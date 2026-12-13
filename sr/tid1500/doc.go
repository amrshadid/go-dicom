// Package tid1500 builds and reads the Imaging Measurement Report (TID 1500,
// PS3.16): a Structured Report that says, for each lesion or region, what was
// measured, where, with what, and from which image or segmentation.
//
// A [Report] holds the title, language, observer and procedures, and its
// groups: a [PlanarROI] is a region on one image (an SCOORD, a 3D shape, or a
// frame of a segmentation), a [VolumetricROI] a volume (a segment of a
// segmentation, or a 3D region). Each [Group] carries its tracking identifier
// and UID, finding, finding sites, algorithm, measurements and qualitative
// evaluations.
//
// [Report.Check] lists what the report lacks against the template, each
// [Issue] citing its row. [Report.Build] writes the SR data set from the
// images it describes: the evidence, the Image Library and the groups, as an
// Enhanced SR, or a Comprehensive 3D SR when a region is 3D. [Read] is the
// reverse, for a report written by any tool; what the model does not hold is
// kept in Unmodeled.
package tid1500
