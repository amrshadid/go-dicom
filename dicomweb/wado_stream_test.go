package dicomweb

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"runtime"
	"runtime/debug"
	"testing"
	"time"
)

// multipartWith writes parts, each with the headers given, as a WADO-RS
// response.
func multipartWith(w http.ResponseWriter, headers []textproto.MIMEHeader, bodies ...[]byte) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for i, part := range bodies {
		pw, _ := mw.CreatePart(headers[i])
		_, _ = pw.Write(part)
	}
	_ = mw.Close()
	w.Header().Set("Content-Type", `multipart/related; type="application/dicom"; boundary="`+mw.Boundary()+`"`)
	_, _ = w.Write(body.Bytes())
}

// TestRetrieveStreamHandsEachPartAsAReader: each part comes with its media
// type, its transfer syntax and its headers, and its bytes as a reader, in
// order; a server that sends the file itself is one part.
func TestRetrieveStreamHandsEachPartAsAReader(t *testing.T) {
	first, second := part10(t, "1.2.3.1"), part10(t, "1.2.3.2")
	client := serve(t, func(w http.ResponseWriter, r *http.Request) {
		multipartWith(w, []textproto.MIMEHeader{
			{"Content-Type": {"application/dicom; transfer-syntax=1.2.840.10008.1.2.1"}, "Content-Location": {"http://x/instances/1"}},
			{"Content-Type": {"application/dicom"}},
		}, first, second)
	})
	type seen struct {
		part StreamPart
		data []byte
	}
	var parts []seen
	err := client.RetrieveStream(ctx(t), "1.2.3.100", "", "", 0, func(p StreamPart) error {
		data, err := io.ReadAll(p.Data)
		parts = append(parts, seen{p, data})
		return err
	})
	if err != nil || len(parts) != 2 {
		t.Fatalf("%d parts, %v", len(parts), err)
	}
	if !bytes.Equal(parts[0].data, first) || !bytes.Equal(parts[1].data, second) {
		t.Error("a part's bytes are not what the server sent")
	}
	p := parts[0].part
	if p.MediaType != "application/dicom" || p.TransferSyntax != "1.2.840.10008.1.2.1" || p.Index != 0 ||
		p.Header.Get("Content-Location") != "http://x/instances/1" || p.ContentType != "application/dicom; transfer-syntax=1.2.840.10008.1.2.1" {
		t.Errorf("first part: %+v", p)
	}
	if parts[1].part.TransferSyntax != "" || parts[1].part.Index != 1 {
		t.Errorf("second part: %+v", parts[1].part)
	}

	// The file itself, with no multipart wrapping.
	single := serve(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/dicom")
		_, _ = w.Write(first)
	})
	var got []byte
	if err := single.RetrieveStream(ctx(t), "1.2", "3.4", "1.2.3.9", 0, func(p StreamPart) error {
		var err error
		got, err = io.ReadAll(p.Data)
		return err
	}); err != nil || !bytes.Equal(got, first) {
		t.Errorf("a single file: %d bytes, %v", len(got), err)
	}

	// fn's error stops the retrieval.
	stop := errors.New("enough")
	calls := 0
	if err := client.RetrieveStream(ctx(t), "1.2.3.100", "", "", 0, func(StreamPart) error { calls++; return stop }); !errors.Is(err, stop) || calls != 1 {
		t.Errorf("%d calls, %v", calls, err)
	}
	if err := client.RetrieveStream(ctx(t), "", "", "", 0, func(StreamPart) error { return nil }); err == nil {
		t.Error("a retrieval with no study was sent")
	}
}

// TestRetrieveStreamBoundsEachPart: a part past the bound ends the retrieval
// with a typed error, whether the function was reading it or left it unread,
// and one of exactly the bound is read whole.
func TestRetrieveStreamBoundsEachPart(t *testing.T) {
	small, big := bytes.Repeat([]byte{1}, 1000), bytes.Repeat([]byte{2}, 1001)
	header := textproto.MIMEHeader{"Content-Type": {"application/dicom"}}
	client := serve(t, func(w http.ResponseWriter, r *http.Request) {
		multipartWith(w, []textproto.MIMEHeader{header, header}, small, big)
	})

	var read int
	err := client.RetrieveStream(ctx(t), "1.2.3.100", "", "", 1000, func(p StreamPart) error {
		data, err := io.ReadAll(p.Data)
		if p.Index == 0 && (err != nil || len(data) != 1000) {
			t.Errorf("a part of exactly the bound: %d bytes, %v", len(data), err)
		}
		read++
		return err
	})
	var tooLarge *PartTooLargeError
	if !errors.As(err, &tooLarge) || !errors.Is(err, ErrPartTooLarge) || tooLarge.Index != 1 || tooLarge.Limit != 1000 || read != 2 {
		t.Errorf("reading: %v after %d parts", err, read)
	}

	// Left unread, it is still too large.
	err = client.RetrieveStream(ctx(t), "1.2.3.100", "", "", 1000, func(StreamPart) error { return nil })
	if !errors.Is(err, ErrPartTooLarge) {
		t.Errorf("a part left unread: %v", err)
	}

	// No bound.
	if err := client.RetrieveStream(ctx(t), "1.2.3.100", "", "", 0, func(p StreamPart) error {
		_, err := io.Copy(io.Discard, p.Data)
		return err
	}); err != nil {
		t.Errorf("no bound: %v", err)
	}
}

// patternBody writes size bytes of a repeating pattern to w.
func patternBody(w io.Writer, size int64) {
	chunk := make([]byte, 1<<20)
	for i := range chunk {
		chunk[i] = byte(i * 31)
	}
	for size > 0 {
		n := int64(len(chunk))
		if n > size {
			n = size
		}
		if _, err := w.Write(chunk[:n]); err != nil {
			return
		}
		size -= n
	}
}

// TestRetrieveStreamMemoryDoesNotGrowWithThePart: an instance several times the
// soft memory limit passes through, hashed as it is read, and arrives whole
// with the heap under the limit.
func TestRetrieveStreamMemoryDoesNotGrowWithThePart(t *testing.T) {
	const limit = 64 << 20
	size := int64(256 << 20)
	switch {
	case testing.Short():
		size = 32 << 20
	case raceEnabled:
		size = 96 << 20
	}
	defer debug.SetMemoryLimit(debug.SetMemoryLimit(limit))

	client := serve(t, func(w http.ResponseWriter, r *http.Request) {
		mw := multipart.NewWriter(w)
		w.Header().Set("Content-Type", `multipart/related; type="application/dicom"; boundary="`+mw.Boundary()+`"`)
		pw, _ := mw.CreatePart(textproto.MIMEHeader{"Content-Type": {"application/dicom"}})
		patternBody(pw, size)
		_ = mw.Close()
	})
	want := sha256.New()
	patternBody(want, size)

	runtime.GC()
	stop := make(chan struct{})
	peak := make(chan uint64, 1)
	go func() {
		var top uint64
		var m runtime.MemStats
		tick := time.NewTicker(5 * time.Millisecond)
		defer tick.Stop()
		for {
			runtime.ReadMemStats(&m)
			top = max(top, m.HeapAlloc)
			select {
			case <-stop:
				peak <- top
				return
			case <-tick.C:
			}
		}
	}()
	long, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	got := sha256.New()
	var n int64
	err := client.RetrieveStream(long, "1.2.3.100", "", "", 0, func(p StreamPart) error {
		var err error
		n, err = io.Copy(got, p.Data)
		return err
	})
	close(stop)
	heap := <-peak
	if err != nil || n != size || !bytes.Equal(got.Sum(nil), want.Sum(nil)) {
		t.Fatalf("%d of %d bytes, %v", n, size, err)
	}
	if heap > limit {
		t.Errorf("the heap peaked at %.1f MiB for a part of %d MiB, over %d MiB", float64(heap)/(1<<20), size>>20, limit>>20)
	}
}
