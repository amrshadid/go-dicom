# tractography

A reader for Tractography Results (PS3.3 A.78): the fiber tracks of a diffusion
MR study. Read-only; the typed model holds the numbers and codes and leaves
the rest of the object in the data set.

`import "github.com/amrshadid/go-dicom/tractography"` · [pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/tractography)

## When to use it

You have the output of a tractography tool and want its tracks as points in
millimeters, with the measurements made along them.

## Key types and functions

| Name | What it is for |
|---|---|
| `Read`, `Tractography` | The object: Frame of Reference and the track sets. |
| `TrackSet` | Number, label, description, anatomical type, diffusion acquisition and model codes, tracking algorithms, display color, the tracks and their measurements and statistics. |
| `Track` | The points of one fiber, as the 32-bit floats stored, and its colors. |
| `Measurement`, `MeasurementValues` | A quantity along the tracks: its concept and units, and for each track the values and, where given, the point indices they belong to (as stored). |
| `TrackStatistic`, `SetStatistic` | A number per track; a number per set. |

## Notes

- Point arrays equal pydicom's raw arrays on an object pydicom builds. No
  public sample of the class was found, so a reading of another tool's file is
  not verified.
- Reading is lenient; `Findings` names what could not be read. Another SOP
  class is an error wrapping `ErrNotTractography`.

## See also

[dataset](dataset.md) · [codes](codes.md)
