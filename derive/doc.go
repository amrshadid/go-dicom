// Package derive makes the data set of a new DICOM object from the objects it
// is derived from: a segmentation of a CT series, a report about an image, a
// presentation state, a parametric map, a structure set. Every writer of such
// an object starts here, so the identity of the new object (its patient, its
// study, its frame of reference, its equipment, its UIDs and dates) is made
// one way and is the same in all of them.
//
// New takes the source data sets and the caller's choices and returns a data
// set that holds the modules every derived object has (PS3.3):
//
//   - Patient (C.7.1.1), Clinical Trial Subject (C.7.1.3), General Study
//     (C.7.2.1), Patient Study (C.7.2.2) and Clinical Trial Study (C.7.2.3),
//     carried from the sources, and Clinical Trial Series (C.7.3.2);
//   - Frame of Reference (C.7.4.1), when the caller says the object lies in
//     the sources' space;
//   - General Series (C.7.3.1): a new Series Instance UID, or the one of the
//     series the caller appends to, and the series number and description;
//   - General Equipment and Enhanced General Equipment (C.7.5.1, C.7.5.2):
//     the equipment the caller names, which is what makes the new object,
//     never copied from a source;
//   - SOP Common (C.12.1): the SOP Class, a new SOP Instance UID, the
//     Specific Character Set, and the creation and content dates.
//
// What is carried is the attributes the module tables of PS3.3 name, taken
// from the tables in package validate, not a list kept here: a private
// element, Burned In Annotation, the series description of a source and
// everything else about the source's own image stay behind. The Type 2
// attributes of those modules that no source had are written present and
// empty (PS3.5 7.4.3).
//
// Sources that disagree about who the patient is, which study it is or which
// frame of reference it lies in are refused with a *ConflictError that names
// the attribute and both values; there is no merging across patients. This is
// the strict side of the reading rule (lenient to read, strict to write): the
// writer refuses to guess.
//
// Character sets are reconciled. Sources in one Specific Character Set give a
// new object in it, the text copied byte for byte. Sources in different sets,
// or text the sources' set cannot hold, give a new object in ISO_IR 192
// (UTF-8), with every copied text decoded from the set it was written in and
// written in UTF-8 (PS3.5 6.1.2.5.3).
//
// De-identification while deriving is not done here: anonymize is the one
// implementation of it.
//
// NewStandalone is New for an object with no source: the identity is the
// caller's patient and study attributes, or a new study, and the rest is made
// as New makes it.
//
// RefsOf, AddCommonInstanceReference and SourceImageItem build the references
// from a derived object to its sources: the Referenced Series Sequence and
// the Studies Containing Other Referenced Instances Sequence (PS3.3 C.12.2),
// and the items of Source Image Sequence and Derivation Image Sequence
// (C.7.6.1.1.4, C.7.6.16.2.6).
package derive
