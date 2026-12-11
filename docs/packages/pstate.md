# pstate

Presentation states: the object that says how an image is to be shown (the
window, the shutter, the part of the image in view, the marks drawn on it)
without changing the image. It writes Grayscale, Color and Pseudo-Color
Softcopy Presentation States, reads those and the Blending, XA/XRF and
Variable Modality LUT ones, and applies a state to a frame to give the picture.

`import "github.com/amrshadid/go-dicom/pstate"` · [pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/pstate)

## When to use it

- A viewer or archive sends you a presentation state with its images and you
  want the picture a radiologist saw, not the raw pixels: `Read`, then `Render`.
- You want to save a window, a crop, a shutter and some marks as an object
  other viewers load over the images: `ToDataset`.

## Key types and functions

| Name | What it is for |
|---|---|
| `Read`, `PresentationState`, `Kind` | Any presentation state as a model: references, Modality, VOI and Presentation LUTs, shutter, displayed areas, rotation and flip, layers, text and graphic annotations, palette; the other kinds' parts in `Blending`, `FrameShutters`, `Masks` and `VariableModality`; the attributes it does not model in `Unmodeled`. |
| `PresentationState.ToDataset` | The data set of a Grayscale, Color or Pseudo-Color state for the images it is for, as a [derive](derive.md) derived object. It refuses what the IOD does not allow (an ICC profile in a grayscale state, a VOI LUT in a color one). |
| `Render`, `RenderOptions` | One frame of an image with the state applied, as an `image.RGBA`. `WholeImage` keeps the whole image, `NoAnnotations` leaves the marks out. |
| `Shutter`, `DisplayedArea`, `Layer`, `Text`, `Graphic`, `LUT`, `Palette` | The parts. |

## Example

```go
ps, err := pstate.Read(prDataset)
img, err := pstate.Render(ps, imageDataset, 1, pstate.RenderOptions{})
// img is the area in view, windowed, shuttered, turned and marked.
```

## Notes

- **Order.** Render applies the Modality LUT, the VOI LUT (the item that names
  the image wins over a general one, PS3.3 C.11.2.1.2; DCMTK takes the first
  item in sequence order), the Presentation LUT, the shutter, PIXEL
  annotations, the displayed area, the rotation then the flip, and DISPLAY
  annotations.
- **Coordinates.** A PIXEL point of (1, 1) is the top left corner of the top
  left pixel, so the pixel at column c and row r (from 0) has its center at
  (c+1.5, r+1.5). Displayed area corners are pixel numbers counted from 1,
  inclusive. Circle centers are (column, row) in the model, the reverse of the
  file's (row, column).
- **No scaling.** SCALE TO FIT, TRUE SIZE and MAGNIFY are stored and read, and
  the picture is at the image's resolution; scaling to a screen is the
  caller's.
- **Shutter values.** A Color or Pseudo-Color state with a shutter holds both
  the gray Shutter Presentation Value and the CIELab value (PS3.3 Table
  C.11.12-1), each at black when not given; a Grayscale state holds the gray
  value only and refuses a CIELab one. A layer's gray and CIELab values are
  both optional in any kind (Table C.10-7).
- **Text** is drawn in the X11 misc-fixed bitmap font (Latin, Greek,
  Cyrillic, Hebrew, Arabic, Thai, kana, CJK ideographs and Hangul
  syllables; missing characters as boxes), 15 pixels a line, cut to its
  bounding box, in logical order with no shaping. INTERPOLATED graphics are drawn as a
  Catmull-Rom curve through their points, and MATRIX units are not drawn.
- **Checked against** `dciodvfy` and DCMTK `dcmpschk` (the written states are
  accepted), and against DCMTK `dcmp2pgm`: the same picture within one level for
  windows, LUTs, inverse, rotation and flip (DCMTK truncates a window to 8 bits,
  `Render` rounds). DCMTK applies neither shutters nor annotations in those
  tools, so they are tested against geometry worked by hand. Blending, XA/XRF
  and Variable Modality LUT states are read from objects pydicom builds; no
  public samples were found.

## See also

[derive](derive.md) · [dataset](dataset.md) · [seg](seg.md) · [validate](validate.md)
