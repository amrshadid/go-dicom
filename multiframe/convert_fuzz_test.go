package multiframe_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/multiframe"
	"github.com/amrshadid/go-dicom/tag"
)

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
	return df.GetDataset(), true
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

// FuzzExtractFrames fuzzes frame extraction (PS3.4 Y.3.3) from a data set
// read from bytes, with a Frame Range Key of the kind chosen made of the
// key bytes: kind 0 is Simple Frame List, 1 Calculated Frame List, 2 Time
// Range. Number of Frames, the functional groups and the pixel data are the
// file's and need not agree; extraction may refuse them, and must never
// panic or allocate for frames the pixel data does not hold.
//
//	go test ./multiframe/ -run='^$' -fuzz='^FuzzExtractFrames$' -fuzztime=60s
func FuzzExtractFrames(f *testing.F) {
	var series []*dataset.Dataset
	for i := 1; i <= 3; i++ {
		series = append(series, ctImage(f, i, float64(i)*2.5))
	}
	enhanced, err := multiframe.ToEnhanced(series, multiframe.Options{})
	if err != nil {
		f.Fatal(err)
	}
	f.Add(fuzzFile(f, enhanced), byte(0), ul(1, 3))
	f.Add(fuzzFile(f, enhanced), byte(1), ul(1, 0xFFFFFFFF, 2))
	f.Add(fuzzFile(f, enhanced), byte(2), fd(0, 1))
	f.Add([]byte{}, byte(0), []byte{})

	f.Fuzz(func(t *testing.T, data []byte, kind byte, key []byte) {
		ds, ok := fuzzDataset(data)
		if !ok {
			return
		}
		keyTag := [...]tag.Tag{tag.New(0x0008, 0x1161), tag.New(0x0008, 0x1162), tag.New(0x0008, 0x1163)}[kind%3]
		vr := dataelem.UL
		if kind%3 == 2 {
			vr = dataelem.FD
		}
		id := dataset.NewDataset()
		_ = id.Add(dataelem.NewDataElement(keyTag, vr, key))
		r, err := multiframe.FrameRangeOf(id)
		if err != nil {
			return
		}
		out, err := multiframe.ExtractFrames(ds, r, multiframe.Options{SOPInstanceUID: "1.2.3"})
		if err != nil {
			return
		}
		_, _ = out.GetPixelDataInfo()
	})
}

// FuzzApplyView fuzzes a view (PS3.4 C.3.5) of two Classic images and a
// third instance read from bytes, which may refer to them in any way, with
// any Referenced Frame Number: the view converts the images and updates
// the third. It may refuse; it must never panic.
//
//	go test ./multiframe/ -run='^$' -fuzz='^FuzzApplyView$' -fuzztime=60s
func FuzzApplyView(f *testing.F) {
	a, b := ctImage(f, 1, 0), ctImage(f, 2, 2.5)
	refs := map[string]string{get(b, 0x0008, 0x0018): get(b, 0x0008, 0x0016)}
	f.Add(fuzzFile(f, presentationState(f, "1.2.3.9", get(a, 0x0020, 0x000E), refs, nil)), true)
	f.Add(fuzzFile(f, presentationState(f, "1.2.3.9", get(a, 0x0020, 0x000E), refs,
		map[string]string{get(b, 0x0008, 0x0018): `1\7\-2\x`})), false)
	f.Add([]byte{}, true)

	f.Fuzz(func(t *testing.T, data []byte, back bool) {
		other, ok := fuzzDataset(data)
		if !ok {
			return
		}
		res, err := multiframe.ApplyView([]*dataset.Dataset{a, b, other}, multiframe.EnhancedView, multiframe.Options{})
		if header, ok := fuzzHeader(data); ok {
			// The same file as a header whose bulk data stayed in it.
			headers := multiframe.Options{WithoutPixelData: true}
			_, _ = multiframe.ApplyView([]*dataset.Dataset{a, b, header}, multiframe.EnhancedView, headers)
			_, _ = multiframe.ApplyView([]*dataset.Dataset{header}, multiframe.ClassicView, headers)
		}
		if err != nil || !back {
			return
		}
		_, _ = multiframe.ApplyView(res.Instances, multiframe.ClassicView, multiframe.Options{})
	})
}

// fuzzHeader is a data set read from bytes with its bulk data left in them
// (dataelem.ValueInFile), as a view made from headers reads one.
func fuzzHeader(data []byte) (*dataset.Dataset, bool) {
	if len(data) > 256<<10 {
		return nil, false
	}
	in := bytes.NewReader(data)
	df, err := filereader.ReadDICOMFileWithOptions(filebase.NewFileReader(in), filereader.ReadOptions{SkipBulkData: true})
	if err != nil || df == nil {
		return nil, false
	}
	ds, _, err := df.GetDatasetWithValuesIn(in)
	return ds, err == nil
}
