package dicomweb

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/tag"
)

// streamer is a StreamBackend that keeps what it is given to stream: a
// digest and the length of the bytes, or the bytes themselves when keep is
// set, under the SOP Instance UID it reads from them.
type streamer struct {
	recorder
	mu      sync.Mutex
	infos   []instanceInfo
	digests [][32]byte
	lengths []int64
	bodies  [][]byte
	keep    bool
	fail    map[string]bool
}

func (s *streamer) PutStream(_ context.Context, data io.Reader) error {
	hash := sha256.New()
	var body bytes.Buffer
	head := &headReader{src: io.TeeReader(data, hash), max: 1 << 20}
	info, err := instanceHeader(head)
	if err != nil {
		return err
	}
	sink := io.Discard
	if s.keep {
		sink = &body
		body.Write(head.buf)
	}
	n, err := io.Copy(sink, io.TeeReader(data, hash))
	if err != nil {
		return err
	}
	n += int64(len(head.buf))
	if s.fail[info.instance] {
		return errors.New("disk full at /srv/archive")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.infos = append(s.infos, info)
	s.lengths = append(s.lengths, n)
	var digest [32]byte
	copy(digest[:], hash.Sum(nil))
	s.digests = append(s.digests, digest)
	s.bodies = append(s.bodies, body.Bytes())
	return nil
}

// TestStoreStreamsToAStreamBackend: each part reaches a StreamBackend as
// the bytes that were sent, not a data set read and written again, with the
// UIDs its header names; the answer is the one Put would have given.
func TestStoreStreamsToAStreamBackend(t *testing.T) {
	files := [][]byte{part10(t, "1.2.3.1"), part10(t, "1.2.3.2")}
	backend := &streamer{keep: true}
	status, answer, raw := post(t, NewServer(backend), "/studies/1.2.3.100", files...)
	if status != http.StatusOK {
		t.Fatalf("status %d: %s", status, raw)
	}
	if len(backend.put) != 0 {
		t.Errorf("Put was called %d times beside PutStream", len(backend.put))
	}
	if len(backend.bodies) != 2 {
		t.Fatalf("PutStream was called %d times", len(backend.bodies))
	}
	for i, body := range backend.bodies {
		if !bytes.Equal(body, files[i]) {
			t.Errorf("instance %d: %d bytes kept, not the %d sent", i, len(body), len(files[i]))
		}
	}
	if want := (instanceInfo{class: ctClass, instance: "1.2.3.1", study: "1.2.3.100"}); backend.infos[0] != want {
		t.Errorf("PutStream was given %+v, want %+v", backend.infos[0], want)
	}
	if kept := listed(answer, "00081199"); len(kept) != 2 {
		t.Errorf("the answer lists %v", kept)
	}
}

// TestStreamBackendRefusals: a part of another study is refused A900 and the
// archive never sees it; one the archive fails is 0110; a part that is not
// a DICOM file is counted and not listed, as Put's path does.
func TestStreamBackendRefusals(t *testing.T) {
	backend := &streamer{fail: map[string]bool{"1.2.3.2": true}}
	other := instance(t, "1.2.3.3")
	if err := other.Add(dataelem.NewDataElement(tagStudyUID, dataelem.UI, "1.2.3.999")); err != nil {
		t.Fatal(err)
	}
	otherFile, err := encodeFile(other)
	if err != nil {
		t.Fatal(err)
	}
	status, answer, raw := post(t, NewServer(backend), "/studies/1.2.3.100",
		part10(t, "1.2.3.1"), part10(t, "1.2.3.2"), otherFile, []byte("not a DICOM file"))
	if status != http.StatusAccepted {
		t.Fatalf("status %d: %s", status, raw)
	}
	if got := listed(answer, "00081198"); got["1.2.3.2"] != reasonProcessingFailure || got["1.2.3.3"] != reasonDoesNotMatch {
		t.Errorf("refused %v", got)
	}
	if len(backend.infos) != 1 || backend.infos[0].instance != "1.2.3.1" {
		t.Errorf("the archive kept %+v", backend.infos)
	}
}

// TestStreamBackendHeaderBound: a file whose identifying attributes do not
// come within WithMaxHeaderBytes is refused 0110 without being read whole.
func TestStreamBackendHeaderBound(t *testing.T) {
	backend := &streamer{}
	// A long private value before the study and series: the UIDs come past
	// the bound.
	ds := instance(t, "1.2.3.1")
	if err := ds.Add(dataelem.NewDataElement(tag.New(0x0009, 0x0010), dataelem.LO, "EXAMPLE")); err != nil {
		t.Fatal(err)
	}
	if err := ds.Add(dataelem.NewDataElement(tag.New(0x0009, 0x1010), dataelem.OB, make([]byte, 64<<10))); err != nil {
		t.Fatal(err)
	}
	file, err := encodeFile(ds)
	if err != nil {
		t.Fatal(err)
	}
	status, answer, raw := post(t, NewServer(backend, WithMaxHeaderBytes(16<<10)), "/studies", file)
	if status != http.StatusConflict {
		t.Fatalf("status %d: %s", status, raw)
	}
	if got := listed(answer, "00081198"); len(got) != 0 {
		// Without a header read there is no SOP Instance UID to list.
		t.Errorf("refused %v", got)
	}
	if len(backend.infos) != 0 {
		t.Errorf("the archive was given %d", len(backend.infos))
	}
}

// pixelsAfter is a Part 10 file of header followed by a Pixel Data value of
// n bytes, as a reader that makes the value as it is read.
func pixelsAfter(header []byte, n uint32) io.Reader {
	element := make([]byte, 12)
	binary.LittleEndian.PutUint16(element[0:], 0x7FE0)
	binary.LittleEndian.PutUint16(element[2:], 0x0010)
	copy(element[4:], "OB")
	binary.LittleEndian.PutUint32(element[8:], n)
	return io.MultiReader(bytes.NewReader(header), bytes.NewReader(element),
		io.LimitReader(zeros{}, int64(n)))
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

// TestStreamBackendMemoryIsBounded: three instances of 128 MiB stored through
// a StreamBackend keep the heap far below one of them, since a part is
// read past its header straight into the archive.
func TestStreamBackendMemoryIsBounded(t *testing.T) {
	if testing.Short() {
		t.Skip("sends 384 MiB")
	}
	const size = 128 << 20
	backend := &streamer{}
	service := httptest.NewServer(NewServer(backend))
	t.Cleanup(service.Close)

	reader, writer := io.Pipe()
	body := multipart.NewWriter(writer)
	go func() {
		for i := range 3 {
			part, err := body.CreatePart(map[string][]string{"Content-Type": {mediaDICOM}})
			if err == nil {
				_, err = io.Copy(part, pixelsAfter(part10(t, fmt.Sprintf("1.2.3.%d", i+1)), size))
			}
			if err != nil {
				_ = writer.CloseWithError(err)
				return
			}
		}
		_ = writer.CloseWithError(body.Close())
	}()

	runtime.GC()
	var peak atomic.Uint64
	done := make(chan struct{})
	go func() {
		var stats runtime.MemStats
		for {
			runtime.ReadMemStats(&stats)
			if stats.HeapAlloc > peak.Load() {
				peak.Store(stats.HeapAlloc)
			}
			select {
			case <-done:
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
	}()
	request, err := http.NewRequest(http.MethodPost, service.URL+"/studies", reader)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", `multipart/related; type="application/dicom"; boundary=`+body.Boundary())
	response, err := http.DefaultClient.Do(request)
	close(done)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status %d", response.StatusCode)
	}
	if len(backend.lengths) != 3 {
		t.Fatalf("the archive kept %d", len(backend.lengths))
	}
	for i, n := range backend.lengths {
		if n < size {
			t.Errorf("instance %d: %d bytes kept", i, n)
		}
	}
	t.Logf("3 instances of %d MiB: peak heap %d MiB", size>>20, peak.Load()>>20)
	if got := peak.Load(); got > 64<<20 {
		t.Errorf("the heap reached %d MiB storing 3 instances of %d MiB", got>>20, size>>20)
	}
}
