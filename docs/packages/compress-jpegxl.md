# compress/jpegxl

A pure Go JPEG XL decoder and Modular encoder, for DICOM's JPEG XL transfer
syntaxes (1.2.840.10008.1.2.4.110, .111 and .112): Modular and VarDCT frames,
layers and animations, every color encoding, floating point samples,
recompressed JPEG files, bare codestreams and containers.

`import "github.com/amrshadid/go-dicom/compress/jpegxl"` · [pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress/jpegxl)

## When to use it

For a JPEG XL codestream you hold yourself, to read its header, decode it to
integer or floating point planes, or code gray or RGB samples losslessly or
with a bounded loss.

For DICOM pixel data, use [dataset](dataset.md) (`PixelArrayInterpreted`,
`CompressJPEGXLLosslessInPlace`, `CompressJPEGXLInPlace`) or
`compress.EncodeJPEGXLLossless` and `compress.EncodeJPEGXL`, which take native
Pixel Data bytes.

## Key types and functions

| Name | What it is for |
|---|---|
| [`DecodeConfig`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress/jpegxl#DecodeConfig), [`Config`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress/jpegxl#Config) | The headers alone: size, bit depth, channels, XYB, alpha, and `Features`. |
| [`Features`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress/jpegxl#Features) | What the codestream uses: frames and animation, layers, patches, splines, noise, lossy frames, an ICC profile, the transfer function, float extra channels. |
| [`Decode`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress/jpegxl#Decode), [`DecodeContext`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress/jpegxl#DecodeContext) | Decode the first frame shown to an `Image`, as djxl does; under a context, looked at before each frame, group and inverse transform. |
| [`DecodeWith`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress/jpegxl#DecodeWith), [`DecodeOptions`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress/jpegxl#DecodeOptions) | Another frame of an animation (`Frame`, counted from 0). |
| [`DecodeFloat`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress/jpegxl#DecodeFloat), [`DecodeFloatWith`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress/jpegxl#DecodeFloatWith), [`FloatImage`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress/jpegxl#FloatImage) | Floating point planes: of an image coded as floats, bit for bit as djxl's, or of any other. |
| [`ErrFloatSamples`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress/jpegxl#ErrFloatSamples) | What `Decode` returns for an image coded as floats, which `DecodeFloat` decodes. |
| [`Image`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress/jpegxl#Image) | Color planes then extra channels, `int32` samples; `Lossless` says whether they are exact. |
| [`EncodeLossless`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress/jpegxl#EncodeLossless), [`EncodeLosslessContext`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress/jpegxl#EncodeLosslessContext) | A bare Modular codestream, gray or RGB, 1 to 16 bits, that decodes exactly. |
| [`EncodeLossy`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress/jpegxl#EncodeLossy), [`EncodeLossyContext`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress/jpegxl#EncodeLossyContext), [`LossyOptions`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress/jpegxl#LossyOptions), [`MaxDistance`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress/jpegxl#MaxDistance) | The same codestream with each residual quantized: a gray sample within half a step of its value, a color one within two steps. |
| [`IsJPEGXL`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress/jpegxl#IsJPEGXL) | Whether bytes start as a codestream or a container. |
| [`UnsupportedError`](https://pkg.go.dev/github.com/amrshadid/go-dicom/compress/jpegxl#UnsupportedError) | A feature that is not decoded, refused by name. |

## Example

```go
// Code a small RGB image as lossless JPEG XL and decode it back.
package main

import (
	"bytes"
	"fmt"
	"log"

	"github.com/amrshadid/go-dicom/compress/jpegxl"
)

func main() {
	const w, h, channels = 32, 16, 3
	samples := make([]uint16, w*h*channels) // interleaved R, G, B
	for i := range samples {
		samples[i] = uint16(i % 256)
	}

	var buf bytes.Buffer
	if err := jpegxl.EncodeLossless(&buf, w, h, channels, 8, samples); err != nil {
		log.Fatal(err)
	}

	cfg, err := jpegxl.DecodeConfig(buf.Bytes())
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(cfg.Width, "x", cfg.Height, cfg.ColorChannels, "channels at", cfg.BitDepth, "bits")

	img, err := jpegxl.Decode(buf.Bytes())
	if err != nil {
		log.Fatal(err)
	}
	same := true
	for i, s := range samples {
		if img.Planes[i%channels][i/channels] != int32(s) {
			same = false
		}
	}
	fmt.Println("lossless:", img.Lossless, "same samples:", same)
}
```

It prints `32 x 16 3 channels at 8 bits` and `lossless: true same samples: true`.

## Notes

- Lossless frames are checked sample for sample against libjxl's `djxl`; lossy
  output is within one level at 8 bits and four at 16 of `djxl`'s.
- Every size and count in a stream is bounded before anything is allocated
  (2^26 pixels, 2^27 samples across channels); reading past the end is an
  error.
- `EncodeLossless` and `EncodeLossy` take unsigned samples. Signed DICOM
  samples are coded as their bit pattern, with Pixel Representation saying so,
  and only losslessly: an error on the bit pattern would wrap the top of the
  range to the bottom.
- `LossyOptions.Distance` is named after cjxl's option but is not its
  perceptual distance, nor on its scale. It sets a quantization step, 3 at
  distance 1 for 8 bits and scaled with the bit depth. On test images,
  distance 4 here is about cjxl's `-m 1 -d 1` in PSNR and size; at equal PSNR
  the codestreams are 1.02 to 1.3 times cjxl's. The coder is near-lossless
  DPCM in the Modular frame (the leaf multiplier of the MA tree), not the
  Squeeze transform or VarDCT cjxl uses.
- Layered frames, patches and the color transforms are checked against djxl
  on images cjxl wrote: exact for lossless frames, within one level for lossy
  ones. cjxl draws every patch with the add mode, so the alpha-weighted
  patch modes (blend above and below, alpha-weighted add above and below,
  and multiply, clamped or not, with unassociated and premultiplied alpha)
  are checked on a two-frame image this package's tests write with them:
  exact against djxl's floating point output, alpha included.
- Splines, which cjxl does not write, are checked against djxl on a frame
  this package's encoder writes with splines added (within one level), and
  against the 60 frames of the libjxl conformance suite's
  `animation_spline` case.

> [!NOTE]
> Not decoded, and refused with an `*UnsupportedError`: an XYB image whose
> ICC profile has no table into it (lookup tables of the device to the PCS
> only, which no color management system converts into). Through the data
> set it, and floating
> point samples (which Pixel Data cannot hold), are
> `dataset.ErrUndecodedSyntax`.
>
> A Modular frame in YCbCr with subsampled chroma (4:2:0, 4:2:2, 4:4:0) is
> decoded and its chroma upsampled as a VarDCT frame's is. libjxl's encoder
> does not write one; the tests craft such streams with this package's
> encoder and match djxl's decode of them exactly.
>
> An XYB image with an ICC profile of lookup tables is put in that profile
> through its PCS to device table (B2A1, or B2A0), as Little CMS evaluates
> it. djxl writes such an image in linear sRGB, labeled so, unless asked
> for an enumerated space; the tests check against djxl's linear output
> converted into the profile by Little CMS's `transicc`.

## See also

[compress](compress.md) · [compress/jpeg2000](compress-jpeg2000.md) ·
[dataset](dataset.md) · [Pixel data](../guides/pixel-data.md)
