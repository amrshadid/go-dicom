package multiframe_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/multiframe"
	"github.com/amrshadid/go-dicom/tag"
)

// maxFuzzFrames is the most frames a data set may declare for the conversion
// fuzz targets to run on it. Each image ToClassic makes holds a copy of the
// instance's attributes, so a count of millions with a few bytes of pixels
// for each is a request for gigabytes that a fuzz run is not to be killed by.
const maxFuzzFrames = 256

// fuzzFile writes ds as a Part 10 file, for a seed.
func fuzzFile(f *testing.F, ds *dataset.Dataset) []byte {
	f.Helper()
	var buf bytes.Buffer
	if err := filewriter.Write(context.Background(), &buf, nil, ds, filewriter.WriteOptions{}); err != nil {
		f.Fatal(err)
	}
	return buf.Bytes()
}

// fuzzDataset reads bytes as a file, and gives its data set when it is one the
// conversion targets may run on.
func fuzzDataset(data []byte) (*dataset.Dataset, bool) {
	if len(data) > 256<<10 {
		return nil, false
	}
	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(data)))
	if err != nil || df == nil {
		return nil, false
	}
	ds := df.GetDataset()
	if n, ok := ds.Uint(tag.New(0x0028, 0x0008)); ok && n > maxFuzzFrames {
		return nil, false
	}
	return ds, true
}

// FuzzToClassic fuzzes the conversion of an enhanced multi-frame image into
// Classic images (PS3.4 C.3.5) on a data set read from bytes.
//
// The number of frames, the Functional Group Sequences and the pixel data
// are the file's, and need not agree. The conversion may refuse the data set;
// what it must never do is panic, and what it makes must be images it can
// itself be asked about.
//
//	go test ./multiframe/ -run='^$' -fuzz='^FuzzToClassic$' -fuzztime=60s
func FuzzToClassic(f *testing.F) {
	var series []*dataset.Dataset
	for i := 1; i <= 3; i++ {
		series = append(series, ctImage(f, i, float64(i)*2.5))
	}
	enhanced, err := multiframe.ToEnhanced(series, multiframe.Options{})
	if err != nil {
		f.Fatal(err)
	}
	f.Add(fuzzFile(f, enhanced))
	f.Add(fuzzFile(f, series[0]))
	f.Add([]byte{})

	f.Fuzz(func(t *testing.T, data []byte) {
		ds, ok := fuzzDataset(data)
		if !ok {
			return
		}
		out, err := multiframe.ToClassic(ds, multiframe.Options{})
		if err != nil || out == nil {
			return
		}
		for _, instance := range out.Instances {
			_, _ = instance.GetPixelDataInfo()
		}
	})
}

// FuzzToEnhanced fuzzes the conversion of Classic images into one enhanced
// multi-frame image on two data sets read from bytes.
//
// The attributes that must agree across the images, the pixel data and the
// Rescale and window attributes are the files', and need not. The conversion
// may refuse them; what it must never do is panic.
//
//	go test ./multiframe/ -run='^$' -fuzz='^FuzzToEnhanced$' -fuzztime=60s
func FuzzToEnhanced(f *testing.F) {
	a, b := ctImage(f, 1, 0), ctImage(f, 2, 2.5)
	f.Add(fuzzFile(f, a), fuzzFile(f, b))
	f.Add(fuzzFile(f, a), fuzzFile(f, a))
	f.Add([]byte{}, []byte{})

	f.Fuzz(func(t *testing.T, first, second []byte) {
		one, ok := fuzzDataset(first)
		if !ok {
			return
		}
		frames := []*dataset.Dataset{one}
		if two, ok := fuzzDataset(second); ok {
			frames = append(frames, two)
		}
		_, _ = multiframe.ToEnhanced(frames, multiframe.Options{})
	})
}
