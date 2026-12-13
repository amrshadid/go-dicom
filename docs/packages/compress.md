# compress

The pixel codecs and the encapsulation format. Every compressed transfer syntax
is decoded here in pure Go, with no CGO: RLE, JPEG
Baseline and Extended, JPEG Lossless, JPEG-LS, JPEG 2000 and HTJ2K, JPEG XL,
Deflated Image Frame Compression, and MPEG-2, H.264 and HEVC video, every
view and layer of a multilayer stream included. Seventeen syntaxes are also
encoded.

`import "github.com/amrshadid/go-dicom/compress"` · [pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress)

## When to use it

Most programs do not call it: `dataset.Dataset` decodes and encodes through it
(`PixelArrayInterpreted`, `RenderFrame`, `DecompressInPlace`,
`CompressJPEG2000LosslessInPlace`, `Transcode`), as do the network and
DICOMweb transcoders. Call it directly to:

- code or decode one frame you already hold as bytes (`EncodeJPEGLS`,
  `EncodeJPEG2000Lossless`, `NewJPEGLSDecompressor().DecompressFrame`, …);
- read a codestream's size from its header before decoding it
  (`FrameHeaderReader`);
- build or take apart encapsulated Pixel Data (`EncapsulateFrames`,
  `ParseFragments`);
- substitute your own decoder for one of the bundled ones
  (`ExternalDecoderRegistry`).

The JPEG 2000 and JPEG XL codecs themselves are
[compress/jpeg2000](compress-jpeg2000.md) and [compress/jpegxl](compress-jpegxl.md).
Splitting encapsulated data into frames is also in [encaps](encaps.md).

```mermaid
flowchart TB
    DS["dataset.Dataset (pixel path)"] --> PICK{"transfer syntax"}
    PICK --> RLE["RLEDecompressor"]
    PICK --> JPG["JPEGDecompressor (Baseline, Extended)"]
    PICK --> REG["ExternalDecoderRegistry"]
    REG --> JLS["JPEGLSDecompressor"]
    REG --> JLL["JPEGLosslessDecompressor"]
    REG --> J2K["JPEG2000Decompressor (compress/jpeg2000)"]
    REG --> JXL["JPEGXLDecompressor (compress/jpegxl)"]
    PICK --> DEF["InflateFrame"]
    ENC["Encode* functions: JPEG-LS, JPEG 2000, HTJ2K, JPEG Lossless, Baseline, Extended, JPEG XL, RLE, DeflateFrame"] --> EF["EncapsulateFrames"]
```

## Key types and functions

| Name | What it is for |
|---|---|
| **Decoding** | |
| [`Decompressor`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#Decompressor), [`FrameDecompressor`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#FrameDecompressor) | A decoder; `DecompressFrame` writes samples at the width Bits Allocated says. |
| [`FrameHeaderReader`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#FrameHeaderReader), [`FrameHeader`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#FrameHeader) | A frame's columns, rows, components and precision, read without decoding. |
| [`DescribeFrame`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#DescribeFrame), [`FrameDescription`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#FrameDescription) | What a bare JPEG, JPEG-LS, JPEG 2000, HTJ2K or JPEG XL frame says of itself: its size, the transfer syntax it is in, and the Photometric Interpretation a data set holding it gives (PS3.5 8.2). |
| [`NewJPEGLSDecompressor`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#NewJPEGLSDecompressor), [`NewJPEGLosslessDecompressor`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#NewJPEGLosslessDecompressor), [`NewJPEG2000Decompressor`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#NewJPEG2000Decompressor), [`NewJPEGXLDecompressor`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#NewJPEGXLDecompressor), [`NewJPEGDecompressor`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#NewJPEGDecompressor), [`NewRLEDecompressor`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#NewRLEDecompressor) | The bundled decoders. |
| [`InflateFrame`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#InflateFrame) | Decode a Deflated Image Frame Compression frame, held to its size. |
| [`ContextFrameDecompressor`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#ContextFrameDecompressor), [`ContextDecompressor`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#ContextDecompressor) | A decode a context can stop. Every bundled decoder is one and looks at the context at its own grain: a line of JPEG-LS and JPEG Lossless, 64 blocks of 12-bit JPEG, a packet, a code-block and 64 lines of the wavelet transform of JPEG 2000 and HTJ2K, a group of JPEG XL, 64 KiB of deflate (`InflateFrameContext`), a segment and a megabyte of RLE. An 8-bit JPEG frame is decoded by `image/jpeg`, looked at before and after. |
| [`VideoDecoder`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#VideoDecoder), [`RegisterVideoDecoder`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#RegisterVideoDecoder), [`VideoDecoderFor`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#VideoDecoderFor) | A video's decoder: its whole stream in, its frames out through a callback under a context, RGB or luma. MPEG-2 (PS3.5 8.2.5, 8.2.6), H.264 (8.2.7 to 8.2.9, and every profile up to High 4:4:4 and the Extended profile, at 8 to 14 bits) and HEVC (8.2.10, 8.2.11, and the range and screen content extensions, up to 16 bits) are decoded here, a frame deeper than 8 bits two bytes a sample; a frame predicted from one the stream does not hold is left undecoded with `VideoFrame.Err`, a `*video.InterFrameError`, and a stream that uses a coding the decoders do not decode with `ErrVideoNotDecoded`. Register one of your own (a cgo binding, an ffmpeg process) in its place, and `DecodedPixelData`, rendering, DICOMweb and `convert --frame` use it. |
| [`VideoLayers`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#VideoLayers), [`DecodeVideoLayers`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#DecodeVideoLayers), [`VideoLayer`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#VideoLayer), [`VideoLayerPicture`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#VideoLayerPicture) | The layers of a multilayer video, base first, and their pictures: the views of H.264 MVC and of MV-HEVC, alpha and depth layers, and the layers of SHVC. A decoder of your own decodes them by implementing `VideoLayerDecoder`. |
| [`GetExternalRegistry`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#GetExternalRegistry), [`ExternalDecoderRegistry`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#ExternalDecoderRegistry) | Replace the JPEG-LS, lossless JPEG, JPEG 2000 or JPEG XL decoder with your own. |
| **Encoding** | |
| [`EncodeJPEGLS`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#EncodeJPEGLS), [`EncodeJPEGLSNearLossless`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#EncodeJPEGLSNearLossless) | JPEG-LS, lossless or within NEAR. |
| [`EncodeJPEG2000Lossless`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#EncodeJPEG2000Lossless), [`EncodeJPEG2000`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#EncodeJPEG2000), [`JPEG2000Rate`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#JPEG2000Rate) | JPEG 2000, lossless or to a ratio or PSNR; `EncodeHTJ2K…` and `EncodeJPEG2000Part2…` likewise. |
| [`EncodeJPEGLossless`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#EncodeJPEGLossless), [`EncodeJPEGBaseline`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#EncodeJPEGBaseline), [`EncodeJPEGExtended`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#EncodeJPEGExtended) | The JPEG processes. |
| [`EncodeJPEGXL`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#EncodeJPEGXL), [`EncodeJPEGXLContext`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#EncodeJPEGXLContext) | JPEG XL (.112) at a distance: each residual quantized, lossless at distance 0; unsigned only when it loses. |
| [`EncodeJPEGXLLossless`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#EncodeJPEGXLLossless), [`DeflateFrame`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#DeflateFrame), [`NewRLECompressor`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#NewRLECompressor) | JPEG XL Lossless, Deflated frames, RLE. |
| [`EncodeJPEGLSContext`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#EncodeJPEGLSContext), [`EncodeJPEG2000LosslessContext`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#EncodeJPEG2000LosslessContext), [`DeflateFrameContext`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#DeflateFrameContext), and the other `…Context` coders | Each coder under a context: once it is done the coder returns its error and no codestream, looking at it at the grain its decoder does (a row of blocks for JPEG Baseline and Extended, every trial coding of a lossy JPEG 2000). |
| **Encapsulation and syntaxes** | |
| [`EncapsulateFrames`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#EncapsulateFrames), [`EncapsulateExtended`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#EncapsulateExtended) | Frames to an encapsulated Pixel Data value, with a Basic or Extended Offset Table. |
| [`FrameEncapsulator`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#FrameEncapsulator), [`NewFrameEncapsulator`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#NewFrameEncapsulator) | The same value written a frame at a time as each is coded, so a coder holds one coded frame and the value, not every frame and then a copy. `EncapsulateFrames` is one given every frame at once. |
| [`NewFrameEncapsulatorTo`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#NewFrameEncapsulatorTo) | An encapsulator that writes each frame's items to an `io.Writer` as it is added, after an empty Basic Offset Table, and holds nothing: what an image coded as it is written to a file goes through. `Close` says whether every frame came. |
| [`ParseFragments`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#ParseFragments), [`ParseBasicOffsets`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#ParseBasicOffsets), [`EncapsulatedData`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#EncapsulatedData) | Take an encapsulated value apart. |
| [`IsEncapsulated`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#IsEncapsulated), [`IsCompressed`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#IsCompressed) | Questions about a transfer syntax UID. |
| [`ErrFrameMismatch`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#ErrFrameMismatch), [`ErrJPEGXLNotDecoded`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#ErrJPEGXLNotDecoded), [`MaxDecompressedSize`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress#MaxDecompressedSize) | Refusals and the bound on decoded size. |

## Example

```go
// Code one frame of native pixel data as lossless JPEG-LS and decode it back.
package main

import (
	"bytes"
	"fmt"
	"log"
	"os"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
)

func main() {
	f, err := os.Open(os.Args[1]) // a native (uncompressed) 16-bit grayscale image
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(f))
	if err != nil {
		log.Fatal(err)
	}
	ds := df.GetDataset()
	info, err := ds.GetPixelDataInfo()
	if err != nil {
		log.Fatal(err)
	}
	frame, err := ds.DecodedPixelData() // native samples, little endian
	if err != nil {
		log.Fatal(err)
	}

	coded, err := compress.EncodeJPEGLS(frame, info.Columns, info.Rows, info.SamplesPerPixel, info.BitsStored)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%d bytes -> %d bytes\n", len(frame), len(coded))

	dec := compress.NewJPEGLSDecompressor()
	header, err := dec.FrameHeader(coded) // the size, without decoding
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("header:", header.Columns, "x", header.Rows, header.Precision, "bits")

	back, err := dec.DecompressFrame(coded, info.BitsAllocated, info.BitsStored, info.PixelRepresentation)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("same samples:", bytes.Equal(back, frame))
	fmt.Println("1.2.840.10008.1.2.4.80 encapsulated:", compress.IsEncapsulated("1.2.840.10008.1.2.4.80"))
}
```

On `CT_small.dcm` it prints `32768 bytes -> 14145 bytes`,
`header: 128 x 128 16 bits` and `same samples: true`.

## Notes

- Samples go in and come out the way native Pixel Data holds them: interleaved
  by pixel, little endian, one byte a sample at 8 bits and two above.
- A decoder checks a frame's header against the data set's Rows, Columns and
  Samples per Pixel before decoding, and the decoded size is bounded by
  `MaxDecompressedSize` (256 MiB) and `MaxInflateRatio`. A frame that would
  need a feature a decoder does not have is refused by name, not decoded
  approximately.
- No encoder chooses a quality or a NEAR for you. The lossy encoders take the
  loss as an argument, and a request to encode to a syntax with no encoder
  fails rather than writing bytes described as that syntax.
- Decoders hold no state between calls; a registry is guarded by a lock.
- What each decoder covers, and how it is checked against other
  implementations, is in [CONFORMANCE.md §8.1](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#81-pixel-data);
  the syntaxes read and written in [§3.2](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#32-transfer-syntaxes-supported-for-files).

> [!WARNING]
> The lossy encoders (`EncodeJPEGBaseline`, `EncodeJPEGExtended`,
> `EncodeJPEG2000`, `EncodeHTJ2K`, `EncodeJPEGLSNearLossless` with NEAR above
> 0) lose detail for good. A data set coded so must say so in Lossy Image
> Compression (0028,2110); the `dataset` methods do that, the bare functions do
> not.

> [!NOTE]
> The package documentation's usage sections predate several API changes (for
> example `EncapsulateBuffer` takes `[]io.ReadSeeker`, and `GenerateFragments`
> sends `[]byte`). `JPEGLSDecoderSkeleton`, `JPEGLosslessDecoderSkeleton` and
> `JPEG2000DecoderSkeleton` are empty placeholders.

## See also

[compress/jpeg2000](compress-jpeg2000.md) · [compress/jpegxl](compress-jpegxl.md) ·
[encaps](encaps.md) · [dataset](dataset.md) · [Pixel data](../guides/pixel-data.md)
