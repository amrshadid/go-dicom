// Package render holds the arithmetic of rendering a DICOM image for
// display that needs no data set: the VOI window functions of PS3.3
// C.11.2.1, the expansion of a segmented palette table (C.7.9.2), the
// sub-pixel shift of a subtraction mask (C.7.6.10.1.2), the reading of
// float and signed samples, and the clamp to 8 bits. Package dataset reads
// the attributes and calls these; it was moved here from there (F9 of the
// 1.13 review), unchanged.
package render
