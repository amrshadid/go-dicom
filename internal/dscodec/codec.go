// Package dscodec encodes and decodes a DICOM data set body (PS3.5 7.1) in a
// transfer syntax, with no preamble and no File Meta Information: the form a
// data set takes in a DIMSE message (PS3.7), in an Encrypted Attributes Data
// Set (PS3.15 E.1.1) and wherever a data set travels without a Part 10 file
// around it. The network package's EncodeDataset, DecodeDataset and
// DecodeUNSequence are wrappers over it.
package dscodec

import (
	"bytes"
	"compress/flate"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"log/slog"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	internalfilereader "github.com/amrshadid/go-dicom/internal/filereader"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
)

// Transfer syntaxes the layout differs for, from the registry.
var (
	implicitVRLittleEndian         = uid.ImplicitVRLittleEndian().String()
	explicitVRBigEndian            = uid.BigEndianTransferSyntax().String()
	deflatedExplicitVRLittleEndian = uid.MustTransferSyntaxUID("DeflatedExplicitVRLittleEndian")
)

// pixelDataTag is (7FE0,0010).
var pixelDataTag = tag.New(0x7FE0, 0x0010)

// Error is a data set that cannot be encoded or decoded. Code is "ENCODE_DS",
// "DECODE_DS" or "DECOMPRESSION_LIMIT".
type Error struct {
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

func newError(code, message string) *Error { return &Error{Code: code, Message: message} }

func newErrorf(code, format string, args ...interface{}) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// undefinedLength is the DICOM sentinel marking an element whose extent is
// delimited rather than stated (PS3.5 Section 7.1).
const undefinedLength uint32 = 0xFFFFFFFF

// Encoding describes how a data set is laid out on the wire for a
// given transfer syntax.
type Encoding struct {
	ExplicitVR bool
	BigEndian  bool
	Deflated   bool

	// Encapsulated means Pixel Data is carried as fragments, which PS3.5 A.4
	// requires be sent with undefined length.
	Encapsulated bool
}

// ForTransferSyntax maps a transfer syntax UID onto its wire encoding.
//
// Every compressed syntax (JPEG, JPEG-LS, JPEG 2000, RLE, MPEG, ...) encodes the
// surrounding data set as Explicit VR Little Endian and compresses only the
// pixel data, so they all fall through to the explicit little-endian default.
func ForTransferSyntax(ts string) Encoding {
	switch ts {
	case implicitVRLittleEndian:
		return Encoding{ExplicitVR: false, BigEndian: false}
	case explicitVRBigEndian:
		return Encoding{ExplicitVR: true, BigEndian: true}
	case deflatedExplicitVRLittleEndian:
		return Encoding{ExplicitVR: true, BigEndian: false, Deflated: true}
	case "":
		// No negotiated syntax known; DICOM's default encoding is implicit VR LE.
		return Encoding{ExplicitVR: false, BigEndian: false}
	default:
		return Encoding{ExplicitVR: true, BigEndian: false,
			Encapsulated: compress.IsEncapsulated(ts)}
	}
}

// byteOrder returns the binary.ByteOrder for this encoding.
func (e Encoding) byteOrder() binary.ByteOrder {
	if e.BigEndian {
		return binary.BigEndian
	}
	return binary.LittleEndian
}

// Encode serializes a data set using the given transfer syntax: the data set
// body alone, with no preamble and no File Meta Information, deflated when the
// syntax is Deflated Explicit VR Little Endian. Pixel Data is written as it is
// held; a caller that must change its syntax first does so before (the network
// package transcodes).
func Encode(ds *dataset.Dataset, transferSyntax string) ([]byte, error) {
	if ds == nil {
		return nil, nil
	}
	enc := ForTransferSyntax(transferSyntax)
	body, err := encodeDatasetBody(ds, enc, nil)
	if err != nil {
		return nil, err
	}
	if enc.Deflated {
		return deflateBytes(body)
	}
	return body, nil
}

// DecodeUNSequence parses the value of an element whose VR is UN as the items
// of a sequence, for a private sequence that arrives as UN with a defined
// length: a sender that did not know the tag sends its value as it found it,
// and PS3.5 6.2.2 says such a value is encoded in Implicit VR Little Endian,
// whatever the transfer syntax around it. The reader keeps a defined-length
// UN value as bytes, as it cannot tell items from other bytes; a caller that
// knows the tag is a sequence walks it with this.
//
// The value must be items and nothing else: it starts with an Item tag
// (FFFE,E000), each item is of defined or undefined length, and the items end
// where the value does (a Sequence Delimitation Item there is accepted). It is
// read strictly, unlike a received data set: an item or element cut short or
// running past the length of what holds it, an undefined length with no
// delimiter before the end, and a Sequence Delimitation Item inside an item
// are each refused with an error rather than read as far as they go. Nesting
// is bounded as for a received data set.
func DecodeUNSequence(ctx context.Context, value []byte) (*sequence.Sequence, error) {
	if len(value) == 0 {
		return sequence.New(), nil
	}
	order := binary.LittleEndian
	if len(value) < 8 || order.Uint16(value[0:]) != tag.ItemTag.Group() || order.Uint16(value[2:]) != tag.ItemTag.Element() {
		return nil, newErrorf("DECODE_DS", "the value does not begin with an item (FFFE,E000); it is not a sequence")
	}
	if uint64(len(value)) >= uint64(undefinedLength) {
		return nil, newErrorf("DECODE_DS", "a value of %d bytes is longer than a defined length can say", len(value))
	}
	// The file reader's parser reads it, as the value of a sequence of
	// defined length in an Implicit VR Little Endian data set: a sequence
	// tag the dictionary knows, its length, then the value. What it would
	// read leniently and warn of (an item cut short or running past its
	// sequence, an undefined length with no delimiter, a delimiter in the
	// wrong place) is refused, as the value must be items and nothing else.
	wrapped := make([]byte, 8, 8+len(value))
	order.PutUint16(wrapped[0:], unSequenceCarrier.Group())
	order.PutUint16(wrapped[2:], unSequenceCarrier.Element())
	order.PutUint32(wrapped[4:], uint32(len(value)))
	wrapped = append(wrapped, value...)
	df, err := filereader.ReadContext(ctx, filebase.NewFileReader(bytes.NewReader(wrapped)),
		filereader.ReadOptions{TransferSyntaxUID: implicitVRLittleEndian, Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		return nil, newErrorf("DECODE_DS", "%v; the value is not a whole sequence", err)
	}
	if len(df.Warnings) > 0 {
		return nil, newErrorf("DECODE_DS", "%s; the value is not a whole sequence", df.Warnings[0])
	}
	seq, err := df.GetDataset().GetSequence(unSequenceCarrier)
	if err != nil {
		return nil, newErrorf("DECODE_DS", "the value is not a sequence: %v", err)
	}
	return seq, nil
}

// unSequenceCarrier is the tag DecodeUNSequence reads a value under:
// Referenced Series Sequence (0008,1115), which the dictionary says is SQ,
// so an Implicit VR reader takes its value as items.
var unSequenceCarrier = tag.New(0x0008, 0x1115)

// Decode parses a data set body encoded with the given transfer syntax (no
// preamble, no File Meta Information), inflating it first when the syntax is
// Deflated Explicit VR Little Endian. The validation warnings building it
// raises go to the logger ctx carries (config.WithLogger).
//
// It is the file reader's parser that reads it (filereader.ReadOptions.
// TransferSyntaxUID), so a received data set is read as a file's is, with
// the same leniency and bounds, and keeps how each element was encoded: a
// preserve write of it (filewriter.WriteOptions.Preserve) is the data set
// the peer sent. Its numbers are held little endian whatever the syntax, as
// a file's are, and Encode writes them back in the syntax's order. It had a
// parser of its own, which held a big endian data set's numbers as they
// came and kept nothing of the original encoding.
func Decode(ctx context.Context, data []byte, transferSyntax string) (*dataset.Dataset, error) {
	df, err := filereader.ReadContext(ctx, filebase.NewFileReader(bytes.NewReader(data)),
		filereader.ReadOptions{TransferSyntaxUID: transferSyntax})
	if err != nil {
		return nil, newErrorf("DECODE_DS", "%v", err)
	}
	// A message's data set arrives whole, so one that ends inside an element
	// was not encoded as the syntax says (a private syntax is read as Explicit
	// VR Little Endian) or was cut by its sender. The file reader drops the
	// element, or keeps the whole fragments of encapsulated Pixel Data, and
	// warns; the data set is refused instead, as the old parser refused it, so
	// a retrieve converting it counts a failed sub-operation rather than
	// sending what came before. A sequence left open at the end is read as far
	// as it goes, as it was.
	for _, w := range df.Warnings {
		if internalfilereader.EndsInsideAnElement(w) {
			return nil, newErrorf("DECODE_DS", "the data set ends inside an element; it is not encoded in %s as stated", transferSyntax)
		}
	}
	ds := df.GetDataset()
	ds.SetTransferSyntaxUID(transferSyntax)
	return ds, nil
}

// writeEncapsulated writes Pixel Data held as fragments: OB, undefined length,
// the items, and a Sequence Delimitation Item (PS3.5 A.4).
//
// It was written with its byte count, like any other element. pynetdicom accepts
// that, and dcmtk refuses it and aborts the association:
//
//	Found explicit length Pixel Data in top level dataset with transfer syntax
//	JPEG Lossless, Non-hierarchical, 1st Order Prediction: Only undefined length permitted
//
// filewriter had the same defect and was fixed first; this is its twin.
//
// Bytes that are not items are refused. Sending them would describe native
// pixels as fragments, which the receiver has no way to detect.
func writeEncapsulated(buf *bytes.Buffer, enc Encoding, data []byte) error {
	order := enc.byteOrder()
	if len(data) < 8 || order.Uint16(data[0:2]) != tag.ItemTag.Group() ||
		order.Uint16(data[2:4]) != tag.ItemTag.Element() {
		return newError("ENCODE_DS",
			"pixel data is not encapsulated, but the context negotiated a syntax that requires it")
	}

	for _, v := range []any{pixelDataTag.Group(), pixelDataTag.Element()} {
		if err := binary.Write(buf, order, v); err != nil {
			return err
		}
	}
	buf.WriteString(string(dataelem.OB))
	buf.Write([]byte{0x00, 0x00}) // reserved
	if err := binary.Write(buf, order, undefinedLength); err != nil {
		return err
	}
	buf.Write(data)
	for _, v := range []any{tag.SequenceDelimiterTag.Group(), tag.SequenceDelimiterTag.Element(), uint32(0)} {
		if err := binary.Write(buf, order, v); err != nil {
			return err
		}
	}
	return nil
}

// writeElement serializes a single data element.
func writeElement(buf *bytes.Buffer, enc Encoding, t tag.Tag, vr dataelem.VR, data []byte) error {
	order := enc.byteOrder()

	// The caller resolves the VR, since it determines the pad byte as well as the
	// header form. The VR field is still exactly two bytes (PS3.5 6.2) whatever
	// the caller did, so anything else goes out as UN.
	if len(vr) != 2 {
		vr = dataelem.UN
	}

	// DICOM requires every Data Element value to have an even length
	// (PS3.5 Section 7.1.1). Pad with the VR's designated padding character:
	// NUL for UI and the binary VRs, space for the text VRs.
	data = dataelem.PadToEven(vr, data)

	if err := binary.Write(buf, order, t.Group()); err != nil {
		return err
	}
	if err := binary.Write(buf, order, t.Element()); err != nil {
		return err
	}

	// Group FFFE holds the item and delimitation tags, which have a 4-byte
	// length and no VR in every transfer syntax (PS3.5 7.5), and
	// readElementHeader reads any tag of the group so. An element of that
	// group a peer sent, written with a VR, read back as a length of "UN\0\0".
	// filewriter's writeHeader does the same.
	if !enc.ExplicitVR || t.Group() == 0xFFFE {
		if err := binary.Write(buf, order, uint32(len(data))); err != nil {
			return err
		}
		buf.Write(data)
		return nil
	}

	buf.WriteString(string(vr))

	if isLongFormVR(vr) {
		buf.Write([]byte{0x00, 0x00}) // reserved
		if err := binary.Write(buf, order, uint32(len(data))); err != nil {
			return err
		}
		buf.Write(data)
		return nil
	}

	if len(data) > 0xFFFF {
		return fmt.Errorf("element %s: value of %d bytes exceeds the 16-bit length field for VR %s",
			t.String(), len(data), vr)
	}
	if err := binary.Write(buf, order, uint16(len(data))); err != nil {
		return err
	}
	buf.Write(data)
	return nil
}

// writeSequence serializes a Sequence (SQ) element and the data sets it holds.
//
// Items are written with explicit lengths rather than delimiters, which keeps
// the encoding self-describing and is accepted by every conforming peer. Item
// tags always use the implicit-style header — tag then 4-byte length, no VR —
// even inside an explicit VR transfer syntax (PS3.5 Section 7.5).
//
// The sequence itself has its byte count too, except where
// tag.Tag.SequenceNeedsUndefinedLength says the peer could not otherwise tell
// it is a sequence: in Implicit VR, under a tag the dictionary does not call
// one, a vendor's private sequence above all. It then has undefined length and
// a Sequence Delimitation Item (PS3.5 6.2.2 Note 5, 7.5.1). With its byte
// count, dcmtk's storescp and pynetdicom's both stored such a sequence as one
// opaque value. The file writer follows the same rule, so a data set sent and
// one written to a file agree.
func writeSequence(buf *bytes.Buffer, enc Encoding, t tag.Tag, seq *sequence.Sequence,
	enclosing []*dataset.Dataset) error {
	order := enc.byteOrder()

	// Serialize the items first so the sequence length is known up front.
	var itemsBuf bytes.Buffer
	for _, item := range seq.Items() {
		child, ok := item.(*dataset.Dataset)
		if !ok {
			// A sequence item that is not a data set cannot be encoded; skip it
			// rather than emitting a malformed item.
			continue
		}

		childBytes, err := encodeDatasetBody(child, enc, enclosing)
		if err != nil {
			return err
		}

		if err := binary.Write(&itemsBuf, order, tag.ItemTag.Group()); err != nil {
			return err
		}
		if err := binary.Write(&itemsBuf, order, tag.ItemTag.Element()); err != nil {
			return err
		}
		if err := binary.Write(&itemsBuf, order, uint32(len(childBytes))); err != nil {
			return err
		}
		itemsBuf.Write(childBytes)
	}

	// Sequence element header.
	if err := binary.Write(buf, order, t.Group()); err != nil {
		return err
	}
	if err := binary.Write(buf, order, t.Element()); err != nil {
		return err
	}
	if enc.ExplicitVR {
		buf.WriteString("SQ")
		buf.Write([]byte{0x00, 0x00}) // reserved
	}
	length := uint32(itemsBuf.Len())
	if t.SequenceNeedsUndefinedLength(enc.ExplicitVR) {
		length = undefinedLength
	}
	if err := binary.Write(buf, order, length); err != nil {
		return err
	}
	buf.Write(itemsBuf.Bytes())
	if length == undefinedLength {
		for _, v := range []any{tag.SequenceDelimiterTag.Group(), tag.SequenceDelimiterTag.Element(), uint32(0)} {
			if err := binary.Write(buf, order, v); err != nil {
				return err
			}
		}
	}
	return nil
}

// encodeDatasetBody serializes a data set's elements without applying the
// deflate wrapper, so it can be nested inside a sequence item. enclosing lists
// the data sets ds is an item of, nearest first.
//
// Each element goes out with the VR dataset.ResolveVR settles on. A data set
// received or read as Implicit VR holds the dictionary's VR, and the ambiguous
// ones — "OB or OW" for Pixel Data, "US or SS" — fell through to UN here: legal,
// but a peer storing it as sent kept image pixels as UN.
func encodeDatasetBody(ds *dataset.Dataset, enc Encoding, enclosing []*dataset.Dataset) ([]byte, error) {
	var buf bytes.Buffer

	// In tag order, as PS3.5 7.1 requires of any encoded data set (#214).
	for _, elem := range ds.ElementsInTagOrder() {
		// An element whose tag cannot be read is an error, not something to
		// skip. Skipping it sent a data set the peer accepted as complete while
		// an attribute was missing from it — the worst outcome available, since
		// nothing on either side reports a problem.
		t, ok := elem.Tag()
		if !ok {
			return nil, newErrorf("ENCODE_DS",
				"element has an unreadable tag (%T); refusing to send a data set with it omitted",
				elem.GetTag())
		}

		// A sequence holds nested data sets rather than a byte value, so it is
		// serialized recursively. Skipping it here would transmit the element
		// as empty and silently drop every nested item.
		if seq, ok := elem.GetValue().(*sequence.Sequence); ok {
			if err := writeSequence(&buf, enc, t, seq, append([]*dataset.Dataset{ds}, enclosing...)); err != nil {
				return nil, err
			}
			continue
		}

		// A value that cannot be rendered is an error. It used to be skipped,
		// and a number set in Go (Rows as uint16) was skipped every time: the
		// peer received an image with no Rows and no error on either side.
		vr := ds.ResolveVR(t, elem, enclosing...)
		data, err := dataelem.ValueBytes(vr, elem.GetValue())
		if err != nil {
			return nil, newErrorf("ENCODE_DS",
				"element %s: %v; refusing to send the data set without it", t.String(), err)
		}

		// A data set holds its numbers little endian, read from a big endian
		// file or message or not (dataelem.SwapByteOrder), so they are
		// reversed for a big endian syntax, as filewriter does; Pixel Data
		// at the width of its samples.
		if enc.BigEndian && dataelem.IsByteOrderSensitive(vr) {
			width := dataelem.PixelDataSwapWidth(vr, 0)
			if t == pixelDataTag {
				width = dataelem.PixelDataSwapWidth(vr, bitsAllocated(ds))
			}
			data = append([]byte(nil), data...)
			dataelem.SwapBytes(data, width)
		}

		// Only the top level: pixel data inside an item, such as an icon, is
		// native whatever the syntax (PS3.5 A.4).
		if enc.Encapsulated && t == pixelDataTag && enclosing == nil && len(data) > 0 {
			if err := writeEncapsulated(&buf, enc, data); err != nil {
				return nil, err
			}
			continue
		}

		if err := writeElement(&buf, enc, t, vr, data); err != nil {
			return nil, err
		}
	}

	return buf.Bytes(), nil
}

// isLongFormVR reports whether a VR uses the 12-byte explicit header
// (2-byte reserved + 4-byte length) rather than the 8-byte short form.
func isLongFormVR(vr dataelem.VR) bool {
	switch vr {
	case dataelem.OB, dataelem.OD, dataelem.OF, dataelem.OL, dataelem.OV,
		dataelem.OW, dataelem.SQ, dataelem.SV, dataelem.UC, dataelem.UN,
		dataelem.UR, dataelem.UT, dataelem.UV:
		return true
	default:
		return false
	}
}

// deflateBytes compresses a data set for the Deflated Explicit VR LE syntax.
func deflateBytes(data []byte) ([]byte, error) {
	var out bytes.Buffer
	w, err := flate.NewWriter(&out, flate.DefaultCompression)
	if err != nil {
		return nil, err
	}
	if _, err := w.Write(data); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// MaxInflatedDatasetSize bounds how much a Deflated Explicit VR Little Endian
// data set may expand to.
//
// Deflate reaches ratios above 1000:1 on repetitive input, so a peer that
// negotiates the deflated transfer syntax can send a few kilobytes that expand
// without limit — a decompression bomb. The transfer syntax is negotiable by
// any peer, so this path is reachable before authentication. 256 MiB is far
// above any legitimate DICOM data set while keeping a hostile one cheap to
// reject.
const MaxInflatedDatasetSize int64 = 256 << 20

// Inflate decompresses a data set encoded with the Deflated syntax,
// refusing input that expands beyond MaxInflatedDatasetSize.
func Inflate(data []byte) ([]byte, error) {
	r := flate.NewReader(bytes.NewReader(data))
	defer r.Close()

	// The limit is scaled to what the peer actually sent. The absolute ceiling
	// alone lets a peer spend a few hundred kilobytes to make this allocate
	// hundreds of megabytes — and this path is reachable before authentication,
	// so the cost of rejecting a bomb should track the cost of building one.
	limit := compress.InflateLimitFor(int64(len(data)), MaxInflatedDatasetSize)

	// Read one byte past the limit: if that byte materializes, the input
	// expands beyond what is allowed and the rest is not worth decompressing.
	limited := io.LimitReader(r, limit+1)
	out, err := io.ReadAll(limited)
	if err != nil {
		return nil, err
	}
	if int64(len(out)) > limit {
		return nil, newErrorf("DECOMPRESSION_LIMIT",
			"deflated data set of %d bytes expands beyond the %d byte limit allowed for its size",
			len(data), limit)
	}
	return out, nil
}

// bitsAllocated is the Bits Allocated (0028,0100) of ds, the data set that
// holds Pixel Data, 0 when it has none.
func bitsAllocated(ds *dataset.Dataset) int {
	elem, ok := ds.Get(tag.New(0x0028, 0x0100))
	if !ok {
		return 0
	}
	b, err := dataelem.ValueBytes(dataelem.US, elem.GetValue())
	if err != nil || len(b) < 2 {
		return 0
	}
	return int(binary.LittleEndian.Uint16(b))
}
