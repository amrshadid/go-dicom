# registration

Readers for the objects that relate one coordinate system to another: Spatial
Registration (PS3.3 A.39.1), Deformable Spatial Registration (A.39.2) and
Spatial Fiducials (A.40). Read-only: the matrices, grids and points come out as
numbers, and the rest of the object stays in the data set.

`import "github.com/amrshadid/go-dicom/registration"` · [pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/registration)

## When to use it

- A registration arrives (from a tool that aligned a CT to an MR, say) and you
  want its 4x4 matrices, to move a contour or a point from one Frame of
  Reference to the other.
- You need the displacement grid of a deformable registration, or the points of
  a Spatial Fiducials object.

## Key types and functions

| Name | What it is for |
|---|---|
| `ReadSpatialRegistration`, `SpatialRegistration`, `Registration` | The Registration Sequence: each item's Frame of Reference, referenced images, type code, comment, matrices, and the fiducials, segments and ROIs it was computed from. |
| `Registration.Matrix` | The one matrix of an item: its `Transforms` multiplied in the order they apply. |
| `Matrix`, `Matrix.Apply`, `Matrix.Mul`, `Matrix.Inverse` | The 4x4 matrix as 16 numbers row by row; move a point by it (`M @ p`), compose, invert. |
| `ReadDeformableRegistration`, `Deformable`, `Grid` | The pre and post matrices and the grids; `Grid.Vectors` reads the Vector Grid Data when asked. |
| `ReadFiducials`, `Fiducials`, `FiducialSet`, `Fiducial` | Each fiducial's identifier, shape, contour points in the Frame of Reference, and graphic coordinates on images. |

## Notes

- The matrices are checked against pydicom's values exactly, and `Apply`
  against numpy's `M @ p` within 1e-9, on objects pydicom builds.
- Reading is lenient: a matrix that does not hold 16 numbers is left out and
  named in `Findings`. A data set of another SOP class is an error wrapping
  `ErrWrongClass`.

## See also

[dataset](dataset.md) · [rtstruct](rtstruct.md) · [volume](volume.md)
