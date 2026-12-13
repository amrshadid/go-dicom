# convert-multiframe

Converts CT, MR and PET images between the Classic single-frame form and the
enhanced multi-frame form: the images of a series become one Legacy Converted
Enhanced image, and an enhanced image becomes one Classic image for each frame.

## When to use it

Use `convert-multiframe -to enhanced` to hand a series to software that wants
one multi-frame object, or to store it as one; use `-to classic` for a viewer
or a pipeline that reads only single-frame CT, MR or PET images. It is what an
archive does for the Query/Retrieve View (0008,0053) of PS3.4 C.4.1.2.2.2, and
what dcm4che's `emf2sf` does in the classic direction.

It writes the Legacy Converted Enhanced classes (PS3.3 A.70, A.71, A.72), not
the true Enhanced CT, MR or PET ones, whose acquisition attributes a converter
cannot supply (PS3.4 C.3.5). It does not convert other modalities, 1-bit or
color images, and it does not rewrite references to the converted images held
by other instances (a presentation state, a report). Instances in the input it
does not convert are not written.

## Examples

### A series to one enhanced image

```bash
go-dicom convert-multiframe -to enhanced mr-series/ enhanced/
```

```
Wrote 1 enhanced instance(s) to enhanced/
```

`mr-series/` here is the seven MR images of one series from pydicom's
`dicomdirtests`. Directories are read recursively, and the Classic images of
each series become one image, a frame for each, in the order of their
Instance Number. What every image shares is in the Shared Functional Groups
Sequence, what differs is in each frame's item of the Per-Frame Functional
Groups Sequence, and what no macro holds is in the Unassigned Converted
Attributes (PS3.3 C.7.6.16.2.25):

```bash
go-dicom info enhanced/*.dcm
```

```
=== DICOM File Information ===
File:         enhanced/2.25.308921055726484575534474794514239189233.dcm
…
Modality:        MR
Study Desc:      Brain-MRA
Series Desc:     ANGIO Projected from   C

Image Dimensions:
─────────────────────────────────────
Rows:            16
Columns:         16
Frames:          7
```

Its SOP Class is Legacy Converted Enhanced MR Image Storage
(1.2.840.10008.5.1.4.1.1.4.4).

### Back to one image a frame

```bash
go-dicom convert-multiframe -to classic enhanced/ classic/
```

```
Wrote 7 classic instance(s) to classic/
```

Each image has the top-level attributes of the enhanced one, those of every
functional group macro in the shared item and in its frame's item, and the
Unassigned Converted Attributes, which are the Classic image's own. The files
are named by SOP Instance UID.

### Nothing to convert

```bash
go-dicom convert-multiframe -to classic ct.dcm out/
```

```
Error: convert-multiframe: nothing to convert to classic: no enhanced or Legacy Converted CT, MR or PET image in the input
```

The other direction says `no Classic CT, MR or PET images of a series in the
input`. Exit status 1.

## Notes

- Every converted instance has a new SOP Instance UID, derived from the UIDs
  of the images it was made of, so converting the same images again gives the
  same UIDs (PS3.4 C.3.5); the enhanced image above has the same UID on every
  run. Each has a Contributing Equipment Sequence item naming this tool.
- A MONOCHROME1 image is written MONOCHROME2, as the enhanced IODs require
  (PS3.3 A.70.3.1), with its samples inverted. A MONOCHROME1 image whose
  Rescale Slope or Intercept is not the identity cannot be, and is refused.
- Compressed input is decoded. The output is Explicit VR Little Endian, or
  Implicit VR Little Endian when the source is in it.
- The Specific Character Set of the source is kept, and its text is written as
  the bytes it had.
- Attributes go where the IOD's module and macro tables put them; those tables
  are generated from PS3.3, the ones [validate](validate.md) checks against.
- `-to` is needed: `enhanced` or `classic`.
- Exit status is 0 when something was converted and written, 1 otherwise.

## See also

- [convert](convert.md), [validate](validate.md), [info](info.md)
- [multiframe](../packages/multiframe.md) package
- [CONFORMANCE.md, Multi-frame conversion and the Enhanced view](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#88-multi-frame-conversion-and-the-enhanced-view)
- [Examples](../examples.md)
