# overlays

Overlay planes (groups 6000–601E) as structs: unpack the bit plane, merge
planes back, and keep graphics and regions of interest next to them.

`import "github.com/amrshadid/go-dicom/overlays"` · [pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/overlays)

> [!WARNING]
> **Legacy.** This package is deprecated: nothing else in the module uses
> it, and new code should not. Overlay Data is packed like 1-bit Pixel Data,
> so `dataset.UnpackFrameBits` and `dataset.PackBits` read and write it;
> [anonymize](anonymize.md) removes or clears overlay groups; graphic
> annotations belong in a presentation state ([pstate](pstate.md)), and
> regions of interest in [rtstruct](rtstruct.md), [seg](seg.md) or
> [sr/tid1500](sr-tid1500.md). It stays so that programs using it still build.

## When to use it

When you need the mask of an overlay as a grid of booleans, or want to build
overlay data from one. `FromDataset` reads every overlay plane of a data set
into an `OverlayManager`, embedded ones included; a group can also be built by
hand. To draw overlays over a picture, use `dataset.RenderOptions.Overlays`;
to read one plane as an image mask, `dataset.Dataset.OverlayPlane`.

## Key types and functions

| Name | What it is for |
|---|---|
| [`OverlayGroup`](https://pkg.go.dev/github.com/amrshadid/go-dicom/overlays#OverlayGroup) | One overlay: group, rows, columns, type, bit position, data, label. |
| [`FromDataset`](https://pkg.go.dev/github.com/amrshadid/go-dicom/overlays#FromDataset) | Every overlay plane of a data set, by its group (0x6000 to 0x601E), with origin and frames. |
| [`NewOverlayManager`](https://pkg.go.dev/github.com/amrshadid/go-dicom/overlays#NewOverlayManager), [`OverlayManager`](https://pkg.go.dev/github.com/amrshadid/go-dicom/overlays#OverlayManager) | Overlays by group number. |
| [`OverlayManager.AddOverlay`](https://pkg.go.dev/github.com/amrshadid/go-dicom/overlays#OverlayManager.AddOverlay), [`OverlayManager.GetOverlay`](https://pkg.go.dev/github.com/amrshadid/go-dicom/overlays#OverlayManager.GetOverlay) | Add one; look one up. |
| [`OverlayManager.ExtractBitPlane`](https://pkg.go.dev/github.com/amrshadid/go-dicom/overlays#OverlayManager.ExtractBitPlane) | The packed bits as `[row][column]bool`. |
| [`OverlayManager.MergeBitPlanes`](https://pkg.go.dev/github.com/amrshadid/go-dicom/overlays#OverlayManager.MergeBitPlanes) | Pack planes back into bytes. |
| [`OverlayManager.GetOverlayBounds`](https://pkg.go.dev/github.com/amrshadid/go-dicom/overlays#OverlayManager.GetOverlayBounds), [`OverlayManager.ValidateOverlay`](https://pkg.go.dev/github.com/amrshadid/go-dicom/overlays#OverlayManager.ValidateOverlay) | The marked area; a consistency check. |
| [`OverlayROI`](https://pkg.go.dev/github.com/amrshadid/go-dicom/overlays#OverlayROI), [`GetROIArea`](https://pkg.go.dev/github.com/amrshadid/go-dicom/overlays#GetROIArea), [`GetROIPerimeter`](https://pkg.go.dev/github.com/amrshadid/go-dicom/overlays#GetROIPerimeter) | Regions of interest kept by group. |
| [`OverlayGraphics`](https://pkg.go.dev/github.com/amrshadid/go-dicom/overlays#OverlayGraphics), [`Point`](https://pkg.go.dev/github.com/amrshadid/go-dicom/overlays#Point) | Graphics kept by group. |

## Example

```go
// Read the overlay planes of a file and count the pixels each marks.
package main

import (
	"fmt"
	"log"
	"os"

	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/overlays"
)

func main() {
	f, err := os.Open(os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(f))
	if err != nil {
		log.Fatal(err)
	}
	om, err := overlays.FromDataset(df.GetDataset())
	if err != nil {
		log.Fatal(err)
	}
	for _, group := range om.GetAllOverlays() {
		plane, err := om.ExtractBitPlane(group.GroupNumber, 0)
		if err != nil {
			log.Fatal(err)
		}
		marked := 0
		for _, row := range plane {
			for _, on := range row {
				if on {
					marked++
				}
			}
		}
		fmt.Printf("%04X: %dx%d overlay at row %d, column %d, %d pixels marked\n", group.GroupNumber,
			group.OverlayColumns, group.OverlayRows, group.OriginRow, group.OriginColumn, marked)
	}
}
```

On pydicom's `examples_overlay.dcm` it prints
`6000: 484x300 overlay at row 1, column 1, 222 pixels marked`, the same count
pydicom's `overlay_array` gives.

## Notes

- `FromDataset` reads through `dataset.Dataset.Overlays` and `OverlayPlane`,
  the module's one reader of overlay planes. An overlay embedded in Pixel
  Data's unused bits (a retired form; the bits outside High Bit and Bits
  Stored, found by `dataset.PixelDataInfo.FreeBit`) is unpacked into 1-bit Overlay Data,
  one frame for each image frame. A multi-frame overlay keeps its frames, one
  after another, and `ExtractBitPlane` reads the first.
- `dataset.RenderFrame` draws overlays when `RenderOptions.Overlays` asks;
  `go-dicom convert --overlays` and the DICOMweb server's rendered pictures
  use it.
- How [validate](validate.md) checks overlay groups against the IOD is in
  [CONFORMANCE.md §8.7](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#87-validation-against-the-iod).

## See also

[dataset](dataset.md) · [validate](validate.md) · [Rendering](../guides/rendering.md)
