package charset

import (
	"context"
	"fmt"
	"strings"
)

// DefaultEncoding is the default character encoding when no Specific Character Set is specified.
const DefaultEncoding = "ISO-8859-1"

// codeExtensionASCII is the encoding name ConvertEncodings gives the default
// repertoire when it is the first of several values ("\ISO 2022 IR 100",
// "ISO 2022 IR 6\ISO 2022 IR 100"): ASCII in G0 and nothing in G1, so a
// character past ASCII is written in a set after it, with that set's escape
// (PS3.5 6.1.2.5.3). Alone, the default repertoire is DefaultEncoding, read
// and written as ISO-8859-1 as before. It is read as ISO-8859-1 either way,
// so a file that put Latin-1 bytes there without an escape still reads.
const codeExtensionASCII = "US-ASCII"

// isDefaultTerm reports whether a Specific Character Set value is the
// default repertoire.
func isDefaultTerm(term string) bool {
	switch strings.TrimSpace(term) {
	case "", "ISO_IR 6", "ISO 2022 IR 6":
		return true
	}
	return false
}

// Delimiter represents characters that reset encoding in multi-encoding scenarios.
type Delimiter byte

// Delimiter constants.
const (
	DelimiterLF  Delimiter = 0x0A // Line Feed
	DelimiterCR  Delimiter = 0x0D // Carriage Return
	DelimiterTAB Delimiter = 0x09 // Tab
	DelimiterFF  Delimiter = 0x0C // Form Feed
	DelimiterCAR Delimiter = 0x5E // Caret (^)
)

// DefaultTextDelimiters is the set of delimiters used for general text VRs.
var DefaultTextDelimiters = NewDelimiterSet(
	DelimiterLF,
	DelimiterCR,
	DelimiterTAB,
	DelimiterFF,
)

// PersonNameDelimiters is the set of delimiters used for Person Name (PN) VR.
var PersonNameDelimiters = NewDelimiterSet(
	DelimiterLF,
	DelimiterCR,
	DelimiterTAB,
	DelimiterFF,
	DelimiterCAR,
)

// DelimiterSet is a set of delimiters for fast lookup.
type DelimiterSet map[byte]struct{}

// NewDelimiterSet creates a new delimiter set from the given delimiters.
func NewDelimiterSet(delims ...Delimiter) DelimiterSet {
	set := make(DelimiterSet, len(delims))
	for _, d := range delims {
		set[byte(d)] = struct{}{}
	}
	return set
}

// Contains checks if a byte is in the delimiter set.
func (ds DelimiterSet) Contains(b byte) bool {
	_, exists := ds[b]
	return exists
}

// EncodingType represents the type of character encoding.
type EncodingType int

const (
	// EncodingTypeSingleByte is for single-byte character encodings.
	EncodingTypeSingleByte EncodingType = iota
	// EncodingTypeMultiByte is for multi-byte character encodings.
	EncodingTypeMultiByte
	// EncodingTypeUnicode is for Unicode encodings.
	EncodingTypeUnicode
	// EncodingTypeStandAlone is for stand-alone encodings without code extensions.
	EncodingTypeStandAlone
)

// EncodingInfo contains metadata about a character encoding.
type EncodingInfo struct {
	DicomName          string
	GoEncoding         string
	Type               EncodingType
	Description        string
	EscapeSequence     []byte
	RequiresTailEscape bool
}

// String returns a string representation of the encoding info.
func (ei *EncodingInfo) String() string {
	if ei == nil {
		return "<nil>"
	}
	return fmt.Sprintf("%s (%s)", ei.DicomName, ei.GoEncoding)
}

// IsStandAlone returns true if this is a stand-alone encoding that cannot
// be used with code extensions.
func (ei *EncodingInfo) IsStandAlone() bool {
	return ei.Type == EncodingTypeStandAlone
}

// IsMultiByte returns true if this is a multi-byte encoding.
func (ei *EncodingInfo) IsMultiByte() bool {
	return ei.Type == EncodingTypeMultiByte
}

// CharacterSet represents a DICOM character set configuration.
type CharacterSet struct {
	OriginalValues []string
	Encodings      []string
	EncodingInfos  []*EncodingInfo
	IsDefault      bool
}

// NewCharacterSet creates a new CharacterSet from DICOM Specific Character Set values.
//
// It is lenient where ValidateEncoding is strict, because a reader has to go
// on with a file that declares something odd. How lenient follows the
// reading validation mode (config.WithReadingValidationMode):
//
//   - A known misspelling ("ISO IR 100") is read as the term meant, with a
//     warning, in every mode.
//   - A term this build does not know is an error under RAISE, as
//     ValidateEncoding reports it. Under WARN (the default) it is replaced by
//     the default repertoire, read as ISO-8859-1, with a warning; under
//     IGNORE the same, silently. The set's Encodings and EncodingInfos then
//     describe the default, while OriginalValues keeps what was given.
//
// A caller building a set to write with, where a wrong term should be
// refused rather than replaced, checks the values with ValidateEncodings
// first.
func NewCharacterSet(values []string) (*CharacterSet, error) {
	return NewCharacterSetWithContext(context.Background(), values)
}

// NewCharacterSetWithContext creates a new CharacterSet with context support for validation mode override.
func NewCharacterSetWithContext(ctx context.Context, values []string) (*CharacterSet, error) {
	if len(values) == 0 || (len(values) == 1 && strings.TrimSpace(values[0]) == "") {
		return &CharacterSet{
			OriginalValues: []string{""},
			Encodings:      []string{DefaultEncoding},
			EncodingInfos:  []*EncodingInfo{GetEncodingInfo("")},
			IsDefault:      true,
		}, nil
	}

	encodings, terms, err := convertEncodingsWithTerms(ctx, values)
	if err != nil {
		return nil, err
	}

	// Each info is the one for the term given, looked up by the term: by Go
	// encoding, ISO_IR 100 was described as ISO 2022 IR 100 and ISO 2022
	// IR 87 as IR 159, since several terms share one encoding.
	infos := make([]*EncodingInfo, len(encodings))
	for i, enc := range encodings {
		if i < len(terms) {
			infos[i] = GetEncodingInfo(terms[i])
		}
		if infos[i] == nil {
			infos[i] = GetEncodingInfoByGoName(enc)
		}
	}

	return &CharacterSet{
		OriginalValues: values,
		Encodings:      encodings,
		EncodingInfos:  infos,
		IsDefault:      false,
	}, nil
}

// PrimaryEncoding returns the primary (first) encoding.
func (cs *CharacterSet) PrimaryEncoding() string {
	if len(cs.Encodings) == 0 {
		return DefaultEncoding
	}
	return cs.Encodings[0]
}

// SupportsCodeExtensions returns true if this character set supports
// code extensions (multiple encodings with escape sequences).
func (cs *CharacterSet) SupportsCodeExtensions() bool {
	return len(cs.Encodings) > 1
}

// String returns a string representation of the character set.
func (cs *CharacterSet) String() string {
	if cs.IsDefault {
		return "Default (ISO-IR 6)"
	}
	return fmt.Sprintf("CharacterSet{%v}", cs.OriginalValues)
}
