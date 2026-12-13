package filewriter

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"unicode/utf8"

	"github.com/amrshadid/go-dicom/charset"
	"github.com/amrshadid/go-dicom/config"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/original"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// UnencodablePolicy says what the writer does with text a data set holds as
// Go text (a string, []string or dataelem.PersonName) that the character set
// its Specific Character Set (0008,0005) declares cannot hold.
type UnencodablePolicy int

const (
	// UpgradeToUTF8 re-declares the Specific Character Set scope ISO_IR 192
	// and writes all of its text in UTF-8, the bytes it already held in the
	// old set included, with one warning naming the first attribute that did
	// not fit. Nothing is lost, and the file says what it holds. The default.
	UpgradeToUTF8 UnencodablePolicy = iota
	// Replace keeps the declaration and writes "?" for each character it
	// cannot hold, as pydicom does.
	Replace
	// Fail refuses the data set, naming the first attribute that does not fit.
	Fail
)

// String names the policy as the command line's -unencodable does.
func (p UnencodablePolicy) String() string {
	switch p {
	case UpgradeToUTF8:
		return "upgrade"
	case Replace:
		return "replace"
	case Fail:
		return "fail"
	}
	return fmt.Sprintf("UnencodablePolicy(%d)", int(p))
}

// WriteOptions are the choices a data set is written with.
type WriteOptions struct {
	// UnencodableText is what is done with text the declared character set
	// cannot hold (see UnencodablePolicy). The zero value is UpgradeToUTF8.
	UnencodableText UnencodablePolicy

	// Source is where Write and WriteFile copy the values a data set left
	// in its file (dataelem.ValueInFile) from: the file it was read from
	// with filereader.ReadOptions.SkipBulkData, or the source
	// GetDatasetWithValuesIn gives for it. It is DCMFileWriter's
	// SetValueSource; nil is none, and such a value is then refused.
	Source io.ReaderAt

	// SourceBigEndian says the data set of Source is big endian (Explicit
	// VR Big Endian); the zero value is little endian, every other syntax.
	SourceBigEndian bool

	// Preserve writes a data set read from a file as the file had it,
	// except where it was changed: an element unchanged since it was read
	// (dataelem.DataElement.Original) is written from the bytes read, under
	// the VR the file wrote (a UN stays UN, PS3.5 6.2.2), and each sequence
	// and item keeps the length form it had (PS3.5 7.5), its length counted
	// again when something inside changed. Text keeps the character set
	// the file declared: an unchanged value is its bytes, and a changed one
	// is encoded in that set, unless it cannot hold it, when the scope is
	// written as without Preserve, under UnencodableText. An element the
	// reader added, the ISO_IR 192 declaration over text it decoded from a
	// guess, is left out. Nothing changed, the data set is written byte for
	// byte as it was read, and an edit changes only what it edits, as an
	// archive operator expects of dcmodify.
	//
	// Bytes cannot be kept across transfer syntaxes: Write and WriteFile
	// keep them only when the meta names the syntax the data set was read
	// in (dataset.Dataset.SourceEncoding), and write any other syntax as
	// without Preserve. A data set built in memory has nothing to keep and
	// is written as without it. ElementsFromDatasetWithOptions, which knows
	// no syntax, keeps them whenever asked.
	//
	// Elements are still written in ascending tag order, and a structure
	// the reader had to repair (an element written implicitly in an
	// explicit VR data set, an element cut short, a repeated tag) is written
	// conformant.
	Preserve bool
}

// ElementsFromDatasetWithOptions is ElementsFromDataset with the choices in
// opts. It returns an error only when opts.UnencodableText is Fail and some
// text does not fit its declared character set.
//
// Text held as Go text is Unicode, and is written in the character set its
// scope declares (PS3.5 6.1.2.4); text held as bytes is taken to be in that
// set already and is written as it is, unless the scope is re-declared. A
// Specific Character Set in a sequence item opens a scope of its own for the
// item; an item without one is in its parent's (PS3.5 7.5). No declaration
// at the top level is the default repertoire, ASCII (PS3.5 6.1.2.2).
func ElementsFromDatasetWithOptions(ds *dataset.Dataset, opts WriteOptions) ([]*DataElement, error) {
	return elementsFromDatasetContext(context.Background(), ds, opts)
}

// elementsFromDatasetContext is ElementsFromDatasetWithOptions logging to
// the logger ctx carries (config.WithLogger), as Write does.
func elementsFromDatasetContext(ctx context.Context, ds *dataset.Dataset, opts WriteOptions) ([]*DataElement, error) {
	c := &textConverter{ctx: ctx, opts: opts, scopes: map[*dataset.Dataset]*textScope{}}
	if ds != nil {
		c.plan(ds, nil)
		if err := c.decide(); err != nil {
			return nil, err
		}
	}
	return elementsFromDataset(ds, nil, c), nil
}

// specificCharacterSetTag is (0008,0005).
var specificCharacterSetTag = tag.New(0x0008, 0x0005)

// utf8Term is ISO_IR 192, Unicode in UTF-8 (PS3.3 Table C.12-5).
const utf8Term = "ISO_IR 192"

// textScope is one Specific Character Set scope: the data set declaring it
// (or the top level, declaring nothing) and every item inheriting it.
type textScope struct {
	owner     *dataset.Dataset
	declared  bool
	terms     []string // the declaration's values, as written
	encodings []string // as charset.ConvertEncodings gives them
	misfit    bool     // some Go text does not fit
	first     tag.Tag  // the first attribute that does not
	upgrade   bool     // re-declared ISO_IR 192

	// For Preserve. preserved is set while the scope keeps the character
	// set its file declared: terms are then that declaration, its
	// unchanged text is written as read, and memoryTerms are what the data
	// set declares in memory, ISO_IR 192 when the reader decoded the text.
	// memoryUTF8 says the bytes the data set holds are UTF-8 where the
	// file's set is not, so changed text held as bytes is text to encode.
	preserved   bool
	memoryTerms []string
	memoryUTF8  bool
}

// textConverter carries the scopes of one data set from plan to write.
type textConverter struct {
	ctx    context.Context // its logger is the one warnings go to
	opts   WriteOptions
	scopes map[*dataset.Dataset]*textScope
	order  []*textScope
}

// logger is the logger of the converter's context, the package's for none.
func (c *textConverter) logger() *slog.Logger {
	if c == nil || c.ctx == nil {
		return config.GetLogger()
	}
	return config.LoggerFromContext(c.ctx)
}

// plan finds the scope of ds and its items and notes, for each, the first
// Go text its declaration cannot hold. Bulk values are not read: only text
// VRs held as Go text are looked at.
func (c *textConverter) plan(ds *dataset.Dataset, parent *textScope) {
	scope := parent
	if elem, ok := ds.Get(specificCharacterSetTag); ok || parent == nil {
		scope = &textScope{owner: ds, declared: ok}
		if ok {
			raw, _ := elem.Bytes()
			scope.terms = characterSetTerms(raw)
		}
		if c.opts.Preserve {
			scope.preserve(elem, ok)
		}
		scope.encodings = encodingsFor(c.ctx, scope.terms)
		c.order = append(c.order, scope)
	}
	c.scopes[ds] = scope
	for _, elem := range ds.ElementsInTagOrder() {
		if seq, isSeq := elem.GetValue().(*sequence.Sequence); isSeq {
			for _, item := range seq.Items() {
				if child, ok := item.(*dataset.Dataset); ok {
					c.plan(child, scope)
				}
			}
			continue
		}
		if scope.misfit || !dataelem.IsCharacterSetVR(elem.GetVR()) {
			continue
		}
		if _, unchanged := original.Of(elem); unchanged && scope.preserved {
			continue
		}
		text, ok := scope.textOf(elem.GetVR(), elem.GetValue())
		if !ok || charset.IsASCII(text) {
			continue
		}
		if fits, _ := charset.CanEncode(text, scope.terms); !fits {
			scope.misfit = true
			scope.first, _ = elem.Tag()
		}
	}
}

// decide applies the policy to each scope with text that does not fit.
func (c *textConverter) decide() error {
	for _, scope := range c.order {
		if !scope.misfit {
			continue
		}
		declared := strings.Join(scope.terms, `\`)
		if declared == "" {
			declared = "the default repertoire (no Specific Character Set)"
		}
		switch c.opts.UnencodableText {
		case Fail:
			return fmt.Errorf("filewriter: %s holds text that %s cannot hold; declare ISO_IR 192, or write with UnencodableText Replace or UpgradeToUTF8",
				scope.first, declared)
		case Replace:
		default:
			if scope.preserved {
				// The file's set cannot hold the change, so the scope is
				// written as it would be without Preserve: in what the data
				// set declares in memory, which for decoded text is ISO_IR
				// 192 and holds anything. Any other is re-declared, as here.
				scope.unpreserve(c.ctx)
				if len(scope.terms) == 1 && scope.terms[0] == utf8Term {
					continue
				}
			}
			scope.upgrade = true
			// The message names the attribute and never repeats its text,
			// which is the patient's.
			c.logger().Warn("filewriter: text the declared character set cannot hold; "+
				"the scope is re-declared ISO_IR 192 and its text written in UTF-8",
				"tag", scope.first.String(), "declared", declared)
		}
	}
	return nil
}

// characterSetTerms splits a Specific Character Set value into its values,
// keeping an empty first value, which is the default repertoire.
func characterSetTerms(raw []byte) []string {
	text := strings.TrimRight(string(raw), " \x00")
	if strings.TrimSpace(text) == "" {
		return nil
	}
	terms := strings.Split(text, `\`)
	for i := range terms {
		terms[i] = strings.TrimSpace(terms[i])
	}
	return terms
}

// goText returns the Unicode text a value holds as Go text, and false for a
// value held as bytes, or as a string that is not UTF-8 and so is taken to be
// bytes already in some set.
func goText(vr dataelem.VR, value any) (string, bool) {
	switch value.(type) {
	case string, []string, dataelem.PersonName, []dataelem.PersonName:
	default:
		return "", false
	}
	b, err := dataelem.ValueBytes(vr, value)
	if err != nil || !utf8.Valid(b) {
		return "", false
	}
	return string(b), true
}

// text returns the bytes a text element of ds is written with, given the
// bytes ValueBytes rendered: Go text encoded in the scope's set (or UTF-8
// when the scope is re-declared), and bytes held in the old set re-encoded
// as UTF-8 when it is. Anything else is returned as it is.
//
// A value re-encoded loses its trailing spaces first. They are padding
// (PS3.5 6.2), insignificant in every text VR, and kept they would come out
// at a new length the writer pads again: "Hôpital " read from a Latin-1 file
// became "Hôpital" and two spaces in UTF-8.
func (c *textConverter) text(ds *dataset.Dataset, vr dataelem.VR, value any, rendered []byte) []byte {
	if c == nil || !dataelem.IsCharacterSetVR(vr) {
		return rendered
	}
	scope := c.scopes[ds]
	if scope == nil {
		return rendered
	}
	if text, ok := scope.textOf(vr, value); ok {
		if charset.IsASCII(text) || scope.upgrade {
			return []byte(text)
		}
		text = strings.TrimRight(text, " ")
		if c.opts.UnencodableText == Replace {
			text = replaceMisfits(text, scope.terms)
		}
		ctx := config.WithWritingValidationMode(context.Background(), config.IGNORE)
		encoded, err := charset.EncodeStringWithContext(ctx, text, scope.encodings)
		if err != nil {
			return rendered
		}
		return encoded
	}
	// ASCII bytes are the same in UTF-8, unless an escape sequence makes
	// them something else: JIS X 0208 under ISO 2022 IR 87 is 7-bit.
	if !scope.upgrade || charset.IsASCII(rendered) && !strings.ContainsRune(string(rendered), rune(charset.ESC)) {
		return rendered
	}
	delimiters := charset.DefaultTextDelimiters
	if vr == dataelem.PN {
		delimiters = charset.PersonNameDelimiters
	}
	decoded, err := charset.DecodeBytes(bytes.TrimRight(rendered, " "), scope.encodings, delimiters)
	if err != nil {
		return rendered
	}
	return []byte(decoded)
}

// replaceMisfits writes "?" for each character the declaration cannot hold,
// judged as CanEncode judges it, so that no declaration is ASCII here too.
func replaceMisfits(text string, terms []string) string {
	var b strings.Builder
	fits := map[rune]bool{}
	for _, r := range text {
		ok, seen := fits[r]
		if !seen {
			ok, _ = charset.CanEncode(string(r), terms)
			fits[r] = ok
		}
		if ok {
			b.WriteRune(r)
		} else {
			b.WriteByte('?')
		}
	}
	return b.String()
}

// declaration returns the Specific Character Set element ds is written with
// when its scope was re-declared ISO_IR 192 and ds owns it, and whether it
// replaces one ds has (false: it is added).
func (c *textConverter) declaration(ds *dataset.Dataset) (*DataElement, bool) {
	if c == nil {
		return nil, false
	}
	scope := c.scopes[ds]
	if scope == nil || !scope.upgrade || scope.owner != ds {
		return nil, false
	}
	return &DataElement{Tag: specificCharacterSetTag, VR: "CS", Value: []byte(utf8Term), Length: uint32(len(utf8Term))}, scope.declared
}
