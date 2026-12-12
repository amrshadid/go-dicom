# Rendering

How go-dicom turns a frame into a picture a screen can show (windowing, lookup
tables, MONOCHROME1, color and ICC profiles), how to write it as a PNG or
JPEG, and how the `volume` package puts the slices of a series in order. It is
for anyone who needs to look at images, or hand them to something that is not
DICOM.

## Overview

`Dataset.RenderFrame` gives an 8-bit `image.Image`: an `*image.Gray` for a
grayscale image, an `*image.NRGBA` for a color one. A grayscale frame goes
through the three lookup stages of PS3.3 C.11; a color frame is converted to
RGB.

```mermaid
flowchart LR
  S[stored values] --> M["Modality LUT, or Rescale Slope and Intercept"]
  M --> V["your Window, or VOI LUT Sequence, or Window Center and Width, or the data's range"]
  V --> P["Presentation LUT Sequence, or Shape, or MONOCHROME1 inversion"]
  P --> G[8-bit gray]
  C[color samples] --> R["YBR or palette to RGB"]
  R --> I{ColorSpace set?}
  I -->|yes| ICC[converted through the ICC profile]
  I -->|no| RGB[8-bit RGB]
```

Rendering decodes the frame first when it is compressed, in any syntax the
library decodes ([Pixel data](pixel-data.md)).

## Render a frame

```go
img, err := ds.RenderFrame(0, &dataset.RenderOptions{
	Window: &dataset.Window{Center: 40, Width: 400}, // Hounsfield units
})
if err != nil {
	return err
}
out, err := os.Create("ct.png")
if err != nil {
	return err
}
defer out.Close()
if err := png.Encode(out, img); err != nil {
	return err
}
```

Frames are counted from 0. Pass `nil` options to use what the file says. What
each stage takes, in order of preference:

| Stage | Used, first that is present |
|---|---|
| Modality | Modality LUT Sequence; Rescale Slope and Intercept |
| VOI | `RenderOptions.Window`; the first VOI LUT Sequence item; the first Window Center and Width, with its VOI LUT Function (LINEAR, LINEAR_EXACT, SIGMOID); the range of the values across all frames |
| Presentation | Presentation LUT Sequence; Presentation LUT Shape (IDENTITY, INVERSE or LIN OD); MONOCHROME1 inverted |

A Presentation LUT Shape of LIN OD (PS3.3 C.11.4, a hardcopy shape) takes
the VOI output as optical density, linear from Min Density (2010,0120) at 0
to Max Density (2010,0130) at the top, sees it on a light box of
Illumination (2010,015E) in a room adding Reflected Ambient Light
(2010,0160), and takes that luminance to P-values by the Grayscale Standard
Display Function (PS3.14). Without the two luminances, the 2000 and
10 cd/m² PS3.4 H.4.2.2.1.1 recommends for transmissive film are used. The
standard gives no default density, so without both densities the shape is
drawn as IDENTITY and `RenderOptions.Warn` is told.

Which input is which density is our reading: C.11.4 says only "input to
Presentation LUT is in linear optical density over the range of Min Density
(2010,0120) and Max Density", with no figure and no statement of direction.
Input 0 is taken as Min Density, in the order the clause names the ends, so
a higher value is denser and darker film.

An enhanced multi-frame image takes its rescale, window and VOI LUT from the
frame's functional group, then the shared one. Where a data set has both a VOI
LUT Sequence and a window, which C.11.2 leaves to the viewer, the table is
used, as pydicom does; your `Window` wins over both.

`RenderOptions`:

| Field | What it does |
|---|---|
| `Window` | A window in the units the Modality LUT produces (Hounsfield units for CT); `Function` is LINEAR when empty. Grayscale only |
| `StoredRange` | For an image with no window and no VOI LUT: show the range Bits Stored can hold, put through the rescale, instead of the range the values reach. The same for every frame, found without reading a pixel |
| `ColorSpace` | Convert through the image's ICC profile into `RenderSRGB`, `RenderAdobeRGB`, `RenderROMMRGB` or `RenderDisplayP3` |
| `ICCProfile` | The profile to convert from, in place of the data set's, for a data set read without its binary values |
| `ICCAbstract` | An abstract profile applied to the colors in the profile connection space on their way into `ColorSpace` |
| `ICCDeviceLink` | A device link profile the picture goes through last: RGB to RGB for color, gray to gray for grayscale |
| `Warn` | Told, once each, of what was drawn otherwise than the data set says: YBR_PARTIAL_420 outside a video, LIN OD without densities |

### Color

`YBR_FULL` and `YBR_FULL_422` are converted to RGB by the standard's equations,
and `PALETTE COLOR` through its tables (segmented ones expanded). Samples wider
than 8 bits keep their most significant 8.

The photometric interpretations the standard has retired are drawn by the
edition that defined them, PS 3.3-1998 C.7.6.3.1.2:

| Photometric | Drawn | Checked against |
|---|---|---|
| `HSV` | hue, saturation and value to RGB (the 1998 text gives no equations; Foley's, as DCMTK uses) | DCMTK `dcm2img`, within 1 level |
| `ARGB` | where the alpha sample is above 0, the palette's color for it; elsewhere the red, green and blue samples | DCMTK where alpha is above 0, exactly (DCMTK draws black where it is 0, against the text) |
| `CMYK` | multiplicative: R = 255 (1 − C/255)(1 − K/255), and so on | Pillow's CMYK to RGB, exactly |
| `YBR_PARTIAL_422` | the inverse of the 1998 equations (Y 16 to 235, CB and CR 16 to 240), its chroma shared by pairs of pixels as `YBR_FULL_422`'s | DCMTK, within 2 levels (DCMTK truncates, with four-decimal constants) |

`YBR_PARTIAL_420` outside a video, where PS3.5 8.2 does not have it, is
drawn by the same equations from the samples as stored, and
`RenderOptions.Warn` is told.

Samples of any whole number of bytes up to 8 are read (24, 40, 48 and 56
bits allocated as well as 8, 16, 32 and 64), signed or not, with the unused
bits above and below the stored ones masked off, as numpy reads the same
bytes.

### ICC profiles

Without `ColorSpace`, color is shown as the samples say, and
`ds.ICCProfile()` returns the profile for the PNG or JPEG to carry, so that a
viewer that manages color does the managing. With it, the picture is converted,
relative colorimetric with clipping, and
`RenderColorSpace.ICCProfile(gray)` gives the profile of the space converted
into:

```go
img, err := ds.RenderFrame(0, &dataset.RenderOptions{ColorSpace: dataset.RenderSRGB})
if err != nil {
	return err // an *ICCProfileError for a profile that cannot be applied
}
profile, err := dataset.RenderSRGB.ICCProfile(false) // false: an RGB profile
```

Profiles of colorants and tone curves and profiles of lookup tables (the
`lut8Type`, `lut16Type` and `lutAtoBType` tags that whole-slide images often
carry, and the floating point `multiProcessElementsType` of the D2Bx and
B2Dx tags), RGB or gray, input, display, output or color space, version 2 or
4, are applied, relative colorimetric: the colorimetric table (D2B1, then
A2B1) when the profile has one, otherwise the perceptual one (D2B0, then
A2B0), the floating point table first as ICC.1 Table 25 says. A table of
three inputs is interpolated tetrahedrally, and the floating point elements
are evaluated, as Little CMS does. An image's profile of another color
space than RGB or gray, or of another class (a device link, which does not
describe the image's colors), is an `*ICCProfileError` that is
`ErrUnsupportedICCProfile` to `errors.Is`. An image with no profile is
taken to be in the space its Color Space (0028,2002) names, otherwise sRGB.

Device link and abstract profiles (ICC.1 8.8, 8.9), version 2 or 4, of
`lut8Type`, `lut16Type` or `lutAtoBType`, go where the pipeline has a place
for them. An abstract profile (`ICCAbstract`, XYZ or CIELAB to XYZ or
CIELAB) edits the colors between the image's profile and `ColorSpace`, as a
transform of three profiles does. A device link (`ICCDeviceLink`) takes the
finished picture from the space it is in to a device's: after `ColorSpace`
when that is set, alone when not. Both are checked against Little CMS's
`transicc` through profiles its `linkicc` makes: a device link within 0.2
of a level of 255, an abstract profile within 0.005 of a unit of L*a*b*, and
a picture through either within a level.

## Render many frames

`RenderFrames` returns every frame at once. `RenderEachFrame` hands each to a
function as it is made and lets it go, and decodes a compressed image once:

```go
err := ds.RenderEachFrame(nil, func(frame int, img image.Image) error {
	fmt.Println("frame", frame, img.Bounds())
	return nil
})
```

For an image too large to hold, read the header with `SkipBulkData` and render
from the file with `RenderFramesFrom`. A native frame is read in bands of rows,
about a megabyte at a time, so memory follows a band and not the frame:

```go
f, err := os.Open("SC_rgb_rle_2frame.dcm")
if err != nil {
	return err
}
defer f.Close()
df, err := filereader.ReadDICOMFileWithOptions(filebase.NewFileReader(f),
	filereader.ReadOptions{SkipBulkData: true})
if err != nil {
	return err
}
frames, err := df.FrameReader(df.ValueSource(f))
if err != nil {
	return err
}
ds := df.GetDataset()
err = ds.RenderFramesFrom(frames, []int{0, 1}, &dataset.RenderOptions{StoredRange: true},
	func(frame int, img image.Image) error {
		out, err := os.Create(fmt.Sprintf("frame-%d.png", frame+1))
		if err != nil {
			return err
		}
		if err := png.Encode(out, img); err != nil {
			out.Close()
			return err
		}
		return out.Close()
	})
```

The picture `RenderFramesFrom` hands over for a native frame draws its rows on
demand: read it only until the function returns. It is neither an
`*image.Gray` nor an `*image.NRGBA`, and `image/jpeg` codes a grayscale picture
in one component only when it is an `*image.Gray`, so copy it into one before
encoding it as JPEG. `StoredRange` saves reading every frame once beforehand to
find the range of an image without a window.

## On the command line

```console
$ go-dicom convert ct.dcm ct.png --format png --window 40,400
Wrote ct.png
$ go-dicom convert JPEG2000.dcm j.jpg --format jpeg --quality 85
Wrote j.jpg
$ go-dicom convert SC_rgb_rle_2frame.dcm frames.png --format png --frame all
Wrote frames-0001.png
Wrote frames-0002.png
$ go-dicom convert examples_rgb_color.dcm us-srgb.png --format png --icc srgb
Wrote us-srgb.png
```

`convert --format png|jpeg` is `RenderFrame`, read a frame at a time and a
native frame a band at a time. `--frame` counts from 1. Without `--icc` the
image's own ICC profile goes into the PNG (iCCP) or JPEG (APP2) unchanged.

`share` renders the same picture and is meant for handing on: it refuses an
image that may hold burned-in text until you say where the text is, or that
there is none:

```console
$ go-dicom share ct.dcm ct-share.png --window 40,400
Wrote ct-share.png
The picture holds pixels only: no name, date or identifier from the file is in it.
Nothing looked at the picture itself. Text drawn into it is still there unless you redacted it.
$ go-dicom share examples_rgb_color.dcm us.png
Error: share: examples_rgb_color.dcm may hold text burned into the pixels: its modality is US (ultrasound), and Burned In Annotation (0028,0301) does not say there is none. Give -redact x,y,width,height for where the text is, -redact auto to fill what a detector finds, -preview to see what it finds, or -allow-burned-in if there is none
```

`-redact`, `-redact auto`, `-preview` and `-detect` are described in
[De-identification](deidentification.md#burned-in-text).

> [!NOTE]
> A PNG or JPEG holds pixels only, apart from an ICC profile. None of the
> file's attributes go into it; text burned into the picture does.

## Assemble a volume

`volume.Assemble` puts the data sets of a series in stack order and checks that
they form a regular stack: one slice after another along their normal, evenly
spaced, the same size. A gantry-tilted CT (slices stacked along the table, not
along their normal) is accepted, with its sheared geometry in `Volume.Step`,
`Tilt` and `Affine`. It reads geometry only, so the data sets need
not hold Pixel Data. An Enhanced CT, Enhanced MR or Legacy Converted
multi-frame image gives a slice for each frame.

```go
var series []*dataset.Dataset
for _, p := range paths {
	ds, err := readHeader(p) // ReadDICOMFileWithOptions with SkipBulkData, then GetDataset
	if err != nil {
		return err
	}
	series = append(series, ds)
}

v, err := volume.Assemble(series, volume.Options{})
var refused *volume.Error
if errors.As(err, &refused) {
	return fmt.Errorf("not a regular stack: %s (slice %d): %s", refused.Kind, refused.Source, refused.Detail)
}
if err != nil {
	return err
}
fmt.Println(len(v.Frames), "slices,", v.Rows, "x", v.Columns, "spacing", v.Spacing, "mm")
for i, fr := range v.Frames {
	fmt.Printf("slice %d: %s at %.1f mm\n", i, filepath.Base(paths[fr.Source]), fr.Offset)
}
```

On the five slices of `dicomdirtests/98892001/CT5N` in pydicom's test files:

```
5 slices, 16 x 16 spacing 2.5 mm
slice 0: 3353 at 0.0 mm
slice 1: 3023 at 2.5 mm
slice 2: 2693 at 5.0 mm
slice 3: 2392 at 7.5 mm
slice 4: 2062 at 10.0 mm
```

`Volume` holds `Rows`, `Columns`, `PixelSpacing`, `Orientation`, `Normal`,
`Spacing`, the pixel `Padding` and the `Frames` in order, each with the index
of its data set (`Source`), its frame (`Index`), `Position` and `Offset`.
`v.ReadFrame(read, i)` gets slice i's pixels through a function of yours, so
the pixels can stay on disk until they are wanted.

### What Assemble refuses

A series that is not one volume is refused with a `*volume.Error`;
`volume.IsKind(err, kind)` tests for one. On other series of the same test
files:

| Kind | Meaning | Example |
|---|---|---|
| `KindNoSlices` | An empty series | |
| `KindMissingGeometry` | Image Position, Image Orientation, Pixel Spacing, Rows or Columns missing or malformed | `missing geometry (slice 0): Rows (0028,0010) or Columns (0028,0011) is missing` |
| `KindMixedGeometry` | Slices differ in Rows, Columns, Pixel Spacing, orientation or padding | `mixed geometry (slice 1): Pixel Spacing [1.171875 1.171875], where data set 0 has [1.367188 1.367188]` |
| `KindDuplicatePosition` | Two slices at one position | |
| `KindTilt` | A tilt that differs between slices, or a slice off the line the others are stacked along (a tilted gantry alone is not refused: see `Volume.Sheared`) | |

A series whose slices are at unequal distances (a slice missing, a spacing that
changes) is not refused: `v.Regular` is false, `v.Intervals` has the distances
and each `Frame` its exact `Offset`.

`Options.SpacingTolerance` (millimeters, default 0.01) and `AngleTolerance`
(degrees, default 0.1) set how strict it is. The package does not resample:
a refused series is yours to resample, or to report.

## Overlays

`RenderOptions.Overlays` burns overlay planes (PS3.3 C.9, groups 6000 to
601E) into the picture, after the window, the Presentation LUT and any color
conversion: a set bit is white, or `Level`, or `Color` (which makes a gray
picture a color one). `Groups` picks some; nil draws every one. A multi-frame
overlay is drawn on the frames it belongs to, from Image Frame Origin
(C.9.3.1.1), and a plane with no frame attributes on every frame. An overlay
embedded in the unused high bits of the samples, a retired form, is drawn
too. The pixels drawn are DCMTK's (`dcm2img +O 0 +Omr`) and the planes
pydicom's `overlay_array`, both checked in the tests.

```go
img, err := ds.RenderFrame(0, &dataset.RenderOptions{Overlays: &dataset.OverlayOptions{}})
```

`Dataset.Overlays` lists the planes and `Dataset.OverlayPlane` gives one as
an `*image.Alpha` in image coordinates; the `overlays` package reads them all
with `overlays.FromDataset`.

## Annotation

`RenderOptions.Annotate` burns text into the corners of the picture, after
the overlays, as DICOMweb's `annotation` parameter asks (PS3.18 8.3.5.1.1,
which leaves the look to the renderer):

| Corner | `AnnotatePatient` | `AnnotateTechnique` |
|---|---|---|
| top left | Patient's Name, Patient ID, Birth Date and Sex | |
| top right | | Modality, Study Date, Series and Instance Number |
| bottom left | | the frame of how many, the window (or VOI LUT) drawn through |
| bottom right | | Slice Thickness, Slice Location; kVp and mAs for CR, DX and CT |

```go
img, err := ds.RenderFrame(0, &dataset.RenderOptions{
	Annotate: dataset.AnnotatePatient | dataset.AnnotateTechnique,
})
```

Values are read in the file's character set. The text is white with a
black shadow one font pixel down and right, in the public-domain X11 misc-fixed font (Latin,
Greek, Cyrillic, Hebrew, Arabic, kana, kanji and the 11,172 Hangul
syllables; a character it has no glyph for, such as Tibetan, is drawn as a
box), scaled with the picture: one font
pixel for every 256 picture pixels of its shorter side, up to four.

`Dataset.AnnotatePicture` draws the same text into a picture you already
have, such as one resized to a viewport, and says what it could not do in an
`AnnotationReport`: a picture less than 64 pixels on a side is not touched
(`TooSmall`), lines that do not fit are left out from the bottom of each
corner up (`Dropped`), and characters with no glyph are counted (`Missing`).
Give it the `RenderOptions` the picture was drawn with, so the window line
says which window; with nil it is left out.

## Limits and gotchas

- **8 bits out.** Rendering is for display. For measurements use the samples
  ([Pixel data](pixel-data.md#read-the-samples)).
- **Refused:** a Presentation LUT Shape other than IDENTITY, INVERSE or LIN
  OD, a photometric interpretation no edition of PS3.3 defines, an ICC
  profile of a kind not applied (see above) when `ColorSpace` is set, and
  any frame the library cannot decode (`ErrUndecodedSyntax`).
- **Without a window the range is the data's**, found across all frames. Two
  series rendered that way are not on the same scale; use `Window`,
  `StoredRange`, or `Range` with a range of your own.
- **Floating point pixels** (Float and Double Float Pixel Data, a
  Parametric Map's) are drawn. With no window their range is the one their
  Real World Value Mapping declares when every frame has the same single
  item, else their values'; NaN, infinities and the image's padding values
  count for no range and are drawn at `NotANumber` (black by default).
  `StoredRange` does not apply: floats have no stored range. Drawing one
  frame at a time (a server does), give `Range` the image's `ValueRange`.
- **A fractional window width** is allowed for `LINEAR_EXACT` and `SIGMOID`
  (PS3.3 C.11.2.1.3); `LINEAR` keeps its width of at least 1.
- **`ApplyWindowing`, `ApplyVOILUT` and `ApplyPresentationLUT` are
  deprecated.** Since 1.13 they draw through `RenderFrame` and give a
  grayscale image's levels as arrays; before, they read samples as unsigned,
  applied no rescale and ignored MONOCHROME1.
- **Burned-in text.** Overlay planes are drawn when asked (above); burned-in text
  is part of the pixels and is rendered.

What is applied and what is not is listed in
[CONFORMANCE.md §8.1](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#81-pixel-data).

## See also

- [Pixel data](pixel-data.md)
- [De-identification](deidentification.md): redacting burned-in text before sharing a picture
- [Examples: make a picture](../examples.md#make-a-picture)
- [dataset.RenderFrame](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.RenderFrame),
  [volume](https://pkg.go.dev/github.com/amrshadid/go-dicom/volume) on pkg.go.dev
