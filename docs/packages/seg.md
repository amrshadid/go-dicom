# seg

Segmentation objects: the masks that mark a structure, a lesion or an organ on
the images of a series. It reads every kind the standard allows and writes
BINARY, FRACTIONAL and LABELMAP ones from planes that say which source image
each lies on, or where they lie.

`import "github.com/amrshadid/go-dicom/seg"` · [pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/seg)

## When to use it

- You have a segmentation (from a model, a viewer, an archive) and want to know
  what it holds and where each plane lies: [`Read`](https://pkg.go.dev/github.com/amrshadid/go-dicom/seg#Read),
  then [`Segmentation.Pixels`](https://pkg.go.dev/github.com/amrshadid/go-dicom/seg#Segmentation.Pixels)
  and [`Pixels.Mask`](https://pkg.go.dev/github.com/amrshadid/go-dicom/seg#Pixels.Mask).
- You have a mask on the pixels of a series and want a Segmentation object that
  any viewer places on the right slices: [`New`](https://pkg.go.dev/github.com/amrshadid/go-dicom/seg#New).

## Key types and functions

| Name | What it is for |
|---|---|
| `ReadSurfaces`, `SurfaceSegmentation`, `Surface` | A Surface Segmentation (PS3.3 A.57) read: the segments as `Segment`, which surfaces make up each (`Links`), and every surface's points, normals, triangles, edges, vertices, strips, fans, lines and facets. Primitive indices are made zero-based. Read-only; points equal pydicom's raw arrays. |
| [`Read`](https://pkg.go.dev/github.com/amrshadid/go-dicom/seg#Read) | The metadata of a segmentation: type, segments with their property codes, frames with the source each names and its place, findings. No pixel is decoded. |
| [`Segmentation.Pixels`](https://pkg.go.dev/github.com/amrshadid/go-dicom/seg#Segmentation.Pixels) | Decodes the pixel data (native, Deflated Image Frame Compression, RLE, JPEG-LS, JPEG 2000) once; `Labels`, `Frame` and `Fractions` cut one frame out. |
| [`Pixels.Mask`](https://pkg.go.dev/github.com/amrshadid/go-dicom/seg#Pixels.Mask), [`Segmentation.FramesFor`](https://pkg.go.dev/github.com/amrshadid/go-dicom/seg#Segmentation.FramesFor) | The plane of one segment on one source frame, all zero when the object leaves the plane out because it is empty. |
| [`Segmentation.MapToSources`](https://pkg.go.dev/github.com/amrshadid/go-dicom/seg#Segmentation.MapToSources), [`Mapping`](https://pkg.go.dev/github.com/amrshadid/go-dicom/seg#Mapping) | Matches each frame to a source by its plane position and orientation, and settles that against the Derivation Image reference: by reference, by geometry, by both, or in conflict. |
| [`New`](https://pkg.go.dev/github.com/amrshadid/go-dicom/seg#New), [`WriteOptions`](https://pkg.go.dev/github.com/amrshadid/go-dicom/seg#WriteOptions), [`Plane`](https://pkg.go.dev/github.com/amrshadid/go-dicom/seg#Plane), [`SegmentPlanes`](https://pkg.go.dev/github.com/amrshadid/go-dicom/seg#SegmentPlanes) | Writes a BINARY, FRACTIONAL (probability or occupancy, maximum 1 to 255) or LABELMAP (8 or 16 bits) segmentation of the planes given. A plane names its source frame (a single image, or a frame of an enhanced one) or has a `Geometry` of its own. |
| [`FromVolume`](https://pkg.go.dev/github.com/amrshadid/go-dicom/seg#FromVolume), [`MaskVolume`](https://pkg.go.dev/github.com/amrshadid/go-dicom/seg#MaskVolume), [`MaskArray`](https://pkg.go.dev/github.com/amrshadid/go-dicom/seg#MaskArray), [`FractionVolume`](https://pkg.go.dev/github.com/amrshadid/go-dicom/seg#FractionVolume), [`FractionArray`](https://pkg.go.dev/github.com/amrshadid/go-dicom/seg#FractionArray) | A mask laid out on the stack of a [volume](volume.md) (`volume.Assemble` order, tilted CT included) becomes a segmentation, and [`Pixels.Volume`](https://pkg.go.dev/github.com/amrshadid/go-dicom/seg#Pixels.Volume) gives one back. |
| [`MappingError`](https://pkg.go.dev/github.com/amrshadid/go-dicom/seg#MappingError) | What the writer refuses, with a kind and the plane it is about. |
| [`Segment`](https://pkg.go.dev/github.com/amrshadid/go-dicom/seg#Segment), [`Algorithm`](https://pkg.go.dev/github.com/amrshadid/go-dicom/seg#Algorithm) | A segment's description: number, label, property category and type codes, modifiers, anatomic region, tracking, algorithm, display color. |

## Example

```go
// Mark a region on the slices of a series and write the segmentation.
series := readSeries(dir) // []*dataset.Dataset, in any order
planes := []seg.SegmentPlanes{{Segment: 1, Planes: []seg.Plane{
	{Source: series[17], Mask: maskOf17}, // Rows*Columns values, 0 or 1
	{Source: series[18], Mask: maskOf18},
}}}
ds, err := seg.New(series, planes, seg.WriteOptions{
	Options: derive.Options{
		Equipment: derive.Equipment{Manufacturer: "Example", ModelName: "Marker", SoftwareVersions: "1.0", DeviceSerialNumber: "1"},
		Series:    derive.SeriesInfo{Number: 901, Description: "Lesion"},
	},
	Type:         seg.Binary,
	ContentLabel: "LESION",
	Segments: []seg.Segment{{
		Number: 1, Label: "Lesion", Algorithm: seg.Manual,
		Category:     codes.Code{Value: "49755003", SchemeDesignator: "SCT", Meaning: "Morphologically Altered Structure"},
		PropertyType: codes.Code{Value: "4147007", SchemeDesignator: "SCT", Meaning: "Mass"},
	}},
})
if err != nil {
	var refused *seg.MappingError // a plane of the wrong size, a duplicate, a source not given ...
	log.Fatal(err)
}
err = filewriter.WriteFile(ctx, "seg.dcm", nil, ds, filewriter.WriteOptions{})
```

## Notes

- **Reading is lenient and says what it did; writing is strict and refuses to
  guess.** `Read` accepts BINARY, FRACTIONAL (probability and occupancy),
  LABELMAP, 3D and TILED_FULL organizations, frames left out for empty planes,
  overlapping segments and segments with no frame. What it cannot interpret is a
  `Finding` on the result, not an error; only an object that is not an image at
  all (no Rows or Columns) is an error, and the result comes with it.
- **The order of the inputs is never used.** A plane names its source, and the
  frames are written sorted by segment and then by position along the stack. The
  same marks on the same series give the same object whatever order the files
  came in. Each frame says which source frame it was made from (Derivation Image
  Sequence), and says that the spatial locations are preserved, so that readers
  that index by source frame (highdicom) accept it.
- **A mapping that would need a guess is refused:** a mask whose length is not
  Rows*Columns of its source or that holds a value other than 0 and 1, two planes
  for one source frame and segment, a source that was not given, sources of
  different studies or frames of reference, a source without Image Position,
  Orientation or Pixel Spacing, a segment without its property codes.
- **Segments Overlap is computed** from the masks and not assumed.
- **Empty planes** are left out unless `KeepEmptyFrames`, as highdicom does; a
  segmentation of nothing is an error, since an object with no frame is not valid.
- **Transfer syntaxes written:** Explicit VR Little Endian (packed 1-bit frames,
  one run of bits across frames, PS3.5 8.1.1), and Deflated Image Frame
  Compression, the syntax made for these frames. Reading takes any syntax the
  decoders take.
- **FRACTIONAL** stores `round(value * MaxFractional)` for fractions from 0 to
  1, and a value outside that is refused, not clipped. **LABELMAP** puts every
  segment of a position in one frame, written as the segment's number (8 bits,
  16 when a number exceeds 255), with the SOP class of a label map; a pixel in
  no segment is 0, which is described as segment 0, "Background" (125040, DCM),
  and named by Pixel Padding Value 0, as PS3.3 C.8.20.2.3.3 and C.8.20.2.4 ask
  and as highdicom writes it; two segments with a pixel set at one pixel are
  refused, and the error names the pixel and the segments.
- **A source with several frames** (Enhanced MR or CT, Legacy Converted) is
  referenced by the frame each plane lies on, in the Referenced Frame Number of
  its Derivation Image; a plane that names no frame of such a source is refused.
  **Planes with no source image** give their own `Geometry` (position,
  orientation, pixel spacing, size and slice thickness); the sources given to
  `New` then only supply the patient, the study and the Frame of Reference, and
  the object references no image.
- A source whose pixel spacing or size differs from the others' is refused; a
  source whose orientation differs gives each frame a Plane Orientation of its
  own.
- Checked against highdicom (reads the mask of every source bit for bit; the
  stored values of a fractional object are `round(v*max)` and the rescaled ones
  are within `0.5/max`; its combined label array is the label array given; a
  Legacy Converted Enhanced MR written by highdicom is a source whose frames the
  object names), dcmqi `segimage2itkimage`, a script that places the mark in
  patient space from the object alone (centroid and the end of the L's foot
  within 0.01 mm), and dciodvfy, which finds no error in any kind, from single
  or enhanced sources or by geometry, in either transfer syntax.
- The command line is [seg](../cli/seg.md): `seg info`, `seg export` and
  `seg create`, which makes a segmentation from a NIfTI mask.

## See also

[derive](derive.md) · [volume](volume.md) · [dataset](dataset.md) ·
[filewriter](filewriter.md) · [validate](validate.md) · [codes](codes.md)
