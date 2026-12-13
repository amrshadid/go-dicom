package filereader

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"math"
	"os"

	"github.com/amrshadid/go-dicom/config"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/hooks"
	fileparse "github.com/amrshadid/go-dicom/internal/filereader"
	"github.com/amrshadid/go-dicom/internal/inflate"
	"github.com/amrshadid/go-dicom/internal/original"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
)

// The parser itself is internal/filereader, which imports nothing that
// builds a data set or decodes pixels, so that filereader/attributes can give
// it alone to a program that reads attributes. These are its types under
// the names they have always had here: an alias is the same type, so a
// value from one package is a value of the other.

// FileMetaInfo contains DICOM file meta header information.
type FileMetaInfo = fileparse.FileMetaInfo

// ReadOptions choose how ReadDICOMFileWithOptions reads a file.
type ReadOptions = fileparse.ReadOptions

// DataElementValue is one data element as it was read: its tag, VR,
// length and value bytes, the items of a sequence, and where it is.
type DataElementValue = fileparse.DataElementValue

// ElementPosition is where a data element sits in the bytes it was read
// from, so that a decoded attribute can be tied back to them.
type ElementPosition = fileparse.ElementPosition

// FragmentPosition is one item of encapsulated pixel data: an (FFFE,E000)
// tag, a 4-byte length, and that many bytes.
type FragmentPosition = fileparse.FragmentPosition

// SequenceItemValue is a single item within a Sequence (SQ) element,
// holding the data elements nested inside that item.
type SequenceItemValue = fileparse.SequenceItemValue

// ValueTooLongError is a value refused because it states more bytes than
// ReadOptions.MaxValueLength.
type ValueTooLongError = fileparse.ValueTooLongError

// TagOrderViolation is a data element whose tag is not greater than the tag of
// the element before it in the same data set (PS3.5 7.1), as
// DICOMFile.TagOrderViolations lists them.
type TagOrderViolation = fileparse.TagOrderViolation

// ErrValueTooLong is what a read refused by ReadOptions.MaxValueLength
// matches with errors.Is.
var ErrValueTooLong = fileparse.ErrValueTooLong

// Visit is a data element ReadOptions.Visit is shown, with the sequences
// and items it is inside.
type Visit = fileparse.Visit

// VisitStep is one level of a Visit's path: a sequence and its item.
type VisitStep = fileparse.VisitStep

// VisitAction is what ReadOptions.Visit decides for an element:
// VisitKeep or VisitDiscard.
type VisitAction = fileparse.VisitAction

// The decisions ReadOptions.Visit returns.
const (
	VisitKeep    = fileparse.VisitKeep
	VisitDiscard = fileparse.VisitDiscard
)

// ErrStopVisit, returned by ReadOptions.Visit, ends the read without an
// error; DICOMFile.Stopped is then set.
var ErrStopVisit = fileparse.ErrStopVisit

// ReadErrorKind says what went wrong with a read, as one of a fixed set, so
// that a program can decide what to do, and log what happened, without the
// text of an error that was built from a file it does not trust. ErrorKind
// gives it, and String is a fixed phrase with nothing of the file in it.
type ReadErrorKind = fileparse.ReadErrorKind

// ReadError is a read's error with its kind. Its Error is the message the
// read has always given, which can quote what the file held; use the kind's
// String where the file is not trusted.
type ReadError = fileparse.ReadError

// The kinds of read failure.
const (
	ReadErrorUnclassified     = fileparse.ReadErrorUnclassified
	ReadErrorTruncated        = fileparse.ReadErrorTruncated
	ReadErrorBadPreamble      = fileparse.ReadErrorBadPreamble
	ReadErrorBadFileMeta      = fileparse.ReadErrorBadFileMeta
	ReadErrorMalformedElement = fileparse.ReadErrorMalformedElement
	ReadErrorNestingTooDeep   = fileparse.ReadErrorNestingTooDeep
	ReadErrorBadDeflate       = fileparse.ReadErrorBadDeflate
	ReadErrorValueTooLong     = fileparse.ReadErrorValueTooLong
	ReadErrorHeaderTooLarge   = fileparse.ReadErrorHeaderTooLarge
)

// The sentinels errors.Is finds in a read's error. ErrValueTooLong and
// ErrHeaderTooLarge are the sentinels of the two limits.
var (
	ErrTruncated        = fileparse.ErrTruncated
	ErrBadPreamble      = fileparse.ErrBadPreamble
	ErrBadFileMeta      = fileparse.ErrBadFileMeta
	ErrMalformedElement = fileparse.ErrMalformedElement
	ErrNestingTooDeep   = fileparse.ErrNestingTooDeep
	ErrBadDeflate       = fileparse.ErrBadDeflate
)

// ErrorKind says what kind of failure a read's error is.
func ErrorKind(err error) ReadErrorKind { return fileparse.ErrorKind(err) }

// HeaderTooLargeError is a read that ended because the tree it had parsed
// would have passed ReadOptions.MaxHeaderBytes.
type HeaderTooLargeError = fileparse.HeaderTooLargeError

// ErrHeaderTooLarge is what a read refused by ReadOptions.MaxHeaderBytes
// matches with errors.Is.
var ErrHeaderTooLarge = fileparse.ErrHeaderTooLarge

// ElementCost and ItemCost are what ReadOptions.MaxHeaderBytes counts for a
// data element and for a sequence item, besides the bytes of its value.
const (
	ElementCost = fileparse.ElementCost
	ItemCost    = fileparse.ItemCost
)

// UndefinedLength is the DICOM sentinel value (0xFFFFFFFF) used in the Value
// Length field to indicate that an element's extent is delimited by a
// Sequence/Item Delimitation Item rather than stated up front. It is legal for
// Sequences (SQ) and for encapsulated Pixel Data. See PS3.5 Section 7.1.
const UndefinedLength uint32 = fileparse.UndefinedLength

// MaxSequenceDepth bounds how deeply nested sequences may be parsed. Real
// DICOM objects nest a handful of levels at most; the limit stops a crafted or
// corrupt file from driving unbounded recursion.
const MaxSequenceDepth = fileparse.MaxSequenceDepth

// UnknownVRBulkLength is how long a value of no known VR may be and still
// be read when bulk data is skipped. Such a value is often a line of text.
const UnknownVRBulkLength = fileparse.UnknownVRBulkLength

// DeflatedExplicitVRLittleEndianUID is the transfer syntax whose data set is
// DEFLATE-compressed after the file meta header (PS3.5 Annex A.5).
const DeflatedExplicitVRLittleEndianUID = fileparse.DeflatedExplicitVRLittleEndianUID

// MaxInflatedDatasetSize bounds how far a deflated data set may expand.
//
// DEFLATE reaches ratios above 1000:1 on repetitive input, so a small file can
// otherwise expand without limit. 256 MiB is far above any legitimate DICOM
// data set while keeping a hostile one cheap to reject.
const MaxInflatedDatasetSize int64 = fileparse.MaxInflatedDatasetSize

// DCMFileReader reads DICOM files.
type DCMFileReader struct {
	parser       *fileparse.Reader
	settings     *config.Settings // Configuration settings for reading behavior
	hookChain    *hooks.HookChain // Hook chain for element processing
	elementCount int              // Count of elements read
}

// NewDCMFileReader creates a new DICOM file reader.
func NewDCMFileReader(reader filebase.Reader) *DCMFileReader {
	return &DCMFileReader{
		parser:       fileparse.NewReader(reader),
		settings:     config.Get(),         // Load global configuration settings
		hookChain:    hooks.NewHookChain(), // Initialize empty hook chain
		elementCount: 0,
	}
}

// ReadPreamble reads the 128-byte DICOM preamble.
func (dfr *DCMFileReader) ReadPreamble() error { return dfr.parser.ReadPreamble() }

// ReadDICMPrefix reads and validates the "DICM" magic string.
func (dfr *DCMFileReader) ReadDICMPrefix() error { return dfr.parser.ReadDICMPrefix() }

// ReadFileMetaInformationGroupLength reads the File Meta Information Group Length (0002,0000).
func (dfr *DCMFileReader) ReadFileMetaInformationGroupLength() (uint32, error) {
	return dfr.parser.ReadFileMetaInformationGroupLength()
}

// ReadFileMetaInfo reads the DICOM file meta information.
func (dfr *DCMFileReader) ReadFileMetaInfo() (*FileMetaInfo, error) {
	return dfr.parser.ReadFileMetaInfo()
}

// ReadTag reads a DICOM tag (4 bytes: group + element).
func (dfr *DCMFileReader) ReadTag() (tag.Tag, error) { return dfr.parser.ReadTag() }

// ReadDataElement reads a data element, including any nested sequence content.
func (dfr *DCMFileReader) ReadDataElement(explicitVR bool) (*DataElementValue, error) {
	return dfr.parser.ReadDataElement(explicitVR)
}

// GetPosition returns the current position in the file.
func (dfr *DCMFileReader) GetPosition() int64 { return dfr.parser.GetPosition() }

// GetFileMetaInfo returns the file meta information.
func (dfr *DCMFileReader) GetFileMetaInfo() *FileMetaInfo { return dfr.parser.GetFileMetaInfo() }

// TextEncodings returns the character encodings in force for the text of a
// data set: those its Specific Character Set (0008,0005) declares, or, when
// it has none, inherited, which is what the data set it is an item of uses
// (PS3.3 C.12.1.1.2). Pass nil for the top of a file. The result is what
// DecodeText takes.
//
// It is for a program that shows the elements of a DICOMFile as they are in
// the file. GetDataset applies the same rules and returns text already
// decoded.
func TextEncodings(elements []*DataElementValue, inherited []string) []string {
	return fileparse.TextEncodings(elements, inherited)
}

// DecodeText returns a value of the given VR as UTF-8 text, decoded under
// encodings as TextEncodings returns them. Only the VRs a character set
// applies to are decoded with it; a UI or a DA is in the default repertoire
// whatever the data set declares. A value that does not decode is returned
// as it is.
func DecodeText(vr string, value []byte, encodings []string) string {
	return fileparse.DecodeText(vr, value, encodings)
}

// ReadDICOMFileWithOptions is ReadDICOMFile with a choice of how to read:
// see ReadOptions. It is ReadContext with context.Background().
func ReadDICOMFileWithOptions(reader filebase.Reader, options ReadOptions) (*DICOMFile, error) {
	return ReadContext(context.Background(), reader, options)
}

// ReadContext is ReadDICOMFileWithOptions under ctx, which can end the read:
// once ctx is done the read returns its error, context.Canceled or
// context.DeadlineExceeded (errors.Is), and no file. The parser looks at ctx
// every 256 elements and every megabyte of value bytes it copies, so a read
// of a gigabyte stops within milliseconds of a cancel, and the looks cost
// nothing a benchmark can see. A ctx that cannot be canceled is not looked
// at at all.
//
// ctx also carries what it carried before: the logger config.WithLogger put
// in it is where the read logs when options.Logger is nil. GetDataset, later,
// logs where the read did, and is not ended by ctx.
func ReadContext(ctx context.Context, reader filebase.Reader, options ReadOptions) (*DICOMFile, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	// The logger travels in a context rather than through a global, so two
	// reads at once each log where they were told to (config.WithLogger),
	// and GetDataset, later, logs where the read did.
	ctx = config.WithLogger(ctx, options.Logger)
	parsed, err := fileparse.Read(ctx, reader, options)
	if err != nil {
		return nil, err
	}
	// What the file keeps is the logger; a cancel after the read has
	// nothing of it to end.
	if ctx.Done() != nil {
		ctx = context.WithoutCancel(ctx)
	}
	return &DICOMFile{
		FileMetaInfo:    parsed.FileMetaInfo,
		DataElements:    parsed.DataElements,
		ExplicitVR:      parsed.ExplicitVR,
		IsLittleEndian:  parsed.IsLittleEndian,
		HasPreamble:     parsed.HasPreamble,
		Preamble:        parsed.Preamble,
		MetaElements:    parsed.MetaElements,
		MetaGroupLength: parsed.MetaGroupLength,
		DataSetOffset:   parsed.DataSetOffset,
		Deflated:        parsed.Deflated,
		Warnings:        parsed.Warnings,
		ctx:             ctx,

		TagOrderViolations:     parsed.TagOrderViolations,
		TagOrderViolationCount: parsed.TagOrderViolationCount,
		Truncated:              parsed.Truncated,
		endsInsideAnElement:    parsed.EndsInsideAnElement,
		Overrun:                parsed.Overrun,
		Stopped:                parsed.Stopped,
	}, nil
}

// DeclaredCharacterSet is the Specific Character Set (0008,0005) the file
// declared, as it was read: its values as written, trimmed of padding, in
// order, and nil when the file has none. GetDataset decodes the text to
// UTF-8 and the data set it builds then says ISO_IR 192; the declaration the
// file made, which still governs the bytes of its UN and private values, is
// here.
func (df *DICOMFile) DeclaredCharacterSet() []string {
	return (&fileparse.File{DataElements: df.DataElements}).DeclaredCharacterSet()
}

// context carries the logger the file was read with, for what it does
// afterwards on the read's behalf: GetDataset and the character set
// methods. A DICOMFile not made by a read has none, and logs to
// config.Logger.
func (df *DICOMFile) context() context.Context {
	if df.ctx == nil {
		return context.Background()
	}
	return df.ctx
}

// RegisterHook registers a hook function at the specified processing level.
// Hooks allow custom processing of data elements during reading.
// Multiple hooks can be registered at the same level; they execute in order.
func (dfr *DCMFileReader) RegisterHook(level hooks.HookLevel, fn hooks.AdvancedHookFunc) error {
	if dfr.hookChain == nil {
		dfr.hookChain = hooks.NewHookChain()
	}
	return dfr.hookChain.RegisterHook(level, fn)
}

// GetHookChain returns the hook chain for this reader.
// Allows direct access for advanced hook chain operations.
func (dfr *DCMFileReader) GetHookChain() *hooks.HookChain {
	if dfr.hookChain == nil {
		dfr.hookChain = hooks.NewHookChain()
	}
	return dfr.hookChain
}

// GetElementCount returns the number of data elements that have been read.
func (dfr *DCMFileReader) GetElementCount() int {
	return dfr.elementCount
}

// ProcessElementThroughHooks converts a raw DataElementValue to DataElement and processes it
// through the registered hook chain. This allows custom processing at various stages
// (PreValidation, PostValidation, PreCompression, PostCompression, etc.).
// Returns the processed element or an error if hook processing fails.
func (dfr *DCMFileReader) ProcessElementThroughHooks(elem *DataElementValue) (*dataelem.DataElement, error) {
	if elem == nil {
		return nil, fmt.Errorf("element cannot be nil")
	}

	// Create DataElement from raw value (elem.Tag is already tag.Tag)
	dataElem := dataelem.NewDataElement(elem.Tag, dataelem.VR(elem.VR), elem.Value)
	if dataElem == nil {
		return nil, fmt.Errorf("failed to create data element from tag %s", elem.Tag.String())
	}

	// Process through hook chain at PostValidation level by default
	// This allows hooks to access the converted element
	if dfr.hookChain != nil && dfr.hookChain.HookCount() > 0 {
		processed, err := dfr.hookChain.ExecuteHooks(dataElem, hooks.PostValidation)
		if err != nil {
			return nil, fmt.Errorf("hook processing failed for tag %s: %w", elem.Tag.String(), err)
		}
		if processed != nil {
			dataElem = processed
		}
	}

	// Increment element count after successful processing
	dfr.elementCount++

	return dataElem, nil
}

// ConvertRawDataElement converts a raw data element using hooks.
// This integrates with the hooks system for custom VR lookup and value conversion.
//
// Deprecated: nothing runs the raw element callbacks of package hooks, so
// the result has no use in this library.
func ConvertRawDataElement(elem *DataElementValue, encoding string) (*hooks.RawDataElement, error) {
	if elem == nil {
		return nil, fmt.Errorf("element cannot be nil")
	}

	// Convert to RawDataElement format
	vrPtr := &elem.VR
	raw := &hooks.RawDataElement{
		Tag:   elem.Tag.String(),
		VR:    vrPtr,
		Value: elem.Value,
	}

	return raw, nil
}

// DICOMFile is a parsed DICOM file: preamble, meta header, and dataset.
type DICOMFile struct {
	FileMetaInfo   *FileMetaInfo
	DataElements   []*DataElementValue
	ExplicitVR     bool
	IsLittleEndian bool

	// HasPreamble reports whether the file began with the 128-byte preamble and
	// the DICM prefix. False means a raw data set with no file meta header,
	// whose encoding is judged from its first element (ExplicitVR,
	// IsLittleEndian).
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
	// retired tags, VR mismatches, truncated meta elements, and data elements
	// that repeat the tag before them or follow a greater one, which PS3.5 7.1
	// does not allow, in the data set and in each sequence item). Parsing
	// continues past these; inspect the slice to surface them.
	Warnings []string

	// TagOrderViolations are the data elements, up to a thousand, whose tag is
	// not greater than the tag of the element before them in the same data set
	// or sequence item (PS3.5 7.1), in the order read; TagOrderViolationCount
	// counts them all, so a count above the length means some were not kept.
	// Each is also among Warnings, in words. A program that acts on the order
	// reads these and not the text of a warning.
	TagOrderViolations     []TagOrderViolation
	TagOrderViolationCount int

	// Truncated reports that the file ended inside an element, or inside a
	// sequence. An element cut short is not in DataElements; a sequence cut
	// short holds the items that were whole before the cut and none after,
	// so it is not the sequence the file meant. Each is also among Warnings,
	// in words; a program that acts on it reads this and not their text.
	Truncated bool

	// Overrun reports that an element ran past the end of the item holding
	// it, or an item past the end of its sequence, once read or as
	// declared (an item claiming more than its sequence has left is read
	// to the sequence's end, and this is set), or elements that follow a
	// stray delimitation item at the top level: the lengths do not
	// describe the bytes. Reading goes on, as pydicom's does, and what came
	// after may have been read from the wrong place. Each is also among
	// Warnings, in words; a program that acts on it reads this and not
	// their text.
	Overrun bool

	// Stopped reports that ReadOptions.Visit ended the read with
	// ErrStopVisit, before the end of the data set.
	Stopped bool

	// ctx carries the logger the file was read with; see context.
	ctx context.Context

	// endsInsideAnElement is the read's File.EndsInsideAnElement, answered
	// by fileparse.EndsInsideAnElementOf.
	endsInsideAnElement bool
}

func init() {
	fileparse.EndsInsideAnElementOf = func(df any) bool {
		f, ok := df.(*DICOMFile)
		return ok && f != nil && f.endsInsideAnElement
	}
}

// GetDataset converts the parsed file into a Dataset, recursively materializing
// any nested sequences as sequence.Sequence values holding child Datasets.
func (df *DICOMFile) GetDataset() *dataset.Dataset {
	return df.dataset(false)
}

// GetDatasetWithValuesInFile is GetDataset for a file read with
// ReadOptions.SkipBulkData, keeping where each skipped value is: its element
// holds a dataelem.ValueInFile instead of nothing. filewriter, given the file
// as its value source, writes the data set back whole with the bytes copied
// from the file, so an image can be rewritten without its pixels in memory.
//
// A deflated file is refused: the offsets of its values count inflated bytes,
// which are not in the file to be copied from (PS3.5 A.5), and a writer given
// the file as its source would copy the wrong bytes. GetDatasetWithValuesIn
// takes the file and returns the source to give the writer, which for a
// deflated file inflates the stream as the values are asked for.
func (df *DICOMFile) GetDatasetWithValuesInFile() (*dataset.Dataset, error) {
	if df.Deflated {
		return nil, fmt.Errorf("the data set is deflated (%s), so its values are not in the file "+
			"to be copied from; use GetDatasetWithValuesIn, which gives the source that has them",
			DeflatedExplicitVRLittleEndianUID)
	}
	return df.dataset(true), nil
}

// GetDatasetWithValuesIn is GetDatasetWithValuesInFile for a file of either
// kind: file is the file the data set was read from with
// ReadOptions.SkipBulkData, and the second result is the source to give
// filewriter's SetValueSource, which holds the bytes the values in the data set
// refer to.
//
// For a file that is not deflated the source is file itself. For a deflated
// one it is a source of the inflated data set, the bytes the offsets count
// (DICOMFile.Deflated), made by inflating the file's DEFLATE stream when a
// range is asked for. A writer copying values in increasing order, as filewriter
// does, inflates the stream once, whatever the number of values, and the memory
// is a window of the stream and not the data set: a deflated file with a 200 MB
// value is rewritten in a few megabytes. A range that lies behind the current
// position starts the inflating again from the start of the data set. The
// source is safe for one call at a time, so concurrent use serializes.
//
//	df, _ := filereader.ReadDICOMFileWithOptions(filebase.NewFileReader(in),
//		filereader.ReadOptions{SkipBulkData: true})
//	ds, source, err := df.GetDatasetWithValuesIn(in)
//	// ... change the attributes of ds ...
//	w.SetValueSource(source, df.IsLittleEndian)
func (df *DICOMFile) GetDatasetWithValuesIn(file io.ReaderAt) (*dataset.Dataset, io.ReaderAt, error) {
	if file == nil {
		return nil, nil, fmt.Errorf("the file the data set was read from is needed to copy its values from")
	}
	return df.dataset(true), df.ValueSource(file), nil
}

// ValueSource returns where the bytes that the offsets of the file's elements
// count are, given the file it was read from: file itself, or for a deflated
// file a source of the inflated data set that reads it by inflating the
// stream (see GetDatasetWithValuesIn). It is what FrameRanges and FrameReader
// take as src, and what a program that reads values by Position.ValueOffset
// reads them from.
func (df *DICOMFile) ValueSource(file io.ReaderAt) io.ReaderAt {
	if !df.Deflated {
		return file
	}
	section := io.NewSectionReader(file, df.DataSetOffset, math.MaxInt64-df.DataSetOffset)
	return inflate.NewSource(inflate.OpenUnmeasured(section, 0, MaxInflatedDatasetSize))
}

// dataset builds the data set, with values left in the file as references
// when inFile is set and as nothing otherwise.
func (df *DICOMFile) dataset(inFile bool) *dataset.Dataset {
	// Character set decisions are recorded on the file, not only logged: a
	// caller writing the data set back is the one who needs to know a guess was
	// made. GetDataset may be called more than once, so each is recorded once.
	ds := elementsToDataset(df.context(), df.DataElements, nil, inFile, func(warning string) {
		for _, existing := range df.Warnings {
			if existing == warning {
				return
			}
		}
		config.LoggerFromContext(df.context()).Warn("filereader: " + warning)
		df.Warnings = append(df.Warnings, warning)
	})

	// The transfer syntax lives in the file meta header, which is not part of
	// the data set. Carrying it across is what lets pixel access know whether
	// PixelData is raw or encapsulated, and which codec to use.
	if df.FileMetaInfo != nil {
		ds.SetTransferSyntaxUID(df.FileMetaInfo.TransferSyntaxUID)
	}
	// How it was encoded goes with it, item by item, for a writer that keeps
	// the file as it was (filewriter.WriteOptions.Preserve).
	recordSource(ds, df.DataElements, df.DataSetTransferSyntax(), df.foundEncoding(), false)
	return ds
}

// DataSetTransferSyntax is the transfer syntax the data set was read in: the
// one the file meta names, or for a file with no meta, or a meta without
// (0002,0010), the encoding the reader found its data set in.
func (df *DICOMFile) DataSetTransferSyntax() string {
	if df.FileMetaInfo != nil && df.FileMetaInfo.TransferSyntaxUID != "" {
		return df.FileMetaInfo.TransferSyntaxUID
	}
	return df.foundEncoding()
}

// foundEncoding is the uncompressed transfer syntax whose encoding the
// reader read the data set in, whatever syntax the file meta names
// (dataset.SourceEncoding.Encoding).
func (df *DICOMFile) foundEncoding() string {
	switch {
	case !df.IsLittleEndian:
		return uid.BigEndianTransferSyntax().String()
	case df.ExplicitVR:
		return uid.ExplicitVRLittleEndian().String()
	default:
		return uid.ImplicitVRLittleEndian().String()
	}
}

// recordSource records on ds, built from elements, how it was encoded, and
// on each item below it: the syntax, the character set it declared, and for
// an item whether it was delimited. The elements' own encodings were
// recorded as each was built (attachOriginal).
func recordSource(ds *dataset.Dataset, elements []*DataElementValue, syntax, encoding string, undefinedLength bool) {
	ds.SetSourceEncoding(dataset.SourceEncoding{
		TransferSyntaxUID: syntax,
		Encoding:          encoding,
		CharacterSet:      (&fileparse.File{DataElements: elements}).DeclaredCharacterSet(),
		UndefinedLength:   undefinedLength,
	})
	for _, e := range elements {
		if e.Items == nil {
			continue
		}
		elem, ok := ds.Get(e.Tag)
		if !ok {
			continue
		}
		seq, ok := elem.GetValue().(*sequence.Sequence)
		if !ok || seq.Length() != len(e.Items) {
			continue
		}
		for i, item := range e.Items {
			child, err := seq.Get(i)
			if err != nil {
				continue
			}
			if childDS, ok := child.(*dataset.Dataset); ok {
				recordSource(childDS, item.Elements, syntax, encoding, item.DeclaredLength == UndefinedLength)
			}
		}
	}
}

// attachOriginal records on elem, built from the element read as source, how
// the file encoded it. source is nil for an element the reader added.
func attachOriginal(elem *dataelem.DataElement, source *DataElementValue) {
	if source == nil {
		original.Attach(elem, original.Element{Added: true})
		return
	}
	attachOriginalAs(elem, source, source.Value)
}

// attachOriginalAs is attachOriginal with raw, a copy of source's value
// bytes, as the bytes read.
func attachOriginalAs(elem *dataelem.DataElement, source *DataElementValue, raw []byte) {
	original.Attach(elem, original.Element{
		Raw:             raw,
		VR:              source.WrittenVR,
		UndefinedLength: source.UndefinedLength,
	})
}

// elementsToDataset builds a Dataset from parsed elements, descending into
// sequence items and decoding text into UTF-8.
//
// The decoding, and what the data set then declares, is fileparse.DecodeItem,
// which attributes.DICOMJSON reads the same elements through, so a data set and
// the JSON of the same file cannot disagree about the text.
//
// inherited is the character set in force from the enclosing data set, which an
// item may override. Passing nil at the top level means "read it from these
// elements". inFile keeps a skipped value as a dataelem.ValueInFile. warn records
// a decision the caller should know about; it may be nil.
func elementsToDataset(ctx context.Context, elements []*DataElementValue, inherited []string, inFile bool, warn func(string)) *dataset.Dataset {
	ds := dataset.NewDataset()
	item := fileparse.DecodeItem(ctx, elements, inherited, warn)

	for _, d := range item.Elements {
		if d.Source != nil && fileparse.IsSequenceElement(d.Source) {
			seq := sequence.New()
			for _, child := range d.Source.Items {
				_ = seq.Append(elementsToDataset(ctx, child.Elements, item.Encodings, inFile, warn))
			}
			_ = ds.AddSequenceWithContext(ctx, d.Tag, seq)
			if elem, ok := ds.Get(d.Tag); ok {
				attachOriginal(elem, d.Source)
			}
			continue
		}

		var elem *dataelem.DataElement
		if inFile && d.Source != nil && d.Source.ValueSkipped {
			elem = dataelem.NewDataElement(d.Tag, dataelem.VR(d.VR), valueInFile(d.Source))
		} else if d.Source != nil && original.SameBytes(d.Value, d.Source.Value) && !dataelem.IsBinaryVR(dataelem.VR(d.VR)) {
			// Text that decodes to itself is the bytes read. GetDataset builds
			// a data set each time it is called, and each gets text of its
			// own, as it did when every text value was decoded into new
			// bytes: an edit made in place to one data set's text does not
			// show in another's. The copy is also what the element records
			// as read, so it still reads as unchanged.
			own := bytes.Clone(d.Value)
			elem = dataelem.NewDataElement(d.Tag, dataelem.VR(d.VR), own)
			attachOriginalAs(elem, d.Source, own)
			_ = ds.AddWithContext(ctx, elem)
			continue
		} else {
			elem = dataelem.NewDataElement(d.Tag, dataelem.VR(d.VR), d.Value)
		}
		attachOriginal(elem, d.Source)
		_ = ds.AddWithContext(ctx, elem)
	}
	return ds
}

// valueInFile is where a skipped value's bytes are.
func valueInFile(elem *DataElementValue) dataelem.ValueInFile {
	offset, length := fileparse.ValueExtent(elem)
	return dataelem.ValueInFile{Offset: offset, Length: length}
}

// ReadDICOMFile reads an entire DICOM file.
func ReadDICOMFile(reader filebase.Reader) (*DICOMFile, error) {
	return ReadDICOMFileWithOptions(reader, ReadOptions{})
}

// ReadFile reads the DICOM file at path under ctx, as ReadContext reads one,
// and closes it. A file read with options.SkipBulkData leaves its bulk values
// in the file; to write them back, open it again and give it to
// GetDatasetWithValuesIn.
func ReadFile(ctx context.Context, path string, options ReadOptions) (*DICOMFile, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return ReadContext(ctx, filebase.NewFileReader(f), options)
}
