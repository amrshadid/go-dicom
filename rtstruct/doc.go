// Package rtstruct reads, rasterizes and writes DICOM RT Structure Sets
// (PS3.3 A.19): the contours that outline a patient's structures (organs,
// targets, avoidance regions) on the images of a series.
//
// # Reading
//
// Read returns every ROI with every contour of every geometric type (POINT,
// OPEN_PLANAR, OPEN_NONPLANAR, CLOSED_PLANAR, CLOSEDPLANAR_XOR), the images
// the set refers to, the observations (RT ROI Interpreted Type) and the display
// colors. It is lenient: what is wrong (a point count that disagrees with the
// Contour Data, a contour of an unknown type, an observation of an ROI that is
// not there) is a [Finding] and the reading goes on.
//
// # Rasterizing
//
// [ROI.Rasterize] fills the closed contours of an ROI on the slices of a
// [volume.Volume]. A voxel is in when its center is in the polygon, by the
// even-odd rule: the rule of matplotlib's Path.contains_points and
// skimage.draw.polygon, so the same file gives the same voxels there. Planning
// systems use sub-voxel or supersampled rules and count differently at the
// boundary. A contour that is not parallel to the image plane, or lies between
// slices, is reported in RasterResult.Unmatched and never snapped to a slice.
//
// # Writing
//
// [FromMasks] writes a structure set from masks laid on the stack of a
// volume. A contour follows the outer edges of the mask's pixels, so filling it
// back with Rasterize gives exactly the mask, and its area is the voxel count
// times the pixel area. Holes are joined to the boundary around them by a cut of
// no width (Keyhole, the default and the most compatible) or written as
// CLOSEDPLANAR_XOR contours.
package rtstruct
