package validate_test

import (
	"bytes"
	"slices"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/internal/testvideo"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/validate"
	"github.com/amrshadid/go-dicom/video"
)

// videoCodes are the codes of the RuleVideo findings of a report.
func videoCodes(findings []validate.Finding) []string {
	var codes []string
	for _, f := range findings {
		if f.Rule == validate.RuleVideo {
			codes = append(codes, f.Code)
		}
	}
	slices.Sort(codes)
	return slices.Compact(codes)
}

func checkVideo(t *testing.T, ds *dataset.Dataset) []string {
	t.Helper()
	report, err := validate.DatasetWithOptions(ds, "", validate.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return videoCodes(report.Findings)
}

// TestVideoInstanceAgreesWithItsStream: an instance whose attributes are
// what its stream holds has no video finding, in each codec and container.
func TestVideoInstanceAgreesWithItsStream(t *testing.T) {
	for _, c := range []struct{ name, syntax string }{
		{"mpeg2.ts", testvideo.MPEG2MPML},
		{"mpeg2.mpg", testvideo.MPEG2MPML},
		{"avc.ts", testvideo.MPEG4HP41},
		{"avc.mp4", testvideo.MPEG4HP41Frag},
		{"hevc.ts", testvideo.HEVCMP51},
		{"hevc.mp4", testvideo.HEVCMP51},
	} {
		ds := testvideo.Instance(t, "1.2.3.4", c.syntax, testvideo.Stream(t, c.name), 3)
		if codes := checkVideo(t, ds); len(codes) != 0 {
			t.Errorf("%s: %v", c.name, codes)
		}
	}
}

// TestVideoFindings plants each mismatch and expects its finding, and only
// it.
func TestVideoFindings(t *testing.T) {
	avc := testvideo.Stream(t, "avc.ts")
	set := func(tg tag.Tag, vr dataelem.VR, value any) func(*testing.T, *dataset.Dataset) {
		return func(t *testing.T, ds *dataset.Dataset) {
			ds.Remove(tg)
			if err := ds.Add(dataelem.NewDataElement(tg, vr, value)); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, c := range []struct {
		code   string
		syntax string
		stream []byte
		plant  func(*testing.T, *dataset.Dataset)
	}{
		{"video-rows-mismatch", testvideo.MPEG4HP41, avc, set(tag.New(0x0028, 0x0010), dataelem.US, uint16(50))},
		{"video-columns-mismatch", testvideo.MPEG4HP41, avc, set(tag.New(0x0028, 0x0011), dataelem.US, uint16(66))},
		{"video-frames-mismatch", testvideo.MPEG4HP41, avc, set(tag.New(0x0028, 0x0008), dataelem.IS, "7")},
		{"video-frame-time-mismatch", testvideo.MPEG4HP41, avc, set(tag.New(0x0018, 0x1063), dataelem.DS, "33.3667")},
		{"video-cine-rate-mismatch", testvideo.MPEG4HP41, avc, set(tag.New(0x0018, 0x0040), dataelem.IS, "30")},
		{"video-photometric", testvideo.MPEG4HP41, avc, set(tag.New(0x0028, 0x0004), dataelem.CS, "RGB")},
		{"video-samples", testvideo.MPEG4HP41, avc, set(tag.New(0x0028, 0x0002), dataelem.US, uint16(1))},
		{"video-planar-configuration", testvideo.MPEG4HP41, avc, set(tag.New(0x0028, 0x0006), dataelem.US, uint16(1))},
		{"video-pixel-representation", testvideo.MPEG4HP41, avc, set(tag.New(0x0028, 0x0103), dataelem.US, uint16(1))},
		{"video-pixel-aspect-ratio", testvideo.MPEG4HP41, avc, set(tag.New(0x0028, 0x0034), dataelem.IS, `1\1`)},
		{"video-stereo-pairs", "1.2.840.10008.1.2.4.105", avc, nil},
		{"video-container", testvideo.MPEG4HP41, testvideo.Stream(t, "avc.264"), nil},
		{"video-codec-mismatch", testvideo.HEVCMP51, avc, nil},
		{"video-stream", testvideo.MPEG4HP41, []byte("no video in here"), nil},
		{"video-hd-size", "1.2.840.10008.1.2.4.101", testvideo.Stream(t, "mpeg2.ts"), nil},
		{"video-bd-size", "1.2.840.10008.1.2.4.103", avc, nil},
	} {
		t.Run(c.code, func(t *testing.T) {
			ds := testvideo.Instance(t, "1.2.3.4", c.syntax, c.stream, 1)
			if c.plant != nil {
				c.plant(t, ds)
			}
			codes := checkVideo(t, ds)
			if !slices.Contains(codes, c.code) {
				t.Fatalf("%v, want %s", codes, c.code)
			}
			// A planted attribute brings no other finding; a stream or
			// syntax that does not fit may bring its own besides.
			if c.plant != nil && len(codes) != 1 {
				t.Errorf("%v, want only %s", codes, c.code)
			}
		})
	}
}

// TestVideoBitDepth: Main 10 is checked against Bits Stored 10, and a
// stream of 8 bits in it is a mismatch.
func TestVideoBitDepth(t *testing.T) {
	ds := testvideo.Instance(t, "1.2.3.4", "1.2.840.10008.1.2.4.108", testvideo.Stream(t, "hevc.ts"), 1)
	testvideo.SetInt(t, ds, tag.New(0x0028, 0x0100), 16)
	testvideo.SetInt(t, ds, tag.New(0x0028, 0x0101), 10)
	testvideo.SetInt(t, ds, tag.New(0x0028, 0x0102), 9)
	if codes := checkVideo(t, ds); !slices.Equal(codes, []string{"video-bit-depth-mismatch"}) {
		t.Fatalf("%v", codes)
	}
}

// TestVideoInFile: the stream left in the file is read through
// Options.Values; with no source the stream checks are left out.
func TestVideoInFile(t *testing.T) {
	ds := testvideo.Instance(t, "1.2.3.4", testvideo.MPEG4HP41Frag, testvideo.Stream(t, "avc.ts"), 4)
	testvideo.SetInt(t, ds, tag.New(0x0028, 0x0008), 9)
	file := testvideo.File(t, ds)
	df, err := filereader.ReadDICOMFileWithOptions(filebase.NewFileReader(bytes.NewReader(file)),
		filereader.ReadOptions{SkipBulkData: true})
	if err != nil {
		t.Fatal(err)
	}
	held, src, err := df.GetDatasetWithValuesIn(bytes.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	report, err := validate.DatasetWithOptions(held, "", validate.Options{Values: src})
	if err != nil {
		t.Fatal(err)
	}
	if codes := videoCodes(report.Findings); !slices.Equal(codes, []string{"video-frames-mismatch"}) {
		t.Fatalf("with the file: %v", codes)
	}
	report, err = validate.DatasetWithOptions(held, "", validate.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if codes := videoCodes(report.Findings); !slices.Equal(codes, []string{"video-stream"}) {
		t.Fatalf("without the file: %v", codes)
	}
	report, err = validate.DatasetWithOptions(held, "", validate.Options{SkipVideo: true})
	if err != nil {
		t.Fatal(err)
	}
	if codes := videoCodes(report.Findings); len(codes) != 0 {
		t.Fatalf("skipped: %v", codes)
	}
}

// TestVideoWithAProbe: Video checks against an Info the caller has.
func TestVideoWithAProbe(t *testing.T) {
	stream := testvideo.Stream(t, "hevc.mp4")
	ds := testvideo.Instance(t, "1.2.3.4", testvideo.HEVCMP51, stream, 1)
	info, err := video.Probe(bytes.NewReader(stream), int64(len(stream)))
	if err != nil {
		t.Fatal(err)
	}
	if f := validate.Video(ds, info); len(f) != 0 {
		t.Fatalf("%v", f)
	}
	info.Frames = 5
	if codes := videoCodes(validate.Video(ds, info)); !slices.Equal(codes, []string{"video-frames-mismatch"}) {
		t.Fatalf("%v", codes)
	}
}
