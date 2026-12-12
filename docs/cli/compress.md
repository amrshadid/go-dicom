# compress

Writes a file's pixel data in a compressed transfer syntax: RLE, JPEG-LS,
JPEG 2000, HTJ2K, lossless or lossy JPEG, lossless or lossy JPEG XL, or
Deflated Image Frame
Compression. Everything else in the file is kept.

## When to use it

Use `compress` to make files smaller for storage or transfer, to produce a
file in the syntax a peer or viewer needs, or to make test files. Compressed
pixel data is decoded first, so a file moves from one syntax to another
directly.

The lossless syntaxes return every sample as it was. A lossy syntax is used
only when you give its parameter (`-quality`, `-near`, `-ratio`, `-psnr` or
`-distance`):
what to lose is never chosen for you. To send files compressed without
writing them first, [storescu](storescu.md) takes the same `-syntax` names.

The closest dcmtk tools are `dcmcrle`, `dcmcjpeg`, `dcmcjpls` and
`dcmcjp2k`; in pydicom, `ds.compress()`.

## Examples

### Lossless

```bash
go-dicom compress -syntax rle ct.dcm ct-rle.dcm
go-dicom compress -syntax jpeg-ls ct.dcm ct-jls.dcm
go-dicom compress -syntax htj2k ct.dcm ct-htj2k.dcm
go-dicom compress -syntax jpeg2000 mr.dcm mr-j2k.dcm
```

```
Wrote ct-rle.dcm: RLE Lossless (1.2.840.10008.1.2.5)
Wrote ct-jls.dcm: JPEG-LS Lossless (1.2.840.10008.1.2.4.80)
Wrote ct-htj2k.dcm: HTJ2K Lossless (1.2.840.10008.1.2.4.201)
Wrote mr-j2k.dcm: JPEG 2000 Lossless (1.2.840.10008.1.2.4.90)
```

On `CT_small.dcm` (39206 bytes) RLE gives 27506 bytes, JPEG-LS 20628, HTJ2K
20964. The SOP Instance UID is kept. `-syntax` also takes the UID itself:
`-syntax 1.2.840.10008.1.2.4.90`.

### JPEG Baseline, lossy

```bash
go-dicom compress -syntax jpeg -quality 90 rgb.dcm rgb-jpeg.dcm
```

```
Wrote rgb-jpeg.dcm: JPEG Baseline (1.2.840.10008.1.2.4.50)
  lossy: Lossy Image Compression is 01, and the instance has a new SOP Instance UID, 2.25.115494908300885828514153027756370068781
```

Without `-quality` it is refused:
`Error: compress: JPEG Baseline is lossy; give -quality from 1 to 100 to accept that`.
A color image is written as `YBR_FULL`; `-chroma 422` halves the color
resolution across (`YBR_FULL_422`) for a smaller file.

> [!WARNING]
> A lossy syntax loses detail at every setting. The output records the loss
> (Lossy Image Compression `01`, its ratio and method) and is given a new SOP
> Instance UID, since a lossy copy is a different instance (PS3.3
> C.7.6.1.1.5). Keep the original if it may be needed for diagnosis.

### JPEG 2000 to a ratio

```bash
go-dicom compress -syntax jpeg2000-lossy -ratio 10 mr.dcm mr-lossy.dcm
```

```
Wrote mr-lossy.dcm: JPEG 2000 (1.2.840.10008.1.2.4.91)
  lossy: Lossy Image Compression is 01, and the instance has a new SOP Instance UID, 2.25.209038795032225044382019226582099810620
```

`-ratio r` keeps the codestream no larger than the samples over r; `-psnr`
asks for a minimum PSNR in decibels instead. The same applies to
`jpeg2000-part2-lossy` and `htj2k-lossy`.

### JPEG XL at a distance

```bash
go-dicom compress -syntax jpeg-xl-lossy -distance 1 rgb.dcm rgb-jxl.dcm
```

```
Wrote rgb-jxl.dcm: JPEG XL (1.2.840.10008.1.2.4.112)
  lossy: Lossy Image Compression is 01, and the instance has a new SOP Instance UID, 2.25.141143212838619886802427417769101168041
```

`-distance` sets a quantization step: 3 at distance 1 for 8 bits, scaled with
the bit depth. A gray sample comes back within half a step of its value, a
color one within two steps. Below 0.5 nothing is lost, and the file is
written in 1.2.840.10008.1.2.4.112 with its UID kept and no loss recorded.
The scale is not cjxl's perceptual distance: on test images distance 4 here
is about cjxl's `-m 1 -d 1`. The codestream is Modular, which every JPEG XL
decoder reads.

### Segmentation or any image, deflated

```bash
go-dicom compress -syntax deflated-frame mr.dcm mr-dfl.dcm
```

```
Wrote mr-dfl.dcm: Deflated Image Frame Compression (1.2.840.10008.1.2.8.1)
```

### From one compressed syntax to another

```bash
go-dicom compress -syntax rle j2k.dcm j2k-rle.dcm
```

```
Wrote j2k-rle.dcm: RLE Lossless (1.2.840.10008.1.2.5)
```

The JPEG 2000 data is decoded and written as RLE. A loss made before is kept
on record.

### Pixels that are lossy already

Pixel data that has been through a lossy coding (Lossy Image Compression
`01`, or a lossy transfer syntax) is coded again only losslessly. A lossy
syntax is refused, since it would lose more:

```bash
go-dicom compress -syntax htj2k-lossy -ratio 10 ct-j2k.dcm ct-again.dcm
```

```
Error: compress: ct-j2k.dcm: the pixel data has been through a lossy coding already, and is not coded again as HTJ2K, which would lose more
```

## Notes

- What a syntax takes: JPEG Baseline takes 8-bit unsigned grayscale and
  color; JPEG Extended adds unsigned grayscale up to 12 bits; JPEG-LS with
  `-near` above 0 takes unsigned images only
  (`Error: compress: ct.dcm: a signed image is coded as JPEG-LS only losslessly, at NEAR 0: …`),
  and so does JPEG XL with a `-distance` of 0.5 or more; lossy JPEG 2000 and
  HTJ2K take signed images too.
- An RGB image in lossless JPEG 2000 and HTJ2K is written as `YBR_RCT`, in
  their lossy forms as `YBR_ICT`; lossless JPEG and JPEG-LS keep `RGB`. Planar
  Configuration becomes 0.
- `-in-place` writes over the input through a new file renamed over it.
  Naming the input as output without it is refused.
- Exit status is 0 when the file was written, 1 otherwise.
- See [CONFORMANCE.md, Transfer syntaxes supported for files](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#32-transfer-syntaxes-supported-for-files)
  and [Pixel data](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#81-pixel-data).

## See also

- [decompress](decompress.md), [storescu](storescu.md), [diff](diff.md)
- [Pixel data](../guides/pixel-data.md)
- [Coming from dcmtk](../coming-from-dcmtk.md)
- [Examples](../examples.md)
