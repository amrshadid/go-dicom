// Package testvideo builds Video Endoscopic Image instances around the test
// streams of testdata/video, for the tests of the packages that read, check
// and serve video (dataset, filereader, validate, dicomweb, the command
// line). It is for tests only; nothing outside a _test.go file imports it.
package testvideo

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strconv"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// Fataler is what building an instance needs of a test.
type Fataler interface {
	Helper()
	Fatal(args ...any)
}

// VideoEndoscopicImageStorage is the SOP Class of the instances built.
const VideoEndoscopicImageStorage = "1.2.840.10008.5.1.4.1.1.77.1.1.1"

// The transfer syntaxes of the test streams.
const (
	MPEG2MPML     = "1.2.840.10008.1.2.4.100"
	MPEG4HP41     = "1.2.840.10008.1.2.4.102"
	MPEG4HP41Frag = "1.2.840.10008.1.2.4.102.1"
	HEVCMP51      = "1.2.840.10008.1.2.4.107"
)

// Dir is the directory of the test streams.
func Dir() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..", "..", "testdata", "video")
}

// Stream returns a test stream by name: mpeg2.ts, avc.mp4, hevc.ts...
func Stream(t Fataler, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(Dir(), name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Instance is a Video Endoscopic Image instance holding stream in syntax,
// cut into the number of fragments given, with an empty Basic Offset Table
// (PS3.5 8.2.5). Its attributes describe the test streams: 6 frames of
// 64x48 at 25 frames a second, YBR_PARTIAL_420, 8 bits.
func Instance(t Fataler, uid, syntax string, stream []byte, fragments int) *dataset.Dataset {
	t.Helper()
	ds := dataset.NewDataset()
	set := func(tg tag.Tag, vr dataelem.VR, value any) {
		ds.Remove(tg)
		if err := ds.Add(dataelem.NewDataElement(tg, vr, value)); err != nil {
			t.Fatal(err)
		}
	}
	for _, e := range []struct {
		t     tag.Tag
		vr    dataelem.VR
		value any
	}{
		{tag.New(0x0008, 0x0008), dataelem.CS, `ORIGINAL\PRIMARY`},
		{tag.New(0x0008, 0x0016), dataelem.UI, VideoEndoscopicImageStorage},
		{tag.New(0x0008, 0x0018), dataelem.UI, uid},
		{tag.New(0x0008, 0x0020), dataelem.DA, "20261210"},
		{tag.New(0x0008, 0x0023), dataelem.DA, "20261210"},
		{tag.New(0x0008, 0x0030), dataelem.TM, "120000"},
		{tag.New(0x0008, 0x0033), dataelem.TM, "120000"},
		{tag.New(0x0008, 0x0050), dataelem.SH, ""},
		{tag.New(0x0008, 0x0060), dataelem.CS, "ES"},
		{tag.New(0x0008, 0x0070), dataelem.LO, ""},
		{tag.New(0x0008, 0x0090), dataelem.PN, ""},
		{tag.New(0x0010, 0x0010), dataelem.PN, "Test^Video"},
		{tag.New(0x0010, 0x0020), dataelem.LO, "TV-001"},
		{tag.New(0x0010, 0x0030), dataelem.DA, ""},
		{tag.New(0x0010, 0x0040), dataelem.CS, ""},
		{tag.New(0x0018, 0x0040), dataelem.IS, "25"},       // Cine Rate
		{tag.New(0x0018, 0x1063), dataelem.DS, "40"},       // Frame Time
		{tag.New(0x0018, 0x1244), dataelem.US, uint16(0)},  // Preferred Playback Sequencing
		{tag.New(0x0020, 0x000D), dataelem.UI, uid + ".1"}, // Study Instance UID
		{tag.New(0x0020, 0x000E), dataelem.UI, uid + ".2"}, // Series Instance UID
		{tag.New(0x0020, 0x0010), dataelem.SH, ""},
		{tag.New(0x0020, 0x0011), dataelem.IS, "1"},
		{tag.New(0x0020, 0x0013), dataelem.IS, "1"},
		{tag.New(0x0020, 0x0020), dataelem.CS, ""},
		{tag.New(0x0028, 0x0002), dataelem.US, uint16(3)},
		{tag.New(0x0028, 0x0004), dataelem.CS, "YBR_PARTIAL_420"},
		{tag.New(0x0028, 0x0006), dataelem.US, uint16(0)},
		{tag.New(0x0028, 0x0008), dataelem.IS, "6"},
		{tag.New(0x0028, 0x0009), dataelem.AT, []byte{0x18, 0x00, 0x63, 0x10}}, // Frame Increment Pointer
		{tag.New(0x0028, 0x0010), dataelem.US, uint16(48)},
		{tag.New(0x0028, 0x0011), dataelem.US, uint16(64)},
		{tag.New(0x0028, 0x0100), dataelem.US, uint16(8)},
		{tag.New(0x0028, 0x0101), dataelem.US, uint16(8)},
		{tag.New(0x0028, 0x0102), dataelem.US, uint16(7)},
		{tag.New(0x0028, 0x0103), dataelem.US, uint16(0)},
		{tag.New(0x0028, 0x2110), dataelem.CS, "01"}, // Lossy Image Compression
	} {
		set(e.t, e.vr, e.value)
	}
	set(tag.New(0x0020, 0x0060), dataelem.CS, "") // Laterality, Type 2C
	// Acquisition Context Sequence, Type 2, empty; Anatomic Region Sequence,
	// Type 1C for a multi-frame VL image, one code of CID 4040.
	if err := ds.AddSequence(tag.New(0x0040, 0x0555), sequence.New()); err != nil {
		t.Fatal(err)
	}
	region := dataset.NewDataset()
	for _, e := range []struct {
		t     tag.Tag
		vr    dataelem.VR
		value string
	}{
		{tag.New(0x0008, 0x0100), dataelem.SH, "818983003"},
		{tag.New(0x0008, 0x0102), dataelem.SH, "SCT"},
		{tag.New(0x0008, 0x0104), dataelem.LO, "Abdomen"},
	} {
		if err := region.Add(dataelem.NewDataElement(e.t, e.vr, e.value)); err != nil {
			t.Fatal(err)
		}
	}
	regions := sequence.New()
	if err := regions.Append(region); err != nil {
		t.Fatal(err)
	}
	if err := ds.AddSequence(tag.New(0x0008, 0x2218), regions); err != nil {
		t.Fatal(err)
	}
	encapsulated, err := compress.EncapsulateFrames([][]byte{stream}, max(fragments, 1), false)
	if err != nil {
		t.Fatal(err)
	}
	set(tag.New(0x7FE0, 0x0010), dataelem.OB, encapsulated)
	ds.SetTransferSyntaxUID(syntax)
	return ds
}

// SetInt replaces an integer attribute of ds: US for the Image Pixel
// attributes, IS for the others.
func SetInt(t Fataler, ds *dataset.Dataset, tg tag.Tag, n int) {
	t.Helper()
	ds.Remove(tg)
	var e *dataelem.DataElement
	if tg.Group() == 0x0028 && tg.Element() != 0x0008 {
		e = dataelem.NewDataElement(tg, dataelem.US, uint16(n))
	} else {
		e = dataelem.NewDataElement(tg, dataelem.IS, strconv.Itoa(n))
	}
	if err := ds.Add(e); err != nil {
		t.Fatal(err)
	}
}

// File is ds written as a DICOM Part 10 file in its own transfer syntax.
func File(t Fataler, ds *dataset.Dataset) []byte {
	t.Helper()
	meta := &filewriter.FileMetaInfo{
		MediaStorageSOPClassUID:    VideoEndoscopicImageStorage,
		MediaStorageSOPInstanceUID: textOf(ds, tag.New(0x0008, 0x0018)),
		TransferSyntaxUID:          ds.TransferSyntaxUID(),
	}
	var out bytes.Buffer
	if err := filewriter.Write(context.Background(), &out, meta, ds, filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func textOf(ds *dataset.Dataset, tg tag.Tag) string {
	if e, ok := ds.Get(tg); ok {
		if s, ok := e.GetValue().(string); ok {
			return s
		}
	}
	return ""
}
