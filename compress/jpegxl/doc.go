// Copyright 2026 Go DICOM authors. See LICENSE file for details.

// Package jpegxl is a pure Go JPEG XL decoder (ISO/IEC 18181-1 codestream,
// ISO/IEC 18181-2 container), written for DICOM's JPEG XL transfer syntaxes
// (PS3.5 §8.2.15 and §A.4.12): 1.2.840.10008.1.2.4.110 (JPEG XL Lossless),
// .111 (JPEG XL JPEG Recompression) and .112 (JPEG XL).
//
// Decode takes a bare codestream or a container and returns integer samples,
// one plane per channel; DecodeConfig reads the header alone, so a caller
// can check the dimensions against what it expects before decoding.
//
// # What is decoded
//
// Modular mode in full (Annex H): the entropy coding of Annex C (prefix
// codes and ANS, hybrid integers, LZ77, clustered contexts), meta-adaptive
// trees with every predictor including the self-correcting one, the RCT,
// Palette (with delta and implicit entries) and Squeeze transforms, extra
// channels, groups, LF groups and progressive passes, and patches drawn from
// reference frames with the Replace and Add modes. That is everything libjxl
// produces for lossless coding (cjxl -d 0, every effort), and it is checked
// sample for sample against libjxl's djxl.
//
// # What is not
//
// VarDCT frames (lossy coding and the pixel decode of recompressed JPEG),
// the XYB and YCbCr color transforms, upsampling, splines, noise, LF frames,
// cropped or blended frames, floating point samples and the alpha-weighted
// patch modes are refused with an *UnsupportedError rather than decoded
// wrongly.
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
