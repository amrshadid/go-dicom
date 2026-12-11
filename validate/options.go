package validate

import "io"

// The Rule names of the checks beyond the module tables. Each Finding of
// one of these classes carries its name in Finding.Rule.
const (
	// RuleVR is a value that breaks its Value Representation: a character
	// the VR does not allow, a value longer than its maximum, a date, time,
	// age, number or UID not in the form PS3.5 Table 6.2-1 gives it, a
	// padding character the VR does not take. An Error.
	RuleVR = "Value Representation"
	// RuleContextGroup is a code of a Code Sequence that is not in the
	// context group PS3.3 names for the attribute (PS3.16 Annex B): an
	// Error for a non-extensible group the attribute is defined by (DCID),
	// a Warning for a group that is only a baseline (BCID) or that may be
	// extended.
	RuleContextGroup = "Context Group"
	// RuleConsistency is a rule between two attributes: Bits Stored
	// greater than Bits Allocated, a Media Storage SOP Instance UID that is
	// not the SOP Instance UID, Pixel Data of another length than the image
	// it describes, one UID for two things. An Error: each is a "shall" of
	// the standard.
	RuleConsistency = "Consistency"
	// RuleRetired is an attribute PS3.6 lists as retired, in an instance:
	// a Warning, as PS3.5 7.1 keeps a retired attribute's meaning but a new
	// IOD does not use it.
	RuleRetired = "Retired"
	// RuleNotInIOD is a standard attribute none of the IOD's modules names.
	// A Warning, reported only when Options.NotInIOD asks: an attribute a
	// module does not name is allowed (PS3.3 A.1.3, Standard Extended SOP
	// Classes in PS3.4 B.1.3), but often a mistake.
	RuleNotInIOD = "Not in IOD"
	// RulePrivate is a private data element that breaks PS3.5 7.8.1: one
	// without the Private Creator of its block, a Private Creator that is
	// empty, not LO, of more than one value, outside the Default Character
	// Repertoire or the same as another of its group, or an element where
	// a private group has none. An Error.
	RulePrivate = "Private Data Elements"
	// RuleVideo is an attribute of a video instance (MPEG-2, H.264, H.265)
	// that breaks what PS3.5 8.2.5 to 8.2.11 ask of its transfer syntax, or
	// that disagrees with the stream its Pixel Data holds: Rows that are
	// not the stream's picture height, a Number of Frames that is not the
	// frames it holds, a stream above the syntax's profile or level. An
	// Error, each a "shall" of the standard, except an MPEG-1 stream in an
	// MPEG-2 syntax, a Warning. Each finding has a Code; see Video.
	RuleVideo = "Video"
)

// Options choose the checks DatasetWithOptions makes beyond the module
// tables. The zero value makes every check that is on by default: value
// representation, context groups, consistency between attributes, retired
// attributes and private data elements. Not-in-IOD is off unless asked for.
type Options struct {
	// SkipVR leaves out the value representation checks (RuleVR).
	SkipVR bool
	// SkipContextGroups leaves out the context group checks
	// (RuleContextGroup).
	SkipContextGroups bool
	// SkipConsistency leaves out the rules between attributes
	// (RuleConsistency).
	SkipConsistency bool
	// SkipRetired leaves out the warning for a retired attribute
	// (RuleRetired).
	SkipRetired bool
	// SkipPrivate leaves out the checks of private data elements
	// (RulePrivate).
	SkipPrivate bool
	// SkipVideo leaves out the checks of a video instance against its
	// transfer syntax and its stream (RuleVideo).
	SkipVideo bool
	// NotInIOD reports each standard attribute at the top level of the
	// data set that no module of the IOD names (RuleNotInIOD).
	NotInIOD bool

	// FileMeta is the File Meta Information of the file the data set was
	// read from, for the rules between it and the data set (PS3.10 7.1).
	// Nil for a data set that did not come from a file: those rules are
	// then not checked.
	FileMeta *FileMeta
	// Values is where the values a reader left in the file are
	// (dataelem.ValueInFile): the file, or for a deflated file its inflated
	// bytes, as filereader's DICOMFile.GetDatasetWithValuesIn returns it.
	// The consistency rules read the Basic Offset Table of encapsulated
	// Pixel Data from it; nil leaves a value in the file unread.
	Values io.ReaderAt
}

// FileMeta is what the consistency rules compare in the File Meta
// Information (PS3.10 7.1).
type FileMeta struct {
	MediaStorageSOPClassUID    string // (0002,0002)
	MediaStorageSOPInstanceUID string // (0002,0003)
	TransferSyntaxUID          string // (0002,0010)

	// Elements are the elements of group 0002 as the file holds them,
	// File Meta Information Group Length (0002,0000) among them when the
	// file has it, for the checks of PS3.10 Table 7.1-1: each Type 1
	// element present with a value, each with the VR PS3.6 gives it, and
	// the group length the length of the rest. Nil leaves them unchecked,
	// for a FileMeta made from the three UIDs alone.
	Elements []FileMetaElement
}

// FileMetaElement is one element of the File Meta Information as a file
// holds it: its tag, the VR written for it (the File Meta Information is
// always explicit VR, PS3.10 7.1) and its value.
type FileMetaElement struct {
	Tag   uint32
	VR    string
	Value []byte
}
