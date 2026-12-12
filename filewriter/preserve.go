package filewriter

import (
	"context"
	"slices"
	"unicode/utf8"

	"github.com/amrshadid/go-dicom/charset"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/original"
	"github.com/amrshadid/go-dicom/tag"
)

// What WriteOptions.Preserve changes in turning a data set into elements.
// Everything here does nothing without it.

// preserve sets up a scope to keep the character set its file declared.
// declaration is the scope's Specific Character Set element, present when
// declared. The scope is kept when the declaration is as it was read, or
// there is none now and none was read; a declaration set or changed since
// is the scope's own, and it is written from what the data set holds.
func (s *textScope) preserve(declaration *dataelem.DataElement, declared bool) {
	s.memoryTerms = s.terms
	if !declared {
		s.preserved = true
		return
	}
	read, unchanged := original.Of(declaration)
	if !unchanged {
		return
	}
	s.preserved = true
	s.terms = nil
	if !read.Added {
		s.terms = characterSetTerms(read.Raw)
	}
	s.memoryUTF8 = isUTF8Terms(s.memoryTerms) && !isUTF8Terms(s.terms)
}

// unpreserve gives up the file's character set for the scope, which is
// then written from what the data set declares in memory.
func (s *textScope) unpreserve(ctx context.Context) {
	s.preserved, s.memoryUTF8 = false, false
	s.terms = s.memoryTerms
	s.encodings = encodingsFor(ctx, s.terms)
	s.misfit = false
}

// textOf is the Unicode text a value holds: its Go text (goText), or in a
// preserved scope whose data set holds decoded UTF-8, the text of a value
// held as UTF-8 bytes, which the file's set has to encode like any other.
func (s *textScope) textOf(vr dataelem.VR, value any) (string, bool) {
	if text, ok := goText(vr, value); ok {
		return text, true
	}
	if b, isBytes := value.([]byte); isBytes && s != nil && s.memoryUTF8 && utf8.Valid(b) {
		return string(b), true
	}
	return "", false
}

// isUTF8Terms reports whether a declaration is ISO_IR 192 alone.
func isUTF8Terms(terms []string) bool {
	return slices.Equal(terms, []string{utf8Term})
}

// encodingsFor is what charset.ConvertEncodings makes of a declaration, or
// the default repertoire for none or one it does not know. What it warns of
// goes to the logger ctx carries.
func encodingsFor(ctx context.Context, terms []string) []string {
	encodings, err := charset.ConvertEncodingsWithContext(ctx, terms)
	if err != nil || len(encodings) == 0 {
		return []string{charset.DefaultEncoding}
	}
	return encodings
}

// kept is the element elem of ds, at t and of resolved VR vr, as its file
// had it, when Preserve keeps it: keep says to write kept, and drop to
// write nothing, for the declaration the reader added over text it
// decoded. Neither, and the element is written from its value. Text in a
// scope that gave up its file's character set is written from its value.
func (c *textConverter) kept(ds *dataset.Dataset, t tag.Tag, vr dataelem.VR, elem *dataelem.DataElement) (kept *DataElement, keep, drop bool) {
	if c == nil || !c.opts.Preserve {
		return nil, false, false
	}
	read, unchanged := original.Of(elem)
	if !unchanged {
		return nil, false, false
	}
	if t == specificCharacterSetTag || dataelem.IsCharacterSetVR(vr) {
		if scope := c.scopes[ds]; scope == nil || !scope.preserved {
			return nil, false, false
		}
	}
	if read.Added {
		return nil, false, true
	}
	written := string(vr)
	if read.VR != "" {
		written = read.VR
	}
	switch value := elem.GetValue().(type) {
	case dataelem.ValueInFile:
		return &DataElement{Tag: t, VR: written, InFile: &value}, true, false
	case []byte:
		length := uint32(len(read.Raw))
		// Fragments the file closed with a delimiter (PS3.5 A.4) are kept so,
		// in an item as at the top level, whether or not the syntax says it
		// encapsulates.
		if read.UndefinedLength {
			length = undefinedLength
		}
		return &DataElement{Tag: t, VR: written, Value: read.Raw, Length: length}, true, false
	}
	return nil, false, false
}

// keepSequenceForm gives a sequence written from elem the length form and
// VR its file wrote it with, when Preserve keeps them: undefined length,
// and UN for one the sender did not know (PS3.5 6.2.2 Note 2).
func (c *textConverter) keepSequenceForm(elem *dataelem.DataElement, written *DataElement) {
	if c == nil || !c.opts.Preserve {
		return
	}
	if read, unchanged := original.Of(elem); unchanged {
		written.UndefinedLength = read.UndefinedLength
		if read.VR == "UN" {
			written.VR = "UN"
		}
	}
}

// itemUndefined reports whether an item is written delimited: under
// Preserve, when it was read so.
func (c *textConverter) itemUndefined(item *dataset.Dataset) bool {
	if c == nil || !c.opts.Preserve {
		return false
	}
	read, ok := item.SourceEncoding()
	return ok && read.UndefinedLength
}
