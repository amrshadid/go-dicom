// Package filereader (internal) is the DICOM file parser: the preamble, the File Meta
// group and the data set, read into the elements as the file holds them. It
// builds no data set and decodes no pixels, so it imports nothing that does:
// filereader adds those on top, and filereader/attributes gives the parser
// alone to a program that reads attributes and must not link the codecs.
//
// The types here are filereader's and attributes', by alias: a DataElementValue
// from any of the three packages is the same type. The package is named
// filereader so that the types print as they always have: %T of a
// *filereader.DataElementValue is still "*filereader.DataElementValue", and
// an error or a log line that names one reads as before. Its import path,
// reflect.Type.PkgPath, is this internal one.
package filereader

import (
	"bytes"
	"compress/flate"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"

	"github.com/amrshadid/go-dicom/charset"
	"github.com/amrshadid/go-dicom/config"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/internal/ctxcheck"
	"github.com/amrshadid/go-dicom/internal/inflate"
	"github.com/amrshadid/go-dicom/internal/vr"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
)

// Reader reads a DICOM file element by element. filereader.DCMFileReader is
// built on it.
type Reader struct {
	// path is the sequences and items being read, for ReadOptions.Visit.
	path []VisitStep

	reader       filebase.Reader
	fileMetaInfo *FileMetaInfo
	position     int64
	metaWarnings []string // Non-fatal issues found while reading the meta header
	preamble     []byte   // the 128 bytes before DICM, as read

	// implicitElements counts the elements found written without a VR in a
	// data set that declares explicit VR, and firstImplicit is the first.
	// They become one warning: a file written that way throughout has
	// thousands of them.
	implicitElements int
	firstImplicit    string

	// orderViolations counts the elements, in a data set or in the items of
	// a sequence, whose tag is not greater than the one before it. The first
	// maxOrderWarnings are warned about each; a file out of order throughout
	// has thousands.
	orderViolations int

	// held is what ReadOptions.MaxHeaderBytes has counted so far.
	held int64

	// truncated is set when a sequence was cut short, for File.Truncated.
	truncated bool

	// endsInsideAnElement is set when encapsulated Pixel Data ends with the
	// stream, for File.EndsInsideAnElement.
	endsInsideAnElement bool

	// overrun is set when an element ran past its item, or an item past its
	// sequence, for File.Overrun.
	overrun bool

	// orderKept holds the first maxOrderKept of those violations, for
	// File.TagOrderViolations.
	orderKept []TagOrderViolation

	// insideUnknown is how many elements of VR UN and undefined length the
	// reader is inside. What such an element holds is implicit VR by rule
	// (PS3.5 6.2.2 Note 5), so an element without a VR there is as it
	// should be and is not counted.
	insideUnknown int

	// Total size of the underlying stream, measured once and reused to bound
	// every declared element length. streamSizeErr records a non-seekable
	// source so the measurement is not retried per element.
	streamSize      int64
	streamSizeKnown bool
	streamSizeErr   error

	// metaElements holds the group-0002 elements exactly as they appeared,
	// including any not represented by a FileMetaInfo field.
	metaElements []*DataElementValue

	// metaGroupLength is the (0002,0000) element, which metaElements leaves
	// out, or nil when the file has none.
	metaGroupLength *DataElementValue

	// options are those the file is being read with.
	options ReadOptions

	// ctx carries options.Logger (config.WithLogger) to everything the
	// read calls that logs. It is nil for a reader made by NewReader, which
	// logs to config.Logger.
	ctx context.Context

	// check looks at ctx every ctxcheck.Elements elements, and the
	// cancelReader the source is wrapped in every ctxcheck.Bytes bytes. It
	// is nil when ctx cannot be canceled.
	check *ctxcheck.Check
}

// NewReader returns a Reader over reader, positioned at its start.
func NewReader(reader filebase.Reader) *Reader {
	return &Reader{reader: reader}
}

// FileMetaInfo contains DICOM file meta header information.
type FileMetaInfo struct {
	MediaStorageSOPClassUID         string
	MediaStorageSOPInstanceUID      string
	TransferSyntaxUID               string
	ImplementationClassUID          string
	ImplementationVersionName       string
	SourceApplicationEntityTitle    string
	SendingApplicationEntityTitle   string
	ReceivingApplicationEntityTitle string
	FileMetaInformationGroupLength  uint32
	FileMetaInformationVersion      []byte
}

// ReadOptions choose how ReadDICOMFileWithOptions reads a file.
type ReadOptions struct {
	// SkipBulkData leaves bulk values in the file instead of reading them
	// into memory: Pixel Data in every form, its fragments when it is
	// encapsulated, and any value of a binary VR (OB, OD, OF, OL, OV, OW or
	// UN) longer than BulkDataThreshold. A value whose VR nobody knows, in
	// an implicit VR file, may be text or may be bulk: it is read up to
	// UnknownVRBulkLength bytes, or BulkDataThreshold when that is more, and
	// left in the file beyond. Each such element has ValueSkipped set and a
	// nil Value, and keeps its Length and its Position, so the bytes can be
	// found again.
	//
	// It is for reading the structure of a file: what it holds and where.
	// Memory then follows the metadata and not the image. A data set built
	// from such a file with GetDataset has those values empty.
	SkipBulkData bool

	// BulkDataThreshold is the longest value of a binary VR still read
	// when SkipBulkData is set. Zero reads none of them. Pixel Data is
	// skipped whatever its length.
	BulkDataThreshold uint32

	// MaxValueLength is the longest value the read holds in memory. A
	// longer one ends the read with a *ValueTooLongError naming it, before
	// any of it is allocated, whether or not the size of the source is
	// known. Zero is no maximum, as before it existed.
	//
	// It bounds a value as it is held: an element's value, a File Meta
	// element's, and encapsulated Pixel Data as a whole, its items and
	// their headers counted. A sequence is not a value and is not bounded
	// by it; its items are read element by element. A value SkipBulkData
	// leaves in the file is not held, so it is not refused either: read
	// with both, Pixel Data of any length is passed over while a value read
	// into memory, text or a binary value under BulkDataThreshold, is held
	// to the maximum.
	MaxValueLength uint32

	// MaxHeaderBytes bounds what the whole parsed tree holds, which
	// MaxValueLength does not: it bounds each value, and a sequence of a
	// million items, each within it, still fills memory. The read counts
	// ElementCost bytes for each data element and ItemCost for each sequence
	// item, at any depth, and the bytes of each value it holds in memory;
	// when the count would pass this, the read ends with a
	// *HeaderTooLargeError, before the value that would pass it is
	// allocated. A value SkipBulkData leaves in the file costs its element
	// and nothing more.
	//
	// The count is a bound on what the read leaves held, the parsed tree and
	// the data set GetDataset builds from it, and not an exact measure. Read
	// with SkipBulkData, it is how large a header may be, and with both
	// options memory stays within about MaxHeaderBytes however the file is
	// built. Zero is no bound, as before it existed.
	MaxHeaderBytes int64

	// Visit, when set, is shown each data element as it is read, at any
	// depth, and decides whether the parsed tree keeps it. An element it
	// discards is not kept, and what it cost MaxHeaderBytes is given back,
	// so a header of any size can be read through it in the memory its
	// largest kept part takes: a million per-frame functional group items
	// pass through, one at a time, when Visit discards them.
	//
	// It sees an element once it is whole: a sequence after its items, with
	// the items and elements Visit kept in it, so a sequence is shown after
	// what it holds. An item none of whose elements was kept is not kept.
	// Values are as stored: in a big endian file a nested value is shown
	// before the read puts it in little endian, which it does for what is
	// kept, at the top level. Text is not decoded; TextEncodings and
	// DecodeText do that with the Specific Character Set Visit has seen.
	// File Meta elements are not shown.
	//
	// An error from Visit ends the read with it. ErrStopVisit ends the read
	// without an error, as the end of the data set would, and File.Stopped
	// says so.
	Visit func(Visit) (VisitAction, error)

	// Logger is where the read logs, and everything it calls: the
	// character set decisions and the validation run as GetDataset builds
	// the data set, later, for the File it returns. Nothing the read
	// does then reaches config.Logger. Nil is config.Logger, as before.
	//
	// To read silently, give it a logger that discards:
	//
	//	filereader.ReadOptions{Logger: slog.New(slog.DiscardHandler)}
	//
	// What is logged names tags, VRs, lengths and offsets, never a value's
	// bytes or text: a file from an untrusted source writes what it likes
	// in its values. What a program should act on is in File.Warnings
	// as well; the log is for someone watching the read.
	Logger *slog.Logger

	// TransferSyntaxUID is the transfer syntax of a data set read with no
	// preamble and no File Meta Information, as a DIMSE message's data set
	// is, whose syntax the presentation context it came on says. Set, the
	// read takes the data set to begin at once, encoded as the syntax
	// says, and does not look for a preamble or guess the encoding from
	// the first element. Empty, the read looks, as it always has.
	TransferSyntaxUID string
}

// logger is where this reader logs: its read's logger, or config.Logger.
func (dfr *Reader) logger() *slog.Logger {
	return config.LoggerFromContext(dfr.ctx)
}

// Visit is a data element ReadOptions.Visit is shown, and where it is.
type Visit struct {
	// Path is the sequences and items it is inside, outermost first; empty
	// at the top level. It is a copy, the Visit's to keep.
	Path []VisitStep
	// Element is the element as read. Visit may keep it, but its value is
	// the read's: change it and what the read keeps changes too.
	Element *DataElementValue
}

// VisitStep is one level of a Visit's path: the sequence, and the item of
// it, counted from 0.
type VisitStep struct {
	Sequence tag.Tag
	Item     int
}

// VisitAction is what ReadOptions.Visit decides for an element.
type VisitAction int

const (
	// VisitKeep keeps the element in the parsed tree.
	VisitKeep VisitAction = iota
	// VisitDiscard leaves it out, and gives back what it cost.
	VisitDiscard
)

// ErrStopVisit, returned by ReadOptions.Visit, ends the read there without
// an error: the elements kept before it are the data set, and File.Stopped
// is set.
var ErrStopVisit = errors.New("filereader: visit stopped")

// visited shows elem to ReadOptions.Visit, and reports whether to keep it.
// heldBefore is what MaxHeaderBytes had counted before elem was read; a
// discarded element's charge, its subtree's included, is given back.
func (dfr *Reader) visited(elem *DataElementValue, heldBefore int64) (bool, error) {
	if dfr.options.Visit == nil {
		return true, nil
	}
	action, err := dfr.options.Visit(Visit{Path: slices.Clone(dfr.path), Element: elem})
	if err != nil {
		if errors.Is(err, ErrStopVisit) {
			return false, err
		}
		return false, &visitError{err: err}
	}
	if action == VisitDiscard {
		dfr.held = heldBefore
		return false, nil
	}
	return true, nil
}

// visitError carries an error ReadOptions.Visit returned up through the
// sequences it was raised in, so that no reading of a truncation takes it.
type visitError struct{ err error }

func (e *visitError) Error() string { return "filereader: visit: " + e.err.Error() }
func (e *visitError) Unwrap() error { return e.err }

// readItemsOf reads the items of sequence t, with the path that Visit is
// shown extended by it.
func (dfr *Reader) readItemsOf(t tag.Tag, explicitVR bool, depth int,
	declaredLength uint32) ([]*SequenceItemValue, int64, error) {
	dfr.path = append(dfr.path, VisitStep{Sequence: t})
	defer func() { dfr.path = dfr.path[:len(dfr.path)-1] }()
	return dfr.readSequenceItems(explicitVR, depth, declaredLength)
}

// ElementCost and ItemCost are what ReadOptions.MaxHeaderBytes counts for a
// data element and for a sequence item, besides the bytes of its value: what
// one takes in the parsed tree and in the data set GetDataset builds from it,
// measured on 64-bit Go (about 200 and 310 bytes for an element, 65 and 240
// for an empty item) and rounded up. At 64 and 32 the count was a quarter to
// a tenth of the memory, and a 12 MB file of empty items held 450 MB under a
// bound of 64 MiB.
const (
	ElementCost = 512
	ItemCost    = 320
)

// ErrHeaderTooLarge is what a read refused by ReadOptions.MaxHeaderBytes
// matches with errors.Is.
var ErrHeaderTooLarge = errors.New("header is larger than the read allows")

// HeaderTooLargeError is a read that ended because what it had parsed would
// have passed ReadOptions.MaxHeaderBytes. Nothing of the file's values is in
// it.
type HeaderTooLargeError struct {
	// Tag is the element the read had reached.
	Tag tag.Tag
	// Offset is where that element's tag begins.
	Offset int64
	// Max is the maximum the read was given.
	Max int64
}

// Error says where the read stopped.
func (e *HeaderTooLargeError) Error() string {
	return fmt.Sprintf("the header is larger than the %d bytes this read holds; it ended at %s, offset %d",
		e.Max, e.Tag.String(), e.Offset)
}

// Is makes the error match ErrHeaderTooLarge.
func (e *HeaderTooLargeError) Is(target error) bool { return target == ErrHeaderTooLarge }

// charge adds n to what the read holds and refuses it when that is more than
// ReadOptions.MaxHeaderBytes.
func (dfr *Reader) charge(t tag.Tag, n, offset int64) error {
	limit := dfr.options.MaxHeaderBytes
	if limit <= 0 {
		return nil
	}
	dfr.held += n
	if dfr.held > limit {
		return &HeaderTooLargeError{Tag: t, Offset: offset, Max: limit}
	}
	return nil
}

// ErrValueTooLong is what a read refused by ReadOptions.MaxValueLength
// matches with errors.Is.
var ErrValueTooLong = errors.New("value is longer than the read allows")

// ValueTooLongError is a value refused because it states more bytes than
// ReadOptions.MaxValueLength. It says which element and where; nothing of
// the value itself is in it, since none of it was read.
type ValueTooLongError struct {
	// Tag is the element whose value it is.
	Tag tag.Tag
	// Length is the length the file states, or for encapsulated Pixel Data
	// the length it would have reached with the next item.
	Length uint64
	// Max is the maximum the read was given.
	Max uint32
	// Offset is where the element's tag begins.
	Offset int64
}

// Error names the element by its dictionary name and tag.
func (e *ValueTooLongError) Error() string {
	name := e.Tag.GetName()
	if name == "" {
		name = "the element"
	}
	return fmt.Sprintf("%s %s at offset %d states a value of %d bytes, more than the maximum of %d this read holds",
		name, e.Tag.String(), e.Offset, e.Length, e.Max)
}

// Is makes the error match ErrValueTooLong.
func (e *ValueTooLongError) Is(target error) bool { return target == ErrValueTooLong }

// ReadPreamble reads the 128-byte DICOM preamble.
func (dfr *Reader) ReadPreamble() error {
	preamble := make([]byte, 128)
	if err := dfr.reader.ReadBytes(preamble); err != nil {
		return fmt.Errorf("failed to read preamble: %w", err)
	}
	dfr.preamble = preamble

	dfr.position += 128
	return nil
}

// ReadDICMPrefix reads and validates the "DICM" magic string.
func (dfr *Reader) ReadDICMPrefix() error {
	prefix := make([]byte, 4)
	if err := dfr.reader.ReadBytes(prefix); err != nil {
		return fmt.Errorf("failed to read DICM prefix: %w", err)
	}

	if string(prefix) != "DICM" {
		return kindErr(ReadErrorBadPreamble, fmt.Errorf("invalid DICM prefix: got %q, expected 'DICM'", string(prefix)))
	}

	dfr.position += 4
	return nil
}

// detectPreamble determines whether the stream begins with a DICOM Part 10
// preamble and DICM prefix, consuming them if so and rewinding to the start if
// not.
//
// A short stream is not an error here: an empty or truncated file simply has no
// preamble, and the caller then finds no elements.
func (dfr *Reader) detectPreamble() (bool, error) {
	start, err := dfr.reader.Seek(0, io.SeekCurrent)
	if err != nil {
		// Not seekable, so the preamble cannot be tested for; assume Part 10,
		// which is what a non-seekable DICOM source almost always is.
		if err := dfr.ReadPreamble(); err != nil {
			return false, fmt.Errorf("failed to read preamble: %w", err)
		}
		if err := dfr.ReadDICMPrefix(); err != nil {
			return false, fmt.Errorf("failed to read DICM prefix: %w", err)
		}
		return true, nil
	}

	header := make([]byte, 132)
	if err := dfr.reader.ReadBytes(header); err != nil {
		// Fewer than 132 bytes: there is no preamble to consume.
		if _, seekErr := dfr.reader.Seek(start, io.SeekStart); seekErr != nil {
			return false, seekErr
		}
		return false, nil
	}

	if string(header[128:132]) == "DICM" {
		dfr.position = start + 132
		dfr.preamble = header[:128]
		return true, nil
	}

	if _, err := dfr.reader.Seek(start, io.SeekStart); err != nil {
		return false, err
	}
	dfr.position = start
	return false, nil
}

// ReadFileMetaInformationGroupLength reads the File Meta Information Group Length (0002,0000).
func (dfr *Reader) ReadFileMetaInformationGroupLength() (uint32, error) {
	tagValue, err := dfr.ReadTag()
	if err != nil {
		return 0, fmt.Errorf("failed to read meta info group length tag: %w", err)
	}

	expectedTag := tag.New(0x0002, 0x0000)
	if tagValue != expectedTag {
		return 0, fmt.Errorf("expected tag %s for file meta info group length, got %s", expectedTag.String(), tagValue.String())
	}

	vr := make([]byte, 2)
	if err := dfr.reader.ReadBytes(vr); err != nil {
		return 0, fmt.Errorf("failed to read VR: %w", err)
	}

	if string(vr) != "UL" {
		return 0, fmt.Errorf("expected VR 'UL' for file meta info group length, got %q", string(vr))
	}

	reserved := make([]byte, 2)
	if err := dfr.reader.ReadBytes(reserved); err != nil {
		return 0, fmt.Errorf("failed to read reserved bytes: %w", err)
	}

	length, err := dfr.reader.ReadUint32()
	if err != nil {
		return 0, fmt.Errorf("failed to read group length: %w", err)
	}

	// ReadTag already accounted for the 4-byte tag; add only the VR (2),
	// reserved (2), and length (4) read here.
	dfr.position += 8
	return length, nil
}

// ReadFileMetaInfo reads the DICOM file meta information.
func (dfr *Reader) ReadFileMetaInfo() (*FileMetaInfo, error) {
	metaInfo := &FileMetaInfo{}

	// (0002,0000) File Meta Information Group Length is the usual way to know
	// where the meta header ends, but it is not always written. A file without
	// it was rejected outright, though its meta header is perfectly readable —
	// the group itself marks its own end, since every element in it is in group
	// 0002 and the data set that follows is not.
	groupLengthStart := dfr.position
	groupLength, haveGroupLength, err := dfr.tryReadMetaGroupLength()
	if err != nil {
		return nil, err
	}
	if haveGroupLength {
		metaInfo.FileMetaInformationGroupLength = groupLength
		// Tag, "UL", a 2-byte length of 4, and the value.
		value := make([]byte, 4)
		binary.LittleEndian.PutUint32(value, groupLength)
		dfr.metaGroupLength = &DataElementValue{
			Tag: tag.New(0x0002, 0x0000), VR: "UL", Value: value, Length: 4,
			Position: ElementPosition{
				Offset: groupLengthStart, ExplicitVR: true,
				LengthOffset: groupLengthStart + 6, LengthSize: 2,
				ValueOffset: groupLengthStart + 8, End: dfr.position,
			},
		}
	}

	startPosition := dfr.position

	// The header is every element of group 0002, whatever (0002,0000) states:
	// the loop ends at the first element of another group. A stated length
	// too small had left the rest of the header, the Transfer Syntax UID with
	// it, to the data set, so a big endian data set was read as little endian
	// and lost; pydicom reads the group whole too. One too large is cut short
	// by the same check. Past the stated length of a deflated data set the
	// bytes are compressed and not read as a tag, and from a source that
	// cannot seek a tag read past it could not be put back: both end there.
	for {
		elementStart := dfr.position
		pastAt := int64(-1) // the source's offset here, when past the stated length
		if haveGroupLength && elementStart-startPosition >= int64(groupLength) {
			if metaInfo.TransferSyntaxUID == DeflatedExplicitVRLittleEndianUID {
				break
			}
			at, err := dfr.reader.Seek(0, io.SeekCurrent)
			if err != nil {
				break
			}
			pastAt = at
		}
		tagValue, err := dfr.ReadTag()
		if err != nil {
			if err == io.EOF {
				break
			}
			// Past the stated length what follows is the data set's to read,
			// and so is its end.
			if pastAt >= 0 {
				if _, seekErr := dfr.reader.Seek(pastAt, io.SeekStart); seekErr == nil {
					dfr.position = elementStart
					break
				}
			}
			return nil, fmt.Errorf("failed to read meta element tag: %w", err)
		}
		if haveGroupLength && elementStart-startPosition >= int64(groupLength) && tagValue.Group() == 0x0002 {
			dfr.logger().Warn("filereader: file meta element past the stated group length; read as meta",
				"tag", tagValue.String(), "groupLength", groupLength)
		}

		// The first element outside group 0002 belongs to the data set. Put it
		// back so the data set parser reads it.
		if tagValue.Group() != 0x0002 {
			if _, seekErr := dfr.reader.Seek(-4, io.SeekCurrent); seekErr != nil {
				return nil, fmt.Errorf("failed to rewind past the end of the meta header: %w", seekErr)
			}
			dfr.position -= 4
			break
		}

		vrBytes := make([]byte, 2)
		if err := dfr.reader.ReadBytes(vrBytes); err != nil {
			return nil, fmt.Errorf("failed to read VR: %w", err)
		}
		vr := string(vrBytes)

		// ReadTag already accounted for the 4-byte tag; add only the VR.
		dfr.position += 2

		var valueLength uint32
		if isShortVR(vr) {
			// ReadUint16 honors the reader's byte order; assembling the two
			// bytes by hand would hardcode little endian and corrupt every
			// length in an explicit VR big endian file.
			short, err := dfr.reader.ReadUint16()
			if err != nil {
				return nil, fmt.Errorf("failed to read value length: %w", err)
			}
			valueLength = uint32(short)
			dfr.position += 2
		} else {
			reserved := make([]byte, 2)
			if err := dfr.reader.ReadBytes(reserved); err != nil {
				return nil, fmt.Errorf("failed to read reserved bytes: %w", err)
			}
			dfr.position += 2

			length, err := dfr.reader.ReadUint32()
			if err != nil {
				return nil, fmt.Errorf("failed to read value length: %w", err)
			}
			valueLength = length
			dfr.position += 4
		}

		if err := dfr.checkMaxValueLength(tagValue, uint64(valueLength), elementStart); err != nil {
			return nil, err
		}
		// The meta group's lengths were allocated with no check at all, so a
		// 200-byte file stating a 1 GiB element here cost 1 GiB even from a
		// file whose size was known (#458). checkValueLength holds it to the
		// bytes there are, and readValue to the bytes that arrive.
		// Refused, the value is passed over to the end of the file, as reading
		// it did: what follows the header is inside the value and is not a
		// data set to be read.
		var value []byte
		err = dfr.checkValueLength(valueLength)
		if err == nil {
			value, err = dfr.readValue(valueLength)
		} else if _, seekErr := dfr.reader.Seek(0, io.SeekEnd); seekErr != nil {
			return nil, fmt.Errorf("failed to pass over a truncated file meta element: %w", seekErr)
		}
		if err != nil {
			// Handle read error gracefully - file meta info might be incomplete/corrupted.
			// Log a warning but continue with what we have so far; the rest of the
			// file may still be readable.
			dfr.logger().Warn("filereader: skipping file meta element",
				"tag", tagValue.String(), "expectedBytes", valueLength, "err", err)
			dfr.metaWarnings = append(dfr.metaWarnings,
				fmt.Sprintf("skipped file meta element %s (expected %d bytes): %v",
					tagValue.String(), valueLength, err))
			return metaInfo, nil
		}
		valueStart := dfr.position - int64(valueLength)

		lengthSize := 4
		if isShortVR(vr) {
			lengthSize = 2
		}
		dfr.metaElements = append(dfr.metaElements, &DataElementValue{
			Tag: tagValue, VR: vr, Value: value, Length: valueLength,
			Position: ElementPosition{
				Offset: elementStart, ExplicitVR: true,
				LengthOffset: valueStart - int64(lengthSize), LengthSize: lengthSize,
				ValueOffset: valueStart, End: dfr.position,
			},
		})

		if err := dfr.storeMetaValue(metaInfo, tagValue, vr, value); err != nil {
			return nil, err
		}
	}

	dfr.fileMetaInfo = metaInfo
	return metaInfo, nil
}

// ReadTag reads a DICOM tag (4 bytes: group + element).
//
// It returns io.EOF when the stream ends before the tag's first byte, which
// is where a data set ends, and an error of kind ReadErrorTruncated when it
// ends inside the tag.
func (dfr *Reader) ReadTag() (tag.Tag, error) {
	var b [4]byte
	n, err := io.ReadFull(dfr.reader, b[:])
	switch {
	case err == io.EOF:
		return tag.Tag(0), io.EOF
	case err == io.ErrUnexpectedEOF:
		return tag.Tag(0), fmt.Errorf("%w: %d of the 4 bytes of a tag", errEndsInsideElement, n)
	case err != nil:
		return tag.Tag(0), err
	}
	dfr.position += 4
	if dfr.reader.GetByteOrder() == filebase.BigEndian {
		return tag.New(binary.BigEndian.Uint16(b[:2]), binary.BigEndian.Uint16(b[2:])), nil
	}
	return tag.New(binary.LittleEndian.Uint16(b[:2]), binary.LittleEndian.Uint16(b[2:])), nil
}

// errEndsInsideElement marks a stream that ends after an element's first
// byte and before its last: inside its tag, VR, length or value. It is a
// truncation, as errTruncatedValue is, found by reading instead of by
// measuring the stream.
var errEndsInsideElement = errors.New("the stream ends inside an element")

// isCut reports whether err is the stream ending inside an element.
func isCut(err error) bool {
	return errors.Is(err, errTruncatedValue) || errors.Is(err, errEndsInsideElement)
}

// endOfStream reports whether err is a read that found the end of the
// stream, in any of the forms the readers below give it.
func endOfStream(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		strings.Contains(err.Error(), "reached end of file")
}

// UndefinedLength is the DICOM sentinel value (0xFFFFFFFF) used in the Value
// Length field to indicate that an element's extent is delimited by a
// Sequence/Item Delimitation Item rather than stated up front. It is legal for
// Sequences (SQ) and for encapsulated Pixel Data. See PS3.5 Section 7.1.
const UndefinedLength uint32 = 0xFFFFFFFF

// ReadDataElement reads a single data element from the dataset.
type DataElementValue struct {
	Tag    tag.Tag
	VR     string
	Value  []byte
	Length uint32

	// WrittenVR is the VR the file wrote for the element, the two bytes
	// after its tag, and empty for an element written implicitly. It
	// differs from VR where the reader reads the value as something else:
	// a UN of an attribute the dictionary knows as the dictionary's VR
	// (PS3.5 6.2.2 Note 2), and an undefined-length element other than
	// Pixel Data as SQ (Note 5). A writer keeping the file as it was writes
	// this one.
	WrittenVR string

	// UndefinedLength reports whether the element declared length 0xFFFFFFFF.
	// Such elements carry no inline value; their content is delimited and is
	// parsed separately (see ReadSequence).
	UndefinedLength bool

	// Items holds the parsed child datasets of a Sequence (SQ) element.
	// It is nil for non-sequence elements.
	Items []*SequenceItemValue

	// Position is where the element was read from. It is the zero value for
	// an element that was not read from a file.
	Position ElementPosition

	// ValueSkipped reports that the value was left unread, because the file
	// was read with ReadOptions.SkipBulkData. Value is then nil, Length is
	// still the length the element states, and Position says where the bytes
	// are.
	ValueSkipped bool
}

// ElementPosition is where a data element sits in the bytes it was read
// from, so that a decoded attribute can be tied back to them.
//
// Offsets count from the first byte of the file. Under the Deflated transfer
// syntax the data set is read after inflating it, and the offsets of its
// elements count from the first byte of the inflated data set instead; see
// File.Deflated.
type ElementPosition struct {
	// Offset is the first byte of the tag.
	Offset int64
	// ExplicitVR reports whether a VR was read from the file. When it was,
	// it is the two bytes after the tag. It is false for an element written
	// implicitly, including one inside a data set that declares explicit VR.
	ExplicitVR bool
	// LengthOffset is the first byte of the length field, and LengthSize
	// its width: 2 for a short explicit VR, otherwise 4.
	LengthOffset int64
	LengthSize   int
	// ValueOffset is the first byte after the length field: the value, or
	// the first item of a sequence or of encapsulated pixel data.
	ValueOffset int64
	// End is the first byte after the element, the Sequence Delimitation
	// Item of an undefined-length element included.
	End int64
	// DelimiterOffset is the first byte of the Sequence Delimitation Item
	// (FFFE,E0DD) that closes an undefined-length element, 8 bytes long. It
	// is 0 when there is none.
	DelimiterOffset int64
	// Fragments are the items of encapsulated pixel data, the Basic Offset
	// Table first. It is nil for anything else.
	Fragments []FragmentPosition
}

// FragmentPosition is one item of encapsulated pixel data: an (FFFE,E000)
// tag, a 4-byte length, and that many bytes.
type FragmentPosition struct {
	// Offset is the first byte of the item's tag, ValueOffset the first
	// byte of its content, and End the first byte after it.
	Offset, ValueOffset, End int64
}

// SequenceItemValue is a single item within a Sequence (SQ) element,
// holding the data elements nested inside that item.
type SequenceItemValue struct {
	Elements []*DataElementValue

	// Offset is where the item's tag begins, counted from the first byte of the
	// file. It is not a parsing detail: a DICOMDIR's directory records form a
	// tree, and the only thing linking a record to its children is a byte
	// offset stored in the parent (PS3.3 F.2.2). Discarding it makes the
	// hierarchy unrecoverable — the flat sequence order is not the tree, which
	// is what pydicom's DICOMDIR-reordered fixture exists to demonstrate.
	Offset int64

	// DeclaredLength is the length the item's header states, UndefinedLength
	// when the item is closed by a delimiter instead.
	DeclaredLength uint32
	// End is the first byte after the item, its Item Delimitation Item
	// included.
	End int64
	// DelimiterOffset is the first byte of the Item Delimitation Item
	// (FFFE,E00D) that closes the item, 8 bytes long, or 0 when it has none.
	DelimiterOffset int64

	// visitDiscarded counts the elements ReadOptions.Visit left out of it.
	visitDiscarded int
}

// MaxSequenceDepth bounds how deeply nested sequences may be parsed. Real
// DICOM objects nest a handful of levels at most; the limit stops a crafted or
// corrupt file from driving unbounded recursion.
const MaxSequenceDepth = 64

// ReadDataElement reads a data element, including any nested sequence content.
//
// It returns io.EOF when the stream ends before the element's first byte,
// which is where a data set ends. A stream that ends anywhere inside the
// element is an error of kind ReadErrorTruncated.
func (dfr *Reader) ReadDataElement(explicitVR bool) (*DataElementValue, error) {
	element, err := dfr.readDataElement(explicitVR, 0)
	if err != nil && err != io.EOF {
		err = kindErr(ReadErrorMalformedElement, err)
	}
	return element, err
}

// readDataElement reads one data element at the given sequence nesting depth.
func (dfr *Reader) readDataElement(explicitVR bool, depth int) (element *DataElementValue, err error) {
	start := dfr.position
	// Past the tag's first byte, the end of the stream is a cut, wherever
	// in the element it falls. Only io.EOF from ReadTag is the end.
	defer func() {
		if err != nil && err != io.EOF && !isCut(err) && endOfStream(err) {
			err = fmt.Errorf("%w: %w", errEndsInsideElement, err)
		}
	}()
	if err := dfr.check.Element(); err != nil {
		return nil, err
	}
	tagValue, err := dfr.ReadTag()
	if err != nil {
		return nil, err
	}

	element = &DataElementValue{
		Tag: tagValue,
	}
	element.Position.Offset = start
	// Wherever the element turns out to end, that is where the reader is.
	defer func() {
		if err == nil {
			element.Position.End = dfr.position
		}
	}()

	// Item and delimitation items (group FFFE) are always encoded as
	// tag + 4-byte length with no VR, even inside explicit VR transfer
	// syntaxes. See PS3.5 Section 7.5.
	if tagValue.Group() == 0xFFFE {
		length, err := dfr.reader.ReadUint32()
		if err != nil {
			return nil, fmt.Errorf("failed to read item length: %w", err)
		}
		dfr.position += 4
		element.Length = length
		element.UndefinedLength = length == UndefinedLength
		element.Position.LengthOffset, element.Position.LengthSize = start+4, 4
		element.Position.ValueOffset = dfr.position
		// An element of the group that is not an item or a delimiter has
		// the group's header too, and its value follows it as any element's
		// does. It was left unread, and the value was read as the next
		// element's header (FuzzDecode found it on a received data set).
		if tagValue != tag.ItemTag && tagValue != tag.ItemDelimiterTag && tagValue != tag.SequenceDelimiterTag &&
			!element.UndefinedLength && length > 0 {
			if err := dfr.checkMaxValueLength(tagValue, uint64(length), start); err != nil {
				return nil, err
			}
			if err := dfr.checkValueLength(length); err != nil {
				return nil, fmt.Errorf("invalid length for tag %s: %w", tagValue.String(), err)
			}
			if err := dfr.charge(tagValue, ElementCost+int64(length), start); err != nil {
				return nil, err
			}
			value, err := dfr.readValue(length)
			if err != nil {
				return nil, fmt.Errorf("failed to read data element value for tag %s (claimed %d bytes): %w",
					tagValue.String(), length, err)
			}
			element.Value = value
		}
		return element, nil
	}

	if err := dfr.charge(tagValue, ElementCost, start); err != nil {
		return nil, err
	}

	// Set when this element turns out to be implicitly encoded despite the data
	// set declaring explicit VR, so its nested items are parsed the same way.
	elementIsImplicit := false

	if explicitVR {
		vrBytes := make([]byte, 2)
		if err := dfr.reader.ReadBytes(vrBytes); err != nil {
			return nil, fmt.Errorf("failed to read VR: %w", err)
		}
		dfr.position += 2

		// Where a VR should be, something that is not one means this element was
		// written implicitly inside a file that declares explicit VR. Writers do
		// it — most often inside sequences — and the result is non-conformant
		// but common enough that both pydicom and dcmtk try to cope.
		//
		// pydicom's approach is taken here: those two bytes are not a VR at all,
		// they are the low half of a 4-byte length, so the element is read as
		// implicit and its VR comes from the dictionary. dcmtk instead assumes a
		// 2-byte length and still loses the file.
		//
		// Without this, parsing stops at the first such element: the two bytes
		// are read as a length, the value is taken from the wrong offset, and
		// every tag after it is read out of the middle of a value.
		// SC_rgb_jpeg.dcm yielded 1 element of the 34 it holds.
		if !isPlausibleVR(vrBytes) {
			high := make([]byte, 2)
			if err := dfr.reader.ReadBytes(high); err != nil {
				return nil, fmt.Errorf("failed to read the rest of an implicit length for %s: %w",
					element.Tag.String(), err)
			}
			dfr.position += 2

			combined := []byte{vrBytes[0], vrBytes[1], high[0], high[1]}
			if dfr.reader.GetByteOrder() == filebase.BigEndian {
				element.Length = binary.BigEndian.Uint32(combined)
			} else {
				element.Length = binary.LittleEndian.Uint32(combined)
			}
			element.VR = tagValue.GetVR()

			// Counted for the file's warnings, which is where a program
			// learns of it. The log has each one, for someone reading a
			// file element by element.
			if dfr.insideUnknown == 0 {
				if dfr.implicitElements == 0 {
					dfr.firstImplicit = element.Tag.String()
				}
				dfr.implicitElements++
			}
			dfr.logger().Debug("filereader: element is implicitly encoded in an explicit VR data set",
				"tag", element.Tag.String(), "vr", element.VR)

			// An element encoded this way sits in a data set the writer was
			// treating as implicit, so anything nested inside it is implicit
			// too. Parsing its items as explicit would fail the same way one
			// level down.
			elementIsImplicit = true
		} else {
			element.VR = string(vrBytes)
			element.WrittenVR = element.VR
			element.Position.ExplicitVR = true

			if err := dfr.readExplicitLength(element); err != nil {
				return nil, err
			}
			// Tag, VR and a 2-byte length, or two reserved bytes and a
			// 4-byte one.
			if dfr.position-start == 8 {
				element.Position.LengthSize = 2
			}
			// Two letters that are not a VR PS3.5 6.2 defines ("AA") were
			// read with the short length they are written with. The element
			// is UN, the VR of an element whose VR is not known, which is
			// what a writer writes it as; held as "AA", it read back from
			// that as another VR. WrittenVR keeps what the file said.
			if !vr.IsValid(element.VR) {
				element.VR = "UN"
			}

			// An intermediary that does not know a tag re-encodes it as UN.
			// PS3.5 6.2.2 Note 2 lets a receiver that does know it read the
			// value as Implicit VR Little Endian, whatever the transfer syntax,
			// and pydicom does so by default. Without this the typed accessors
			// refuse the value and a UN-encoded sequence is never parsed:
			// rtdose_rle.dcm has 35 such elements and its Referenced RT Plan
			// Sequence stayed an opaque blob.
			// Defined length only: an undefined length means items whatever the
			// dictionary says (Note 5), and the branch below reads them.
			if known := dictionaryVRForUN(element.VR, element.Tag, dfr.reader.GetByteOrder()); known != "" &&
				element.Length != UndefinedLength {
				element.VR = known
				// Note 2 again: the value is implicit VR little endian, so
				// anything nested inside it is too.
				elementIsImplicit = true
			}
		}
	} else {
		length, err := dfr.reader.ReadUint32()
		if err != nil {
			return nil, fmt.Errorf("failed to read value length: %w", err)
		}
		element.Length = length
		dfr.position += 4
		// Implicit VR carries no VR on the wire; recover it from the dictionary
		// so sequences can be recognized and descended into.
		element.VR = tagValue.GetVR()
	}

	element.UndefinedLength = element.Length == UndefinedLength
	if element.Position.LengthSize == 0 {
		element.Position.LengthSize = 4
	}
	element.Position.ValueOffset = dfr.position
	element.Position.LengthOffset = dfr.position - int64(element.Position.LengthSize)

	// Sequences are parsed into items rather than read as an opaque value.
	if IsSequenceVR(element.VR) {
		if depth >= MaxSequenceDepth {
			return nil, kindErr(ReadErrorNestingTooDeep, fmt.Errorf("sequence nesting exceeds maximum depth %d at tag %s",
				MaxSequenceDepth, element.Tag.String()))
		}
		// A UN of defined length that the dictionary calls a sequence is read
		// as one (PS3.5 6.2.2 Note 2), but its bytes need not be items: a
		// value written as UN by a writer that did not know it held a
		// sequence. Then it is kept as the UN it was written as, with a
		// warning, rather than failing the read of a file that is sound.
		fromUN, at, heldAt, positionAt := element.WrittenVR == "UN", int64(-1), dfr.held, dfr.position
		if fromUN {
			if offset, err := dfr.reader.Seek(0, io.SeekCurrent); err == nil {
				at = offset
			}
		}
		items, delimiter, err := dfr.readItemsOf(element.Tag, explicitVR && !elementIsImplicit, depth+1, element.Length)
		if err != nil && at >= 0 && ErrorKind(err) != ReadErrorHeaderTooLarge && ErrorKind(err) != ReadErrorValueTooLong &&
			ErrorKind(err) != ReadErrorNestingTooDeep {
			if _, seekErr := dfr.reader.Seek(at, io.SeekStart); seekErr == nil {
				dfr.position, dfr.held = positionAt, heldAt
				dfr.warn("%s is UN and its dictionary VR is SQ, but its value is not a sequence (%v); kept as UN",
					element.Tag.String(), err)
				element.VR = "UN"
				elementIsImplicit = false
				err = nil
				items = nil
			}
		}
		if err != nil {
			return nil, fmt.Errorf("failed to read sequence %s: %w", element.Tag.String(), err)
		}
		if element.VR == "SQ" {
			element.Items = items
			element.Position.DelimiterOffset = delimiter
			return element, nil
		}
	}

	// Undefined length on an element the dictionary does not call a sequence is
	// still almost always a sequence. Only pixel data uses undefined length to
	// mean encapsulation, so anything else carrying it holds items — most often
	// a private element written with VR UN because the writer had no dictionary
	// entry for it, which PS3.5 §6.2.2 says to read as a sequence.
	//
	// Routing these to the encapsulation reader failed at the first item: a
	// sequence item may itself have undefined length, which a pixel fragment
	// never does. UN_sequence.dcm and nested_priv_SQ.dcm were both unreadable
	// for that reason while pydicom read them.
	if element.UndefinedLength && !element.Tag.IsPixelData() {
		if depth >= MaxSequenceDepth {
			return nil, kindErr(ReadErrorNestingTooDeep, fmt.Errorf("sequence nesting exceeds maximum depth %d at tag %s",
				MaxSequenceDepth, element.Tag.String()))
		}
		if element.VR == "UN" {
			dfr.insideUnknown++
		}
		items, delimiter, err := dfr.readItemsOf(element.Tag, explicitVR && !elementIsImplicit, depth+1, element.Length)
		if element.VR == "UN" {
			dfr.insideUnknown--
		}
		if err != nil {
			return nil, fmt.Errorf("failed to read undefined-length sequence %s: %w",
				element.Tag.String(), err)
		}
		element.VR = "SQ"
		element.Items = items
		element.Position.DelimiterOffset = delimiter
		return element, nil
	}

	// An undefined length on pixel data means encapsulated (fragmented) pixel
	// data: a run of items terminated by a Sequence Delimitation Item.
	if element.UndefinedLength {
		element.ValueSkipped = dfr.options.SkipBulkData
		value, fragments, delimiter, err := dfr.readEncapsulatedValue(element.Tag, start)
		if err != nil {
			return nil, fmt.Errorf("failed to read encapsulated value for %s: %w",
				element.Tag.String(), err)
		}
		element.Value = value
		element.Position.Fragments = fragments
		element.Position.DelimiterOffset = delimiter
		return element, nil
	}

	if element.Length > 0 {
		bulk := dfr.isBulk(element)
		// The caller's maximum comes before the check against the stream: a
		// value too long to hold is refused as that, not dropped as a
		// truncation, whatever is left of the file. A value left in the file
		// is not held, so it is not refused.
		if !bulk {
			if err := dfr.checkMaxValueLength(element.Tag, uint64(element.Length), start); err != nil {
				return nil, err
			}
		}
		// Guard the allocation against a corrupt or hostile length field before
		// committing memory to it.
		if err := dfr.checkValueLength(element.Length); err != nil {
			return nil, fmt.Errorf("invalid length for tag %s: %w", element.Tag.String(), err)
		}
		if bulk {
			if err := dfr.skip(element.Length); err != nil {
				return nil, fmt.Errorf("failed to pass over the value of tag %s (claimed %d bytes): %w",
					element.Tag.String(), element.Length, err)
			}
			element.ValueSkipped = true
			return element, nil
		}
		if err := dfr.charge(element.Tag, int64(element.Length), start); err != nil {
			return nil, err
		}
		value, err := dfr.readValue(element.Length)
		if err != nil {
			return nil, fmt.Errorf("failed to read data element value for tag %s (claimed %d bytes): %w",
				element.Tag.String(), element.Length, err)
		}
		element.Value = value
	}

	return element, nil
}

// UnknownVRBulkLength is how long a value of no known VR may be and still
// be read when bulk data is skipped. Such a value is often a line of text.
const UnknownVRBulkLength = 1024

// isBulk reports whether an element's value is left unread under the options
// the file is being read with.
func (dfr *Reader) isBulk(element *DataElementValue) bool {
	if !dfr.options.SkipBulkData {
		return false
	}
	if element.Tag.IsPixelData() {
		return true
	}
	if element.VR == "" {
		return element.Length > max(dfr.options.BulkDataThreshold, UnknownVRBulkLength)
	}
	if element.Length <= dfr.options.BulkDataThreshold {
		return false
	}
	// An implicit VR file has the dictionary's VR, which may offer a choice,
	// "OB or OW". It is bulk when every choice is binary: "US or OW" may
	// yet be a short list of numbers.
	for _, choice := range vr.Choices(element.VR) {
		if !vr.IsBinary(choice) {
			return false
		}
	}
	return true
}

// skip passes over n bytes of the stream without keeping them: by seeking
// where the stream can, by reading and discarding where it cannot.
func (dfr *Reader) skip(n uint32) error {
	if n == 0 {
		return nil
	}
	if _, err := dfr.reader.Seek(int64(n), io.SeekCurrent); err == nil {
		dfr.position += int64(n)
		return nil
	}
	scratch := make([]byte, 64<<10)
	for left := int64(n); left > 0; {
		chunk := scratch
		if left < int64(len(chunk)) {
			chunk = chunk[:left]
		}
		if err := dfr.reader.ReadBytes(chunk); err != nil {
			return err
		}
		left -= int64(len(chunk))
		dfr.position += int64(len(chunk))
	}
	return nil
}

// checkValueLength rejects declared value lengths that cannot be satisfied by
// the underlying stream, so a corrupt or crafted file cannot make the reader
// allocate for an element far larger than the data that exists.
//
// Every element is checked, not only large ones. An earlier version skipped
// the check below 16 MiB on the theory that a small allocation is harmless,
// but a 200-byte file declaring a 15 MiB element still allocated 15 MiB before
// discovering the stream was short — cheap once, ruinous in a loop. The stream
// size is measured once and cached, so the check costs nothing per element.
// errTruncatedValue marks a length that runs past the end of the stream, so a
// caller can tell a file that was cut short from one whose bytes did not mean
// what they claimed. The two call for different handling: the first loses what
// is missing, the second invalidates what was already read.
var errTruncatedValue = errors.New("value runs past the end of the stream")

func (dfr *Reader) checkValueLength(length uint32) error {
	size, err := dfr.streamSizeOnce()
	if err != nil {
		// Size is not knowable (non-seekable source); fall back to reading and
		// letting the short-read check report the truncation.
		return nil //nolint:nilerr // unknown size is not an error, just unverifiable
	}

	remaining := size - dfr.position
	if remaining < 0 {
		remaining = 0
	}
	if int64(length) > remaining {
		return fmt.Errorf("%w: declared length %d exceeds %d bytes remaining",
			errTruncatedValue, length, remaining)
	}
	return nil
}

// checkMaxValueLength refuses a value longer than ReadOptions.MaxValueLength,
// before anything is allocated for it. offset is where the element's tag
// begins.
func (dfr *Reader) checkMaxValueLength(t tag.Tag, length uint64, offset int64) error {
	limit := dfr.options.MaxValueLength
	if limit == 0 || length <= uint64(limit) {
		return nil
	}
	return &ValueTooLongError{Tag: t, Length: length, Max: limit, Offset: offset}
}

// valuePieceSize is the first piece a value of unknown bound is read into;
// see readValue.
const valuePieceSize = 64 << 10

// readValue reads a value of n bytes and advances the position past it.
//
// When the size of the source is known, checkValueLength has already held n
// to the bytes that are there, and the value is one allocation. When it is
// not, as for a socket or an upload body, n is the file's word alone: it was
// allocated whole, so a stream stating 1 GiB and sending 16 bytes cost 1 GiB
// (#458). It is read in pieces instead, the first of 64 KiB and each after
// doubling what has arrived, so what is held is never more than twice what
// the source has sent, plus the first piece. network's readPDUBody does the
// same for a PDU.
func (dfr *Reader) readValue(n uint32) ([]byte, error) {
	if _, err := dfr.streamSizeOnce(); err == nil || n <= valuePieceSize {
		value := make([]byte, n)
		if err := dfr.reader.ReadBytes(value); err != nil {
			return nil, err
		}
		dfr.position += int64(n)
		return value, nil
	}
	// The position moves only once the whole value is in, as it does for one
	// read: a value cut short leaves it at the value's start, which is where
	// the warning about the truncation says the file ends.
	size := int(n)
	value := make([]byte, valuePieceSize)
	if err := dfr.reader.ReadBytes(value); err != nil {
		return nil, err
	}
	for len(value) < size {
		grown := make([]byte, min(size, 2*len(value)))
		copy(grown, value)
		if err := dfr.reader.ReadBytes(grown[len(value):]); err != nil {
			return nil, fmt.Errorf("after %d bytes: %w", len(value), err)
		}
		value = grown
	}
	dfr.position += int64(n)
	return value, nil
}

// maxOrderWarnings is how many elements out of tag order a read warns about
// one by one.
const maxOrderWarnings = 10

// maxOrderKept is how many violations File.TagOrderViolations holds; the
// count beyond them is in File.TagOrderViolationCount. A file out of order
// throughout would otherwise cost memory in proportion to its elements.
const maxOrderKept = 1000

// TagOrderViolation is a data element whose tag is not greater than the tag
// of the element before it in the same data set, which PS3.5 7.1 does not
// allow. The element is kept as read; this records where the order broke.
type TagOrderViolation struct {
	// Tag is the element's tag and Previous the tag of the element before it.
	Tag, Previous tag.Tag
	// Offset is where the element begins, in the file, or in the inflated
	// data set of a deflated file.
	Offset int64
	// InItem reports that the two are in a sequence item, not the top-level
	// data set.
	InItem bool
	// Repeated reports that Tag equals Previous: the same tag twice. Otherwise
	// Tag is the smaller.
	Repeated bool
}

// tagOrder follows the tags of one data set, a top-level one or an item of a
// sequence, as they are read.
type tagOrder struct {
	last uint32
	any  bool
}

// checkTagOrder warns when an element's tag is not greater than the tag of
// the element before it in the same data set. PS3.5 7.1 puts the data
// elements of a data set in increasing tag order, each tag once. The element
// is kept as read: the warning is the only effect, as a file written this way
// is common enough and its elements are all there.
func (dfr *Reader) checkTagOrder(o *tagOrder, t tag.Tag, offset int64, inItem bool) {
	defer func() { o.last, o.any = uint32(t), true }()
	if !o.any || uint32(t) > o.last {
		return
	}
	dfr.orderViolations++
	before := tag.Tag(o.last)
	if len(dfr.orderKept) < maxOrderKept {
		dfr.orderKept = append(dfr.orderKept, TagOrderViolation{
			Tag: t, Previous: before, Offset: offset, InItem: inItem, Repeated: t == before,
		})
	}
	if dfr.orderViolations > maxOrderWarnings {
		return
	}
	where := "of the data set"
	if inItem {
		where = "of a sequence item"
	}
	if t == before {
		dfr.warn("data element %s at offset %d repeats %s, the tag of the element before it; "+
			"PS3.5 7.1 puts the data elements %s in increasing tag order, each once; both are kept",
			t, offset, before, where)
		return
	}
	dfr.warn("data element %s at offset %d follows %s, a greater tag; "+
		"PS3.5 7.1 puts the data elements %s in increasing tag order; kept as read",
		t, offset, before, where)
}

// orderSummary says how many elements beyond the ones warned about were out
// of tag order, once the read is done.
func (dfr *Reader) orderSummary() {
	if dfr.orderViolations > maxOrderWarnings {
		dfr.warn("%d more data elements are out of increasing tag order (PS3.5 7.1); "+
			"%d in all", dfr.orderViolations-maxOrderWarnings, dfr.orderViolations)
	}
}

// warn records a non-fatal problem found while reading the data set.
func (dfr *Reader) warn(format string, args ...any) {
	dfr.metaWarnings = append(dfr.metaWarnings, fmt.Sprintf(format, args...))
}

// streamSizeOnce returns the total size of the underlying stream, measuring it
// on first use and caching the result. Measuring costs three seeks, which is
// why it is not repeated per element.
func (dfr *Reader) streamSizeOnce() (int64, error) {
	if dfr.streamSizeKnown {
		if dfr.streamSizeErr != nil {
			return 0, dfr.streamSizeErr
		}
		return dfr.streamSize, nil
	}
	dfr.streamSizeKnown = true

	current, err := dfr.reader.Seek(0, io.SeekCurrent)
	if err != nil {
		dfr.streamSizeErr = err
		return 0, err
	}
	end, err := dfr.reader.Seek(0, io.SeekEnd)
	if err != nil {
		dfr.streamSizeErr = err
		return 0, err
	}
	if _, err := dfr.reader.Seek(current, io.SeekStart); err != nil {
		dfr.streamSizeErr = err
		return 0, err
	}

	dfr.streamSize = end
	return end, nil
}

// readSequenceItems reads the items of a Sequence (SQ) element. A declared
// length of UndefinedLength means the sequence runs until a Sequence
// Delimitation Item; otherwise it spans exactly declaredLength bytes.
//
// It also returns where the Sequence Delimitation Item began, or 0 when the
// sequence ended without one.
func (dfr *Reader) readSequenceItems(explicitVR bool, depth int, declaredLength uint32) ([]*SequenceItemValue, int64, error) {
	var items []*SequenceItemValue
	itemIndex := 0

	undefined := declaredLength == UndefinedLength
	if !undefined {
		if err := dfr.checkValueLength(declaredLength); err != nil {
			return nil, 0, err
		}
	}
	start := dfr.position

	for {
		if !undefined && dfr.position-start >= int64(declaredLength) {
			return items, 0, nil
		}

		marker, err := dfr.readItemHeader()
		if err != nil {
			// A sequence that is whole has ended before here, at its length
			// or its delimiter, so the end of the stream is a cut. The items
			// read are whole, and kept, as below.
			if err == io.EOF || isCut(err) && len(items) > 0 {
				dfr.truncated = true
				dfr.warn("sequence ends with the stream, without its end; keeping the %d complete items before it",
					len(items))
				return items, 0, nil
			}
			return nil, 0, err
		}

		switch marker.tag {
		case tag.SequenceDelimiterTag:
			// End of an undefined-length sequence.
			return items, dfr.position - 8, nil
		case tag.ItemTag:
			// Where the item tag started, which is 8 bytes back: 4 for the tag
			// and 4 for the length that readItemHeader has already consumed.
			itemStart := dfr.position - 8
			if err := dfr.charge(marker.tag, ItemCost, itemStart); err != nil {
				return nil, 0, err
			}

			// An item whose declared body runs past the end of its sequence is
			// still an item: its elements are all there, and only the length
			// field is wrong. Dropping it loses real data — pydicom's
			// DICOMDIR-nooffset declares 248 bytes for its last directory
			// record with 224 left, and the record it holds is complete, so the
			// file came back with 51 of its 52 records and an IMAGE missing
			// (#122).
			//
			// The item is read to the end of the sequence instead. A header
			// sitting exactly at that end has nothing to read and is not an
			// item at all: recording one would invent a record the file does
			// not contain.
			length := marker.length
			if !undefined && length != UndefinedLength {
				remaining := int64(declaredLength) - (dfr.position - start)
				// A header of length 0 that ends the sequence exactly is an
				// empty item, which PS3.5 7.5 allows and DCMTK and pydicom
				// read: a Type 1 functional group macro whose attributes are
				// all optional is written so. Only a header that claims bytes
				// with none left is not an item.
				if remaining < 0 || remaining == 0 && length > 0 {
					// A body declared with no room left goes on past the
					// sequence, read at the level above: an overrun, as below.
					if length > 0 {
						dfr.overrun = true
					}
					dfr.warn("sequence item header at the end of the sequence, "+
						"declaring %d bytes with none left; ending the sequence", length)
					return items, 0, nil
				}
				if int64(length) > remaining {
					// The read still keeps the item's complete elements, but the
					// lengths do not describe the bytes: what the item claimed
					// past the sequence is read at the level above, under that
					// level's character set. A program that refuses on Overrun
					// must see it.
					dfr.overrun = true
					dfr.warn("sequence item declares %d bytes with %d left in the sequence; "+
						"keeping the complete elements it holds", length, remaining)
					length = uint32(remaining)
				}
			}

			if n := len(dfr.path); n > 0 {
				dfr.path[n-1].Item = itemIndex
			}
			itemIndex++
			heldBefore := dfr.held
			item, err := dfr.readSequenceItem(explicitVR, depth, length)
			if err == nil && item.visitDiscarded > 0 && len(item.Elements) == 0 {
				// Visit kept nothing of it: neither is the item kept.
				dfr.held = heldBefore - ItemCost
				continue
			}
			if err != nil {
				// A file cut short loses its last item, not the sequence. The
				// items already read are complete and were parsed from bytes
				// that are all there; discarding them because the next one is
				// short throws away good data to punish a defect it had no part
				// in. pydicom's DICOMDIR-nooffset ends 24 bytes into its last
				// directory record, and dropping the sequence loses the other
				// 51 records with it.
				//
				// Only for truncation. Any other error means the bytes did not
				// mean what they claimed, and continuing past that would build
				// a data set out of a misreading.
				if isCut(err) && len(items) > 0 {
					dfr.truncated = true
					dfr.warn("sequence is truncated; keeping the %d complete items before it: %v",
						len(items), err)
					return items, 0, nil
				}
				return nil, 0, err
			}
			// The same for an item that runs past the end of its sequence.
			if !undefined && dfr.position-start > int64(declaredLength) {
				dfr.overrun = true
				dfr.warn("item at %d runs %d bytes past the end of its sequence of %d bytes",
					itemStart, dfr.position-start-int64(declaredLength), declaredLength)
			}
			item.Offset = itemStart
			item.DeclaredLength = marker.length
			item.End = dfr.position
			items = append(items, item)
		default:
			return nil, 0, kindErr(ReadErrorMalformedElement, fmt.Errorf("unexpected tag %s inside sequence (expected item or delimiter)",
				marker.tag.String()))
		}
	}
}

// itemHeader is the tag + length pair that prefixes a sequence item or delimiter.
type itemHeader struct {
	tag    tag.Tag
	length uint32
}

// readItemHeader reads the tag and 4-byte length of an item or delimitation item.
func (dfr *Reader) readItemHeader() (*itemHeader, error) {
	t, err := dfr.ReadTag()
	if err != nil {
		return nil, err
	}
	length, err := dfr.reader.ReadUint32()
	if err != nil {
		if endOfStream(err) {
			return nil, fmt.Errorf("%w: failed to read item length: %w", errEndsInsideElement, err)
		}
		return nil, fmt.Errorf("failed to read item length: %w", err)
	}
	dfr.position += 4
	return &itemHeader{tag: t, length: length}, nil
}

// readSequenceItem reads the data elements contained in a single sequence item.
func (dfr *Reader) readSequenceItem(explicitVR bool, depth int, declaredLength uint32) (*SequenceItemValue, error) {
	item := &SequenceItemValue{}

	undefined := declaredLength == UndefinedLength
	if !undefined {
		if err := dfr.checkValueLength(declaredLength); err != nil {
			return nil, err
		}
	}
	start := dfr.position

	var order tagOrder
	for {
		if !undefined && dfr.position-start >= int64(declaredLength) {
			return item, nil
		}

		heldBefore := dfr.held
		elem, err := dfr.readDataElement(explicitVR, depth)
		if err != nil {
			// An item that is whole has ended before here, at its length or
			// its delimiter, so the end of the stream is a cut. Its elements
			// are whole, and kept.
			if err == io.EOF {
				dfr.truncated = true
				dfr.warn("sequence item ends with the stream, without its end; keeping its %d complete elements",
					len(item.Elements))
				return item, nil
			}
			return nil, err
		}

		// An Item Delimitation Item closes an undefined-length item.
		if elem.Tag == tag.ItemDelimiterTag {
			item.DelimiterOffset = elem.Position.Offset
			return item, nil
		}
		// A Sequence Delimitation Item here means the enclosing sequence ended
		// without an explicit item delimiter; treat the item as complete, and
		// say so: the item was not closed as PS3.5 7.5.2 has it closed.
		if elem.Tag == tag.SequenceDelimiterTag {
			dfr.warn("sequence item closed at %d by a Sequence Delimitation Item, without its Item Delimitation Item",
				elem.Position.Offset)
			return item, nil
		}

		// An element that runs past the end of its item means the lengths do
		// not describe the bytes, and what is read next may be read from the
		// wrong place. Reading goes on, as pydicom's does; File.Overrun says
		// so for a program that refuses such a file.
		if !undefined && dfr.position-start > int64(declaredLength) {
			dfr.overrun = true
			dfr.warn("element %s at %d runs %d bytes past the end of its item of %d bytes",
				elem.Tag.String(), elem.Position.Offset, dfr.position-start-int64(declaredLength), declaredLength)
		}

		dfr.checkTagOrder(&order, elem.Tag, elem.Position.Offset, true)
		keep, err := dfr.visited(elem, heldBefore)
		if err != nil {
			return nil, err
		}
		if !keep {
			item.visitDiscarded++
			continue
		}
		item.Elements = append(item.Elements, elem)
	}
}

// readEncapsulatedValue reads an undefined-length, non-sequence element
// (encapsulated Pixel Data) and returns the encapsulation exactly as it appears
// in the file: the Basic Offset Table item, every fragment item, and each of
// their (FFFE,E000) headers.
//
// An earlier version skipped the offset table and concatenated the fragment
// payloads, on the stated reasoning that frame boundaries would be recovered by
// the encaps package. They could not be. That package parses the item
// structure, and by the time it saw the value there was no structure left —
// ExtractEncapsulatedFrames failed with "failed to parse basic offset table"
// because there was no longer a table to parse, and multi-frame compressed
// images could not be split at all.
//
// Keeping the encapsulation also matches what pydicom exposes as PixelData for
// a compressed instance, so a value read here means the same thing as the value
// a user would see there.
func (dfr *Reader) readEncapsulatedValue(t tag.Tag, start int64) ([]byte, []FragmentPosition, int64, error) {
	var raw bytes.Buffer
	var fragments []FragmentPosition

	for {
		marker, err := dfr.readItemHeader()
		if err != nil {
			// Encapsulated pixel data ends at its delimiter, so the end of the
			// stream is a cut. The fragments read are whole, and kept.
			if err == io.EOF {
				dfr.truncated = true
				dfr.endsInsideAnElement = true
				dfr.warn("encapsulated pixel data ends with the stream, without its delimiter; keeping its %d complete fragments",
					len(fragments))
				return raw.Bytes(), fragments, 0, nil
			}
			return nil, nil, 0, err
		}

		if marker.tag == tag.SequenceDelimiterTag {
			// The delimiter closes the encapsulation and is not part of it.
			return raw.Bytes(), fragments, dfr.position - 8, nil
		}
		if marker.tag != tag.ItemTag {
			return nil, nil, 0, kindErr(ReadErrorMalformedElement, fmt.Errorf("unexpected tag %s in encapsulated data (expected item or delimiter)",
				marker.tag.String()))
		}
		if marker.length == UndefinedLength {
			return nil, nil, 0, kindErr(ReadErrorMalformedElement, fmt.Errorf("encapsulated data item has undefined length"))
		}

		// The value held is the whole encapsulation, each item's header
		// included, so that is what the maximum bounds; skipped, nothing of
		// it is held.
		if !dfr.options.SkipBulkData {
			if err := dfr.checkMaxValueLength(t, uint64(raw.Len())+8+uint64(marker.length), start); err != nil {
				return nil, nil, 0, err
			}
		}
		if marker.length > 0 {
			if err := dfr.checkValueLength(marker.length); err != nil {
				return nil, nil, 0, err
			}
		}
		if !dfr.options.SkipBulkData {
			if err := dfr.charge(t, 8+int64(marker.length), start); err != nil {
				return nil, nil, 0, err
			}
		}
		// Left in the file: where each fragment is, and nothing of it.
		if dfr.options.SkipBulkData {
			if err := dfr.skip(marker.length); err != nil {
				return nil, nil, 0, fmt.Errorf("failed to pass over an encapsulated fragment (%d bytes): %w",
					marker.length, err)
			}
			fragments = append(fragments, FragmentPosition{
				Offset:      dfr.position - int64(marker.length) - 8,
				ValueOffset: dfr.position - int64(marker.length),
				End:         dfr.position,
			})
			continue
		}

		writeItemHeader(&raw, dfr.reader.GetByteOrder(), marker)

		if marker.length > 0 {
			fragment, err := dfr.readValue(marker.length)
			if err != nil {
				return nil, nil, 0, fmt.Errorf("failed to read encapsulated fragment (%d bytes): %w",
					marker.length, err)
			}
			raw.Write(fragment)
		}
		fragments = append(fragments, FragmentPosition{
			Offset:      dfr.position - int64(marker.length) - 8,
			ValueOffset: dfr.position - int64(marker.length),
			End:         dfr.position,
		})
	}
}

// writeItemHeader re-serializes an item header into buf.
//
// The header is rebuilt rather than captured because the reader is consumed
// forward and may not be seekable. Using the reader's own byte order is what
// makes the result byte-identical to the file: readItemHeader decoded the tag
// and length with that order, so encoding them back with it round-trips.
func writeItemHeader(buf *bytes.Buffer, order filebase.ByteOrder, marker *itemHeader) {
	var b [8]byte
	group, element := marker.tag.Group(), marker.tag.Element()

	if order == filebase.BigEndian {
		binary.BigEndian.PutUint16(b[0:2], group)
		binary.BigEndian.PutUint16(b[2:4], element)
		binary.BigEndian.PutUint32(b[4:8], marker.length)
	} else {
		binary.LittleEndian.PutUint16(b[0:2], group)
		binary.LittleEndian.PutUint16(b[2:4], element)
		binary.LittleEndian.PutUint32(b[4:8], marker.length)
	}
	buf.Write(b[:])
}

// isSequenceVR reports whether a VR denotes a Sequence of Items.
func IsSequenceVR(vr string) bool {
	return vr == "SQ"
}

// GetPosition returns the current position in the file.
func (dfr *Reader) GetPosition() int64 {
	return dfr.position
}

// GetFileMetaInfo returns the file meta information.
func (dfr *Reader) GetFileMetaInfo() *FileMetaInfo {
	return dfr.fileMetaInfo
}

// isShortVR checks if a VR uses short format (2-byte length instead of 4-byte
// after the VR). The long format (reserved field and 4-byte length) is
// vr.HasLongLength's list, PS3.5 7.1.2.
func isShortVR(v string) bool { return !vr.HasLongLength(v) }

// storeMetaValue stores a parsed meta information value into the appropriate FileMetaInfo field.
// It handles the standard DICOM file meta information tags (Group 0002).
func (dfr *Reader) storeMetaValue(metaInfo *FileMetaInfo, t tag.Tag, vr string, value []byte) error {
	group := t.Group()
	element := t.Element()

	// toString is a value as text, up to a NUL: a UI is padded with one
	// (PS3.5 6.2), and some writers pad other values so.
	toString := func(b []byte) string {
		s := string(b)
		if idx := strings.Index(s, "\x00"); idx >= 0 {
			return s[:idx]
		}
		return s
	}
	// padded is a value of a VR padded with spaces, AE and SH here, without
	// its trailing spaces, which PS3.5 Table 6.2-1 makes non-significant: a
	// title of odd length is read as it was given, not with the space that
	// made it even. Leading spaces are kept. They are as non-significant,
	// but the meta is written back from these fields, so a title read
	// without them would be written without them; a trailing pad is put
	// back by the writer as it was.
	padded := func(b []byte) string {
		return strings.TrimRight(toString(b), " ")
	}

	// uid is a UI value without its padding. PS3.5 6.2 pads a UID with a
	// NUL, but writers pad with a space too, and a Transfer Syntax UID read
	// with its space names no syntax: a big endian data set was then read as
	// little endian and lost. pydicom and dcmdump read it.
	uid := func(b []byte) string {
		return strings.TrimRight(toString(b), " ")
	}

	switch {
	case group == 0x0002 && element == 0x0001:
		metaInfo.FileMetaInformationVersion = value
	case group == 0x0002 && element == 0x0002:
		metaInfo.MediaStorageSOPClassUID = uid(value)
	case group == 0x0002 && element == 0x0003:
		metaInfo.MediaStorageSOPInstanceUID = uid(value)
	case group == 0x0002 && element == 0x0010:
		metaInfo.TransferSyntaxUID = uid(value)
	case group == 0x0002 && element == 0x0012:
		metaInfo.ImplementationClassUID = uid(value)
	case group == 0x0002 && element == 0x0013:
		metaInfo.ImplementationVersionName = padded(value)
	// Application Entity titles are (0002,0016..0018) per PS3.6; the 0x0100
	// range previously used here belongs to Private Information attributes.
	case group == 0x0002 && element == 0x0016:
		metaInfo.SourceApplicationEntityTitle = padded(value)
	case group == 0x0002 && element == 0x0017:
		metaInfo.SendingApplicationEntityTitle = padded(value)
	case group == 0x0002 && element == 0x0018:
		metaInfo.ReceivingApplicationEntityTitle = padded(value)
	}

	return nil
}

// SpecificCharacterSetTag is (0008,0005).
const SpecificCharacterSetTag = tag.Tag(0x00080005)

// TextEncodings returns the character encodings in force for the text of a
// data set: those its Specific Character Set (0008,0005) declares, or, when
// it has none, inherited, which is what the data set it is an item of uses
// (PS3.3 C.12.1.1.2). Pass nil for the top of a file. The result is what
// DecodeText takes.
//
// It is for a program that shows the elements of a File as they are in
// the file. GetDataset applies the same rules and returns text already
// decoded.
func TextEncodings(elements []*DataElementValue, inherited []string) []string {
	encodings, _ := EncodingsFor(context.Background(), elements, inherited)
	return encodings
}

// DecodeText returns a value of the given VR as UTF-8 text, decoded under
// encodings as TextEncodings returns them. Only the VRs a character set
// applies to are decoded with it; a UI or a DA is in the default repertoire
// whatever the data set declares. A value that does not decode is returned
// as it is.
func DecodeText(vrName string, value []byte, encodings []string) string {
	return string(DecodeTextValue(context.Background(), vrName, value, encodings))
}

// EncodingsFor settles the character set for a data set, and reports whether it
// is a fallback rather than what the file asked for.
//
// PS3.5 6.1.2.3: an absent or empty Specific Character Set means the default
// repertoire, which is ASCII. Files holding Latin-1 names under no declaration
// are common from older equipment, and pydicom decodes them with iso8859 and
// warns. Doing the same rescues the names; leaving the bytes alone and then
// declaring ISO_IR 192 over them, which is what happened before, destroyed them
// on the next write.
func EncodingsFor(ctx context.Context, elements []*DataElementValue, inherited []string) (encodings []string, fellBack bool) {
	for _, elem := range elements {
		if elem.Tag != SpecificCharacterSetTag {
			continue
		}
		declared := ParseSpecificCharacterSet(strings.TrimSpace(string(elem.Value)))
		if len(declared) == 0 {
			return []string{charset.DefaultEncoding}, true
		}
		converted, err := charset.ConvertEncodingsWithContext(ctx, declared)
		if err != nil || len(converted) == 0 {
			return []string{charset.DefaultEncoding}, true
		}
		return converted, isFallbackEncoding(declared, converted)
	}
	if inherited != nil {
		return inherited, false
	}
	return []string{charset.DefaultEncoding}, true
}

// isFallbackEncoding reports whether the conversion gave the default because it
// did not recognize what was declared, rather than because Latin-1 was asked
// for. ISO_IR 999 decodes correctly today through this path; the caller is
// still entitled to know a guess was made.
func isFallbackEncoding(declared, converted []string) bool {
	if len(converted) != 1 || converted[0] != charset.DefaultEncoding {
		return false
	}
	for _, term := range declared {
		switch strings.TrimSpace(term) {
		case "", "ISO_IR 6", "ISO 2022 IR 6", "ISO_IR 100", "ISO 2022 IR 100":
			return false
		}
	}
	return true
}

// DecodeTextValue converts a text value from its declared character set to
// UTF-8, leaving everything else alone.
//
// Without this the ordinary accessors hand back whatever bytes were in the file,
// so a name written in Greek, Hebrew, Japanese or plain accented Latin comes out
// as mojibake unless the caller knows to reach for the decoding API. That is
// most of the world, and it is not something a caller can be expected to
// discover from a wrong-looking string.
func DecodeTextValue(ctx context.Context, vrName string, value []byte, encodings []string) []byte {
	if len(value) == 0 || len(encodings) == 0 || !vr.IsText(vrName) {
		return value
	}

	delimiters := charset.DefaultTextDelimiters
	if vrName == "PN" {
		delimiters = charset.PersonNameDelimiters
	}
	// The declaration covers only some text VRs. A CS, UI or DA is in the
	// default repertoire whatever it says, so decoding one with the declared
	// set read the bytes E9 58 as "щX" under ISO_IR 144, where pydicom reads
	// "éX" (#198).
	if !vr.IsCharacterSet(vrName) {
		encodings = []string{charset.DefaultEncoding}
	}

	decoded, err := charset.DecodeBytesWithContext(ctx, value, encodings, delimiters)
	if err != nil {
		// A value that will not decode is left as it was found. Dropping it
		// would lose data that is merely in an encoding this build does not
		// know, and the caller can still reach the bytes through the file.
		return value
	}
	// Text that decodes to itself, ASCII above all, is the bytes read: the
	// data set holds them and not a copy, and a writer keeping the file as
	// it was sees the value is the one read.
	if decoded == string(value) {
		return value
	}
	return []byte(decoded)
}

// Read reads a whole file, as options say. It logs to options.Logger, or
// when that is nil to the logger ctx carries (config.WithLogger). filereader.ReadDICOMFileWithOptions and
// attributes.Read are this.
//
// A ctx that is canceled ends the read with its error (context.Canceled or
// context.DeadlineExceeded) and no File: the parser looks at it every 256
// elements and every megabyte of value bytes copied, so a read of a
// gigabyte stops within a few milliseconds.
func Read(ctx context.Context, reader filebase.Reader, options ReadOptions) (file *File, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	check := ctxcheck.New(ctx)
	if check != nil {
		reader = &cancelReader{Reader: reader, check: check}
		// Whatever the parser made of a read that failed once the context
		// was done (a truncation, a malformed element), the read was
		// canceled, and says so.
		defer func() {
			if canceled := check.Err(); canceled != nil {
				file, err = nil, canceled
			}
		}()
	}
	dfr := NewReader(reader)
	dfr.options = options
	dfr.check = check
	// The logger travels in a context rather than through a global, so two
	// reads at once each log where they were told to (config.WithLogger).
	dfr.ctx = config.WithLogger(ctx, options.Logger)

	dicomFile := &File{
		DataElements: make([]*DataElementValue, 0),
	}
	// Whether the encoding has to be worked out from the data set itself.
	sniffed := false
	// Bits Allocated as it is read, for the Pixel Data byte-order swap below.
	bitsAllocated := 0
	// How many warnings belonged to the meta header. Warnings recorded while the
	// data set is parsed are appended after it, and were never copied to the
	// file at all: the copy below happens before the data set is read, so a
	// truncated or overrunning sequence warned into a slice nobody looked at.
	metaWarningCount := 0

	// A DICOM Part 10 file opens with a 128-byte preamble and the characters
	// DICM. A raw DICOM stream — as produced by some modalities, and what
	// travels on the network — has neither and begins directly with the data
	// set. Detect which this is rather than assuming.
	hasPreamble := false
	if options.TransferSyntaxUID == "" {
		if hasPreamble, err = dfr.detectPreamble(); err != nil {
			return nil, kindErr(ReadErrorBadPreamble, err)
		}
	}
	dicomFile.HasPreamble = hasPreamble
	if hasPreamble {
		dicomFile.Preamble = dfr.preamble
	}

	var metaInfo *FileMetaInfo
	if hasPreamble {
		metaInfo, err = dfr.ReadFileMetaInfo()
		if err != nil {
			return nil, kindErr(ReadErrorBadFileMeta, fmt.Errorf("failed to read file meta information: %w", err))
		}
		dicomFile.FileMetaInfo = metaInfo
		dicomFile.MetaElements = dfr.metaElements
		dicomFile.MetaGroupLength = dfr.metaGroupLength
		dicomFile.Warnings = append(dicomFile.Warnings, dfr.metaWarnings...)
		metaWarningCount = len(dfr.metaWarnings)
	} else if options.TransferSyntaxUID != "" {
		// A data set whose syntax the caller knows, a DIMSE message's.
		metaInfo = &FileMetaInfo{TransferSyntaxUID: options.TransferSyntaxUID}
		dicomFile.FileMetaInfo = metaInfo
	} else {
		// Without a meta header there is no stated transfer syntax. Implicit VR
		// Little Endian is the DICOM default (PS3.5 Section 10.1), but the first
		// element usually says otherwise plainly enough to read, so look before
		// falling back to it.
		metaInfo = &FileMetaInfo{}
		dicomFile.FileMetaInfo = metaInfo
		sniffed = true
	}

	dicomFile.DataSetOffset = dfr.position

	ts := metaInfo.TransferSyntaxUID
	dicomFile.ExplicitVR, dicomFile.IsLittleEndian = determineTransferSyntax(ts)

	// Why the encoding is not known from the file meta group, when it is not.
	// Transfer Syntax UID (0002,0010) is Type 1, and files are written
	// without it, or with a UID that is not a transfer syntax at all. Either
	// way the group says nothing of how the data set is encoded, and a
	// reader that assumed implicit VR lost every element of one that was
	// explicit (#273). The data set's first element says, as it does for a
	// file with no meta group, and the reader says that it looked.
	//
	// unstated is what is said, up to the encoding the data set is read as.
	unstated := ""
	switch {
	case sniffed:
		unstated = "no file meta header; parsing as a raw data set in"
	case ts == "":
		unstated = "the file meta has no Transfer Syntax UID (0002,0010); reading the data set as"
	case !uid.InTransferSyntaxRoot(ts):
		unstated = "Transfer Syntax UID " + ts + " is not one the standard registers; reading the data set as"
	}
	if unstated != "" {
		explicit, little, looked := dfr.sniffDataSetHead()
		if looked {
			dicomFile.ExplicitVR, dicomFile.IsLittleEndian = explicit, little
		}
		warning := unstated + " " + describeEncoding(dicomFile.ExplicitVR, dicomFile.IsLittleEndian)
		// A file with a meta group was expected to say. Whether the
		// encoding was read off the data set or assumed is worth knowing.
		switch {
		case sniffed:
		case looked:
			warning += ", judged from its first element"
		default:
			warning += ", the default"
		}
		dicomFile.Warnings = append(dicomFile.Warnings, warning)
	}

	// Under the Deflated syntax the meta header is uncompressed but everything
	// after it is raw DEFLATE. Inflate the remainder and continue from that,
	// since the element parser reads a plain data set.
	if ts == DeflatedExplicitVRLittleEndianUID {
		// How many compressed bytes are left bounds how far they may expand.
		// A non-seekable source cannot answer, and inflateRemainder falls back
		// to the absolute ceiling when told a non-positive size.
		compressedSize := int64(-1)
		if size, sizeErr := dfr.streamSizeOnce(); sizeErr == nil {
			compressedSize = size - dfr.position
		}

		if dfr.options.SkipBulkData {
			// A read that leaves the bulk values where they are is a read that
			// does not want them in memory, and inflating the whole data set
			// into a slice to find where they end put them there: a deflated
			// file with a 200 MB value took 200 MB to read. The inflated bytes
			// are a stream instead, measured once (the bound against a bomb
			// holds exactly as it does below) and read forward, a skipped
			// value being inflated and dropped. The data set is then read
			// with the memory of its attributes.
			stream, err := inflate.Open(reader, compressedSize, MaxInflatedDatasetSize)
			if err != nil {
				return nil, kindErr(ReadErrorBadDeflate, fmt.Errorf("failed to inflate deflated data set: %w", err))
			}
			reader = dfr.cancellable(filebase.NewFileReader(stream))
		} else {
			inflated, err := inflateRemainder(reader, compressedSize)
			if err != nil {
				return nil, kindErr(ReadErrorBadDeflate, fmt.Errorf("failed to inflate deflated data set: %w", err))
			}
			reader = dfr.cancellable(filebase.NewFileReader(bytes.NewReader(inflated)))
		}
		dfr.reader = reader
		// Offsets now refer to the inflated data set, which begins at zero.
		dicomFile.Deflated = true
		dfr.position = 0
		dfr.streamSizeKnown = false
	}

	if dicomFile.IsLittleEndian {
		reader.SetByteOrder(filebase.LittleEndian)
	} else {
		reader.SetByteOrder(filebase.BigEndian)
	}

	var topOrder tagOrder
	// strayAt is where a delimitation item stood at the top level, -1 when
	// none has; an element read after it sets Overrun.
	strayAt := int64(-1)
	strays := 0
	for {
		heldBefore := dfr.held
		element, err := dfr.ReadDataElement(dicomFile.ExplicitVR)
		if err != nil {
			if err == io.EOF {
				break
			}
			// A read the context ended is neither truncated nor malformed,
			// and says nothing about the file.
			if canceled := dfr.check.Err(); canceled != nil {
				return nil, canceled
			}
			// Visit ended the read: on purpose, which is no error, or with
			// its own error, which no test below may take for a truncation.
			if errors.Is(err, ErrStopVisit) {
				dicomFile.Stopped = true
				break
			}
			var ve *visitError
			if errors.As(err, &ve) {
				return nil, ve
			}
			// The caller's maximum ends the read. It is not a truncation, and
			// the tests on the text below must never take it for one.
			if errors.Is(err, ErrValueTooLong) {
				return nil, err
			}
			// So does the maximum depth of nesting. Stopping there and
			// keeping what came before, as this did, dropped every element
			// from the deep sequence on with no sign but a warning.
			if errors.Is(err, ErrNestingTooDeep) {
				return nil, err
			}
			errMsg := err.Error()
			// An element declaring more bytes than the file holds means the file
			// is truncated. Everything read so far is kept and the incomplete
			// element is dropped, with a warning naming it.
			//
			// pydicom instead returns the element with whatever bytes were
			// present — 8130 of a declared 8192 for MR_truncated.dcm. That is a
			// deliberate difference rather than an oversight: a partially read
			// pixel buffer handed back as PixelData can be rendered as an image
			// without anything looking wrong, and for a value the caller cannot
			// tell is short, dropping it is safer than shortening it. Callers
			// wanting the partial bytes have the file and the offset from the
			// warning.
			//
			// So is a stream that ends anywhere else inside an element: in its
			// tag, VR or length. Only the end before an element's first byte
			// is the end of the data set.
			if isCut(err) || endOfStream(err) ||
				strings.Contains(errMsg, "claimed") && strings.Contains(errMsg, "bytes") ||
				strings.Contains(errMsg, "exceeds") {
				dfr.logger().Warn("filereader: file is truncated; dropping the incomplete element",
					"position", dfr.position, "err", err)
				dicomFile.Warnings = append(dicomFile.Warnings,
					fmt.Sprintf("file is truncated at position %d; the incomplete element was "+
						"dropped and the %d elements before it are intact: %v",
						dfr.position, len(dicomFile.DataElements), err))
				dicomFile.Truncated = true
				dicomFile.EndsInsideAnElement = true
				break
			}
			return nil, kindErr(ReadErrorMalformedElement, fmt.Errorf("failed to read data element: %w", err))
		}

		// Big endian values are converted once here so that everything
		// downstream can assume little endian; see normalizeByteOrder.
		if !dicomFile.IsLittleEndian {
			normalizeByteOrder(element, bitsAllocated)
		}
		// Bits Allocated decides how wide a native Pixel Data sample is, and it
		// precedes Pixel Data in every conforming file (group 0028 before 7FE0).
		if element.Tag == bitsAllocatedTag && len(element.Value) >= 2 {
			bitsAllocated = int(binary.LittleEndian.Uint16(element.Value))
		}

		if err := validateDataElement(element); err != nil {
			dicomFile.Warnings = append(dicomFile.Warnings,
				fmt.Sprintf("tag %s: %v", element.Tag.String(), err))
		}

		// A delimitation item at the top level is stray: the sequence parser
		// consumes every one that closes a sequence or an item, so one here
		// closes nothing. It used to end the data set, dropping every element
		// after it with no flag and no warning; pydicom does that for an item
		// delimiter and reads on past a sequence delimiter. It is stepped
		// over and the elements after it are read. Most often a sequence or
		// item before it declared a length shorter than what it held, so what
		// follows was meant to be inside it and is read at the top level
		// instead: once an element follows, the lengths did not describe the
		// bytes, and Overrun says so. One that ends the file misreads nothing
		// and is a warning only.
		if element.Tag == tag.SequenceDelimiterTag || element.Tag == tag.ItemDelimiterTag {
			// Said once: a file of nothing else must not grow a warning for
			// every 8 bytes.
			if strays++; strayAt < 0 {
				strayAt = element.Position.Offset
				dfr.warn("stray delimitation item %s at %d at the top level, outside any sequence or item; "+
					"stepped over", element.Tag.String(), element.Position.Offset)
			}
			continue
		}
		if strayAt >= 0 && !dfr.overrun {
			dfr.overrun = true
			dfr.warn("elements follow the stray delimitation item at %d and are read at the top level, "+
				"where the lengths before them did not place them", strayAt)
		}

		dfr.checkTagOrder(&topOrder, element.Tag, element.Position.Offset, false)
		keep, err := dfr.visited(element, heldBefore)
		if errors.Is(err, ErrStopVisit) {
			dicomFile.Stopped = true
			break
		}
		if err != nil {
			return nil, err
		}
		if keep {
			dicomFile.DataElements = append(dicomFile.DataElements, element)
		}
	}
	dfr.orderSummary()
	if strays > 1 {
		dfr.warn("%d stray delimitation items at the top level in all, the first at %d", strays, strayAt)
	}

	// A file that declares explicit VR and holds elements without one is
	// not conformant, and readable: the reader took each as implicit, with
	// its VR from the dictionary, as pydicom does. Said once, with how many.
	if dfr.implicitElements > 0 {
		warning := fmt.Sprintf("%d element(s) are written without a VR in a data set that declares "+
			"explicit VR, the first at %s; each was read as implicit VR, with its VR from the dictionary",
			dfr.implicitElements, dfr.firstImplicit)
		dfr.logger().Warn("filereader: " + warning)
		dfr.warn("%s", warning)
	}

	// The warnings recorded while the data set was parsed, which the copy above
	// could not have seen.
	if len(dfr.metaWarnings) > metaWarningCount {
		dicomFile.Warnings = append(dicomFile.Warnings, dfr.metaWarnings[metaWarningCount:]...)
	}
	// A read that ended where the context was found done, without a
	// failure to report, ends with the context's error all the same.
	if err := dfr.check.Now(); err != nil {
		return nil, err
	}
	dicomFile.TagOrderViolations = dfr.orderKept
	dicomFile.TagOrderViolationCount = dfr.orderViolations
	dicomFile.Truncated = dicomFile.Truncated || dfr.truncated
	dicomFile.EndsInsideAnElement = dicomFile.EndsInsideAnElement || dfr.endsInsideAnElement
	dicomFile.Overrun = dfr.overrun

	return dicomFile, nil
}

// cancellable wraps a source the read moves to, the inflated data set of a
// deflated file, in a cancelReader when the read can be canceled.
func (dfr *Reader) cancellable(reader filebase.Reader) filebase.Reader {
	if dfr.check == nil {
		return reader
	}
	return &cancelReader{Reader: reader, check: dfr.check}
}

// DeflatedExplicitVRLittleEndianUID is the transfer syntax whose data set is
// DEFLATE-compressed after the file meta header (PS3.5 Annex A.5). It stays an
// untyped constant, which a computed value could not be (a caller may switch on
// it); TestDeflatedUIDIsTheRegistrys holds it to the uid registry.
const DeflatedExplicitVRLittleEndianUID = "1.2.840.10008.1.2.1.99"

// MaxInflatedDatasetSize bounds how far a deflated data set may expand.
//
// DEFLATE reaches ratios above 1000:1 on repetitive input, so a small file can
// otherwise expand without limit. 256 MiB is far above any legitimate DICOM
// data set while keeping a hostile one cheap to reject.
const MaxInflatedDatasetSize int64 = 256 << 20

// inflateRemainder reads everything left in the stream and inflates it,
// refusing input that expands past what a stream of compressedSize bytes is
// allowed to produce.
//
// Pass a non-positive compressedSize when the remaining length is unknown, as
// it is for a non-seekable source; MaxInflatedDatasetSize is then the only
// bound available.
func inflateRemainder(reader filebase.Reader, compressedSize int64) ([]byte, error) {
	// The limit scales with the compressed size, up to the ceiling. A source
	// that can seek is inflated twice, first only counting, so a bomb is
	// refused having held nothing and a data set that fits is held once at
	// its size; read into a growing buffer, a 280 KB file held 600 MB before
	// it was refused. One that cannot seek grows a buffer up to the limit.
	limit := inflate.LimitFor(compressedSize, MaxInflatedDatasetSize)
	var out []byte
	var tooLarge bool
	var err error
	if start, seekErr := reader.Seek(0, io.SeekCurrent); seekErr == nil {
		out, tooLarge, err = inflate.Measured(func() (io.ReadCloser, error) {
			if _, err := reader.Seek(start, io.SeekStart); err != nil {
				return nil, err
			}
			return flate.NewReader(reader), nil
		}, limit)
	} else {
		zr := flate.NewReader(reader)
		defer zr.Close()
		out, tooLarge, err = inflate.Capped(zr, limit)
	}
	if err != nil {
		return nil, err
	}
	if tooLarge {
		return nil, kindErr(ReadErrorBadDeflate, fmt.Errorf("data set of %d compressed bytes expands beyond the %d byte limit allowed for its size",
			compressedSize, limit))
	}
	return out, nil
}

// determineTransferSyntax determines the VR type and byte order from a transfer syntax UID.
// Returns (explicitVR, littleEndian).
//
// Examples:
// - ImplicitVRLittleEndian (default): (false, true)
// - ExplicitVRLittleEndian: (true, true)
// - ExplicitVRBigEndian: (true, false)
// - Compressed formats (JPEG, RLE, etc.): (true, true)
func determineTransferSyntax(ts string) (bool, bool) {
	return uid.TransferSyntaxEncoding(ts)
}

// validateDataElement validates a data element against the DICOM dictionary.
// It checks that:
// 1. Standard tags are registered in the DICOM dictionary
// 2. The tag is not retired
// 3. The VR matches the dictionary entry (or is a valid variant like "OB or OW")
//
// Private tags (odd group numbers) always pass validation.
func validateDataElement(elem *DataElementValue) error {
	dict := tag.GlobalDictionary()
	info := dict.Get(elem.Tag)

	if info == nil {
		// Any odd group passes, private or one PS3.5 7.1.1 reserves.
		if elem.Tag.Group()&1 == 1 {
			return nil
		}
		// Group lengths, (gggg,0000), are standard but not enumerated in the
		// dictionary. See tag.IsGroupLength.
		if elem.Tag.IsGroupLength() {
			return nil
		}
		return fmt.Errorf("unknown standard tag: %s", elem.Tag)
	}

	if info.Retired {
		return fmt.Errorf("tag %s (%s) is retired", elem.Tag, info.Name)
	}

	if elem.VR != "" && info.VR != "" {
		if !vr.MatchesDictionary(elem.VR, info.VR) {
			return fmt.Errorf("VR mismatch for %s: expected %s, got %s",
				elem.Tag, info.VR, elem.VR)
		}
	}

	return nil
}

// dictionaryVRForUN gives the VR to read a UN element with, or "" to keep UN.
//
// Only a public tag the dictionary knows unambiguously: a private tag has no
// entry to take a VR from, and an entry offering a choice ("US or SS") cannot be
// settled without the attributes that decide it, which is the writer's job
// (dataset.ResolveVR). Guessing either would describe bytes as something they
// may not be.
//
// Little endian only. Note 2 says a UN value is little endian whatever the
// transfer syntax, so in a big endian file a resolved value would be the one
// value in the data set that must not be byte-swapped — and normalizeByteOrder
// swaps by VR. Keeping UN there is correct rather than conservative: the bytes
// stay as they are, which is what UN means.
func dictionaryVRForUN(elemVR string, t tag.Tag, order filebase.ByteOrder) string {
	if elemVR != "UN" || order == filebase.BigEndian {
		return ""
	}
	if t.Group()%2 == 1 {
		// A private creator is LO by definition — its value is the vendor's own
		// name (PS3.5 7.8.1) — so it needs no dictionary. Every other private
		// tag keeps UN: there is no entry to take a VR from.
		if e := t.Element(); e >= 0x0010 && e <= 0x00FF {
			return "LO"
		}
		return ""
	}
	known := t.GetVR()
	if known == "" || known == "UN" || vr.OffersChoice(known) {
		return ""
	}
	return known
}

// normalizeByteOrder converts an element's value from big endian to the little
// endian representation the rest of the library assumes.
//
// Dataset stores values as opaque bytes with no record of how to interpret
// them, and everything downstream — pixel access, numeric conversion, the JSON
// model — reads them as little endian. Rather than thread the file's byte order
// through all of that, big endian values are normalised once here, so a data
// set means the same thing regardless of how the file was encoded.
func normalizeByteOrder(elem *DataElementValue, bitsAllocated int) {
	// Native Pixel Data is reversed at its sample width, not at the width OW
	// implies: at 32 or 64 bits the two-byte swap leaves each sample's halves
	// transposed, which is #124. Encapsulated Pixel Data is fragments, not
	// samples, and is never reversed.
	if elem.Tag == pixelDataTag && !elem.UndefinedLength {
		vr.SwapBytes(elem.Value, vr.PixelDataSwapWidth(elem.VR, bitsAllocated))
	} else {
		// Swap in place: the value was allocated by this reader and is not shared.
		vr.SwapByteOrder(elem.VR, elem.Value)
	}

	// Sequence items carry their own elements, encoded the same way, and an
	// item describing its own image — an icon — has its own Bits Allocated.
	for _, item := range elem.Items {
		itemBits := 0
		for _, nested := range item.Elements {
			normalizeByteOrder(nested, itemBits)
			if nested.Tag == bitsAllocatedTag && len(nested.Value) >= 2 {
				itemBits = int(binary.LittleEndian.Uint16(nested.Value))
			}
		}
	}
}

// bitsAllocatedTag is (0028,0100) and pixelDataTag is (7FE0,0010).
var (
	bitsAllocatedTag = tag.New(0x0028, 0x0100)
	pixelDataTag     = tag.New(0x7FE0, 0x0010)
)

// isPlausibleVR reports whether two bytes could be a Value Representation.
//
// Every VR is two uppercase ASCII letters (PS3.5 §6.2). Checking the shape
// rather than membership in the list of known VRs is deliberate: a private or
// future VR this build does not recognize is still a VR, and treating it as a
// length would corrupt the rest of the file. The check only has to separate
// "this is a VR" from "this is the low half of a length".
func isPlausibleVR(b []byte) bool {
	if len(b) != 2 {
		return false
	}
	return b[0] >= 'A' && b[0] <= 'Z' && b[1] >= 'A' && b[1] <= 'Z'
}

// readExplicitLength reads the value length of an explicit VR element.
//
// Short-form VRs carry a 2-byte length; the rest carry two reserved bytes and
// then a 4-byte one (PS3.5 §7.1.2). Both are read through the reader so its byte
// order applies — assembling them by hand hardcodes little endian and corrupts
// every length in a big endian file.
func (dfr *Reader) readExplicitLength(element *DataElementValue) error {
	if isShortVR(element.VR) {
		short, err := dfr.reader.ReadUint16()
		if err != nil {
			return fmt.Errorf("failed to read value length: %w", err)
		}
		element.Length = uint32(short)
		dfr.position += 2
		return nil
	}

	reserved := make([]byte, 2)
	if err := dfr.reader.ReadBytes(reserved); err != nil {
		return fmt.Errorf("failed to read reserved bytes: %w", err)
	}
	dfr.position += 2

	length, err := dfr.reader.ReadUint32()
	if err != nil {
		return fmt.Errorf("failed to read value length: %w", err)
	}
	element.Length = length
	dfr.position += 4
	return nil
}

// tryReadMetaGroupLength reads (0002,0000) if it is the next element.
//
// It reports whether the element was there. A file that omits it is
// non-conformant but readable, so the absence is not an error — the tag is put
// back and the caller finds the end of the header by watching the group instead.
func (dfr *Reader) tryReadMetaGroupLength() (uint32, bool, error) {
	start, err := dfr.reader.Seek(0, io.SeekCurrent)
	if err != nil {
		// Not seekable, so the tag cannot be put back: require the element,
		// which is what a conformant file has anyway.
		length, err := dfr.ReadFileMetaInformationGroupLength()
		return length, err == nil, err
	}

	tagValue, err := dfr.ReadTag()
	if err != nil {
		return 0, false, fmt.Errorf("failed to read the first meta element tag: %w", err)
	}

	if tagValue != tag.New(0x0002, 0x0000) {
		if _, seekErr := dfr.reader.Seek(start, io.SeekStart); seekErr != nil {
			return 0, false, seekErr
		}
		dfr.position = start
		dfr.logger().Warn("filereader: file meta header has no group length element",
			"firstTag", tagValue.String())
		return 0, false, nil
	}

	// Rewind and let the dedicated reader consume the whole element, so its
	// VR and length checks still apply.
	if _, err := dfr.reader.Seek(start, io.SeekStart); err != nil {
		return 0, false, err
	}
	dfr.position = start

	length, err := dfr.ReadFileMetaInformationGroupLength()
	if err != nil {
		return 0, false, err
	}
	return length, true, nil
}

// sniffDataSetEncoding reports how a data set with no file meta header is
// encoded, by looking at its first element.
//
// PS3.5 Section 10.1 makes Implicit VR Little Endian the default, and assuming
// it is what this used to do. But the default applies to a stream that carries
// no other information, and the first element carries plenty: an explicit VR
// data set puts two ASCII letters where an implicit one puts the low half of a
// length. The two are distinguishable, and the cost of not distinguishing them
// is total — reading an explicit VR stream as implicit takes the VR characters
// as part of the length, which then runs past the end of the file, and every
// element is dropped. pydicom's corpus has two such files, and both produced an
// empty data set and no error.
//
// Endianness follows from the group number. A data set begins at group 0x0002
// or 0x0008, so of the two readings the correct one is the smaller: 0x0008 one
// way is 0x0800 the other. Implicit VR is always little endian — the standard
// defines no implicit big-endian syntax — so only the explicit case has a
// choice to make.
//
// A group that reads the same both ways, (0000,0000) say, tells nothing, so the
// element is stepped over and the next one decides; each byte order measures
// the element with its own reading of the length, and an order whose next
// element has no VR is not the one. The head holds as many bytes as there are
// to look at; past its end the explicit answer stays, little endian.
//
// Returns false if the head is too short to tell, leaving the default in place.
func sniffDataSetEncoding(head []byte) (explicitVR, littleEndian, ok bool) {
	if len(head) < 8 {
		return false, true, false
	}

	if !vr.IsValid(string(head[4:6])) {
		// No VR where an explicit data set would put one, so implicit — which
		// exists only in little endian.
		return false, true, true
	}
	return true, sniffByteOrder(head), true
}

// sniffByteOrder reports whether the explicit VR element at the start of head,
// and the ones after it while their group reads the same both ways, are little
// endian.
func sniffByteOrder(head []byte) bool {
	for len(head) >= 8 {
		groupLE := uint16(head[0]) | uint16(head[1])<<8
		groupBE := uint16(head[0])<<8 | uint16(head[1])
		if groupLE != groupBE {
			return groupLE < groupBE
		}
		nextLE, okLE := nextExplicitElement(head, true)
		nextBE, okBE := nextExplicitElement(head, false)
		switch {
		case okLE && okBE && nextLE == nextBE:
			head = head[nextLE:] // the length reads the same as well
		case okLE && !okBE:
			return true
		case okBE && !okLE:
			return false
		default:
			return true // both or neither lead to an element: no telling
		}
	}
	return true
}

// nextExplicitElement measures the explicit VR element at the start of head in
// one byte order and reports where the next element starts, if one with a VR
// starts there inside head.
func nextExplicitElement(head []byte, little bool) (int, bool) {
	name := string(head[4:6])
	header, length := 8, uint64(0)
	if vr.HasLongLength(name) {
		if len(head) < 12 {
			return 0, false
		}
		header = 12
		if little {
			length = uint64(binary.LittleEndian.Uint32(head[8:12]))
		} else {
			length = uint64(binary.BigEndian.Uint32(head[8:12]))
		}
	} else if little {
		length = uint64(binary.LittleEndian.Uint16(head[6:8]))
	} else {
		length = uint64(binary.BigEndian.Uint16(head[6:8]))
	}
	next := uint64(header) + length
	if next+8 > uint64(len(head)) || !vr.IsValid(string(head[next+4:next+6])) {
		return 0, false
	}
	return int(next), true
}

// sniffDataSetHead peeks at the first element and reports how it is encoded,
// leaving the stream where it found it.
func (dfr *Reader) sniffDataSetHead() (explicitVR, littleEndian, ok bool) {
	start, err := dfr.reader.Seek(0, io.SeekCurrent)
	if err != nil {
		return false, true, false // not seekable: cannot look without consuming
	}
	// Enough for a few short elements, in case the first ones read the same
	// in both byte orders; a shorter data set is looked at whole.
	head := make([]byte, 256)
	n, readErr := io.ReadFull(dfr.reader, head)
	if _, seekErr := dfr.reader.Seek(start, io.SeekStart); seekErr != nil {
		return false, true, false
	}
	dfr.position = start
	if readErr != nil && !errors.Is(readErr, io.ErrUnexpectedEOF) {
		return false, true, false
	}
	return sniffDataSetEncoding(head[:n])
}

// describeEncoding names an encoding for a warning message.
func describeEncoding(explicitVR, littleEndian bool) string {
	vr, order := "implicit VR", "little endian"
	if explicitVR {
		vr = "explicit VR"
	}
	if !littleEndian {
		order = "big endian"
	}
	return vr + " " + order
}
