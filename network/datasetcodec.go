package network

import (
	"bytes"
	"compress/flate"
	"context"
	"encoding/binary"
	"fmt"
	"io"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// maxDatasetElementLength bounds a single declared element length when decoding
// a received data set. The length field is peer-controlled, so it is checked
// against the bytes actually remaining before any allocation is made.
const maxDatasetElementLength = 1 << 30

// undefinedLength is the DICOM sentinel marking an element whose extent is
// delimited rather than stated (PS3.5 Section 7.1).
const undefinedLength uint32 = 0xFFFFFFFF

// maxSequenceDepth bounds nesting while decoding, so a crafted data set cannot
// drive unbounded recursion.
const maxSequenceDepth = 64

// transferSyntaxEncoding describes how a data set is laid out on the wire for a
// given transfer syntax.
type transferSyntaxEncoding struct {
	ExplicitVR bool
	BigEndian  bool
	Deflated   bool

	// Encapsulated means Pixel Data is carried as fragments, which PS3.5 A.4
	// requires be sent with undefined length.
	Encapsulated bool

	// strict refuses what a received data set is forgiven: a sequence or item
	// cut short, an undefined length with no delimiter before the end, and an
	// element or item that runs past the length of what holds it. A received
	// data set is read leniently, as it always was; DecodeUNSequence, which
	// must tell items from bytes that only resemble them, reads strictly.
	strict bool
}

// errTruncated is the strict reader's refusal of a value cut short.
func errTruncated(what string) error {
	return NewPDUErrorf("DECODE_DS", "%s; the value is not a whole sequence", what)
}

// encodingForTransferSyntax maps a transfer syntax UID onto its wire encoding.
//
// Every compressed syntax (JPEG, JPEG-LS, JPEG 2000, RLE, MPEG, ...) encodes the
// surrounding data set as Explicit VR Little Endian and compresses only the
// pixel data, so they all fall through to the explicit little-endian default.
func encodingForTransferSyntax(ts string) transferSyntaxEncoding {
	switch ts {
	case ImplicitVRLittleEndianUID:
		return transferSyntaxEncoding{ExplicitVR: false, BigEndian: false}
	case ExplicitVRBigEndianUID:
		return transferSyntaxEncoding{ExplicitVR: true, BigEndian: true}
	case DeflatedExplicitVRLittleEndianUID:
		return transferSyntaxEncoding{ExplicitVR: true, BigEndian: false, Deflated: true}
	case "":
		// No negotiated syntax known; DICOM's default encoding is implicit VR LE.
		return transferSyntaxEncoding{ExplicitVR: false, BigEndian: false}
	default:
		return transferSyntaxEncoding{ExplicitVR: true, BigEndian: false,
			Encapsulated: compress.IsEncapsulated(ts)}
	}
}

// byteOrder returns the binary.ByteOrder for this encoding.
func (e transferSyntaxEncoding) byteOrder() binary.ByteOrder {
	if e.BigEndian {
		return binary.BigEndian
	}
	return binary.LittleEndian
}

// EncodeDataset serializes a data set using the given transfer syntax.
//
// The transfer syntax must be the one negotiated for the presentation context
// the data will be sent on; encoding with a different syntax than the peer
// agreed to produces a data set the peer cannot parse.
func EncodeDataset(ds *dataset.Dataset, transferSyntax string) ([]byte, error) {
	return encodeDataset(ds, transferSyntax, NetworkConfig{})
}

// encodeDataset is EncodeDataset for a sender that has said how much loss it
// accepts: NetworkConfig.JPEGQuality above zero lets an image be coded as JPEG
// Baseline, and NetworkConfig.JPEGLSNear says the error allowed under JPEG-LS
// Near-Lossless, when that is the syntax negotiated.
func encodeDataset(ds *dataset.Dataset, transferSyntax string, config NetworkConfig) ([]byte, error) {
	if ds == nil {
		return nil, nil
	}

	// Pixel data compressed under one syntax is not pixel data under another.
	// Sending it unchanged puts encapsulated fragments on the wire described as
	// native pixels, which the receiver cannot detect.
	ds, err := transcodePixelData(ds, transferSyntax, config)
	if err != nil {
		return nil, &PDUError{Code: "ENCODE_DS", Message: err.Error(), Err: err}
	}

	enc := encodingForTransferSyntax(transferSyntax)
	body, err := encodeDatasetBody(ds, enc, nil)
	if err != nil {
		return nil, err
	}

	if enc.Deflated {
		return deflateBytes(body)
	}
	return body, nil
}

// DecodeDataset parses a data set encoded with the given transfer syntax.
//
// The validation warnings building it raises go to config.Logger. A server
// or client given its own logger decodes what it receives with that logger
// instead.
func DecodeDataset(data []byte, transferSyntax string) (*dataset.Dataset, error) {
	return decodeDataset(context.Background(), data, transferSyntax)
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
func DecodeUNSequence(value []byte) (*sequence.Sequence, error) {
	return decodeUNSequence(context.Background(), value)
}

func decodeUNSequence(ctx context.Context, value []byte) (*sequence.Sequence, error) {
	if len(value) == 0 {
		return sequence.New(), nil
	}
	order := binary.LittleEndian
	if len(value) < 8 || order.Uint16(value[0:]) != tag.ItemTag.Group() || order.Uint16(value[2:]) != tag.ItemTag.Element() {
		return nil, NewPDUErrorf("DECODE_DS", "the value does not begin with an item (FFFE,E000); it is not a sequence")
	}
	r := bytes.NewReader(value)
	seq, err := readSequence(ctx, r, transferSyntaxEncoding{strict: true}, order, uint32(len(value)), 0)
	if err != nil {
		return nil, err
	}
	if r.Len() != 0 {
		return nil, NewPDUErrorf("DECODE_DS", "%d bytes after the last item; the value is not a sequence", r.Len())
	}
	return seq, nil
}

// decodeDataset is DecodeDataset building the data set under ctx: the
// validation warnings of each element go to the logger ctx carries
// (config.WithLogger), which is the receiving server's or client's own when
// it was given one (Association.logContext).
func decodeDataset(ctx context.Context, data []byte, transferSyntax string) (*dataset.Dataset, error) {
	enc := encodingForTransferSyntax(transferSyntax)

	if enc.Deflated {
		inflated, err := inflateBytes(data)
		if err != nil {
			return nil, NewPDUErrorf("DECODE_DS", "failed to inflate deflated data set: %v", err)
		}
		data = inflated
	}

	// The data set records the syntax it arrived in, as the file reader's does.
	// Whether Pixel Data holds pixels or encapsulated fragments, and which codec
	// made them, is a property of the syntax and nothing else. Without it a
	// received JPEG instance looked uncompressed: storescp and qrscp wrote its
	// fragments into files declaring Explicit VR Little Endian, and forwarding it
	// over an uncompressed context would have sent them as pixels.
	ds := dataset.NewDataset()
	ds.SetTransferSyntaxUID(transferSyntax)
	r := bytes.NewReader(data)
	order := enc.byteOrder()

	for r.Len() > 0 {
		t, vr, length, err := readElementHeader(r, enc, order)
		if err != nil {
			if err == io.EOF {
				break
			}
			return nil, err
		}

		if err := readElementValue(ctx, ds, r, enc, order, t, vr, length, 0); err != nil {
			return nil, err
		}
	}

	return ds, nil
}

// readElementValue reads the value of the element whose header was just read,
// and adds it to ds. A data set's own elements and those of a sequence item
// are read here alike: the item reader used to have rules of its own, and an
// undefined-length element inside an item silently ended the item.
//
// depth is the nesting of the sequence a sequence value would open.
func readElementValue(ctx context.Context, ds *dataset.Dataset, r *bytes.Reader, enc transferSyntaxEncoding,
	order binary.ByteOrder, t tag.Tag, vr dataelem.VR, length uint32, depth int) error {

	// Sequences hold nested data sets and are parsed recursively, so the
	// items survive rather than being flattened into an opaque value.
	//
	// An undefined length on anything but pixel data is a sequence too,
	// whatever the VR says (PS3.5 6.2.2 Note 5, CP-246). In Implicit VR a
	// private tag has no dictionary VR, and an undefined length is the only
	// sign that it holds items; pynetdicom and most modalities send a vendor's
	// private sequence so. It was read as encapsulated pixel data, which fails
	// at the first item of undefined length, and the C-STORE was refused with
	// 0110. The file reader asks tag.Tag.IsPixelData the same question.
	if vr == dataelem.SQ || (length == undefinedLength && !t.IsPixelData()) {
		// The value of an element sent as UN is Implicit VR Little Endian,
		// whatever the syntax around it (PS3.5 6.2.2): the sender did not know
		// the VRs inside either.
		itemEnc := enc
		if vr == dataelem.UN && enc.ExplicitVR {
			itemEnc = transferSyntaxEncoding{strict: enc.strict}
		}
		seq, err := readSequence(ctx, r, itemEnc, itemEnc.byteOrder(), length, depth)
		if err != nil {
			return err
		}
		_ = ds.AddSequenceWithContext(ctx, t, seq)
		return nil
	}

	// An undefined length on pixel data means encapsulated pixel data: items,
	// closed by a Sequence Delimitation Item (PS3.5 A.4). The value is the
	// items alone, as the file reader holds it.
	//
	// This used to take the rest of the data set as the value. That kept the
	// peer's delimiter inside it, so a file written from it closed the
	// sequence twice and dcmtk refused it, and it swallowed any element after
	// Pixel Data.
	if length == undefinedLength {
		value, err := readEncapsulated(r, order)
		if err != nil {
			return err
		}
		_ = ds.AddWithContext(ctx, dataelem.NewDataElement(t, vr, value))
		return nil
	}

	if uint64(length) > uint64(r.Len()) {
		return NewPDUErrorf("DECODE_DS",
			"element %s declares %d bytes but only %d remain", t.String(), length, r.Len())
	}
	if length > maxDatasetElementLength {
		return NewPDUErrorf("DECODE_DS",
			"element %s length %d exceeds maximum %d", t.String(), length, maxDatasetElementLength)
	}

	value := make([]byte, length)
	if _, err := io.ReadFull(r, value); err != nil {
		return NewPDUErrorf("DECODE_DS", "failed to read value for %s: %v", t.String(), err)
	}
	_ = ds.AddWithContext(ctx, dataelem.NewDataElement(t, vr, value))
	return nil
}

// readEncapsulated reads encapsulated pixel data up to and including its
// Sequence Delimitation Item, and returns the items without the delimiter.
func readEncapsulated(r *bytes.Reader, order binary.ByteOrder) ([]byte, error) {
	var value bytes.Buffer
	for {
		var group, element uint16
		var length uint32
		if err := binary.Read(r, order, &group); err != nil {
			return nil, NewPDUError("DECODE_DS", "encapsulated pixel data has no sequence delimiter")
		}
		if err := binary.Read(r, order, &element); err != nil {
			return nil, NewPDUError("DECODE_DS", "truncated item tag in encapsulated pixel data")
		}
		if err := binary.Read(r, order, &length); err != nil {
			return nil, NewPDUError("DECODE_DS", "truncated item length in encapsulated pixel data")
		}

		switch tag.New(group, element) {
		case tag.SequenceDelimiterTag:
			return value.Bytes(), nil
		case tag.ItemTag:
			if uint64(length) > uint64(r.Len()) {
				return nil, NewPDUErrorf("DECODE_DS",
					"a pixel data fragment declares %d bytes but only %d remain", length, r.Len())
			}
			_ = binary.Write(&value, order, group)
			_ = binary.Write(&value, order, element)
			_ = binary.Write(&value, order, length)
			if _, err := io.CopyN(&value, r, int64(length)); err != nil {
				return nil, NewPDUErrorf("DECODE_DS", "reading a pixel data fragment: %v", err)
			}
		default:
			return nil, NewPDUErrorf("DECODE_DS",
				"unexpected tag %s in encapsulated pixel data", tag.New(group, element).String())
		}
	}
}

// readElementHeader reads one element's tag, VR, and value length.
func readElementHeader(r *bytes.Reader, enc transferSyntaxEncoding, order binary.ByteOrder) (tag.Tag, dataelem.VR, uint32, error) {
	var group, element uint16
	if err := binary.Read(r, order, &group); err != nil {
		return 0, "", 0, io.EOF
	}
	if err := binary.Read(r, order, &element); err != nil {
		return 0, "", 0, NewPDUError("DECODE_DS", "truncated element tag")
	}
	t := tag.New(group, element)

	// Item and delimitation items always use implicit-style headers.
	if group == 0xFFFE {
		var length uint32
		if err := binary.Read(r, order, &length); err != nil {
			return 0, "", 0, NewPDUError("DECODE_DS", "truncated item length")
		}
		return t, dataelem.UN, length, nil
	}

	if !enc.ExplicitVR {
		var length uint32
		if err := binary.Read(r, order, &length); err != nil {
			return 0, "", 0, NewPDUError("DECODE_DS", "truncated element length")
		}
		return t, dataelem.VR(t.GetVR()), length, nil
	}

	vrBytes := make([]byte, 2)
	if _, err := io.ReadFull(r, vrBytes); err != nil {
		return 0, "", 0, NewPDUError("DECODE_DS", "truncated VR")
	}
	vr := dataelem.VR(vrBytes)

	if isLongFormVR(vr) {
		if _, err := r.Seek(2, io.SeekCurrent); err != nil { // reserved
			return 0, "", 0, NewPDUError("DECODE_DS", "truncated reserved bytes")
		}
		var length uint32
		if err := binary.Read(r, order, &length); err != nil {
			return 0, "", 0, NewPDUError("DECODE_DS", "truncated element length")
		}
		return t, vr, length, nil
	}

	var shortLen uint16
	if err := binary.Read(r, order, &shortLen); err != nil {
		return 0, "", 0, NewPDUError("DECODE_DS", "truncated element length")
	}
	return t, vr, uint32(shortLen), nil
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
func writeEncapsulated(buf *bytes.Buffer, enc transferSyntaxEncoding, data []byte) error {
	order := enc.byteOrder()
	if len(data) < 8 || order.Uint16(data[0:2]) != tag.ItemTag.Group() ||
		order.Uint16(data[2:4]) != tag.ItemTag.Element() {
		return NewPDUError("ENCODE_DS",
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
func writeElement(buf *bytes.Buffer, enc transferSyntaxEncoding, t tag.Tag, vr dataelem.VR, data []byte) error {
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
	data = padToEvenLength(vr, data)

	if err := binary.Write(buf, order, t.Group()); err != nil {
		return err
	}
	if err := binary.Write(buf, order, t.Element()); err != nil {
		return err
	}

	if !enc.ExplicitVR {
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
func writeSequence(buf *bytes.Buffer, enc transferSyntaxEncoding, t tag.Tag, seq *sequence.Sequence,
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
func encodeDatasetBody(ds *dataset.Dataset, enc transferSyntaxEncoding, enclosing []*dataset.Dataset) ([]byte, error) {
	var buf bytes.Buffer

	// In tag order, as PS3.5 7.1 requires of any encoded data set (#214).
	for _, elem := range ds.ElementsInTagOrder() {
		// An element whose tag cannot be read is an error, not something to
		// skip. Skipping it sent a data set the peer accepted as complete while
		// an attribute was missing from it — the worst outcome available, since
		// nothing on either side reports a problem.
		t, ok := elem.Tag()
		if !ok {
			return nil, NewPDUErrorf("ENCODE_DS",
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
			return nil, NewPDUErrorf("ENCODE_DS",
				"element %s: %v; refusing to send the data set without it", t.String(), err)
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

// readSequence parses the items of a Sequence (SQ) element. A declaredLength of
// 0xFFFFFFFF means the sequence is delimited rather than sized.
func readSequence(ctx context.Context, r *bytes.Reader, enc transferSyntaxEncoding, order binary.ByteOrder,
	declaredLength uint32, depth int) (*sequence.Sequence, error) {

	if depth > maxSequenceDepth {
		return nil, NewPDUErrorf("DECODE_DS",
			"sequence nesting exceeds maximum depth %d", maxSequenceDepth)
	}

	seq := sequence.New()
	undefined := declaredLength == undefinedLength

	if !undefined {
		if uint64(declaredLength) > uint64(r.Len()) {
			return nil, NewPDUErrorf("DECODE_DS",
				"sequence declares %d bytes but only %d remain", declaredLength, r.Len())
		}
	}
	start := r.Len()

	for {
		read := start - r.Len()
		if !undefined && read >= int(declaredLength) {
			if enc.strict && read > int(declaredLength) {
				return nil, errTruncated(fmt.Sprintf("an item runs %d bytes past the sequence's length %d",
					read-int(declaredLength), declaredLength))
			}
			return seq, nil
		}
		if r.Len() < 8 {
			if enc.strict && (r.Len() > 0 || undefined) {
				if undefined && r.Len() == 0 {
					return nil, errTruncated("a sequence of undefined length ends with no Sequence Delimitation Item")
				}
				return nil, errTruncated(fmt.Sprintf("%d bytes are left, too few for an item header", r.Len()))
			}
			return seq, nil
		}

		itemTag, itemLen, err := readItemHeader(r, order)
		if err != nil {
			if enc.strict {
				return nil, errTruncated("an item header is cut short")
			}
			return seq, nil //nolint:nilerr // a truncated item ends the sequence
		}

		if itemTag == tag.SequenceDelimiterTag {
			return seq, nil
		}
		if itemTag != tag.ItemTag {
			return nil, NewPDUErrorf("DECODE_DS",
				"unexpected tag %s inside sequence (expected item or delimiter)", itemTag)
		}

		child, err := readSequenceItem(ctx, r, enc, order, itemLen, depth)
		if err != nil {
			return nil, err
		}
		_ = seq.Append(child)
	}
}

// readSequenceItem parses the elements of one sequence item into a Dataset.
func readSequenceItem(ctx context.Context, r *bytes.Reader, enc transferSyntaxEncoding, order binary.ByteOrder,
	declaredLength uint32, depth int) (*dataset.Dataset, error) {

	child := dataset.NewDataset()
	undefined := declaredLength == undefinedLength

	if !undefined && uint64(declaredLength) > uint64(r.Len()) {
		return nil, NewPDUErrorf("DECODE_DS",
			"sequence item declares %d bytes but only %d remain", declaredLength, r.Len())
	}
	start := r.Len()

	for {
		read := start - r.Len()
		if !undefined && read >= int(declaredLength) {
			if enc.strict && read > int(declaredLength) {
				return nil, errTruncated(fmt.Sprintf("an element runs %d bytes past the item's length %d",
					read-int(declaredLength), declaredLength))
			}
			return child, nil
		}
		if r.Len() == 0 {
			if enc.strict && undefined {
				return nil, errTruncated("an item of undefined length ends with no Item Delimitation Item")
			}
			return child, nil
		}

		t, vr, length, err := readElementHeader(r, enc, order)
		if err != nil {
			if enc.strict {
				return nil, errTruncated("an element header inside an item is cut short")
			}
			return child, nil //nolint:nilerr // a truncated element ends the item
		}

		// An Item Delimitation Item closes an undefined-length item.
		if t == tag.ItemDelimiterTag {
			return child, nil
		}
		if t == tag.SequenceDelimiterTag {
			if enc.strict {
				return nil, errTruncated("a Sequence Delimitation Item inside an item")
			}
			return child, nil
		}

		if err := readElementValue(ctx, child, r, enc, order, t, vr, length, depth+1); err != nil {
			return nil, err
		}
	}
}

// readItemHeader reads an item or delimitation item: a tag and a 4-byte length,
// with no VR regardless of the transfer syntax.
func readItemHeader(r *bytes.Reader, order binary.ByteOrder) (tag.Tag, uint32, error) {
	var group, element uint16
	if err := binary.Read(r, order, &group); err != nil {
		return 0, 0, err
	}
	if err := binary.Read(r, order, &element); err != nil {
		return 0, 0, err
	}
	var length uint32
	if err := binary.Read(r, order, &length); err != nil {
		return 0, 0, err
	}
	return tag.New(group, element), length, nil
}

// padToEvenLength appends the VR's padding byte when a value has odd length.
// Returns the input unchanged when it is already even.
func padToEvenLength(vr dataelem.VR, data []byte) []byte {
	if len(data)%2 == 0 {
		return data
	}

	pad := byte(0x00)
	if info := dataelem.GetVRInfo(vr); info != nil {
		pad = info.PadValue
	}

	// Copy rather than append in place: the caller's slice may alias the
	// element's stored value, which must not be mutated by encoding.
	padded := make([]byte, len(data)+1)
	copy(padded, data)
	padded[len(data)] = pad
	return padded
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

// inflateBytes decompresses a data set encoded with the Deflated syntax,
// refusing input that expands beyond MaxInflatedDatasetSize.
func inflateBytes(data []byte) ([]byte, error) {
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
		return nil, NewPDUErrorf("DECOMPRESSION_LIMIT",
			"deflated data set of %d bytes expands beyond the %d byte limit allowed for its size",
			len(data), limit)
	}
	return out, nil
}
