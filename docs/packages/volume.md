# volume

Assembles the slices of a series into a stack: which slice comes next, how far
apart they are (equally or not), and where each lies in the patient. It reads geometry
and decides order; it does not load pixels.

`import "github.com/amrshadid/go-dicom/volume"` · [pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/volume)

## When to use it

Before building a 3D array from a CT or MR series, or before measuring
across slices. It accepts single-frame images (one file each), the frames of
Enhanced CT, Enhanced MR and Legacy Converted multi-frame images, and the
frames of a multi-frame image placed by a Grid Frame Offset Vector, as an RT
Dose is (PS3.3 C.8.8.3.2). Any other multi-frame image with no per-frame
positions is refused with `KindMissingGeometry`, not taken as one slice.

## Key types and functions

| Name | What it is for |
|---|---|
| [`Assemble`](https://pkg.go.dev/github.com/amrshadid/go-dicom/volume#Assemble) | Order a series' data sets into a stack, or refuse it. |
| [`PlaneOf`](https://pkg.go.dev/github.com/amrshadid/go-dicom/volume#PlaneOf), [`Plane`](https://pkg.go.dev/github.com/amrshadid/go-dicom/volume#Plane) | The position, orientation, pixel spacing and size of one image or one frame of an enhanced image, read as `Assemble` reads them, for code that places one plane without assembling the stack. |
| [`Volume`](https://pkg.go.dev/github.com/amrshadid/go-dicom/volume#Volume) | Rows, columns, pixel spacing, orientation, normal, slice spacing, frames, padding; `Regular` and `Intervals` for slices at unequal distances; `Step`, `Tilt` and `Sheared` for a stack stacked off its normal (a gantry-tilted CT). |
| [`Volume.Affine`](https://pkg.go.dev/github.com/amrshadid/go-dicom/volume#Volume.Affine), [`Volume.Grid`](https://pkg.go.dev/github.com/amrshadid/go-dicom/volume#Volume.Grid), [`Grid`](https://pkg.go.dev/github.com/amrshadid/go-dicom/volume#Grid) | The true geometry: the 4 by 4 matrix from (column, row, slice) to the patient position of a voxel's center, a sheared one for a tilted stack. |
| [`Orthogonal`](https://pkg.go.dev/github.com/amrshadid/go-dicom/volume#Orthogonal) | A volume of perpendicular axes you describe: the target of `Resample`. |
| [`Resample`](https://pkg.go.dev/github.com/amrshadid/go-dicom/volume#Resample), [`Nearest`](https://pkg.go.dev/github.com/amrshadid/go-dicom/volume#Nearest), [`Trilinear`](https://pkg.go.dev/github.com/amrshadid/go-dicom/volume#Trilinear) | Put the values of one grid on another, voxel center to voxel center through both affines; outside the source is 0. Nearest for masks and labels, trilinear for fractions and images. Equal to `scipy.ndimage.map_coordinates` (bit for bit for nearest, within 1e-5 for trilinear). |
| [`Frame`](https://pkg.go.dev/github.com/amrshadid/go-dicom/volume#Frame) | One slice: which data set, which frame in it, position, offset along the normal. |
| [`Volume.ReadFrame`](https://pkg.go.dev/github.com/amrshadid/go-dicom/volume#Volume.ReadFrame) | A slice's pixels in stack order, through a read function you give. |
| [`Options`](https://pkg.go.dev/github.com/amrshadid/go-dicom/volume#Options), [`DefaultSpacingTolerance`](https://pkg.go.dev/github.com/amrshadid/go-dicom/volume#DefaultSpacingTolerance) | Spacing and angle tolerances. |
| [`Error`](https://pkg.go.dev/github.com/amrshadid/go-dicom/volume#Error), [`ErrorKind`](https://pkg.go.dev/github.com/amrshadid/go-dicom/volume#ErrorKind), [`IsKind`](https://pkg.go.dev/github.com/amrshadid/go-dicom/volume#IsKind) | Why a series was refused. |
| [`KindTilt`](https://pkg.go.dev/github.com/amrshadid/go-dicom/volume#KindTilt), [`KindMixedGeometry`](https://pkg.go.dev/github.com/amrshadid/go-dicom/volume#KindMixedGeometry), [`KindDuplicatePosition`](https://pkg.go.dev/github.com/amrshadid/go-dicom/volume#KindDuplicatePosition) | Some of the reasons: a tilt that differs between slices or a slice off the line of the others, slices of different size, two slices at one position. |
| [`PixelPadding`](https://pkg.go.dev/github.com/amrshadid/go-dicom/volume#PixelPadding) | The padding value and range, when the series declares one. |

## Example

```go
// Put the slices of a series in stack order and report its geometry.
package main

import (
	"errors"
	"fmt"
	"log"
	"os"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/volume"
)

func main() {
	var series []*dataset.Dataset
	for _, path := range os.Args[1:] { // the files of one series, in any order
		f, err := os.Open(path)
		if err != nil {
			log.Fatal(err)
		}
		df, err := filereader.ReadDICOMFileWithOptions(filebase.NewFileReader(f),
			filereader.ReadOptions{SkipBulkData: true}) // geometry needs no pixels
		f.Close()
		if err != nil {
			log.Fatal(err)
		}
		series = append(series, df.GetDataset())
	}

	v, err := volume.Assemble(series, volume.Options{})
	var refused *volume.Error
	if errors.As(err, &refused) {
		log.Fatalf("not a regular stack (%v): %s", refused.Kind, refused.Detail)
	} else if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%d slices of %dx%d, pixel spacing %v mm, slice spacing %g mm\n",
		len(v.Frames), v.Columns, v.Rows, v.PixelSpacing, v.Spacing)
	for i, fr := range v.Frames {
		fmt.Printf("slice %d: file %d frame %d at %.2f mm\n", i, fr.Source, fr.Index, fr.Offset)
	}
}
```

Given `CT_small.dcm` it prints one slice of 128x128 with pixel spacing
`[0.661468 0.661468]`. Given `CT_small.dcm` and `MR_small.dcm` it refuses them
with `KindMixedGeometry`.

## Notes

- A series that assembles is one volume: its slices lie on one line. Anything
  else is refused rather than guessed: a tilt that differs between slices, a
  slice off the line of the others, two slices at one position, missing
  geometry.
- Slices on one line at unequal distances (a slice missing, a spacing that
  changes) are accepted. `Regular` is false, `Spacing` is 0 (there is no one
  distance), `Intervals` has the distance from each slice to the next, and
  every `Frame` has its exact `Position` and `Offset`. The `Affine` of such a
  volume is the map of a lattice of the mean step that the slices do not lie
  on, so a caller that needs the true place of slice k uses `Frames[k]`, not
  `Affine`. To check, read `Regular` (or compare `Intervals`) before using
  `Spacing` or `Affine` as a slice distance. `Grid.SliceAt` carries where each
  slice is, and `Resample` reads between the real positions: nearest by
  distance in millimeters, trilinear by the weights of the two slices around a
  point (checked against `scipy.interpolate.RegularGridInterpolator` on the
  non-uniform axis). Put such a volume on a regular grid with `Orthogonal` and
  `Resample`; nothing does it for you.
- A CT stacked along the table with a tilted gantry (Gantry/Detector Tilt
  0018,1120) is a regular stack whose axes are not perpendicular. It is
  accepted: `Sheared` is true, `Tilt` is the angle between the table and the
  normal of the slices, `Step` is the vector from slice to slice, and `Affine`
  places every voxel. `Offset` and `Spacing` stay distances along `Normal`.
  Put such a stack on perpendicular axes with `Resample` and `Orthogonal`
  before code that wants axis-aligned slices. Slices whose tilt differs, or
  one that leaves the line the others lie on, are still `KindTilt`. Uneven
  spacing along the tilted line is accepted as above. `KindGap` and
  `KindUnevenSpacing` are no longer returned.
- Read with `filereader.ReadOptions{SkipBulkData: true}`: geometry needs no
  pixels, and `ReadFrame` reads them later from the files.
- `Spacing` is 0 for a single slice, and `Step` is then the normal times the
  slice thickness (1 mm without one).

> [!TIP]
> Test the reason with `errors.As(err, &refused)` and `refused.Kind`, or
> `volume.IsKind(err, volume.KindTilt)`. For a missing slice, read
> `v.Regular` and `v.Intervals` of the volume that came back.

## See also

[dataset](dataset.md) · [filereader](filereader.md) ·
[Pixel data](../guides/pixel-data.md)
