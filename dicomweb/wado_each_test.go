package dicomweb

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http/httptest"
	"runtime"
	"runtime/debug"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
)

// heldStudy serves n multi-frame instances of study 1.2.3.100, series
// 1.2.3.9, named 1.2.3.7.1 to 1.2.3.7.n.
func heldStudy(t *testing.T, n int) (*Client, *recorder) {
	t.Helper()
	backend := &recorder{}
	for i := 1; i <= n; i++ {
		uid := fmt.Sprintf("1.2.3.7.%d", i)
		file, err := encodeFile(multiFrame(t, uid, 4, 16, 16))
		if err != nil {
			t.Fatal(err)
		}
		backend.hold(uid, file)
	}
	service := httptest.NewServer(NewServer(backend))
	t.Cleanup(service.Close)
	return mustClient(t, service.URL), backend
}

// readParts collects what a streaming call hands over, as MediaParts.
func readParts(parts *[]MediaPart) func(StreamPart) error {
	return func(p StreamPart) error {
		data, err := io.ReadAll(p.Data)
		if err != nil {
			return err
		}
		*parts = append(*parts, MediaPart{Data: data, ContentType: p.ContentType, MediaType: p.MediaType,
			TransferSyntax: p.TransferSyntax, Location: p.Header.Get("Content-Location")})
		return nil
	}
}

// sameParts compares what a streaming call handed over with what its
// buffered twin returned.
func sameParts(t *testing.T, what string, streamed, buffered []MediaPart) {
	t.Helper()
	if len(streamed) != len(buffered) || len(buffered) == 0 {
		t.Fatalf("%s: %d parts streamed, %d buffered", what, len(streamed), len(buffered))
	}
	for i := range buffered {
		if !bytes.Equal(streamed[i].Data, buffered[i].Data) || streamed[i].MediaType != buffered[i].MediaType ||
			streamed[i].TransferSyntax != buffered[i].TransferSyntax || streamed[i].Location != buffered[i].Location {
			t.Errorf("%s: part %d differs: %s %q, buffered %s %q", what, i, streamed[i].ContentType,
				streamed[i].Location, buffered[i].ContentType, buffered[i].Location)
		}
	}
}

// TestStreamingTwinsMatchTheBufferedCalls: frames, bulk data, rendered
// pictures and metadata handed over as they arrive are what the buffered
// calls return, part for part and data set for data set, in JSON and XML.
func TestStreamingTwinsMatchTheBufferedCalls(t *testing.T) {
	client, _ := heldStudy(t, 3)
	ctx := context.Background()
	const study, series, instance = "1.2.3.100", "1.2.3.9", "1.2.3.7.2"

	frames := []int{3, 1, 4}
	buffered, err := client.RetrieveFrames(ctx, study, series, instance, frames, FrameOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var streamed []MediaPart
	if err := client.RetrieveFramesStream(ctx, study, series, instance, frames, FrameOptions{}, 0, readParts(&streamed)); err != nil {
		t.Fatal(err)
	}
	sameParts(t, "frames", streamed, buffered)

	uri := "studies/" + study + "/series/" + series + "/instances/" + instance + "/bulkdata/7FE00010"
	buffered, err = client.RetrieveBulkData(ctx, uri)
	if err != nil {
		t.Fatal(err)
	}
	streamed = nil
	if err := client.RetrieveBulkDataStream(ctx, uri, 0, readParts(&streamed)); err != nil {
		t.Fatal(err)
	}
	sameParts(t, "bulk data", streamed, buffered)

	for _, asked := range [][]int{{2}, {1, 2}} {
		buffered, err = client.RetrieveRendered(ctx, study, series, instance, asked, RenderedOptions{MediaType: mediaPNG})
		if err != nil {
			t.Fatal(err)
		}
		streamed = nil
		if err := client.RetrieveRenderedStream(ctx, study, series, instance, asked, RenderedOptions{MediaType: mediaPNG},
			0, readParts(&streamed)); err != nil {
			t.Fatal(err)
		}
		sameParts(t, fmt.Sprintf("rendered %v", asked), streamed, buffered)
	}

	for _, encoding := range []MetadataEncoding{EncodingJSON, EncodingXML} {
		client := mustClient(t, client.base.String(), WithMetadataEncoding(encoding))
		all, err := client.RetrieveMetadata(ctx, study, "", "")
		if err != nil {
			t.Fatal(err)
		}
		var each []*dataset.Dataset
		if err := client.RetrieveMetadataEach(ctx, study, "", "", 1<<20, func(ds *dataset.Dataset) error {
			each = append(each, ds)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if len(each) != 3 || len(all) != 3 {
			t.Fatalf("%v: %d data sets streamed, %d buffered", encoding, len(each), len(all))
		}
		for i := range all {
			a, _ := all[i].ToDICOMJSONString()
			b, _ := each[i].ToDICOMJSONString()
			if a != b {
				t.Errorf("%v: data set %d differs:\n%s\n%s", encoding, i, b, a)
			}
		}
	}
}

// TestStreamingTwinsBound: a metadata object past its bound is a
// *MatchTooLargeError, a frame past its bound a *PartTooLargeError, a
// part's reader read after the function returned fails, and an error from
// the function is returned as it is.
func TestStreamingTwinsBound(t *testing.T) {
	client, _ := heldStudy(t, 2)
	ctx := context.Background()
	err := client.RetrieveMetadataEach(ctx, "1.2.3.100", "", "", 64, func(*dataset.Dataset) error { return nil })
	if !errors.Is(err, ErrMatchTooLarge) {
		t.Errorf("a metadata object over 64 bytes: %v", err)
	}
	err = client.RetrieveFramesStream(ctx, "1.2.3.100", "1.2.3.9", "1.2.3.7.1", []int{1}, FrameOptions{}, 100,
		func(StreamPart) error { return nil })
	if !errors.Is(err, ErrPartTooLarge) {
		t.Errorf("a frame of 256 bytes under a bound of 100: %v", err)
	}
	var kept io.Reader
	err = client.RetrieveFramesStream(ctx, "1.2.3.100", "1.2.3.9", "1.2.3.7.1", []int{1, 2}, FrameOptions{}, 0,
		func(p StreamPart) error {
			kept = p.Data
			return nil
		})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := kept.Read(make([]byte, 1)); !errors.Is(err, errPartDone) {
		t.Errorf("a part read after its function returned: %v", err)
	}
	stop := errors.New("enough")
	if err := client.RetrieveBulkDataStream(ctx, "studies/1.2.3.100/series/1.2.3.9/instances/1.2.3.7.1/bulkdata/7FE00010", 0,
		func(StreamPart) error { return stop }); err != stop {
		t.Errorf("the function's error came back as %v", err)
	}
}

// TestStoreDatasetsStreamMemoryIsBounded: 1,000 data sets of 1 MB each
// (100 under -short), each made when next asks for it, are written into the
// request as they go, and the server keeps them all with the heap held to
// a few MiB, where StoreDatasets would hold every file at once.
func TestStoreDatasetsStreamMemoryIsBounded(t *testing.T) {
	count := 1000
	if testing.Short() {
		count = 100
	}
	const size, limit = 1 << 20, 64 << 20
	defer debug.SetMemoryLimit(debug.SetMemoryLimit(limit))
	backend := &discardBackend{}
	service := httptest.NewServer(NewServer(backend))
	defer service.Close()
	client := mustClient(t, service.URL)

	pixels := bytes.Repeat([]byte{0x5A}, size)
	i := 0
	next := func() (*dataset.Dataset, error) {
		if i == count {
			return nil, io.EOF
		}
		ds := instance(t, fmt.Sprintf("1.2.826.0.1.3680043.10.511.%d", i))
		_ = ds.Add(dataelem.NewDataElement(tagPixelData, dataelem.OW, pixels))
		i++
		return ds, nil
	}
	runtime.GC()
	stop := make(chan struct{})
	peak := peakHeap(stop)
	start := time.Now()
	result, err := client.StoreDatasetsStream(context.Background(), "", next)
	close(stop)
	heap := <-peak
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Stored) != count || backend.kept.Load() != int64(count) {
		t.Fatalf("stored %d, the server kept %d of %d", len(result.Stored), backend.kept.Load(), count)
	}
	t.Logf("%d data sets of 1 MB in %v: peak heap %.1f MiB", count, time.Since(start).Round(time.Millisecond), float64(heap)/(1<<20))
	if heap > 2*limit && !raceEnabled {
		t.Errorf("the heap peaked at %.1f MiB", float64(heap)/(1<<20))
	}

	// A data set that is not an instance ends the request with the reason.
	_, err = client.StoreDatasetsStream(context.Background(), "", func() (*dataset.Dataset, error) {
		return dataset.NewDataset(), nil
	})
	if err == nil {
		t.Error("a data set with no SOP Instance UID was sent")
	}
}
