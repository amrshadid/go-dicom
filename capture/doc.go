// Package capture writes and reads Secondary Capture images: a picture, or
// frames of pictures, that came from nowhere the DICOM model describes (a
// screenshot, a scan, a render, a frame grab).
//
// FromImages makes the object from Go images, FromPNG from a PNG, FromSamples
// from samples the caller has already laid out (which is the way to make
// 1-bit frames), and FromJPEG puts baseline JPEG files in as they are, as
// fragments, so nothing is decoded and nothing more is lost. One frame is a
// Secondary Capture Image (PS3.3 A.8.1); several are the multi-frame class the
// samples fit: Single Bit, Grayscale Byte, Grayscale Word or True Color
// (A.8.2 to A.8.5). Samples that fit none are refused with the reason.
//
// With sources the object is derived (package derive): it joins their patient
// and study, and the equipment is required. With none, derive.NewStandalone
// makes a new study from the Patient and Study attributes in Options.Patient.
//
// The writers refuse what they cannot make true. A picture with a transparent
// pixel is refused, since DICOM has none and flattening it changes it. A
// multi-frame object needs Burned In Annotation, YES or NO, with no default:
// claiming NO for a screenshot of a report is a privacy defect. The frames of
// one object are of one size and kind; JPEGs that are not baseline are
// refused with their kind. A multi-frame object says when its frames are: the
// Frame Time, a Frame Time Vector, or, for frames that are not moments of
// time, a Page Number Vector.
//
// Read reports what a Secondary Capture data set says about itself (the IOD,
// the frame count, the Frame Increment Pointer and the vector it names) and,
// being lenient, lists what is wrong with it in Info.Issues instead of
// refusing it.
package capture
