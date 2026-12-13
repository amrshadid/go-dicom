# rtstruct

Reads an RT Structure Set (PS3.3 A.19) and exports one of its regions of
interest (ROIs) as pictures or as a NIfTI volume on the grid of the series.

## When to use it

Use `rtstruct info` to see what a structure set says about itself: its label,
the frame of reference, the images it refers to, and every ROI with its number,
name, interpreted type (ORGAN, PTV, GTV, EXTERNAL, ...), generation algorithm,
display color and contours by geometric type, and what in it could not be
understood.

Use `rtstruct export` to hand an ROI to a program that reads NIfTI or pictures:
the closed contours are filled on the grid of the series the set was drawn on.

A voxel is in the ROI when its center is inside the contour (the even-odd rule
of matplotlib's `Path.contains_points` and scikit-image). A planning system
that fills sub-voxels counts differently at the boundary, so a voxel count here
is not the planning system's.

## Examples

### Describe a structure set

```bash
go-dicom rtstruct info structures.dcm
```

```
RT Structure Set "STRUCTS"
Made 20261208 081910
Frame of reference 1.2.826.0.1.3680043.8.498.4
6 referenced image(s)
1 ROI(s)
  3  "Body"  EXTERNAL  manual  color 200,10,20
      5 CLOSED_PLANAR contour(s), 148 point(s)
```

Anything the reader did not understand (a point count that disagrees with the
Contour Data, a contour of an unknown type, an observation of an ROI that is not
there) is printed after as `Finding:` lines. `-json` prints the same as a
document with `"schemaVersion": 1`.

### Export an ROI as a NIfTI volume

```bash
go-dicom rtstruct export structures.dcm -roi Body -series ct/ -format nifti -o body.nii.gz
```

The ROI is the name or the ROI Number. The volume is uint8, 0 and 1, on the grid
of the series (`volume.Assemble` order, a tilted gantry included), ready for any
NIfTI reader.

Contours that enclose no area (points, open contours) and contours that are not
parallel to the image plane or lie between two slices are listed as
`Not filled:` lines and left out; a contour is never moved to the nearest slice.

### Export an ROI as pictures

```bash
go-dicom rtstruct export structures.dcm -roi 3 -series ct/ -format png
```

One PNG per slice that has a voxel set, in a directory named after the file and
the ROI.

## Flags

| Flag | Meaning |
|---|---|
| `-json` | `info`: print the document as JSON |
| `-roi NAME\|NUMBER` | `export`: the ROI, by name (exact, then ignoring case) or ROI Number; a name two ROIs share is refused |
| `-series <dir>` | `export`: the series the contours lie on |
| `-format png\|nifti` | `export`: pictures or volume |
| `-o <out>` | `export`: a directory for png, a file for nifti (`.gz` compresses) |
| `-rule evenodd\|union` | `export`: how the contours of a slice combine; `evenodd` (default) makes an inner contour a hole, `union` ORs `CLOSED_PLANAR` contours. `CLOSEDPLANAR_XOR` contours are XORed either way |
| `-tolerance <mm>` | `export`: how far a contour's points may be from a slice's plane |

In Go, see [`rtstruct`](../packages/rtstruct.md), which also writes a structure
set from masks.
