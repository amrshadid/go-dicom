# Pixel data

How go-dicom decodes, compresses and transcodes pixel data: which transfer
syntaxes it reads and writes, the calls that move between them, and the rules
that stop it losing detail you did not agree to lose. It is for anyone who
needs the samples of an image, or a file in another syntax.

## Overview

The transfer syntax of a file says how its Pixel Data is held. In the native
syntaxes it is the samples themselves. In the compressed ones it is
encapsulated: a sequence of fragments, each frame a codestream of its syntax,
with an optional offset table saying where each frame starts. Every codec in
the library is pure Go; there is no CGO and nothing to register.

```mermaid
flowchart TD
  P[Pixel Data] --> N{encapsulated?}
  N -->|no| S[samples as stored]
  N -->|yes| D{decoder for the syntax?}
  D -->|yes| F["frame header checked against Rows, Columns, Samples per Pixel"]
  F --> S2[decoded samples]
  D -->|no| E[ErrUndecodedSyntax]
```

Decoded samples come out one pixel after another, little endian, whatever the
planar configuration, with 4:2:2 chroma expanded and a JPEG 2000 color
transform undone.

## Transfer syntaxes

| Syntax | UID | Decoded | Encoded by | Lossy |
|---|---|---|---|---|
| Implicit VR Little Endian | `1.2.840.10008.1.2` | native | native | no |
| Explicit VR Little Endian | `1.2.840.10008.1.2.1` | native | native | no |
| Explicit VR Big Endian | `1.2.840.10008.1.2.2` | native | native | no |
| Deflated Explicit VR Little Endian | `1.2.840.10008.1.2.1.99` | native | native | no |
| RLE Lossless | `1.2.840.10008.1.2.5` | yes | `CompressRLELosslessInPlace` | no |
| JPEG Baseline | `1.2.840.10008.1.2.4.50` | yes | `CompressJPEGBaselineInPlace(quality)`, `CompressJPEGBaseline422InPlace(quality)` | yes |
| JPEG Extended | `1.2.840.10008.1.2.4.51` | yes | `CompressJPEGExtendedInPlace(quality)` | yes |
| JPEG Lossless, Process 14 | `1.2.840.10008.1.2.4.57` | yes | `CompressJPEGLosslessInPlace` | no |
| JPEG Lossless, Selection Value 1 | `1.2.840.10008.1.2.4.70` | yes | `CompressJPEGLosslessSV1InPlace` | no |
| JPEG-LS Lossless | `1.2.840.10008.1.2.4.80` | yes | `CompressJPEGLSLosslessInPlace` | no |
| JPEG-LS Near-Lossless | `1.2.840.10008.1.2.4.81` | yes | `CompressJPEGLSNearLosslessInPlace(near)` | above NEAR 0 |
| JPEG 2000 Lossless | `1.2.840.10008.1.2.4.90` | yes | `CompressJPEG2000LosslessInPlace` | no |
| JPEG 2000 | `1.2.840.10008.1.2.4.91` | yes | `CompressJPEG2000InPlace(rate)` | yes |
| JPEG 2000 Part 2 Lossless | `1.2.840.10008.1.2.4.92` | yes | `CompressJPEG2000Part2LosslessInPlace` | no |
| JPEG 2000 Part 2 | `1.2.840.10008.1.2.4.93` | yes | `CompressJPEG2000Part2InPlace(rate)` | yes |
| HTJ2K Lossless | `1.2.840.10008.1.2.4.201` | yes | `CompressHTJ2KLosslessInPlace` | no |
| HTJ2K Lossless RPCL | `1.2.840.10008.1.2.4.202` | yes | `CompressHTJ2KLosslessRPCLInPlace` | no |
| HTJ2K | `1.2.840.10008.1.2.4.203` | yes | `CompressHTJ2KInPlace(rate)` | yes |
| JPEG XL Lossless | `1.2.840.10008.1.2.4.110` | yes | `CompressJPEGXLLosslessInPlace` | no |
| JPEG XL JPEG Recompression | `1.2.840.10008.1.2.4.111` | yes | no | no |
| JPEG XL | `1.2.840.10008.1.2.4.112` | yes, most features | `CompressJPEGXLInPlace(distance)` | above distance 0.5 |
| Deflated Image Frame Compression | `1.2.840.10008.1.2.8.1` | yes | `CompressDeflatedImageFrameInPlace` | no |
| MPEG-2 | `1.2.840.10008.1.2.4.100`, `.100.1`, `.101`, `.101.1` | yes, to RGB | no | yes |
| MPEG-4 AVC/H.264 | `1.2.840.10008.1.2.4.102` to `.106.1` | yes, to RGB; every view of an MVC stream with `DecodeVideoLayers` | no | yes |
| HEVC/H.265 | `1.2.840.10008.1.2.4.107`, `.108` | yes, to RGB; the layers of MV-HEVC and SHVC with `DecodeVideoLayers` | no | yes |

The encoders are listed at run time by `dataset.PixelEncoders()`, and one is
found by `dataset.PixelEncoderFor(uid)`. Each encoder accepts only some
images: JPEG Baseline takes 8-bit unsigned grayscale and color; JPEG Extended
takes those and unsigned grayscale of up to 12 bits stored; JPEG-LS above NEAR
0 takes unsigned images only; JPEG XL Lossless takes gray or RGB at 8 or 16
bits allocated, and JPEG XL the same, unsigned only when the distance loses. An image an encoder does not take is refused with an error.

The details, decoder by decoder and feature by feature, are in
[CONFORMANCE.md §3.2](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#32-transfer-syntaxes-supported-for-files)
and [§8.1](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#81-pixel-data).

## Read the samples

`DecodedPixelData` returns all the frames as native bytes, decoding them when
the syntax is compressed. `DecodedPixelSize` says how many bytes that will be,
from the header alone, so you can refuse an image before decoding it:

```go
size, err := dataset.DecodedPixelSize(ds)
if err != nil {
	return err
}
if size > 512<<20 {
	return fmt.Errorf("image of %d bytes is larger than this program decodes", size)
}
pixels, err := ds.DecodedPixelData()
if err != nil {
	return err
}
fmt.Println(ds.TransferSyntaxUID(), len(pixels)) // 1.2.840.10008.1.2.4.91 524288 for JPEG2000.dcm
```

`RawPixelData` is the element as stored, which for a compressed image is
fragments, not pixels.

For numbers rather than bytes:

| Call | Shape | Notes |
|---|---|---|
| `PixelArrayInterpreted()` | `[frame][row][column]` | Signed when Pixel Representation says so, sign-extended from Bits Stored |
| `PixelArrayBySample()` | `[frame][row][column][sample]` | Color samples kept apart; `PixelDataShape()` gives the shape |
| `PixelArray()` | `[frame][row][column]` | The Go type follows Bits Allocated, so a signed image arrives unsigned; color samples are flattened into the columns |

Samples are in the color space the Photometric Interpretation names: a
`YBR_FULL` image gives YBR, not RGB, as pydicom does. `RenderFrame` converts
for display ([Rendering](rendering.md)).

## Read one frame at a time

For a large multi-frame image, read the header with `SkipBulkData`, and the
frames from the file one by one. `DecodeFrame` decodes a frame's codestream
with the data set describing it; Pixel Data itself need not be in the data
set:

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
ds := df.GetDataset() // the header; Pixel Data stays in the file
frames, err := df.FrameReader(df.ValueSource(f))
if err != nil {
	return err
}
for i := 0; i < frames.Frames(); i++ {
	codestream, err := frames.ReadFrame(i) // as stored: RLE here
	if err != nil {
		return err
	}
	samples, err := ds.DecodeFrame(codestream)
	if err != nil {
		return err
	}
	fmt.Printf("frame %d: %d bytes stored, %d decoded\n", i, len(codestream), len(samples))
}
```

```
frame 0: 664 bytes stored, 30000 decoded
frame 1: 664 bytes stored, 30000 decoded
```

`df.ValueSource(f)` is the file itself, or for a deflated file a reader that
inflates it. A native frame comes out little endian whatever the file's byte
order; `ReadFrameBytes` reads part of one. `DecodedFrameSize(ds)` is the size
of one decoded frame.

### Frames from your own index

An archive that keeps its own table of byte ranges can still decode and draw
every native frame from the stored bytes alone, with `LayoutOf` at ingest and
`NativeFrame` later. Three layouts need more than the bytes of a frame's range:
a big endian file, whose samples are reversed in units counted from the start
of the value (an 8-bit image in OW with an odd frame length shares a pair with
the next frame); a 1-bit image, whose frames are packed with no padding
(PS3.5 8.1.1) and may begin inside a byte; and a deflated file, whose
positions count the inflated data set. The layout says what to read and how to
turn it into what `FrameReader.ReadFrame` gives, which is built on the same
two functions:

```go
// At ingest, with the file at hand: keep each frame's layout in the index.
df, err := filereader.ReadDICOMFileWithOptions(filebase.NewFileReader(f),
	filereader.ReadOptions{SkipBulkData: true})
if err != nil {
	return err
}
layout, err := df.LayoutOf(0)
if err != nil {
	return err
}
fmt.Printf("read %d bytes at %d, reversed in %d-byte units\n",
	layout.Length, layout.Offset, layout.SwapWidth)

// Later, from the index: read those bytes and lay them out.
stored := make([]byte, layout.Length)
if _, err := f.ReadAt(stored, layout.Offset); err != nil {
	return err
}
frame, err := filereader.NativeFrame(stored, layout)
if err != nil {
	return err
}
fmt.Printf("frame 0: %d bytes, little endian, first sample %d\n",
	len(frame), uint16(frame[0])|uint16(frame[1])<<8)
```

```
read 8192 bytes at 1516, reversed in 2-byte units
frame 0: 8192 bytes, little endian, first sample 905
```

That is pydicom's `MR_small_bigendian.dcm`, whose first sample pydicom also
reads as 905. For a deflated file `layout.Inflated` is set and the offsets
count the inflated data set: read them from `df.ValueSource(f)`, or use
`df.FrameReader(df.ValueSource(f))`, which inflates the stream forward as the
frames are asked for in order and starts it again only for a frame behind the
last one read. An encapsulated frame has `layout.Encapsulated` set; its
fragments are where `FrameRanges` says, and `NativeFrame` passes its codestream
through.

### Frames and offset tables

`FrameRanges` says where each frame's fragments lie in the file. It finds them
from the Extended Offset Table (7FE0,0001), then the Basic Offset Table, then
the fragment count and the end-of-image markers. The `encaps` package does the
same for fragments in memory (`encaps.FrameRanges`, `encaps.Frames`).

An image this library codes again frame by frame (cleaned, redacted or
recoded by anonymize) is written with an empty Basic Offset Table, whether
the image is held in memory or streamed to the file: a frame's offset is not
known before it is coded, and the two paths give the same bytes. PS3.5 A.4
allows an empty table. Each frame is one fragment, so a reader that needs
random access finds the frames from the fragments, as `FrameRanges` does.

The frames of a video are one bitstream, not frames one after another, so
`FrameReader` and `FrameRanges` refuse them with an error that is both
`filereader.ErrVideoFrames` and `dataset.ErrUndecodedSyntax` to `errors.Is`.
Its decoded frames are read with `Dataset.OpenVideoFrames` instead, given
`DICOMFile.VideoStream`: a `FrameReader` that decodes the stream once for
frames read in order, with the data set that describes them.

## Decompress and compress in place

```go
if err := ds.CompressJPEGLSLosslessInPlace(); err != nil {
	return err
}
// ... and back to native
if err := ds.DecompressInPlace(); err != nil {
	return err
}
```

`DecompressInPlace` makes the data set describe what it now holds: the transfer
syntax becomes Explicit VR Little Endian, Planar Configuration 0,
`YBR_FULL_422` becomes `YBR_FULL`, `YBR_RCT` and `YBR_ICT` become `RGB`, and the
Extended Offset Table goes. Lossy Image Compression is kept: decoding does not
undo a loss. A data set already native is left alone, and on an error nothing
changes.

A `Compress…InPlace` method decodes first when the pixel data is compressed in
another syntax, and sets the attributes the new syntax needs. A lossy one sets
Lossy Image Compression to `01` and adds its ratio and method; it does not
change the SOP Instance UID, which is yours to do (the `compress` command does
it).

To choose the syntax at run time, take its encoder:

```go
enc, ok := dataset.PixelEncoderFor("1.2.840.10008.1.2.4.81") // JPEG-LS Near-Lossless
if !ok {
	return errors.New("no encoder")
}
params := dataset.EncoderParams{JPEGLSNear: 2}
fmt.Println(enc.Name, enc.Lossy, enc.Loses(params)) // JPEG-LS Near-Lossless true true
err := enc.EncodeInPlace(ds, params)
```

`EncoderParams` carries the one parameter a lossy coder takes: `JPEGQuality`
(1 to 100), `JPEGChroma422`, `JPEGLSNear`, `JPEG2000Rate`
(`compress.JPEG2000Rate{Ratio: 10}` or `{PSNR: 45}`, exactly one set), or
`JPEGXLDistance` (0 to 25).

## Transcode

`Transcode` returns a copy in another syntax and leaves the original alone. It
decodes, codes, or only changes the recorded syntax, as the pair needs:

```mermaid
flowchart TD
  T["Transcode(target, opts)"] --> C{target has a coder?}
  C -->|no| NE[ErrNoEncoder]
  C -->|yes| L{target lossy?}
  L -->|no| OK[decode if needed, code losslessly]
  L -->|yes| A{option allows the loss?}
  A -->|no| LN[ErrLossyNotAllowed]
  A -->|yes| P{pixels already lossy?}
  P -->|yes| LN
  P -->|no| OK2[code lossily, Lossy Image Compression 01]
```

```go
_, err := ds.Transcode("1.2.840.10008.1.2.4.50", dataset.TranscodeOptions{})
fmt.Println(errors.Is(err, dataset.ErrLossyNotAllowed)) // true: JPEG Baseline needs a quality

j2k, err := ds.Transcode("1.2.840.10008.1.2.4.90", dataset.TranscodeOptions{})
if err != nil {
	return err
}
lossy, err := ds.Transcode("1.2.840.10008.1.2.4.91", dataset.TranscodeOptions{
	JPEG2000Rate: compress.JPEG2000Rate{Ratio: 10},
})
if err != nil {
	return err
}
_, err = lossy.Transcode("1.2.840.10008.1.2.4.203", dataset.TranscodeOptions{
	JPEG2000Rate: compress.JPEG2000Rate{Ratio: 5},
})
fmt.Println(errors.Is(err, dataset.ErrLossyNotAllowed)) // true: never a second loss
_ = j2k
```

The rules:

- **No loss without consent.** `TranscodeOptions{}` allows none. Each lossy
  syntax is allowed by its own field: `JPEGQuality` for JPEG Baseline and
  Extended, `JPEGLSNear` above 0 for JPEG-LS Near-Lossless, `JPEG2000Rate` for
  lossy JPEG 2000 and HTJ2K, `JPEGXLDistance` of 0.5 or more for JPEG XL.
  JPEG-LS Near-Lossless and JPEG XL with no parameter are coded losslessly,
  which their syntaxes include.
- **Never a second loss.** Pixel data that has been lossily coded, as Lossy
  Image Compression `01` or a lossy source syntax says, is not coded lossily
  again. Decoding it, or coding it again losslessly, is allowed and keeps
  `01`; pixel data decoded from a lossy syntax gets `01` and the syntax's
  method (`ISO_10918_1` for JPEG Baseline) when the data set does not say so,
  as PS3.3 C.7.6.1.1.5 asks of every copy (`MarkLossyCompression`). A C-GET
  or C-MOVE that re-encodes for its destination goes through `Transcode`, so
  the instance it sends keeps the mark. Asking for the syntax it is already
  in changes nothing.
  `Transcode` and the `Compress…InPlace` methods always hold to this. A
  caller that means a second loss, such as one that blanks burned-in text
  and codes the image again in its own syntax, sets
  `EncoderParams.AllowFurtherLoss` and calls `PixelEncoder.EncodeInPlace`;
  the result lists both codings in Lossy Image Compression Ratio and Method.
- **No UID changes.** A lossy copy that is to be stored as an instance of its
  own needs a new SOP Instance UID from the caller (PS3.3 C.7.6.1.1.5).

The errors, through `errors.Is`: `ErrNoEncoder` (no coder for the target),
`ErrUndecodedSyntax` (the source cannot be decoded), `ErrLossyNotAllowed`.
`network.ErrLossyNotAllowed` is the same error, so a send refused for the same
reason matches either.

> [!CAUTION]
> The never-a-second-loss rule belongs to `Transcode` and to sending over the
> network. The `Compress…InPlace` methods, `PixelEncoder.EncodeInPlace` and the
> `compress` command code what they are asked to, even pixel data that was
> lossily coded before. Check Lossy Image Compression first if that matters.

## What is refused

- **A few video frames and streams** are read, stored, de-identified and
  sent as they are, but not decoded. MPEG-2, H.264 (every profile up to High
  4:4:4, and the Extended profile) and HEVC (version 1, the range and screen
  content extensions) are decoded whole; frames come out as RGB, as the data
  set says once decoded, or as luma for MONOCHROME2, and a frame deeper than
  8 bits is two bytes a sample. A frame predicted from one the stream does
  not hold (a stream that starts at a picture that is not a random access
  point) is refused with an error that is `ErrUndecodedSyntax` and
  `video.ErrInterFrame`, a `*video.InterFrameError` naming the nearest frames
  that decode, and the frames after it still read; it is never decoded
  wrongly. A stream that uses one of the few codings the decoders do not
  decode (an HEVC bit depth above 16, separate color planes in HEVC, a base
  layer outside the stream, and the cases CONFORMANCE.md §8.6 lists) is
  refused with `ErrUndecodedSyntax` and `compress.ErrVideoNotDecoded`; a
  decoder registered with `compress.RegisterVideoDecoder` takes the place of
  this module's. Redacting a video's pixels is refused for every coding.
- **Some JPEG XL images** are not decoded: an XYB image whose ICC profile
  has no table into it (lookup tables of the device to the PCS only, which
  no color management system converts into). A frame of floating point
  samples is refused too, as Pixel Data holds integers (PS3.5 8.1.1);
  `compress/jpegxl.DecodeFloat` decodes it. The error is
  `ErrUndecodedSyntax` and names the feature. An animated JPEG XL frame
  decodes to its first frame shown.
- **JPEG 2000 features outside the decoder's set** (Part 2 extensions other
  than the multiple component transformations, deeper than 16 bits, subsampled
  components in a DICOM frame, and others) are refused by name rather than
  guessed at
  ([CONFORMANCE.md §8.1](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#81-pixel-data)).
- **A frame that does not match its data set** (other columns, rows or
  components, or samples wider than Bits Allocated) is refused before it is
  decoded, so a small codestream cannot make the decoder allocate a large
  image.
- **A single frame of a JPEG 2000 Part 2 image held as one codestream** cannot
  be decoded alone; the whole image can.

A file that cannot be decoded still reads, writes and travels: only its pixels
cannot be had.

## On the command line

```console
$ go-dicom compress -syntax jpeg-ls ct.dcm ct-jls.dcm
Wrote ct-jls.dcm: JPEG-LS Lossless (1.2.840.10008.1.2.4.80)
$ go-dicom compress -syntax htj2k ct.dcm ct-htj2k.dcm
Wrote ct-htj2k.dcm: HTJ2K Lossless (1.2.840.10008.1.2.4.201)
$ go-dicom compress -syntax jpeg ct.dcm ct-jpeg.dcm
Error: compress: JPEG Baseline is lossy; give -quality from 1 to 100 to accept that
$ go-dicom compress -syntax jpeg2000-lossy -ratio 10 ct.dcm ct-j2kl.dcm
Wrote ct-j2kl.dcm: JPEG 2000 (1.2.840.10008.1.2.4.91)
  lossy: Lossy Image Compression is 01, and the instance has a new SOP Instance UID, 2.25.271662734467119809120465317127288282391
$ go-dicom decompress ct-jls.dcm ct-back.dcm
Wrote ct-back.dcm: Explicit VR Little Endian (1.2.840.10008.1.2.1)
$ go-dicom diff ct.dcm ct-back.dcm --ignore-meta --ignore SpecificCharacterSet
$ echo $?
0
```

The `-syntax` names:

| Name (aliases) | Syntax | Parameter |
|---|---|---|
| `rle` | RLE Lossless | |
| `jpeg-ls` (`jpegls`, `jls`) | JPEG-LS Lossless | |
| `jpeg-ls-near` (`jls-near`) | JPEG-LS Near-Lossless | `-near` |
| `jpeg2000` (`j2k`) | JPEG 2000 Lossless | |
| `jpeg2000-lossy` (`j2k-lossy`) | JPEG 2000 | `-ratio` or `-psnr` |
| `jpeg2000-part2` (`j2k-part2`) | JPEG 2000 Part 2 Lossless | |
| `jpeg2000-part2-lossy` (`j2k-part2-lossy`) | JPEG 2000 Part 2 | `-ratio` or `-psnr` |
| `htj2k` | HTJ2K Lossless | |
| `htj2k-rpcl` | HTJ2K Lossless RPCL | |
| `htj2k-lossy` | HTJ2K | `-ratio` or `-psnr` |
| `jpeg-lossless` | JPEG Lossless, Process 14 | |
| `jpeg-lossless-sv1` | JPEG Lossless, Selection Value 1 | |
| `deflated-frame` (`deflated-image-frame`) | Deflated Image Frame Compression | |
| `jpeg-xl` (`jpegxl`, `jxl`) | JPEG XL Lossless | |
| `jpeg-xl-lossy` (`jpegxl-lossy`, `jxl-lossy`) | JPEG XL | `-distance` |
| `jpeg` (`jpeg-baseline`) | JPEG Baseline | `-quality`, `-chroma 422` |
| `jpeg-extended` (`jpeg-12bit`) | JPEG Extended | `-quality` |

A UID works as well as a name. A lossy syntax is used only when its parameter
is given, and the command then gives the instance a new SOP Instance UID.
`decompress` writes Explicit VR Little Endian and keeps the UID and any record
of an earlier loss. Both take `-in-place`, which writes a new file and renames
it over the input.

## Limits and gotchas

- **`compress.MaxDecompressedSize`** (256 MiB) bounds what stored pixel data
  may decode to, and a small input may not claim more than a 1000:1 expansion
  (`compress.MaxInflateRatio`, with an 8 MiB floor). Check `DecodedPixelSize`
  yourself for a tighter bound.
- **`PixelArray`'s Go type follows Bits Allocated**, not Pixel Representation.
  Use `PixelArrayInterpreted` for signed images.
- **A transcoded lossy copy keeps its UID.** Give it a new one before storing
  it as its own instance.
- **Planar Configuration, Photometric Interpretation and the offset tables
  change** with decompression and compression; the data set is updated to
  match, so write the data set the call left, not a copy taken before.
- **Deflated Image Frame Compression is not the Deflated transfer syntax.** The
  first compresses each frame; the second the whole data set
  ([Reading and writing](reading-and-writing.md#deflated-files)).

## See also

- [Rendering](rendering.md): frames as images
- [Reading and writing](reading-and-writing.md): reading without the pixels, writing the result
- [Examples: compress and decompress](../examples.md#compress-and-decompress)
- [dataset](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataset#Dataset.Transcode),
  [compress](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress),
  [encaps](https://pkg.go.dev/github.com/amrshadid/go-dicom/encaps) on pkg.go.dev
- [CONFORMANCE.md §3.2 and §8.1](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#32-transfer-syntaxes-supported-for-files)
