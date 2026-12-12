// Package pixelcodec holds the steps around the image codecs that need
// neither a data set nor its image attributes: the color conversion
// before a JPEG encoder, the masking of samples before a JPEG-LS one and
// the grouping of JPEG 2000 Part 2 fragments into codestreams. They were
// in package dataset (F9 of the 1.13 review); it imports nothing that
// leads back there.
package pixelcodec
