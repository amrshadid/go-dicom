# convert

Writes a DICOM file in another format: DICOM JSON, DICOM XML, a flat JSON or
CSV listing of its elements, a NIfTI-1 volume, a PNG or JPEG picture, or the
video stream of an MPEG-2, H.264 or HEVC file as MP4 or a bare stream.

## When to use it

Use `convert` to hand a file's contents to a tool that does not read DICOM:
a picture for a report or a web page, a listing for a spreadsheet, NIfTI for
analysis software, or DICOM JSON and XML for a DICOMweb client or a script.

DICOM JSON (`--format dicom-json`) and DICOM XML (`--format dicom-xml`) hold
the whole data set and can be read back into a file with
[create](create.md). The `json` and `csv` formats are flat listings for
reading; they leave out sequences and binary values and cannot be read back.

A picture holds pixels only, but text burned into the image is still in it.
To hand a picture on, use [share](share.md), which refuses an image that may
hold burned-in text unless told where it is.

The closest dcmtk tools are `dcm2json`, `dcm2xml --native-format` and
`dcm2pnm` / `dcmj2pnm`.

## Examples

### A picture, with a window

```bash
go-dicom convert ct.dcm ct.png --format png --window 40,400
```

```
Wrote ct.png
```

`--window` takes center and width in the image's output units (Hounsfield
units for CT). Without it the file's own window is used, or the full range of
the data when there is none. The picture is what a viewer shows: lookup
tables or rescale and window applied, MONOCHROME1 inverted, color converted
to RGB, at 8 bits. A Parametric Map or any image of Float or Double Float
Pixel Data is drawn too: without a window over the range its Real World
Value Mapping declares, or else over its values, with NaN, infinities and
padding values black.

### One of the file's own windows

```bash
go-dicom convert ramp.dcm low.png --voi window:2
go-dicom convert ramp.dcm x.png --voi 9
```

```
Wrote low.png
Error: convert: --voi is "9" and the image has 3: 1 (window:1) 2048,4096 FULL; 2 (window:2) 1000.5,500 LOW; 3 (window:3) 3000,1201.25 HIGH
```

An image may hold several windows and several VOI LUT Sequence items, as
alternative views for the user to choose among (PS3.3 C.11.2). `--voi` picks
one: `window:N` or `table:N`, or a bare `N` for the Nth of all of them,
tables first, counted from 1. `window:N` is the file's own Nth window; a
window whose values are not numbers, or whose width is below 1, is not
offered. A choice the file does not have is refused with the list of those
it has and their explanations. Without `--voi` the first
table is used, else the first window, as before. `--window` and `--voi`
cannot be given together.

### Every frame, or a JPEG

```bash
go-dicom convert cine.dcm frames.png --format png --frame all
go-dicom convert rgb.dcm rgb.jpg --format jpeg --quality 85
```

```
Wrote frames-0001.png
Wrote frames-0002.png
Wrote rgb.jpg
```

`--frame` counts from 1. With `all`, each frame goes beside the output name
as `name-0001.png`, `name-0002.png` and so on. `--quality` applies to JPEG
(default 90); PNG is lossless.

### Overlays drawn over the picture

```bash
go-dicom convert mr.dcm mr.png --overlays all
go-dicom convert mr.dcm mr.png --overlays 6000,6002
```

```
Wrote mr.png
Wrote mr.png
```

`--overlays` draws the file's overlay planes (PS3.3 C.9), such as the
annotations or regions of interest a modality marked, in white over the
picture: `all`, `none` (the default), or groups listed in hexadecimal. The
retired form held in the pixel data's unused high bits is drawn as well. A
multi-frame overlay is drawn on the frames it belongs to (C.9.3.1.1). A
group the file does not have is refused. The overlay pixels are the ones
DCMTK's `dcm2img +O 0 +Omr` draws.

### Patient and technique text in the corners

```bash
go-dicom convert mr.dcm mr.png --annotate patient,technique
```

```
Wrote mr.png
```

`--annotate` burns text into the picture, as DICOMweb's `annotation`
parameter does (PS3.18 8.3.5.1.1): `patient` puts the patient's name, ID,
birth date and sex top left; `technique` puts the modality, study date and
series and instance number top right, the frame and the window drawn
through bottom left, and slice thickness and location (and kVp and mAs for
CR, DX and CT) bottom right. The text is white with a black shadow, in a
public-domain fixed font that grows with the picture. A picture less than
64 pixels on a side is left as it is; lines that do not fit are left out
from the bottom of each corner up. The picture then carries the patient's
identity, so `share` has no such option.

### Through a presentation state

```bash
go-dicom convert ct.dcm ct.png --pstate ps.dcm --viewport 512,512
```

```
Wrote ct.png
```

`--pstate` shows the image as the presentation state says (PS3.3 A.33):
its lookup tables, mask subtraction, shutters, activated overlays,
displayed area, rotation and flip, and graphic and text annotations.
`--viewport` is the box the displayed area is shown in: SCALE TO FIT makes
it as large as fits, MAGNIFY and TRUE SIZE are cut to it about the center.
`--pixel-pitch` is the size of a screen pixel in millimeters, which TRUE
SIZE needs; without it TRUE SIZE is shown as SCALE TO FIT, with a warning.
`--frame` chooses among the frames the state is for. `--window`, `--voi`,
`--overlays` and `--annotate` do not go with it, since the state says what
those say. A Blending state, which needs two series registered, is refused.

### DICOM JSON, to read back later

```bash
go-dicom convert ct.dcm ct.json --format dicom-json
go-dicom convert j2k.dcm j2k.json --format dicom-json
```

```
Wrote ct.json: DICOM JSON, 258 top-level elements
Wrote j2k.json: DICOM JSON, 151 top-level elements
  its Pixel Data is compressed, in 1.2.840.10008.1.2.4.91; create it back with -syntax 1.2.840.10008.1.2.4.91
```

This is the PS3.18 Annex F model DICOMweb serves, binary values as
`InlineBinary`. JSON carries no transfer syntax, so for compressed pixel data
the command prints the `-syntax` that `create` needs to rebuild the file.
Text is written as UTF-8, and Specific Character Set says what the file
declared, as PS3.18 F.2 has it: the character set of the source.

### DICOM XML

```bash
go-dicom convert ct.dcm ct.xml --format dicom-xml
```

```
Wrote ct.xml: Native DICOM Model XML, 258 top-level elements
```

The Native DICOM Model of PS3.19 Annex A, as `dcm2xml --native-format`
writes it.

### A listing, or NIfTI

```bash
go-dicom convert ct.dcm ct.csv --format csv
go-dicom convert rtdose.dcm dose.nii --format nifti
```

```
Tag,Name,VR,Length,Value
"0002,0001",File Meta Information Version,OB,2,<2 bytes>
"0002,0002",Media Storage SOP Class UID,UI,26,1.2.840.10008.5.1.4.1.1.2
…
```

NIfTI output is a single-file NIfTI-1 image of the decoded pixels, every
frame, placed in the patient as dcm2niix places it: the image's position and
orientation, each frame's functional groups, or an RT Dose's Grid Frame
Offset Vector, turned from DICOM's LPS into NIfTI's RAS. Rescale Slope and
Intercept go in `scl_slope` and `scl_inter` (an RT Dose's Dose Grid Scaling,
so its values are doses); frames with different rescales are written as
float32 with it applied. An image with no place in the patient is written
with sform and qform codes 0. Frames at unequal distances, an image that
maps its values through a Modality LUT Sequence, and more than 32767 voxels
along an axis are refused with the reason.

### A video, as MP4 or a bare stream

```bash
go-dicom convert endoscopy.dcm endoscopy.mp4
go-dicom convert endoscopy.dcm endoscopy.265 --format h265
```

```
Wrote endoscopy.mp4
```

The video stream (PS3.5 8.2.5 to 8.2.11) is written without being decoded.
`mp4` is an MP4 file: one held as MP4 is written as it is, and H.264 or HEVC
held in a transport stream or bare is put into a fragmented MP4 with every
NAL unit unchanged. `h264` and `h265` write the Annex B stream, and `mpg`
the MPEG-2 stream as it is held. MPEG-2 has no MP4 form here, and a format
for another codec than the file's is refused. The stream is read where it
lies in the file, so a long video is not held in memory. The extensions
`.mp4`, `.mpg`, `.264` and `.265` choose the format by themselves.

### A frame of a video, as a picture

```bash
go-dicom convert endoscopy.dcm frame.png --frame 120
```

A frame of an MPEG-2, H.264 or HEVC video is decoded and written as `png`
or `jpeg` like a frame of any image: the stream is decoded from its start up
to the frame, and its samples, YBR_PARTIAL_420, are converted to RGB. A frame
predicted from one the stream does not hold (a stream that starts at a
picture that is not a random access point) is refused, and the message names
the nearest frames that decode.

### A smaller listing

```bash
go-dicom convert ct.dcm ct.json.gz --compress
go-dicom convert rtdose.dcm dose.nii.gz
```

```
…
Applying gzip compression...
Compression ratio: 16.0% (23986 -> 3838 bytes)
Writing output: ct.json.gz
Output size: 3838 bytes
Conversion completed successfully (compressed)!
```

`--compress` applies to `json`, `csv` and `nifti`. The output is gzip
(RFC 1952), so a `.nii.gz` opens in NIfTI tools. A name ending in `.gz` is
written gzipped without `--compress`.

## Notes

> [!IMPORTANT]
> Without `--format`, the output's extension chooses the format: `.json`,
> `.csv`, `.nii` (or `.nii.gz`), `.png`, `.jpg` or `.jpeg`, and `.xml` for
> `dicom-xml`. Any other name is written as `json`. DICOM JSON has no
> extension of its own, so it always needs `--format dicom-json`; an explicit
> `--format` is always taken as given.

- `--icc srgb` (or `adobergb`, `rommrgb`, `displayp3`) converts the picture
  through the image's ICC profile and embeds the target profile. Without it,
  an image's own ICC profile is embedded as it is and the samples are not
  converted. Profiles of colorants and tone curves and profiles of lookup
  tables, floating point ones included, are applied.
- A file with no image (a structured report, say) cannot be written as PNG,
  JPEG or NIfTI: `Error: convert: the instance has no image to convert`.
  NIfTI also refuses color images at more than 8 bits per sample.
- `--compress` is refused for `dicom-json`, `dicom-xml`, `png` and `jpeg`.
- The output is written to a temporary file beside it and renamed into place
  once complete, in every format: a failed or interrupted write leaves the file that was there and no temporary file. A file written over
  keeps its permission.
- The input is never changed. Exit status is 0 on success and 1 on any error.

## See also

- [create](create.md), [share](share.md), [show](show.md)
- [Rendering](../guides/rendering.md)
- [Pixel data](../guides/pixel-data.md)
- [DICOMweb client](../guides/dicomweb-client.md)
- [Examples](../examples.md)
