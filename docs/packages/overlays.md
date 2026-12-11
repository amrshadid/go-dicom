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
overlay data from one. The package does not read a data set: you copy Overlay
Rows, Columns, Type and Data from group 60xx into an `OverlayGroup` yourself,
as the example does.

## Key types and functions

| Name | What it is for |
|---|---|
| [`OverlayGroup`](https://pkg.go.dev/github.com/amrshadid/go-dicom/overlays#OverlayGroup) | One overlay: group, rows, columns, type, bit position, data, label. |
| [`NewOverlayManager`](https://pkg.go.dev/github.com/amrshadid/go-dicom/overlays#NewOverlayManager), [`OverlayManager`](https://pkg.go.dev/github.com/amrshadid/go-dicom/overlays#OverlayManager) | Overlays by group number. |
| [`OverlayManager.AddOverlay`](https://pkg.go.dev/github.com/amrshadid/go-dicom/overlays#OverlayManager.AddOverlay), [`OverlayManager.GetOverlay`](https://pkg.go.dev/github.com/amrshadid/go-dicom/overlays#OverlayManager.GetOverlay) | Add one; look one up. |
| [`OverlayManager.ExtractBitPlane`](https://pkg.go.dev/github.com/amrshadid/go-dicom/overlays#OverlayManager.ExtractBitPlane) | The packed bits as `[row][column]bool`. |
| [`OverlayManager.MergeBitPlanes`](https://pkg.go.dev/github.com/amrshadid/go-dicom/overlays#OverlayManager.MergeBitPlanes) | Pack planes back into bytes. |
| [`OverlayManager.GetOverlayBounds`](https://pkg.go.dev/github.com/amrshadid/go-dicom/overlays#OverlayManager.GetOverlayBounds), [`OverlayManager.ValidateOverlay`](https://pkg.go.dev/github.com/amrshadid/go-dicom/overlays#OverlayManager.ValidateOverlay) | The marked area; a consistency check. |
| [`OverlayROI`](https://pkg.go.dev/github.com/amrshadid/go-dicom/overlays#OverlayROI), [`GetROIArea`](https://pkg.go.dev/github.com/amrshadid/go-dicom/overlays#GetROIArea), [`GetROIPerimeter`](https://pkg.go.dev/github.com/amrshadid/go-dicom/overlays#GetROIPerimeter) | Regions of interest kept by group. |
| [`OverlayGraphics`](https://pkg.go.dev/github.com/amrshadid/go-dicom/overlays#OverlayGraphics), [`Point`](https://pkg.go.dev/github.com/amrshadid/go-dicom/overlays#Point) | Graphics kept by group. |

## Example

```go
// Copy the first overlay plane of a file into an OverlayManager and count
// the pixels it marks.
package main

import (
	"encoding/binary"
	"fmt"
	"log"
	"os"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/overlays"
	"github.com/amrshadid/go-dicom/tag"
)

func us(ds *dataset.Dataset, t tag.Tag) int {
	if e, ok := ds.Get(t); ok {
		if b, ok := e.Bytes(); ok && len(b) >= 2 {
			return int(binary.LittleEndian.Uint16(b))
		}
	}
	return 0
}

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
	ds := df.GetDataset()

	// The package does not read data sets: the overlay's attributes are
	// copied from group 6000 by hand.
	group := &overlays.OverlayGroup{
		GroupNumber:          0x6000,
		OverlayRows:          us(ds, tag.New(0x6000, 0x0010)),
		OverlayColumns:       us(ds, tag.New(0x6000, 0x0011)),
		OverlayData:          ds.GetValue(tag.New(0x6000, 0x3000)),
		OverlayType:          "G",
		OverlayBitsAllocated: 1,
	}
	om := overlays.NewOverlayManager()
	if err := om.AddOverlay(group); err != nil {
		log.Fatal(err)
	}
	plane, err := om.ExtractBitPlane(0x6000, 0)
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
	fmt.Printf("%dx%d overlay, %d pixels marked\n", group.OverlayColumns, group.OverlayRows, marked)
}
```

On pydicom's `examples_overlay.dcm` it prints
`484x300 overlay, 222 pixels marked`, the same count pydicom gives.

## Notes

- It works on the Overlay Data (60xx,3000) bytes you give it; it does not
  look in Pixel Data for overlays stored in its unused high bits.
- `dataset.RenderFrame` does not draw overlays.
- How [validate](validate.md) checks overlay groups against the IOD is in
  [CONFORMANCE.md §8.7](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#87-validation-against-the-iod).

> [!NOTE]
> This is a thin, standalone package: no other package in the module uses it.

## See also

[dataset](dataset.md) · [validate](validate.md) · [Rendering](../guides/rendering.md)
