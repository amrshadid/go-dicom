// Copyright 2026 Go DICOM authors. See LICENSE file for details.

// Package jpegxl is a pure Go JPEG XL decoder and Modular encoder
// (ISO/IEC 18181-1 codestream,
// ISO/IEC 18181-2 container), written for DICOM's JPEG XL transfer syntaxes
// (PS3.5 §8.2.15 and §A.4.12): 1.2.840.10008.1.2.4.110 (JPEG XL Lossless),
// .111 (JPEG XL JPEG Recompression) and .112 (JPEG XL).
//
// Decode takes a bare codestream or a container and returns integer samples,
// one plane per channel, of the first frame shown, as djxl does; DecodeWith
// returns another frame of an animation. DecodeFloat returns floating point
// samples, of an image coded as floats (which Decode refuses with
// ErrFloatSamples) or of any other. DecodeConfig reads the headers alone,
// so a caller can check the dimensions against what it expects before
// decoding, and its Features say what the codestream uses: layers,
// animation, patches, splines, noise, lossy frames, an ICC profile, the
// transfer function.
//
// EncodeLossless writes a bare codestream in Modular mode, gray or RGB at 1
// to 16 bits per sample, that Decode and libjxl's djxl both return exactly:
// the gradient predictor, the RCT (YCoCg) for RGB, prefix codes, runs of a
// repeated value as LZ77 copies, and a frame larger than 256 by 256 coded
// group by group. EncodeLossy writes the same frame with each residual
// quantized (LossyOptions), every gray sample within half a step of the one
// given and every color one within two steps; djxl returns what Decode
// does. Its one setting, Distance, is named after cjxl's but is not cjxl's
// perceptual (Butteraugli) distance nor on its scale: it sets the step, 3
// at distance 1 for 8 bits, scaled with the bit depth, and nothing is lost
// below 0.5. On test images distance 4 here gives about the PSNR and size
// of cjxl -m 1 -d 1, and at equal PSNR the codestreams are 1.02 to 1.3
// times cjxl's. The coder is near-lossless DPCM in the Modular frame (the
// MA tree leaf's multiplier), not the Squeeze transform or VarDCT.
//
// # What is decoded
//
// Modular mode in full (Annex H): the entropy coding of Annex C (prefix
// codes and ANS, hybrid integers, LZ77, clustered contexts), meta-adaptive
// trees with every predictor including the self-correcting one, the RCT,
// Palette (with delta and implicit entries) and Squeeze transforms, extra
// channels, groups, LF groups and progressive passes, and patches drawn from
// reference frames with every blend mode. That is everything libjxl
// produces for lossless coding (cjxl -d 0, every effort), and it is checked
// sample for sample against libjxl's djxl.
//
// VarDCT mode (Annex I), which lossy coding and recompressed JPEG files
// use: every transform from DCT2x2 to DCT256x256 with IDENTITY and AFV,
// custom and default dequantization tables, chroma from luma, adaptive LF
// smoothing, coefficient orders and progressive passes. And the frame
// pipeline still images need: chroma upsampling (of a Modular frame's
// subsampled YCbCr too), Gaborish, the
// edge-preserving filter, 2x, 4x and 8x upsampling, photon noise, splines
// (§K.4, drawn after the patches and before upsampling), LF frames, and the
// XYB and YCbCr color transforms. XYB is returned in the
// image's color encoding: its primaries and white point (Bradford
// adaptation), its transfer function including PQ and HLG (with HLG's
// inverse OOTF at the intensity target), or its ICC profile, of colorants
// and tone curves or of lookup tables, read from the codestream's predicted
// form (Annex E.4). Lossy output is checked against djxl's floating point output:
// within one level at 8 bits and four at 16, the difference float32
// arithmetic in another order explains.
//
// Frames are composed as Annex F.2 says: cropped and offset frames, every
// blend mode (replace, add, blend, multiply-add and multiply, alpha-weighted
// or not) over the saved reference frames, extra channels blended by their
// own modes, and animation, whose frames are counted and any one returned.
// Floating point samples decode bit for bit as djxl's.
//
// # What is not
//
// An XYB image whose ICC profile has no way into it (lookup tables of the
// device to the PCS only, which no color management system converts into)
// is refused with an *UnsupportedError rather than decoded wrongly.
//
// # Hostile input
//
// Every count, size and depth taken from the stream is bounded before
// anything is allocated from it: image and frame dimensions (2^26 pixels,
// 2^27 samples across channels), extra channels, MA tree nodes and height,
// histogram alphabets, TOC entries, patches, frames and transform-produced
// channels. Reading past the end of the data is an error, never a run of
// zeros.
package jpegxl
