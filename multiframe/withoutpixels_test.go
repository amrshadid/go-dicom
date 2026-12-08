package multiframe_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/multiframe"
	"github.com/amrshadid/go-dicom/tag"
)

var pixelDataTag = tag.New(0x7FE0, 0x0010)

// header is an instance as a read with SkipBulkData gives it: its Pixel
// Data a dataelem.ValueInFile of the length it had, short by cut bytes.
func header(t testing.TB, ds *dataset.Dataset, cut int64) *dataset.Dataset {
	t.Helper()
	out := ds.Clone()
	elem, ok := out.Get(pixelDataTag)
	if !ok {
		t.Fatalf("no Pixel Data")
	}
	b, ok := elem.Bytes()
	if !ok {
		t.Fatalf("Pixel Data is not bytes")
	}
	out.Remove(pixelDataTag)
	ref := dataelem.ValueInFile{Offset: 1024, Length: int64(len(b)) - cut}
	if err := out.Add(dataelem.NewDataElement(pixelDataTag, elem.GetVR(), ref)); err != nil {
		t.Fatal(err)
	}
	return out
}

// encoded is a data set's bytes without its Pixel Data.
func encoded(t testing.TB, ds *dataset.Dataset) []byte {
	t.Helper()
	c := ds.Clone()
	c.Remove(pixelDataTag)
	var buf bytes.Buffer
	if err := filewriter.Write(context.Background(), &buf, nil, c, filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// sameButPixels fails unless the views made with and without pixels hold
// the same instances, the same but for Pixel Data, which only the one made
// with pixels has.
func sameButPixels(t *testing.T, full, headers *multiframe.ViewResult) {
	t.Helper()
	if len(full.Instances) != len(headers.Instances) || len(full.Unconverted) != len(headers.Unconverted) {
		t.Fatalf("with pixels %d instances (%d unconverted), without %d (%d)",
			len(full.Instances), len(full.Unconverted), len(headers.Instances), len(headers.Unconverted))
	}
	for i := range full.Instances {
		if !bytes.Equal(encoded(t, full.Instances[i]), encoded(t, headers.Instances[i])) {
			t.Errorf("instance %d differs without its pixels", i)
		}
	}
}

// TestViewWithoutPixelData: Options.WithoutPixelData makes the same view,
// UIDs and all, from headers whose Pixel Data was left in the file, with no
// Pixel Data in what it converted; the Classic view of what that made too.
func TestViewWithoutPixelData(t *testing.T) {
	var set, headers []*dataset.Dataset
	for i := 0; i < 3; i++ {
		ct := ctImage(t, i+1, float64(i)*2.5)
		set = append(set, ct)
		headers = append(headers, header(t, ct, 0))
	}
	full, err := multiframe.ApplyView(set, multiframe.EnhancedView, multiframe.Options{})
	if err != nil {
		t.Fatal(err)
	}
	made, err := multiframe.ApplyView(headers, multiframe.EnhancedView, multiframe.Options{WithoutPixelData: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(made.Conversions) != 1 {
		t.Fatalf("%d conversions", len(made.Conversions))
	}
	sameButPixels(t, full, made)
	if made.Instances[0].Contains(pixelDataTag) {
		t.Errorf("the enhanced image made without pixels has Pixel Data")
	}

	enhanced := header(t, full.Instances[0], 0)
	back, err := multiframe.ApplyView([]*dataset.Dataset{full.Instances[0]}, multiframe.ClassicView, multiframe.Options{})
	if err != nil {
		t.Fatal(err)
	}
	backHeaders, err := multiframe.ApplyView([]*dataset.Dataset{enhanced}, multiframe.ClassicView, multiframe.Options{WithoutPixelData: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(backHeaders.Conversions) != 1 || len(backHeaders.Instances) != 3 {
		t.Fatalf("the classic view without pixels: %d instances, %v unconverted", len(backHeaders.Instances), backHeaders.Unconverted)
	}
	sameButPixels(t, back, backHeaders)
	for _, ds := range backHeaders.Instances {
		if ds.Contains(pixelDataTag) {
			t.Errorf("a Classic image made without pixels has Pixel Data")
		}
	}
}

// TestWithoutPixelDataRefusesShortPixels: native Pixel Data left in the
// file that cannot hold the frames is refused, as it is when read.
func TestWithoutPixelDataRefusesShortPixels(t *testing.T) {
	var headers []*dataset.Dataset
	for i := 0; i < 2; i++ {
		headers = append(headers, header(t, ctImage(t, i+1, float64(i)), 4))
	}
	if _, err := multiframe.ToEnhanced(headers, multiframe.Options{WithoutPixelData: true}); err == nil {
		t.Errorf("images whose Pixel Data is short were converted")
	}
	enhanced, err := multiframe.ToEnhanced([]*dataset.Dataset{ctImage(t, 1, 0), ctImage(t, 2, 1)}, multiframe.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := multiframe.ToClassic(header(t, enhanced, 4), multiframe.Options{WithoutPixelData: true}); err == nil {
		t.Errorf("an enhanced image whose Pixel Data is short was converted")
	}
}
