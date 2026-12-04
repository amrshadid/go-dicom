package anonymize_test

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
)

// TestFillValueAndMasksOfPixelsLeftInTheFile: an image left in its file is
// filled with a value and a mask as it is copied to the output, native and
// compressed (decoded a frame at a time as it goes), and a second call adds
// to the first.
func TestFillValueAndMasksOfPixelsLeftInTheFile(t *testing.T) {
	const frames, rows, cols = 3, 24, 40
	const fill = 1234
	value := int64(fill)
	rect := dataset.PixelRegion{X: 2, Y: 3, Width: 5, Height: 4}
	options := dataset.RedactOptions{
		Fill:  &value,
		Masks: []dataset.PixelMask{{Frame: 1, Runs: []dataset.PixelRun{{Y: 10, X: 5, Length: 12}, {Y: 11, X: 8, Length: 3}}}},
	}
	later := dataset.RedactOptions{Masks: []dataset.PixelMask{{Frame: -1, Runs: []dataset.PixelRun{{Y: 20, X: 30, Length: 100}}}}}

	for _, c := range []struct {
		name  string
		write func(*testing.T, string, int, int, int)
		with  func(*dataset.Dataset, dataset.RedactOptions, ...dataset.PixelRegion) error
	}{
		{"native", bigImage, (*dataset.Dataset).RedactPixelRegionsWith},
		{"compressed", bigCompressedImage, (*dataset.Dataset).DecompressRedactingRegionsWith},
	} {
		dir := t.TempDir()
		input, output := filepath.Join(dir, "in.dcm"), filepath.Join(dir, "out.dcm")
		c.write(t, input, frames, rows, cols)

		f, err := os.Open(input)
		if err != nil {
			t.Fatal(err)
		}
		df, err := filereader.ReadDICOMFileWithOptions(filebase.NewFileReader(f),
			filereader.ReadOptions{SkipBulkData: true, BulkDataThreshold: 1 << 20})
		if err != nil {
			t.Fatal(err)
		}
		ds, err := df.GetDatasetWithValuesInFile()
		if err != nil {
			t.Fatal(err)
		}
		if err := c.with(ds, options, rect); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		// Only the fill of the first call is given again: a later call fills
		// what it names, with black.
		if err := c.with(ds, later); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		writeTo(t, output, ds, f, df.IsLittleEndian)
		_ = f.Close()

		out, err := os.Open(output)
		if err != nil {
			t.Fatal(err)
		}
		odf, err := filereader.ReadDICOMFileWithOptions(filebase.NewFileReader(out),
			filereader.ReadOptions{SkipBulkData: true, BulkDataThreshold: math.MaxUint32})
		if err != nil {
			t.Fatal(err)
		}
		reader, err := odf.FrameReader(out)
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < frames; i++ {
			frame, err := reader.ReadFrame(i)
			if err != nil {
				t.Fatal(err)
			}
			for y := 0; y < rows; y++ {
				for x := 0; x < cols; x++ {
					want := int(sampleOf(0, 0, y))
					if c.name == "native" {
						want = int(sampleOf(i, x, y))
					}
					switch {
					case x >= 2 && x < 7 && y >= 3 && y < 7:
						want = fill
					case i == 1 && y == 10 && x >= 5 && x < 17, i == 1 && y == 11 && x >= 8 && x < 11:
						want = fill
					case y == 20 && x >= 30:
						want = 0
					}
					if got := int(binary.LittleEndian.Uint16(frame[(y*cols+x)*2:])); got != want {
						t.Fatalf("%s: frame %d (%d,%d) is %d, want %d", c.name, i, x, y, got, want)
					}
				}
			}
		}
		_ = out.Close()
	}
}
