# pstate

Presentation states: the object that says how an image is to be shown (the
window, the shutter, the part of the image in view, the marks drawn on it)
without changing the image. It writes Grayscale, Color and Pseudo-Color
Softcopy Presentation States, reads those and the Blending, Advanced
Blending, XA/XRF, Variable Modality LUT and Planar MPR ones, and applies a
state to a frame to give the picture, blending the series of a blending
state; it draws the plane of a Grayscale Planar MPR state through its series.

`import "github.com/amrshadid/go-dicom/pstate"` · [pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/pstate)

## When to use it

- A viewer or archive sends you a presentation state with its images and you
  want the picture a radiologist saw, not the raw pixels: `Read`, then `Render`.
- A blending state lays a PET or other series in color over a CT or MR one:
  `Read`, then `RenderBlend` with a `BlendSource` that finds the series.
- A Grayscale Planar MPR state names a plane through a volume: `Read`, then
  `RenderMPR` with the same kind of source.
- You want to save a window, a crop, a shutter and some marks as an object
  other viewers load over the images: `ToDataset`.

## Key types and functions

| Name | What it is for |
|---|---|
| `Read`, `PresentationState`, `Kind` | Any presentation state as a model: references, Modality, VOI and Presentation LUTs, shutter, displayed areas, rotation and flip, layers, text and graphic annotations, palette; the other kinds' parts in `Blending`, `AdvancedBlending`, `FrameShutters`, `Masks`, `VariableModality` and `PlanarMPR`; the attributes it does not model in `Unmodeled`. |
| `PresentationState.ToDataset` | The data set of a Grayscale, Color or Pseudo-Color state for the images it is for, as a [derive](derive.md) derived object. It refuses what the IOD does not allow (an ICC profile in a grayscale state, a VOI LUT in a color one). |
| `Render`, `RenderOptions` | One frame of an image with the state applied, as an `image.RGBA`: the displayed area scaled into `Width` by `Height`, turned, flipped and marked. `WholeImage` keeps the whole image, `NoAnnotations` leaves the marks and activated overlays out, `DisplayPixelSpacing` is the screen's pitch for TRUE SIZE, `ColorSpace` what a color state's ICC profile converts into (sRGB by default), and `Warn` is told what was understood and not met. |
| `RenderBlend`, `BlendSource`, `MemorySource`, `PresentationState.BlendDrawnOn` | One frame of a Blending (PS3.3 C.11.14) or Advanced Blending (C.11.33) state: the frame shown is the grid, the other series are registered and resampled onto it and blended (PS3.4 N.2.4, N.2.6), then cut, scaled, turned and marked as `Render` does. The source gives the series as headers and an instance whole when its pixels are needed; `MemorySource` serves data sets in memory. `RenderOptions.MaxVoxels` bounds what is read of a series. `BlendDrawnOn` names the images a state is drawn on. |
| `RenderMPR`, `PlanarMPRDetails`, `VolumeInput` | The THIN plane of a Grayscale Planar MPR Volumetric Presentation State (PS3.3 A.80.1, C.11.26) through its one input volume, read and resampled as `RenderBlend` reads a series. |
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
- **Blending.** `RenderBlend` draws a Blending state on the UNDERLYING frame
  asked for: C.11.14 does not say which input's grid the blend is drawn on,
  and this is our reading. An Advanced Blending state is drawn on the input
  whose Geometry for Display is TRUE, as C.11.33 says, or else on input 1,
  a choice C.11.33 leaves to the application. Every other input is put in
  the grid's Frame of Reference: the same one, or through a Spatial
  Registration the state references (a = M b, the matrix from the
  registered Frame of Reference to the registration's own, inverted to
  read b at a). Only the slices the frame passes through are read, one more
  on either side, at most `MaxVoxels` (2^26 by default) as the series'
  headers describe them, so a header claiming a huge series is refused
  before a pixel is read; they are resampled trilinearly with
  `volume.Resample`. A series of one image is a slab its Slice Thickness
  thick. Each input goes through its Modality LUT and VOI LUT and no
  Presentation LUT, its VOI output range mapped to 0 to 1 (with no VOI, the
  range its stored values can hold); a grayscale input with a palette is
  looked up in it, the entries scaled by their bits. The VOI output is
  taken at 8 bits, as `dataset.RenderFrame` draws it, before it is
  resampled and looked up, so a palette of more than 256 entries (4096,
  say) is indexed in 256 steps; the picture is 8-bit as well. FOREGROUND weighs the
  first input by the Relative Opacity and the second by one minus it, EQUAL
  each by one over the inputs there (N.2.6). A superimposed pixel outside
  its series is padding, so the underlying image is shown alone there: C.11.14
  says nothing of it, and this is our reading, as N.2.6 says for padding.
  Advanced Blending thresholds make padding of the pixels they do not show,
  judged on the stored values. Time Series Blending, a Deformable Spatial
  Registration, and two Frames of Reference no referenced registration
  relates are refused. DCMTK does not draw blending: the tests check the
  N.2.4.3 and N.2.6 arithmetic worked by hand, and the geometry against a
  linear ramp, which trilinear interpolation reads exactly between voxels,
  on planes shifted, turned, finer than the series and registered by a
  turn and a shift.
- **Planar MPR.** `RenderMPR` draws the view rectangle of a Grayscale
  Planar MPR state: MPR View Width by Height millimeters from MPR Top Left
  Hand Corner, along the two view directions, in the state's Frame of
  Reference (C.11.26). How many pixels it is drawn in C.11.26 leaves to the
  application, and this is our reading: as fine as the finest Pixel
  Spacing of the input's first image, or as many square pixels as fit
  `RenderOptions.Width` by `Height`. The pixels tile the rectangle, their
  centers half a pixel in from its edges. The input is registered, read
  slice by slice within `MaxVoxels`, taken through its Modality and VOI
  LUTs at 8 bits and resampled trilinearly, as a blended series is; a
  pixel outside the volume is black, and INVERSE inverts the rest. A slab
  (MPR Thickness Type SLAB, rendered by a Rendering Method, C.11.23,
  C.11.26), a style other than PLANAR, cropping (C.11.24), an input that
  is not a VOLUME (a SURFACE, C.11.23), more than one input, and a
  Compositing Planar MPR state or TRUE_COLOR presentation, whose inputs
  are classified into RGBA and composited (C.11.27, PS3.4 FF.2), are
  refused, each naming its clause. The Volume Rendering states (A.80.2)
  are not read. No tool we can run draws an MPR state: the tests check the
  plane against the linear ramp, between voxels, oblique, partly outside
  the volume, inverted and registered.
- **Refused.** By `Render`, a Blending or Advanced Blending state, which
  `RenderBlend` draws from its series, and a Planar MPR state, which
  `RenderMPR` draws; a Pixel Intensity Relationship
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
  tools, so they are tested against geometry worked by hand. Blending,
  Advanced Blending, XA/XRF, Variable Modality LUT and Planar MPR states are read from
  objects pydicom builds; no public samples were found.

## See also

[derive](derive.md) · [dataset](dataset.md) · [seg](seg.md) · [validate](validate.md)
