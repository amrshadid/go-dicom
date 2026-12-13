package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	vrfacts "github.com/amrshadid/go-dicom/internal/vr"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/values"
)

// showSchemaVersion is the version of the document `show --json` prints. It
// goes up when a field is renamed, removed or changes meaning; a field added
// does not change it.
const showSchemaVersion = 1

// showDocument is a file as `show --json` describes it: what it holds and
// where each part of it sits.
type showDocument struct {
	SchemaVersion int    `json:"schemaVersion"`
	File          string `json:"file"`
	Size          int64  `json:"size"`
	// Preamble is false for a bare data set, which has no preamble, prefix
	// or file meta group.
	Preamble       bool         `json:"preamble"`
	Regions        []showRegion `json:"regions"`
	TransferSyntax showSyntax   `json:"transferSyntax"`
	// OffsetsRelativeTo is "file", or "inflatedDataSet" for the elements of
	// a deflated data set, which are read after inflating it.
	OffsetsRelativeTo string        `json:"offsetsRelativeTo"`
	FileMeta          []showElement `json:"fileMeta"`
	DataSet           []showElement `json:"dataSet"`
	Warnings          []string      `json:"warnings"`
	// Video is what the stream of a video (MPEG-2, H.264, H.265) holds, as
	// video.Probe reads it; absent for any other file.
	Video *showVideo `json:"video,omitempty"`
}

// showRegion is a part of a Part 10 file, from offset up to endOffset.
type showRegion struct {
	Name      string `json:"name"`
	Offset    int64  `json:"offset"`
	EndOffset int64  `json:"endOffset"`
}

// showSyntax is how the data set is encoded.
type showSyntax struct {
	UID          string `json:"uid"`
	ExplicitVR   bool   `json:"explicitVR"`
	LittleEndian bool   `json:"littleEndian"`
	Deflated     bool   `json:"deflated"`
}

// showElement is a data element and its bytes.
type showElement struct {
	Tag     string `json:"tag"`
	Keyword string `json:"keyword"`
	Name    string `json:"name"`
	VR      string `json:"vr"`
	VM      int    `json:"vm"`
	// Value is the value as text. It is absent for a sequence and for
	// binary values, which are given by their position alone.
	Value *string `json:"value,omitempty"`

	TagOffset int64 `json:"tagOffset"`
	// VROffset is null when the element has no VR in the file.
	VROffset     *int64 `json:"vrOffset"`
	LengthOffset int64  `json:"lengthOffset"`
	LengthSize   int    `json:"lengthSize"`
	ValueOffset  int64  `json:"valueOffset"`
	// ValueLength counts the bytes from valueOffset to the end of the
	// content. A delimiter that closes it is not part of it.
	ValueLength     int64 `json:"valueLength"`
	UndefinedLength bool  `json:"undefinedLength"`
	EndOffset       int64 `json:"endOffset"`

	// PrivateCreator is the creator of a private data element's block
	// (PS3.5 7.8.1), and PrivateName the private dictionary's name for it
	// when the dictionary knows it; both are absent for other elements.
	PrivateCreator string `json:"privateCreator,omitempty"`
	PrivateName    string `json:"privateName,omitempty"`
	// VRSource is "implicit-unknown" when vr is empty: the file states no
	// VR and no dictionary has one.
	VRSource string `json:"vrSource,omitempty"`

	Items     []showItem     `json:"items,omitempty"`
	Fragments []showFragment `json:"fragments,omitempty"`
	Delimiter *showDelimiter `json:"delimiter,omitempty"`
}

// showItem is an item of a sequence.
type showItem struct {
	Tag             string         `json:"tag"`
	TagOffset       int64          `json:"tagOffset"`
	LengthOffset    int64          `json:"lengthOffset"`
	LengthSize      int            `json:"lengthSize"`
	ValueOffset     int64          `json:"valueOffset"`
	ValueLength     int64          `json:"valueLength"`
	UndefinedLength bool           `json:"undefinedLength"`
	EndOffset       int64          `json:"endOffset"`
	Elements        []showElement  `json:"elements"`
	Delimiter       *showDelimiter `json:"delimiter,omitempty"`
}

// showFragment is an item of encapsulated pixel data.
type showFragment struct {
	Tag         string `json:"tag"`
	TagOffset   int64  `json:"tagOffset"`
	ValueOffset int64  `json:"valueOffset"`
	ValueLength int64  `json:"valueLength"`
	EndOffset   int64  `json:"endOffset"`
}

// showDelimiter is an Item or Sequence Delimitation Item: a tag and a
// 4-byte length of zero.
type showDelimiter struct {
	Tag       string `json:"tag"`
	TagOffset int64  `json:"tagOffset"`
	EndOffset int64  `json:"endOffset"`
}

// writeShowJSON reads path and writes its description to out.
func writeShowJSON(out io.Writer, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	// The document gives bulk values by their position alone, so they are
	// left in the file: memory follows the metadata, not the image (#274).
	df, err := filereader.ReadContext(fileContext(), filebase.NewFileReader(f), filereader.ReadOptions{SkipBulkData: true})
	if err != nil {
		return err
	}

	doc := describeFile(df, path, info.Size())
	if in, err := probeVideoOf(df, f); err != nil {
		doc.Warnings = append(doc.Warnings, "the video stream cannot be read: "+err.Error())
	} else if in != nil {
		doc.Video = showVideoOf(in)
	}
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	encoder.SetEscapeHTML(false)
	return encoder.Encode(doc)
}

// describeFile is the document for a file that has been read.
func describeFile(df *filereader.DICOMFile, path string, size int64) showDocument {
	doc := showDocument{
		SchemaVersion:     showSchemaVersion,
		File:              path,
		Size:              size,
		Preamble:          df.HasPreamble,
		OffsetsRelativeTo: "file",
		FileMeta:          []showElement{},
		Warnings:          append([]string{}, df.Warnings...),
		TransferSyntax: showSyntax{
			ExplicitVR: df.ExplicitVR, LittleEndian: df.IsLittleEndian, Deflated: df.Deflated,
		},
	}
	if df.FileMetaInfo != nil {
		doc.TransferSyntax.UID = df.FileMetaInfo.TransferSyntaxUID
	}
	if df.HasPreamble {
		doc.Regions = append(doc.Regions,
			showRegion{"preamble", 0, 128},
			showRegion{"prefix", 128, 132},
			showRegion{"fileMeta", 132, df.DataSetOffset})
		if df.MetaGroupLength != nil {
			doc.FileMeta = append(doc.FileMeta, describeElements([]*filereader.DataElementValue{df.MetaGroupLength}, nil)...)
		}
		doc.FileMeta = append(doc.FileMeta, describeElements(df.MetaElements, nil)...)
	}
	doc.Regions = append(doc.Regions, showRegion{"dataSet", df.DataSetOffset, size})
	if df.Deflated {
		doc.OffsetsRelativeTo = "inflatedDataSet"
	}
	doc.DataSet = describeElements(df.DataElements, nil)
	return doc
}

// describeElements describes the elements of one data set. outer is the
// scope of the data set it is an item of, nil at the top.
func describeElements(elements []*filereader.DataElementValue, outer *displayScope) []showElement {
	scope := newDisplayScope(elements, outer)
	out := make([]showElement, 0, len(elements))
	for _, e := range elements {
		out = append(out, describeElement(e, scope))
	}
	return out
}

func describeElement(e *filereader.DataElementValue, scope *displayScope) showElement {
	p := e.Position
	vr := scope.vr(e)
	out := showElement{
		Tag:             e.Tag.String(),
		Keyword:         scope.keyword(e.Tag),
		Name:            scope.name(e.Tag),
		VR:              vr,
		TagOffset:       p.Offset,
		LengthOffset:    p.LengthOffset,
		LengthSize:      p.LengthSize,
		ValueOffset:     p.ValueOffset,
		UndefinedLength: e.UndefinedLength,
		EndOffset:       p.End,
	}
	if p.ExplicitVR {
		vr := p.Offset + 4
		out.VROffset = &vr
	}
	if creator, ok := scope.creator(e.Tag); ok {
		out.PrivateCreator = creator
		out.PrivateName = scope.privateName(e.Tag)
	}
	if vr == "" {
		out.VRSource = "implicit-unknown"
	}
	contentEnd := p.End
	if p.DelimiterOffset != 0 {
		contentEnd = p.DelimiterOffset
		out.Delimiter = &showDelimiter{tag.SequenceDelimiterTag.String(), p.DelimiterOffset, p.DelimiterOffset + 8}
	}
	out.ValueLength = contentEnd - p.ValueOffset

	switch {
	case e.VR == "SQ" || e.Items != nil:
		out.VM = 1
		out.Items = make([]showItem, 0, len(e.Items))
		for _, item := range e.Items {
			described := showItem{
				Tag:             tag.ItemTag.String(),
				TagOffset:       item.Offset,
				LengthOffset:    item.Offset + 4,
				LengthSize:      4,
				ValueOffset:     item.Offset + 8,
				UndefinedLength: item.DeclaredLength == filereader.UndefinedLength,
				EndOffset:       item.End,
				Elements:        describeElements(item.Elements, scope),
			}
			itemContentEnd := item.End
			if item.DelimiterOffset != 0 {
				itemContentEnd = item.DelimiterOffset
				described.Delimiter = &showDelimiter{tag.ItemDelimiterTag.String(), item.DelimiterOffset, item.DelimiterOffset + 8}
			}
			described.ValueLength = itemContentEnd - described.ValueOffset
			out.Items = append(out.Items, described)
		}
	case p.Fragments != nil:
		out.VM = 1
		for _, fragment := range p.Fragments {
			out.Fragments = append(out.Fragments, showFragment{
				tag.ItemTag.String(), fragment.Offset, fragment.ValueOffset,
				fragment.End - fragment.ValueOffset, fragment.End,
			})
		}
	case e.ValueSkipped:
		// Bulk data left in the file: one value, given by where it is.
		out.VM = 1
	default:
		value, vm, isText := displayValue(vr, e.Value, scope.encodings)
		out.VM = vm
		if isText {
			out.Value = &value
		}
	}
	return out
}

// displayValue is a value as text, how many values it holds, and whether
// it is one to show at all: bulk binary is given by its position alone.
func displayValue(vr string, raw []byte, encodings []string) (text string, vm int, show bool) {
	if len(raw) == 0 {
		// An empty value is no values. For a text or number VR that is an
		// empty string. For bulk binary nothing is shown, as when it holds
		// bytes: a reader told that such a VR never has a value should not
		// meet one because the element happens to be empty.
		return "", 0, !vrfacts.IsBinary(vr)
	}
	if text, vm, ok := formatNumbers(vr, raw); ok {
		return text, vm, true
	}
	if vrfacts.IsBinary(vr) {
		return "", 1, false
	}
	switch vr {
	case "":
		// Nobody knows what this is: the file states no VR and the
		// dictionary has none. It is shown when it reads as text, which is
		// often what it is, and given by its position when it does not:
		// bytes written out as a string are of no use to anyone.
		text := strings.TrimRight(string(raw), " \x00")
		for _, r := range text {
			if r == utf8.RuneError || (!unicode.IsPrint(r) && !unicode.IsSpace(r)) {
				return "", 1, false
			}
		}
		return text, 1, true
	}
	if vr == "AT" || vrfacts.IsBinaryNumber(vr) {
		// A number VR whose length is not a whole number of values.
		return "", 1, false
	}
	text = strings.TrimRight(decodeTextWithCharset(raw, vr, encodings), " \x00")
	if vrfacts.IsSingleValued(vr) {
		// One value whatever it holds: a backslash is text in these.
		return text, 1, true
	}
	return text, strings.Count(text, `\`) + 1, true
}

// formatNumbers is the values of a binary number VR as text, with a
// backslash between them as DICOM writes a list, and how many there are. It
// reports false for any other VR, and for a value that is not a whole number
// of values long.
//
// One function for both forms of show: the table printed a number only when
// there was exactly one, and `<6 bytes>` for three (#282).
func formatNumbers(vr string, raw []byte) (text string, count int, ok bool) {
	name := vr
	switch vr {
	case "US", "SS", "UL", "SL", "UV", "SV", "FL", "FD":
	case "AT":
		// A tag is the two unsigned words of its group and element.
		name = "US"
	default:
		return "", 0, false
	}
	size := vrfacts.ValueSize(vr)
	if len(raw) == 0 || len(raw)%size != 0 {
		return "", 0, false
	}
	// values.DecodeNumbers is the one decoder of a number.
	n, err := values.DecodeNumbers(name, raw, true)
	if err != nil {
		return "", 0, false
	}
	var texts []string
	switch {
	case vr == "AT":
		for i := 0; i+1 < len(n.Unsigned); i += 2 {
			texts = append(texts, tag.New(uint16(n.Unsigned[i]), uint16(n.Unsigned[i+1])).String())
		}
	case vr == "FL":
		for _, v := range n.Float {
			texts = append(texts, fmt.Sprint(float32(v)))
		}
	case vr == "FD":
		for _, v := range n.Float {
			texts = append(texts, fmt.Sprint(v))
		}
	case n.Signed != nil:
		for _, v := range n.Signed {
			texts = append(texts, fmt.Sprint(v))
		}
	default:
		for _, v := range n.Unsigned {
			texts = append(texts, fmt.Sprint(v))
		}
	}
	return strings.Join(texts, `\`), len(texts), true
}
