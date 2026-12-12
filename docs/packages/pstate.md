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
| `Render`, `RenderOptions` | One frame of an image with the state applied, as an `image.RGBA`: the displayed area scaled into `Width` by `Height`, turned, flipped and marked. `WholeImage` keeps the whole image, `NoAnnotations` leaves the marks and activated overlays out, `DisplayPixelSpacing` is the screen's pitch for TRUE SIZE, `ColorSpace` what a color state's ICC profile converts into (sRGB by default), and `Warn` is told what was understood and not met. |
| `Find`, `PresentationState.Applies`, `PresentationState.Frames` | Which states are for an image, whether one is for a frame, and the frames of an instance it is for. |
| `Shutter`, `DisplayedArea`, `Layer`, `Text`, `Graphic`, `LUT`, `Palette` | The parts. |

## Example

```go
ps, err := pstate.Read(prDataset)
img, err := pstate.Render(ps, imageDataset, 1, pstate.RenderOptions{})
// img is the area in view, windowed, shuttered, turned and marked.
```

## Notes

- **Order.** Render applies the Modality LUT (the Variable Modality LUT item
  that names the image, else the general one), the mask subtraction of an
  XA/XRF state, the VOI LUT (the item that names the image wins over a
  general one, PS3.3 C.11.2.1.2; DCMTK takes the first item in sequence
  order), the Presentation LUT or the palette, the shutter and the frame
  shutters, the activated overlays, the displayed area with its scaling, the
  rotation then the flip, and the annotations, which follow the view.
- **Coordinates.** A PIXEL point of (0, 0) is the top left corner of the top
  left pixel, and (1, 1) its bottom right corner (PS3.3 Table C.10-5), so the
  pixel at column c and row r (from 0) has its center at (c+0.5, r+0.5).
  Releases up to 1.12 put (1, 1) at the top left corner, one pixel off.
  MATRIX points are in the Total Pixel Matrix of a tiled image, offset by its
  origin. Displayed area corners are pixel numbers counted from 1, inclusive,
  and may lie outside the image, which is then shown black there. Circle
  centers are (column, row) in the model, the reverse of the file's (row,
  column).
- **Scaling** (PS3.3 C.10.4). SCALE TO FIT puts the displayed area as large as
  it fits into the box, MAGNIFY scales it by the Presentation Pixel
  Magnification Ratio, and TRUE SIZE by the Presentation Pixel Spacing over
  the screen's (`DisplayPixelSpacing`; without it the area is scaled to fit,
  with a warning). The aspect ratio is kept. Shrinking averages, enlarging
  repeats pixels. A picture of more than 2^26 pixels is refused.
- **Overlays.** Overlay Activation (60xx,1001) draws the plane the state
  holds, or the image's own, in the layer named, in the layer's order. A
  group neither holds is a warning, not an error. DCMTK `dcmp2pgm` does not
  draw overlays, so they are tested against geometry worked by hand.
- **Masks.** An XA/XRF state's Mask Subtraction (AVG_SUB, TID, REV_TID; PS3.3
  C.7.6.10, C.11.19) is applied with its contrast frame averaging, its
  sub-pixel shift and the shifts of its regions
  (`dataset.RenderOptions.Subtraction`). A Pixel Intensity Relationship LUT
  (C.11.19, `Mask.IntensityLUTs`) takes the stored values of the frames its
  LUT Frame Range names into logarithmic space in place of the Modality LUT
  before the mask is subtracted, as PS3.4 N.2.5.1 says; checked against
  numpy on the same values and table.
- **LIN OD.** A Presentation LUT Shape of LIN OD, which C.11.6 does not
  list for softcopy, is drawn as `dataset.RenderFrame` draws it, from the
  image's Min and Max Density, and as IDENTITY, with `Warn` told, when the
  image has none.
- **Refused.** A Blending state (it needs two series registered and one
  resampled onto the other, PS3.3 C.11.14), a Pixel Intensity Relationship
  LUT item without a table that can be read, and a rotation that is not a
  multiple of 90 degrees (Image Rotation is an enumerated value). The error
  names what was refused.
- **Shutter values.** A Color or Pseudo-Color state with a shutter holds both
  the gray Shutter Presentation Value and the CIELab value (PS3.3 Table
  C.11.12-1), each at black when not given; a Grayscale state holds the gray
  value only and refuses a CIELab one. A layer's gray and CIELab values are
  both optional in any kind (Table C.10-7).
- **Text** is drawn in the X11 misc-fixed bitmap font (Latin, Greek,
  Cyrillic, Hebrew, Arabic, Thai, kana, CJK ideographs and Hangul
  syllables; missing characters as boxes), 15 pixels a line, cut to its
  bounding box, in logical order with no shaping. INTERPOLATED graphics are drawn as a
  Catmull-Rom curve through their points.
- **Checked against** `dciodvfy` and DCMTK `dcmpschk` (the written states are
  accepted), and against DCMTK `dcmp2pgm`: the same picture within one level for
  windows, LUTs, inverse, rotation and flip (DCMTK truncates a window to 8 bits,
  `Render` rounds). DCMTK applies neither shutters nor annotations in those
  tools, so they are tested against geometry worked by hand. Blending, XA/XRF
  and Variable Modality LUT states are read from objects pydicom builds; no
  public samples were found.

## See also

[derive](derive.md) · [dataset](dataset.md) · [seg](seg.md) · [validate](validate.md)
