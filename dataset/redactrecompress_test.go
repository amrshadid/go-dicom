package dataset_test

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
)

// expectedRedaction is what DecompressRedactingRegionsWith leaves of ds's
// pixels: the samples a recompressed redaction has to decode to.
func expectedRedaction(t *testing.T, ds *dataset.Dataset, options dataset.RedactOptions, regions ...dataset.PixelRegion) []byte {
	t.Helper()
	copied := ds.Clone()
	if err := copied.DecompressRedactingRegionsWith(options, regions...); err != nil {
		t.Fatal(err)
	}
	return append([]byte(nil), storedPixels(t, copied)...)
}

// TestRecompressRedactingRegionsKeepsTheSyntax: in each syntax with a
// lossless coder, the filled image stays in its syntax and decodes to what
// DecompressRedactingRegionsWith gives, frame for frame; gray at 8 and 12
// bits, RGB, several frames. Left in its file and coded as it is written,
// the image is written as the same bytes.
func TestRecompressRedactingRegionsKeepsTheSyntax(t *testing.T) {
	images := []struct {
		name                           string
		columns, rows, samples, frames int
		allocated, stored              int
		photometric                    string
	}{
		{"12-bit gray, 3 frames", 33, 21, 1, 3, 16, 12, "MONOCHROME2"},
		{"8-bit RGB, 2 frames", 24, 18, 3, 2, 8, 8, "RGB"},
	}
	fill := int64(7)
	for _, syntax := range []string{
		compress.RLELossless, compress.JPEGLSLossless, compress.JPEGLSNearLossless, compress.JPEGLosslessNonHierarch,
		compress.JPEGLossless, compress.JPEG2000Lossless, compress.HTJ2KLossless, compress.JPEGXLLossless,
		compress.DeflatedImageFrameCompression,
	} {
		encoder, _ := dataset.PixelEncoderFor(syntax)
		for _, im := range images {
			ds, _ := nativeImage(im.columns, im.rows, im.samples, im.frames, im.allocated, im.stored, false, im.photometric, 0)
			if err := encoder.EncodeInPlace(ds, dataset.EncoderParams{}); err != nil {
				t.Fatalf("%s, %s: %v", encoder.Name, im.name, err)
			}
			options := dataset.RedactOptions{}
			if im.samples == 1 {
				options.Fill = &fill
			}
			regions := []dataset.PixelRegion{{X: 3, Y: 2, Width: 10, Height: 5}, {X: 20, Y: 10, Width: 30, Height: 30}}
			want := expectedRedaction(t, ds, options, regions...)
			inFile := recompressedInFile(t, ds, options, regions...)

			kept, err := ds.RecompressRedactingRegionsWith(options, regions...)
			if err != nil || !kept {
				t.Fatalf("%s, %s: kept %v, %v", encoder.Name, im.name, kept, err)
			}
			if ds.TransferSyntaxUID() != syntax {
				t.Errorf("%s, %s: the syntax is %s", encoder.Name, im.name, ds.TransferSyntaxUID())
			}
			if ds.Contains(tagLossy) {
				t.Errorf("%s, %s: a lossless recoding recorded a loss", encoder.Name, im.name)
			}
			if !bytes.Equal(fileBytes(t, ds, nil), inFile) {
				t.Errorf("%s, %s: left in the file, the image is written otherwise", encoder.Name, im.name)
			}
			if err := ds.DecompressInPlace(); err != nil {
				t.Fatalf("%s, %s: decompress: %v", encoder.Name, im.name, err)
			}
			if got := storedPixels(t, ds); !bytes.Equal(got[:len(want)], want) {
				t.Errorf("%s, %s: the recoded image does not decode to the filled samples", encoder.Name, im.name)
			}
		}
	}
}

// fileBytes is ds written as a file, its values left in a file copied from
// source.
func fileBytes(t *testing.T, ds *dataset.Dataset, source *os.File) []byte {
	t.Helper()
	path := filepath.Join(t.TempDir(), "out.dcm")
	opts := filewriter.WriteOptions{}
	if source != nil {
		opts.Source = source
	}
	if err := filewriter.WriteFile(context.Background(), path, nil, ds, opts); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// recompressedInFile writes ds to a file, reads it back with its Pixel Data
// left there, fills the regions with RecompressRedactingRegionsWith and
// returns the file then written: each frame decoded, filled and coded as
// it is written.
func recompressedInFile(t *testing.T, ds *dataset.Dataset, options dataset.RedactOptions, regions ...dataset.PixelRegion) []byte {
	t.Helper()
	path := filepath.Join(t.TempDir(), "in.dcm")
	if err := filewriter.WriteFile(context.Background(), path, nil, ds, filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	df, err := filereader.ReadDICOMFileWithOptions(filebase.NewFileReader(f),
		filereader.ReadOptions{SkipBulkData: true, BulkDataThreshold: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	left, err := df.GetDatasetWithValuesInFile()
	if err != nil {
		t.Fatal(err)
	}
	if kept, err := left.RecompressRedactingRegionsWith(options, regions...); err != nil || !kept {
		t.Fatalf("left in the file: kept %v, %v", kept, err)
	}
	return fileBytes(t, left, f)
}

// TestRecompressRedactingRegionsLeavesALossySyntaxNative: JPEG Baseline is
// not coded again, which would lose more: the image is left native, as
// DecompressRedactingRegionsWith leaves it, and false says so. Native
// pixels are filled in place, their syntax kept.
func TestRecompressRedactingRegionsLeavesALossySyntaxNative(t *testing.T) {
	ds, _ := nativeImage(16, 16, 1, 2, 8, 8, false, "MONOCHROME2", 0)
	if err := ds.CompressJPEGBaselineInPlace(90); err != nil {
		t.Fatal(err)
	}
	region := dataset.PixelRegion{X: 1, Y: 1, Width: 4, Height: 4}
	want := expectedRedaction(t, ds, dataset.RedactOptions{}, region)
	kept, err := ds.RecompressRedactingRegionsWith(dataset.RedactOptions{}, region)
	if err != nil || kept {
		t.Fatalf("kept %v, %v; want false, nil", kept, err)
	}
	if ds.TransferSyntaxUID() != "1.2.840.10008.1.2.1" || !bytes.Equal(storedPixels(t, ds), want) {
		t.Errorf("syntax %s, or the pixels differ from DecompressRedactingRegionsWith's", ds.TransferSyntaxUID())
	}

	native, _ := nativeImage(16, 16, 1, 2, 8, 8, false, "MONOCHROME2", 0)
	if kept, err := native.RecompressRedactingRegionsWith(dataset.RedactOptions{}, region); err != nil || !kept {
		t.Errorf("native: kept %v, %v; want true, nil", kept, err)
	}
	if _, err := native.RecompressRedactingRegionsWith(dataset.RedactOptions{}); err == nil {
		t.Error("no region was accepted")
	}
}

// heapChild names the variable that makes
// TestRecompressRedactingRegionsHoldsAboutOneFrame measure, in a process of
// its own.
const heapChild = "GODICOM_REDACT_HEAP_CHILD"

// TestRecompressRedactingRegionsHoldsAboutOneFrame measures the live heap
// while a 200-frame RLE image is filled and coded again. Beside the stored
// image and the coded result it holds what one frame's decoding and coding
// take, whatever the frame count; decoding the image whole
// (DecompressRedactingRegionsWith) holds all 200. Left in its file and coded
// as the output is written, the image holds that frame's work alone: neither
// the stored image nor the result is in memory. It measures in a process of
// its own, where no other test's goroutines allocate beside it.
func TestRecompressRedactingRegionsHoldsAboutOneFrame(t *testing.T) {
	if testing.Short() {
		t.Skip("codes 200 frames")
	}
	if os.Getenv(heapChild) == "" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestRecompressRedactingRegionsHoldsAboutOneFrame$", "-test.v", "-test.count=1")
		cmd.Env = append(os.Environ(), heapChild+"=1")
		out, err := cmd.CombinedOutput()
		t.Logf("%s", out)
		if err != nil {
			t.Fatalf("the measuring process: %v", err)
		}
		return
	}
	const columns, rows, frames = 256, 256, 200
	const frameBytes = columns * rows * 2
	region := dataset.PixelRegion{X: 0, Y: 0, Width: 64, Height: 16}
	image := func() (*dataset.Dataset, int64) {
		ds, _ := nativeImage(columns, rows, 1, frames, 16, 12, false, "MONOCHROME2", 0)
		if err := ds.CompressRLELosslessInPlace(); err != nil {
			t.Fatal(err)
		}
		return ds, int64(len(storedPixels(t, ds)))
	}

	// What is held is weighed at each step of each frame's recoding, with a
	// collection first, from the goroutine doing the work: what is counted
	// is what is live there, not what a collection running beside the work
	// had not yet reached.
	ds, stored := image()
	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)
	var peak uint64
	steps := 0
	restore := dataset.SetRecodeStep(func() {
		steps++
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		peak = max(peak, m.HeapAlloc)
	})
	kept, err := ds.RecompressRedactingRegionsWith(dataset.RedactOptions{}, region)
	restore()
	if err != nil || !kept {
		t.Fatalf("kept %v, %v", kept, err)
	}
	if steps != 3*frames {
		t.Fatalf("%d steps weighed, want %d", steps, 3*frames)
	}
	// Beside the stored image and the result being written (its room is
	// the stored size), what a frame's work holds.
	held := int64(peak) - int64(before.HeapAlloc) - stored
	ds, _ = image()
	whole := peakDuring(func() {
		if err := ds.DecompressRedactingRegionsWith(dataset.RedactOptions{}, region); err != nil {
			t.Fatal(err)
		}
	})
	t.Logf("stored %d bytes; recoding held %.1f frames beside the result, decoding whole %.1f frames beside the stored image",
		stored, float64(held)/frameBytes, float64(whole)/frameBytes)
	if held > 4*frameBytes {
		t.Errorf("recoding held %d bytes beside the %d-byte result: %.1f frames of %d, for at most 4",
			held, stored, float64(held)/frameBytes, frames)
	}

	// Left in the file: read with the pixels left there, filled, and
	// written, each frame coded as it is written.
	dir := t.TempDir()
	input, output := filepath.Join(dir, "in.dcm"), filepath.Join(dir, "out.dcm")
	ds, _ = image()
	if err := filewriter.WriteFile(context.Background(), input, nil, ds, filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	ds = nil
	f, err := os.Open(input)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	df, err := filereader.ReadDICOMFileWithOptions(filebase.NewFileReader(f),
		filereader.ReadOptions{SkipBulkData: true, BulkDataThreshold: 1 << 10})
	if err != nil {
		t.Fatal(err)
	}
	inFile, err := df.GetDatasetWithValuesInFile()
	if err != nil {
		t.Fatal(err)
	}
	if kept, err := inFile.RecompressRedactingRegionsWith(dataset.RedactOptions{}, region); err != nil || !kept {
		t.Fatalf("left in the file: kept %v, %v", kept, err)
	}
	runtime.GC()
	runtime.ReadMemStats(&before)
	peak, steps = 0, 0
	restore = dataset.SetRecodeStep(func() {
		steps++
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		peak = max(peak, m.HeapAlloc)
	})
	err = filewriter.WriteFile(context.Background(), output, nil, inFile, filewriter.WriteOptions{Source: f})
	restore()
	if err != nil {
		t.Fatal(err)
	}
	if steps != 3*frames {
		t.Fatalf("left in the file: %d steps weighed, want %d", steps, 3*frames)
	}
	streamed := int64(peak) - int64(before.HeapAlloc)
	t.Logf("left in the file: coding as it was written held %.1f frames", float64(streamed)/frameBytes)
	if streamed > 4*frameBytes {
		t.Errorf("coding as it was written held %d bytes: %.1f frames of %d, for at most 4",
			streamed, float64(streamed)/frameBytes, frames)
	}
	written, err := filereader.ReadFile(context.Background(), output, filereader.ReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ds, _ = image()
	want := expectedRedaction(t, ds, dataset.RedactOptions{}, region)
	back := written.GetDataset()
	if back.TransferSyntaxUID() != compress.RLELossless {
		t.Errorf("left in the file, the image was written in %s", back.TransferSyntaxUID())
	}
	if err := back.DecompressInPlace(); err != nil {
		t.Fatal(err)
	}
	if got := storedPixels(t, back); !bytes.Equal(got[:len(want)], want) {
		t.Error("left in the file, the image written does not decode to the image filled")
	}
}

// peakDuring runs work and returns the most the live heap grew above where
// it started while work ran.
func peakDuring(work func()) int64 {
	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)
	var peak atomic.Uint64
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		var m runtime.MemStats
		for {
			runtime.GC()
			runtime.ReadMemStats(&m)
			if m.HeapAlloc > peak.Load() {
				peak.Store(m.HeapAlloc)
			}
			select {
			case <-stop:
				return
			case <-time.After(time.Millisecond):
			}
		}
	}()
	work()
	close(stop)
	wg.Wait()
	return int64(peak.Load()) - int64(before.HeapAlloc)
}

// pydicomSameSamples prints "same" when pydicom decodes the file in
// argv[1] to the samples in argv[2] (native, frame after frame), and what
// differs otherwise.
const pydicomSameSamples = `
import sys
from pydicom import dcmread
ds = dcmread(sys.argv[1])
got = ds.pixel_array.tobytes()
want = open(sys.argv[2], "rb").read()[:len(got)]
print("same" if got == want else "DIFFERENT: %d of %d bytes, %s" % (len(got), len(want), ds.file_meta.TransferSyntaxUID))
`

// TestPydicomDecodesARecompressedRedaction is the archive's acceptance
// check of a fill kept in its lossless syntax: pydicom (with pylibjpeg's
// libjpeg and OpenJPEG plugins) decodes every filled frame to the filled
// samples, in each syntax it decodes, and the syntax is the stored one.
func TestPydicomDecodesARecompressedRedaction(t *testing.T) {
	python := outsidetools.PythonWith(t, "pydicom", "numpy", "pylibjpeg", "libjpeg", "openjpeg")
	script := filepath.Join(t.TempDir(), "same.py")
	if err := os.WriteFile(script, []byte(pydicomSameSamples), 0o600); err != nil {
		t.Fatal(err)
	}
	fill := int64(7)
	for _, syntax := range []string{
		compress.RLELossless, compress.JPEGLSLossless, compress.JPEGLSNearLossless, compress.JPEGLosslessNonHierarch,
		compress.JPEGLossless, compress.JPEG2000Lossless, compress.HTJ2KLossless,
	} {
		encoder, _ := dataset.PixelEncoderFor(syntax)
		for _, im := range []struct {
			name                           string
			columns, rows, samples, frames int
			allocated, stored              int
			photometric                    string
		}{
			{"12-bit gray, 3 frames", 33, 21, 1, 3, 16, 12, "MONOCHROME2"},
			{"8-bit RGB, 2 frames", 24, 18, 3, 2, 8, 8, "RGB"},
		} {
			ds, _ := nativeImage(im.columns, im.rows, im.samples, im.frames, im.allocated, im.stored, false, im.photometric, 0)
			if err := encoder.EncodeInPlace(ds, dataset.EncoderParams{}); err != nil {
				t.Fatalf("%s, %s: %v", encoder.Name, im.name, err)
			}
			options := dataset.RedactOptions{}
			if im.samples == 1 {
				options.Fill = &fill
			}
			regions := []dataset.PixelRegion{{X: 3, Y: 2, Width: 10, Height: 5}, {X: 20, Y: 10, Width: 30, Height: 30}}
			want := expectedRedaction(t, ds, options, regions...)
			if kept, err := ds.RecompressRedactingRegionsWith(options, regions...); err != nil || !kept {
				t.Fatalf("%s, %s: kept %v, %v", encoder.Name, im.name, kept, err)
			}
			if ds.TransferSyntaxUID() != syntax {
				t.Errorf("%s, %s: the syntax is %s", encoder.Name, im.name, ds.TransferSyntaxUID())
			}
			dir := t.TempDir()
			file, samples := filepath.Join(dir, "filled.dcm"), filepath.Join(dir, "want.raw")
			if err := filewriter.WriteFile(context.Background(), file, nil, ds, filewriter.WriteOptions{}); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(samples, want, 0o600); err != nil {
				t.Fatal(err)
			}
			out, err := exec.Command(python, "-I", script, file, samples).CombinedOutput()
			if err != nil || string(bytes.TrimSpace(out)) != "same" {
				t.Errorf("%s, %s: pydicom: %v %s", encoder.Name, im.name, err, out)
			}
		}
	}
}
