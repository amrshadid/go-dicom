# multiframe

Conversion between Classic single-frame CT, MR and PET images and the
enhanced multi-frame form of the same data, and the Query/Retrieve View that
presents a stored set in either form.

`import "github.com/amrshadid/go-dicom/multiframe"` · [pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/multiframe)

## When to use it

- A series of Classic images as one Legacy Converted Enhanced image (PS3.3
  A.70, A.71, A.72): `ToEnhanced`.
- An enhanced or legacy-converted multi-frame image as one Classic image per
  frame: `ToClassic`.
- An archive answering a request with a Query/Retrieve View (0008,0053) of
  `CLASSIC` or `ENHANCED` (PS3.4 C.4.1.2.2.2): `ParseView` and `ApplyView`.

The same conversions from the command line are
[`go-dicom convert-multiframe`](../cli/convert-multiframe.md).

Where an attribute goes is not decided in this package. The IOD module
tables and Functional Group Macro tables of PS3.3, generated from the
standard, are in [validate](validate.md): a Classic attribute goes to the
module that holds it, or to the macro whose table holds it, and what is in
neither goes to the Unassigned Converted Attributes (PS3.3 C.7.6.16.2.25).

## Key types and functions

| Name | What it is for |
|---|---|
| [`ToEnhanced`](https://pkg.go.dev/github.com/amrshadid/go-dicom/multiframe#ToEnhanced) | One Legacy Converted Enhanced image from the images of one series, a frame for each in the order given. What every frame shares is stated once, what differs per frame. |
| [`ToClassic`](https://pkg.go.dev/github.com/amrshadid/go-dicom/multiframe#ToClassic), [`Classic`](https://pkg.go.dev/github.com/amrshadid/go-dicom/multiframe#Classic) | One Classic image per frame, and the tags of a true Enhanced image that have no Classic form (`Dropped`). |
| [`Options`](https://pkg.go.dev/github.com/amrshadid/go-dicom/multiframe#Options) | The UIDs of what is made (derived from the sources when empty), `ReuseSourceUIDs` to give the Classic images back their original UIDs, `Equipment` and `ContributionTime` for Contributing Equipment Sequence, `MaxCopiedElements`, the bound on what `ToClassic` copies, and `WithoutPixelData`, to make everything but the pixels from headers read with their Pixel Data left in the file. |
| [`View`](https://pkg.go.dev/github.com/amrshadid/go-dicom/multiframe#View), [`ParseView`](https://pkg.go.dev/github.com/amrshadid/go-dicom/multiframe#ParseView) | `DefaultView`, `ClassicView`, `EnhancedView`, from the value of (0008,0053). |
| [`ApplyView`](https://pkg.go.dev/github.com/amrshadid/go-dicom/multiframe#ApplyView), [`ViewResult`](https://pkg.go.dev/github.com/amrshadid/go-dicom/multiframe#ViewResult) | A set of instances as a view presents it: the instances, the `Conversions` made (which UIDs replace which) and what could not be converted (`Unconverted`, with the reason). |
| [`ExtractFrames`](https://pkg.go.dev/github.com/amrshadid/go-dicom/multiframe#ExtractFrames) | The new instance of some of the frames of a multi-frame image, as a FRAME level Composite Instance Root Retrieve sends it (PS3.4 Y.3.3): a new SOP Instance UID, the Frame Extraction Sequence naming the source and the key, Number of Frames, the per-frame items, frame vectors and timing of the frames kept. Encapsulated frames are copied without decoding. |
| [`FrameRangeOf`](https://pkg.go.dev/github.com/amrshadid/go-dicom/multiframe#FrameRangeOf), [`FrameRange`](https://pkg.go.dev/github.com/amrshadid/go-dicom/multiframe#FrameRange), [`FrameRangeError`](https://pkg.go.dev/github.com/amrshadid/go-dicom/multiframe#FrameRangeError) | The Frame Range Key of an identifier (Simple Frame List, Calculated Frame List or Time Range, PS3.4 Y.3.2), and the frames it names in an instance (`Frames`). |
| [`Kind`](https://pkg.go.dev/github.com/amrshadid/go-dicom/multiframe#Kind), [`ClassicKind`](https://pkg.go.dev/github.com/amrshadid/go-dicom/multiframe#ClassicKind), [`EnhancedKind`](https://pkg.go.dev/github.com/amrshadid/go-dicom/multiframe#EnhancedKind) | CT, MR or PET, from a SOP Class UID, with the Classic, Enhanced and Legacy Converted SOP classes of each. |

## Example

```go
// Make one enhanced MR image of a series, split it again, and present the
// series in the Enhanced view.
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/multiframe"
)

func main() {
	paths, _ := filepath.Glob(filepath.Join(os.Args[1], "*"))
	var series []*dataset.Dataset
	for _, p := range paths {
		df, err := filereader.ReadFile(context.Background(), p, filereader.ReadOptions{})
		if err != nil {
			log.Fatal(err)
		}
		series = append(series, df.GetDataset())
	}

	enhanced, err := multiframe.ToEnhanced(series, multiframe.Options{})
	if err != nil {
		log.Fatal(err)
	}
	frames := enhanced.GetStringByKeyword("NumberOfFrames")
	class := enhanced.GetStringByKeyword("SOPClassUID")
	fmt.Println(class, "frames:", frames)

	classic, err := multiframe.ToClassic(enhanced, multiframe.Options{ReuseSourceUIDs: true})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("classic images:", len(classic.Instances), "dropped:", len(classic.Dropped))
	first := classic.Instances[0].GetStringByKeyword("SOPInstanceUID")
	orig := series[0].GetStringByKeyword("SOPInstanceUID")
	fmt.Println("first keeps its UID:", first == orig)

	view, err := multiframe.ApplyView(series, multiframe.EnhancedView, multiframe.Options{})
	if err != nil {
		log.Fatal(err)
	}
	for _, c := range view.Conversions {
		fmt.Printf("enhanced view: %d instance(s), %d sources -> %s\n",
			len(view.Instances), len(c.Sources), c.Results[0])
	}
}
```

Run on a folder of seven Classic MR images of one series, it prints:

```
1.2.840.10008.5.1.4.1.1.4.4 frames: 7
classic images: 7 dropped: 0
first keeps its UID: true
enhanced view: 1 instance(s), 7 sources -> 2.25.308921055726484575534474794514239189233
```

`1.2.840.10008.5.1.4.1.1.4.4` is Legacy Converted Enhanced MR Image Storage.
The UID of the converted instance is derived from the sources' UIDs
(`uid.Derive`), so it is the same each time, and the same one
`go-dicom convert-multiframe -to enhanced` gives for those files.

## Notes

- A conversion is deterministic, as PS3.4 C.3.5 asks of an archive's
  converted instances, so a C-FIND and the C-MOVE after it agree on what each
  instance is. A Contribution DateTime is written only when
  `Options.ContributionTime` is set.
- `ToEnhanced` converts MONOCHROME1 to MONOCHROME2 by inverting the samples
  (PS3.3 A.70.3.1), and refuses an image whose rescale is not the identity.
  Compressed pixel data is decoded; the result is native (Explicit VR Little
  Endian). The images given are not changed.
- `ToClassic` does not trust Number of Frames: a count the Pixel Data cannot
  hold is refused, and what it copies is bounded by
  `Options.MaxCopiedElements` (the larger of a million elements and one per
  16 bytes of Pixel Data by default; negative lifts it).
- `ApplyView` updates the instances of the set that refer to a converted
  one (a presentation state, a report, a key object selection) as new
  instances with their references changed, as PS3.4 C.3.5 requires; only
  within the set given, which should hold every instance of the patient.
- `ExtractFrames` refuses a video transfer syntax (PS3.4 Y.3.3 leaves it to
  the SCP), drops private attributes, the concatenation attributes and the
  Extended Offset Table, and checks that the Pixel Data holds Number of
  Frames before it trusts it. An attribute that refers to frames by number
  outside the per-frame items and the Frame Increment Pointer vectors is
  copied as it is.
- `dcmstore`, and so `qrscp`, answers a C-FIND, C-MOVE or C-GET in the view
  its identifier names on an association that agreed Enhanced Multi-Frame
  Image Conversion; `findscu`, `movescu` and `getscu -view` ask for it.
  [CONFORMANCE §8.8](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#88-multi-frame-conversion-and-the-enhanced-view)
  lists what is done and what is not.

## See also

[convert-multiframe](../cli/convert-multiframe.md) · [dataset](dataset.md) ·
[uid](uid.md) · [validate](validate.md)
