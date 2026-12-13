package filereader

import "strings"

// File is a parsed DICOM file: preamble, meta header and data set, as the
// file holds them. filereader.DICOMFile has the same fields and adds what
// builds a data set from them.
type File struct {
	FileMetaInfo   *FileMetaInfo
	DataElements   []*DataElementValue
	ExplicitVR     bool
	IsLittleEndian bool

	// HasPreamble reports whether the file began with the 128-byte preamble and
	// the DICM prefix. False means a raw data set with no file meta header,
	// which is parsed as implicit VR little endian.
	HasPreamble bool

	// Preamble is the 128 bytes before DICM, as the file holds them: zeros,
	// or what an Application Profile or implementation put there (PS3.10
	// 7.1), a TIFF header for one. Nil for a file with no preamble.
	Preamble []byte

	// MetaElements holds the group-0002 file meta elements as they appeared in
	// the file, including any without a corresponding FileMetaInfo field.
	// FileMetaInfo carries the recognized ones in typed form.
	MetaElements []*DataElementValue

	// MetaGroupLength is the File Meta Information Group Length element
	// (0002,0000), which MetaElements leaves out, or nil for a file written
	// without one.
	MetaGroupLength *DataElementValue

	// DataSetOffset is where the data set begins in the file: after the
	// file meta group, or 0 for a file with none.
	DataSetOffset int64

	// Deflated reports that the data set was inflated before it was read
	// (PS3.5 A.5). The positions of its elements then count from the first
	// byte of the inflated data set, not of the file.
	Deflated bool

	// Warnings collects non-fatal issues found while parsing (unknown tags,
	// retired tags, VR mismatches, truncated meta elements). Parsing continues
	// past these; inspect the slice to surface them.
	Warnings []string

	// Truncated reports that the file ended inside an element, or inside a
	// sequence. An element cut short is not in DataElements; a sequence cut
	// short holds the items that were whole before the cut and none after,
	// so it is not the sequence the file meant. Each is also among
	// Warnings, in words; this is for a program to act on.
	Truncated bool

	// EndsInsideAnElement reports that the data set ended inside an
	// element: one dropped, or encapsulated Pixel Data without its
	// delimiter, whose whole fragments are kept. A sequence left open at
	// the end, whose items are whole, is Truncated and not this. It is set
	// where the warning saying so is made, so no reader of it depends on
	// the warning's words. Package filereader keeps it unexported and
	// answers EndsInsideAnElementOf, for dscodec, which refuses such a data
	// set in a message.
	EndsInsideAnElement bool

	// Overrun reports that an element ran past the end of the item holding
	// it, or an item past the end of its sequence, once read or as
	// declared (an item claiming more than its sequence has left is read
	// to the sequence's end, and this is set), or elements that follow a
	// stray delimitation item at the top level: the lengths do not
	// describe the bytes. Reading goes on, as pydicom's does, and what came
	// after may have been read from the wrong place. Each is also among
	// Warnings, in words; this is for a program to act on.
	Overrun bool

	// Stopped reports that ReadOptions.Visit ended the read with
	// ErrStopVisit, before the end of the data set.
	Stopped bool

	// TagOrderViolations are the data elements, up to a thousand, whose tag
	// is not greater than the one before them in the same data set (PS3.5
	// 7.1), in the order read; TagOrderViolationCount counts them all. Each
	// is also among Warnings, in words; these are for a program to act on.
	TagOrderViolations     []TagOrderViolation
	TagOrderViolationCount int
}

// DeclaredCharacterSet is the Specific Character Set (0008,0005) the file
// declared, as it was read: its values as written, trimmed of padding, in
// order, and nil when the file has none. The data set GetDataset builds says
// ISO_IR 192 once its text is decoded to UTF-8; the file's own declaration,
// which is still the character set of its UN and private values, is here.
func (f *File) DeclaredCharacterSet() []string {
	for _, elem := range f.DataElements {
		if elem.Tag == SpecificCharacterSetTag {
			value := strings.Trim(string(elem.Value), " \x00")
			if value == "" {
				return nil
			}
			return ParseSpecificCharacterSet(value)
		}
	}
	return nil
}

// ParseSpecificCharacterSet splits a Specific Character Set (0008,0005)
// value into its defined terms, each trimmed; a value may name several,
// separated by backslashes (PS3.3 C.12.1.1.2).
func ParseSpecificCharacterSet(value string) []string {
	if value == "" {
		return []string{}
	}

	parts := strings.Split(value, "\\")

	result := make([]string, 0, len(parts))
	for _, part := range parts {
		trimmed := strings.TrimSpace(part)
		result = append(result, trimmed)
	}

	return result
}

// EndsInsideAnElementOf reports File.EndsInsideAnElement of a
// filereader.DICOMFile, which holds it unexported so the public API does
// not grow. Package filereader sets it.
var EndsInsideAnElementOf func(df any) bool
