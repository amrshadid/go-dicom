# seg

Reads a segmentation (PS3.3 A.51), exports one of its segments as pictures
or as a NIfTI volume, and makes a segmentation from a NIfTI mask.

## When to use it

Use `seg info` to see what a segmentation says about itself: its type, its
segments, how each frame is tied to a source image, and what in it could not
be understood. It reads BINARY, FRACTIONAL and LABELMAP objects in any
transfer syntax the decoders take, and the ones other tools wrote.

Use `seg export` to hand a segment to a program that reads NIfTI or pictures.
Use `seg create` to turn the mask a model or a research tool made, as a NIfTI
file, into a DICOM segmentation that names the images it was made on: the
workflow of `itkimage2segimage` in dcmqi.

The commands never resample. A mask that is not on the grid of the source
series is refused; put it there first (in Go, `volume.Resample`).

## Examples

### Describe a segmentation

```bash
go-dicom seg info lesion.dcm
```

```
FRACTIONAL segmentation, 12 by 16, 2 frame(s), 8 bit(s) allocated
SOP class 1.2.840.10008.5.1.4.1.1.66.4
Fractional type OCCUPANCY, maximum 100
Dimension organization 3D
Segments overlap: NO
Frame of reference 1.2.826.0.1.3680043.8.498.14
7 referenced instance(s)
  2 frame(s) mapped by reference
1 segment(s)
  1  "P"   [85756007, SCT]   [85756007, SCT]  MANUAL  2 frame(s)
```

Each segment is its number, label, property type and category as meaning and
`[code, scheme]`, its algorithm, and how many frames hold it. A frame is
mapped by `reference` when its Derivation Image Sequence names the source
image, and by `none` when it does not. Anything the reader did not
understand is printed after as `Finding:` lines. `-json` prints the same as a
document with `"schemaVersion": 1`.

### Export a segment as a NIfTI volume

```bash
go-dicom seg export lesion.dcm -segment 1 -format nifti -source ./series -o lesion.nii.gz
```

With `-source`, the series the segmentation was made on, the volume is on the
grid of that series, with an empty plane where the segmentation has none.
Without it the grid is the one the frames' own positions make; frames that
are a whole number of steps apart on one line are a stack, and the steps with
no frame are zeros. Frames that are not are refused, and `-source` is the
way round. A BINARY or LABELMAP segment is written as 0 and 1, a FRACTIONAL
one as its stored values (0 to the maximum).

### Export a segment as pictures

```bash
go-dicom seg export lesion.dcm -segment 2 -format png -o pictures
```

One 8-bit grayscale PNG per frame that holds the segment, `frame-0004.png`
for frame 4: 255 where the segment is, 0 elsewhere; a fractional frame is
scaled so that its maximum is 255.

### Make a segmentation from a mask

```bash
go-dicom seg create -source ./series -mask mask.nii.gz -labels labels.json -o seg.dcm
```

`labels.json` describes the segments; the value of a segment in the mask is
its Segment Number:

```json
{
  "contentLabel": "TEST_MASK",
  "seriesNumber": 801,
  "seriesDescription": "Mask",
  "segments": [
    {"value": 1, "label": "Block",
     "category": {"code": "49755003", "scheme": "SCT", "meaning": "Morphologically Altered Structure"},
     "type": {"code": "4147007", "scheme": "SCT", "meaning": "Mass"}},
    {"value": 2, "label": "Bar", "algorithm": "AUTOMATIC", "algorithmName": "hand",
     "category": {"code": "85756007", "scheme": "SCT", "meaning": "Tissue"},
     "type": {"code": "85756007", "scheme": "SCT", "meaning": "Tissue"}}
  ]
}
```

`-type labelmap` writes a label map, one frame for each slice with the
segments in it; `-type fractional` takes a float mask of 0 to 1 and one
segment, with `-fractional-type` and `-max-fractional`; `-deflate` writes a
BINARY object in Deflated Image Frame Compression.

## What the mask has to be

- NIfTI-1, a single file (`.nii` or `.nii.gz`), uint8, int16 or float32, three
  dimensions. The affine is the sform when its code is set, the qform else;
  a file with neither is refused, since a mask on a guess has no place in
  the patient. NIfTI is RAS and DICOM is LPS: the conversion is explicit.
- Its affine must be the series' grid, up to a permutation or a flip of its
  axes (a mask with its slices in the other order is fine) and to
  `-tolerance` millimeters (0.01). A different voxel size, a different
  orientation, a half-voxel shift or a different size is refused, and the
  error says which.
- A value in the mask that no segment describes is refused, with the slice,
  row and column of the first.

## Notes

- The series of `-source` is a directory of DICOM files of one series; a
  file that is not DICOM is skipped, and two series are refused. It has to be
  one volume (see [volume](../packages/volume.md)): a gantry-tilted CT is one,
  and so is a series with a slice missing or a spacing that changes. For such a
  series `seg create` and `seg export -format nifti` refuse, since a NIfTI volume
  has one distance between slices, and say so; `seg create -resample` takes for
  each slice of the series the nearest voxel of the mask, and
  `seg export -resample <mm>` writes the mask on slices that far apart. Nothing is
  resampled unless you give the flag.
- The segmentation takes its patient, study and Frame of Reference from the
  series and names every image of it, and each frame names the image it lies
  on with Spatial Locations Preserved.
- It is checked against highdicom, dcmqi and dciodvfy; see
  [seg](../packages/seg.md) for the writer in Go.

## See also

[show](show.md) · [validate](validate.md) · [sr](sr.md) ·
[seg](../packages/seg.md) · [volume](../packages/volume.md)
