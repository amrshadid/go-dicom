// Package overlays keeps overlay planes and the annotations drawn next to
// them as plain structs, by overlay group number.
//
// An [OverlayGroup] holds what the caller copies into it from the 60xx group (Overlay Rows, Columns, Type, Bit
// Position and Data, a label and a description). An [OverlayManager] keeps
// groups, and regions of interest ([OverlayROI]) and graphics
// ([OverlayGraphics]) filed under a group number, behind a mutex, so it is
// safe for concurrent use.
//
// [OverlayManager.ExtractBitPlane] unpacks a group's Overlay Data as
// [row][column]bool, reading the bits least significant first (PS3.5 8.1.2);
// the bit position it is given is checked to be 0 to 7 and otherwise not used,
// since Overlay Data is a plane of its own. [OverlayManager.MergeBitPlanes]
// packs planes back, a bit set where any plane is set.
// [OverlayManager.GetOverlayBounds] is the box around the set bits,
// [OverlayManager.ValidateOverlay] checks the size, that the data holds
// exactly rows x columns bits, and the type, and [GetROIArea] and
// [GetROIPerimeter] measure a region's polygon.
//
// [FromDataset] fills a manager with every overlay plane of a data set, read
// through dataset.Dataset.Overlays, by its own group number (0x6000 to
// 0x601E), with its origin and frames, so that programs built on this package
// can take planes from a file. To draw overlays over a picture, use
// dataset.RenderOptions.Overlays.
//
// Deprecated: nothing else in the module uses this package, and no new code
// should. dataset.Dataset.Overlays reads overlay planes, and
// dataset.PackBits writes Overlay Data; the anonymize package removes or clears overlay
// groups; graphic annotations belong in a presentation state (package pstate),
// and regions of interest in an RT Structure Set (rtstruct), a segmentation
// (seg) or a measurement report (sr/tid1500). The package stays so that
// programs using it still build.
package overlays
