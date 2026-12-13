// Package pmap reads and writes DICOM Parametric Map objects (PS3.3 A.75): an
// image whose pixels are quantities (an ADC, a Ktrans, a SUV, a T1) and not
// intensities, together with the Real World Value Mapping that says what the
// stored values stand for.
//
// # Writing
//
// New builds a map from planes, each naming the source image it was made from
// (or carrying a Geometry of its own) and one of Float32, Float64, Uint16 or
// Int16 values. The frames are written in position order along the stack
// whatever order the planes came in. Float maps are native Explicit VR Little
// Endian only (PS3.5 8.2: Float Pixel Data has no encapsulated form); integer
// maps may also use Deflated Image Frame Compression, RLE, JPEG-LS Lossless or
// JPEG 2000 Lossless. A map that would need a guess is refused with a
// [MappingError].
//
// # Reading
//
// Read is lenient: a frame without geometry or mapping is read and the
// problem is in [Map.Issues]. [Map.Stored] returns a frame's stored values and
// [Map.RealWorld] the values after the mapping (NaN where a stored value
// falls outside the mapping's range).
//
// The float pixel data and the mapping are read and written by package dataset
// ([dataset.Dataset.FloatFrame], [dataset.Dataset.SetFloatPixelData32],
// [dataset.RealWorldValueMapping]); this package adds the object around them.
package pmap
