// Package seg reads and writes DICOM Segmentation objects (PS3.3 A.51): the
// masks that mark a structure, a lesion or an organ on the images of a series.
//
// # Reading
//
// Read accepts every instance the standard allows: Segmentation Storage and
// Label Map Segmentation Storage, BINARY, FRACTIONAL (probability and
// occupancy) and LABELMAP, native or in any transfer syntax the decoders take,
// patient (3D) and TILED_FULL dimension organizations, frames left out for
// empty planes, segments that overlap and segments with no frame at all. What
// it cannot interpret it reports as a [Finding] on the result and not as an
// error. Only an object that cannot be read as an image at all (no Rows,
// Columns or Number of Frames) is an error, and then what could be read is
// returned with it.
//
// Each frame is mapped to the source image it was made from: by the Derivation
// Image Sequence (the source's SOP Instance UID and frame), by geometry
// (Segmentation.MapToSources compares its plane position and orientation
// with the sources'), or by both, with the method recorded for every frame in
// [FrameInfo.MappedBy]. Two candidates, or a reference and a geometry that
// disagree, is [MappedConflict] and is never settled silently.
//
// # Writing
//
// New writes a BINARY, FRACTIONAL or LABELMAP Segmentation from planes that name
// the source image (or the frame of an enhanced one) each lies on, or that give
// a geometry of their own; FromVolume does so for masks laid out on the stack of
// a [volume.Volume]. The mapping is always explicit: the order the source files are given
// in is never used, frames are written sorted by segment and then by position
// along the stack, and the object says which source frame each came from. New
// refuses what it would otherwise have to guess, with a [*MappingError]: a
// plane of the wrong size, two planes for one source frame and segment, a plane
// of a source that was not given, sources of different studies or frames of
// reference, a source without geometry, a segment without its property codes.
// Reading is lenient and says what it did; writing is strict and refuses to
// guess.
//
// The packages that cooperate: [derive] makes the identity of the new object
// (patient, study, frame of reference, equipment, UIDs), [volume] reads the
// geometry of a source image, [dataset] packs the bits (PackBits) and writes
// and reads frames of 1-bit pixel data, and [validate] checks the result.
package seg
