# capture

Secondary Capture images: write one from pictures, and read what one says
about itself. A screenshot, a scan, a render or a frame grab becomes a DICOM
image, single frame or several.

`import "github.com/amrshadid/go-dicom/capture"` · [pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/capture)

## When to use it

- Make an image from Go images or a PNG: `FromImages`, `FromPNG`.
- Put baseline JPEG files in without decoding them: `FromJPEG`.
- Make 1-bit frames, or any samples you have laid out yourself: `FromSamples`.
- Find out which Secondary Capture IOD a data set is, how many frames it has
  and how they are ordered: `Read`.

The command line's [`create`](../cli/create.md) makes a Secondary Capture from
a PNG or JPEG with this package.

## Key types and functions

| Name | What it is for |
|---|---|
| [`FromImages`](https://pkg.go.dev/github.com/amrshadid/go-dicom/capture#FromImages), [`FromPNG`](https://pkg.go.dev/github.com/amrshadid/go-dicom/capture#FromPNG) | One frame for each image, uncompressed. Gray is 8 or 16 bits, color 8 or 16. Transparency is refused. |
| [`SamplesOfImages`](https://pkg.go.dev/github.com/amrshadid/go-dicom/capture#SamplesOfImages) | The pixels of images as `FromImages` reads them, without making an object. |
| [`FromJPEG`](https://pkg.go.dev/github.com/amrshadid/go-dicom/capture#FromJPEG) | One frame for each baseline JPEG file, as it is, in the JPEG Baseline syntax, marked lossy. |
| [`FromSamples`](https://pkg.go.dev/github.com/amrshadid/go-dicom/capture#FromSamples), [`Samples`](https://pkg.go.dev/github.com/amrshadid/go-dicom/capture#Samples) | Frames of samples as stored; the only way to make 1-bit frames. |
| [`Options`](https://pkg.go.dev/github.com/amrshadid/go-dicom/capture#Options) | `derive.Options` (series, equipment, UID root), `Patient` for an object with no source, `BurnedInAnnotation`, `ConversionType`, `FrameTime` or `FrameTimes`, `MultiFrame`. |
| [`Read`](https://pkg.go.dev/github.com/amrshadid/go-dicom/capture#Read), [`Info`](https://pkg.go.dev/github.com/amrshadid/go-dicom/capture#Info) | The IOD, frame count, pixel description, Frame Increment Pointer and the vector it names; what is wrong, as `Issues`. |
| [`SecondaryCaptureImage`](https://pkg.go.dev/github.com/amrshadid/go-dicom/capture#SecondaryCaptureImage) and the four multi-frame constants | The SOP class UIDs. |

## Example

```go
// Frames of a screen recording as a multi-frame True Color Secondary
// Capture, joined to the study of the file the recording is about.
package main

import (
	"context"
	"image"
	"log"
	"os"

	"github.com/amrshadid/go-dicom/capture"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
)

func main() {
	f, err := os.Open(os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	df, err := filereader.ReadDICOMFileWithOptions(filebase.NewFileReader(f), filereader.ReadOptions{SkipBulkData: true})
	if err != nil {
		log.Fatal(err)
	}
	var frames []image.Image // decoded elsewhere, all one size
	opts := capture.Options{BurnedInAnnotation: "NO", FrameTime: 40}
	opts.Equipment = derive.Equipment{Manufacturer: "Example", ModelName: "Recorder", SoftwareVersions: "1", DeviceSerialNumber: "1"}
	ds, err := capture.FromImages(frames, []*dataset.Dataset{df.GetDataset()}, opts)
	if err != nil {
		log.Fatal(err)
	}
	if err := filewriter.WriteFile(context.Background(), os.Args[2], nil, ds, filewriter.WriteOptions{}); err != nil {
		log.Fatal(err)
	}
}
```

## Notes

- **The SOP class is picked from the samples.** One frame is always a
  Secondary Capture Image. Several are Single Bit (1-bit), Grayscale Byte
  (8-bit gray), Grayscale Word (16-bit gray) or True Color (8-bit RGB); 16-bit
  color has no multi-frame class and is refused.
- **Burned In Annotation has no default.** A multi-frame object needs `YES` or
  `NO`; one frame leaves it out when empty (it is Type 3 there).
- **When the frames are.** `FrameTime` makes Frame Time the Frame Increment
  Pointer; `FrameTimes` a Frame Time Vector (first value 0); with neither the
  frames are numbered in a Page Number Vector, since inventing a time would be
  wrong.
- **JPEG is not re-encoded.** The fragment is your file, byte for byte. A JPEG
  that is progressive, extended, lossless or arithmetic is refused; save it as
  baseline or give the pixels as an image.
- **Laterality** (`Options.Laterality`, `R` or `L`) is written only where
  General Series requires it (PS3.3 C.7.3.1): `Options.BodyPartExamined` is a
  paired structure (PS3.16 Table L-5) and no Image Laterality is present. It
  is then empty when no side is given. Everywhere else it is left out, as
  PS3.5 7.4 says of a Type 2C element whose condition is not met, and giving
  a side where it does not apply is an error.
- `Read` is lenient: a multi-frame object with no pointer is read and the
  missing pointer is in `Info.Issues`. It returns an error wrapping
  `ErrNotSecondaryCapture` for any other SOP class.

## See also

[derive](derive.md) · [filewriter](filewriter.md) · [pixels](pixels.md) ·
[`create`](../cli/create.md)
