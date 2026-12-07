# rtstruct

RT Structure Sets: the contours that outline a patient's structures (organs,
targets, avoidance regions) on the images of a series. It reads every ROI and
every geometric type, fills closed contours on a [volume](volume.md), and writes
a structure set from masks.

`import "github.com/amrshadid/go-dicom/rtstruct"` · [pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/rtstruct)

## When to use it

- You have a structure set and want what it holds, tolerating what other
  systems write: [`Read`](https://pkg.go.dev/github.com/amrshadid/go-dicom/rtstruct#Read).
- You want a structure as a mask on the voxels of a series:
  [`ROI.Rasterize`](https://pkg.go.dev/github.com/amrshadid/go-dicom/rtstruct#ROI.Rasterize).
- You have masks (a model's output, a segmentation) and want a structure set a
  planning system or viewer loads over the series:
  [`FromMasks`](https://pkg.go.dev/github.com/amrshadid/go-dicom/rtstruct#FromMasks).

## Key types and functions

| Name | What it is for |
|---|---|
| [`Read`](https://pkg.go.dev/github.com/amrshadid/go-dicom/rtstruct#Read), [`StructureSet`](https://pkg.go.dev/github.com/amrshadid/go-dicom/rtstruct#StructureSet), [`ROI`](https://pkg.go.dev/github.com/amrshadid/go-dicom/rtstruct#ROI), [`Contour`](https://pkg.go.dev/github.com/amrshadid/go-dicom/rtstruct#Contour) | The typed model: ROIs with name, number, color, interpreted type, algorithm; contours of every type with their points and the images they lie on; the images the set refers to. `Findings` lists what was wrong and read on. |
| [`ROI.Rasterize`](https://pkg.go.dev/github.com/amrshadid/go-dicom/rtstruct#ROI.Rasterize), [`RasterOptions`](https://pkg.go.dev/github.com/amrshadid/go-dicom/rtstruct#RasterOptions), [`RasterResult`](https://pkg.go.dev/github.com/amrshadid/go-dicom/rtstruct#RasterResult) | Fills the closed contours on the slices of a volume. The mask is a [`seg.MaskArray`](seg.md); `Unmatched` lists the contours left out and why; `Findings` the Contour Image Sequence entries that disagree with the geometry. |
| [`FromMasks`](https://pkg.go.dev/github.com/amrshadid/go-dicom/rtstruct#FromMasks), [`MaskROI`](https://pkg.go.dev/github.com/amrshadid/go-dicom/rtstruct#MaskROI), [`ContourOptions`](https://pkg.go.dev/github.com/amrshadid/go-dicom/rtstruct#ContourOptions) | Writes the structure set of masks laid on a volume's slices, with the Referenced Frame of Reference tree, a Contour Image Sequence per contour, and the ROI, contour and observation items. |

## Example

```go
series := readSeries(dir) // []*dataset.Dataset
vol, _ := volume.Assemble(series, volume.Options{})
ds, err := rtstruct.FromMasks(series, vol, []rtstruct.MaskROI{
	{Name: "Liver", InterpretedType: "ORGAN", Mask: seg.MaskArray{Rows: vol.Rows, Columns: vol.Columns, Data: liver}},
}, rtstruct.ContourOptions{Label: "STRUCTS"}, derive.Options{
	Equipment: derive.Equipment{Manufacturer: "Example", ModelName: "Marker", SoftwareVersions: "1.0", DeviceSerialNumber: "1"},
	Series:    derive.SeriesInfo{Number: 904, Description: "Structures"},
})

s, _ := rtstruct.Read(ds)
res, _ := s.ROIs[0].Rasterize(vol, rtstruct.RasterOptions{})
// res.Mask equals liver, bit for bit
```

## Notes

- **A voxel is in when its center is.** The rule is even-odd on the scanline
  through the center (matplotlib's `Path.contains_points`, scikit-image's
  `draw.polygon`). Planning systems fill sub-voxels or supersample, so voxel
  counts differ from theirs at the boundary; this is stated, not hidden. A
  center exactly on an edge is decided by a fixed half-open convention and not
  by the direction of the contour.
- **A contour is on a slice or it is reported.** All its points must be within
  `Tolerance` (the larger of 0.01 mm and 1% of the spacing) of one slice's plane.
  One not parallel to the image, or between slices, or outside the stack, is in
  `Unmatched` with the reason; it is never moved to the nearest slice. POINT and
  open contours enclose no area and are reported the same way.
- **Several contours on a slice** combine by XOR (`EvenOdd`, the default: an
  inner contour is a hole, as planning systems that export holes as inner
  contours mean it) or by OR (`Union`). `CLOSEDPLANAR_XOR` contours are XORed
  under either rule (PS3.3 C.8.8.6.1).
- **Writing follows the pixel edges.** A contour's corners are the pixel corners
  of the mask in patient space, so filling it back gives exactly the mask and the
  polygon's area is the voxel count times the pixel area. Collinear points are
  dropped, which changes nothing. Marching squares was not used: it cuts
  corners, loses pixels that touch diagonally and under-reports the area.
- **Holes** are joined to the boundary around them by a cut of no width
  (`Keyhole`, the default and the most compatible: one `CLOSED_PLANAR` contour per
  region) or written as `CLOSEDPLANAR_XOR` contours (`XOR`, which some planning
  systems do not read). Pixels that touch only at a corner are separate regions.
- **`Simplify`** above 0 drops points within that many millimeters
  (Douglas-Peucker); the contours then fill back to nearly the mask, and
  `ContourOptions.Report` says by how many voxels. At 0 a difference is an error:
  the writer fills what it wrote back and refuses to return a set that does not
  give the mask.
- **Checked against** David Clunie's `dciodvfy` (no error or warning), pydicom,
  and an independent rasterizer (pydicom plus matplotlib `contains_points`) that
  gives bit-equal masks, and the same left-out contours, for the sets written
  here on a turned stack and for pydicom's own `rtstruct.dcm` on grids made for
  it.
- **Read against other readers.** 28 RT Structure Sets (rt-utils and
  dicompyler-core test data, pydicom's `rtstruct.dcm`, and public sets from the
  Imaging Data Commons) give the same ROI numbers, names, contour counts and
  point counts as pydicom and dicompyler-core. On the rt-utils test set the mask
  equals rt-utils' voxel for voxel (1443 voxels). On real planning-system sets
  (a pancreas ROI, and bones, skin and bowel of a pediatric CT) the Dice with
  rt-utils is 0.95 to 0.99 and the count here is 1 to 5 % lower: `cv2.fillPoly`
  fills the boundary pixels, a voxel here is in when its center is in the contour.
  `export` makes pictures of any series that is one volume, a slice missing or
  uneven spacing included (each contour is filled on its own slice; on a real CT
  with gaps of 8, 36 and 63 mm the masks equal rt-utils' voxel for voxel). NIfTI
  needs one distance between slices: a series without one is refused with the
  distances named, and `-resample <mm>` writes the mask on slices that far apart
  (nearest neighbor); nothing is resampled unless you ask.
