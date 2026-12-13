package anonymize

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/encaps"
	"github.com/amrshadid/go-dicom/tag"
)

// Text can hide in a JPEG stream without being in a pixel. A comment segment
// (COM, 0xFFFE) holds free text by definition, and the application segments
// (APP0 to APP15, 0xFFE0 to 0xFFEF) hold whatever the program that wrote them
// put there: an Exif block with a device serial number and a date, an XMP
// packet, a thumbnail, a vendor's note of the patient the image was taken
// of. A decoder reads none of it, and a de-identifier that looks at
// attributes and pixels does not either, so it travels in the file. The
// segments are inside the fragments of encapsulated Pixel Data, which every
// frame of the JPEG families keeps: Baseline, Extended, Lossless, and JPEG-LS,
// whose marker syntax is the same (ISO/IEC 14495-1 Annex C).

// ErrJPEGSegmentsNotSearched is wrapped by the error JPEGSegmentText and
// RemoveJPEGText return for pixel data whose segments they do not search: a
// transfer syntax that is encapsulated and is none of the JPEG, JPEG 2000,
// HTJ2K and JPEG XL families, which is to say video (MPEG-2, H.264, HEVC),
// and a JPEG 2000 codestream inside a JP2 container, whose boxes are not
// read. It is an error and not an empty result because an empty result would
// say there is no text.
var ErrJPEGSegmentsNotSearched = errors.New("anonymize: the segments of this pixel data are not searched")

// ErrJPEGSegmentOverlong is wrapped by the error RemoveJPEGText returns for a
// frame with a table or header segment that declares more bytes than it
// defines.
var ErrJPEGSegmentOverlong = errors.New("anonymize: a JPEG table or header segment is longer than its contents")

// JPEGSegment is a comment or application segment of one frame of JPEG data.
type JPEGSegment struct {
	// Frame is the frame the segment is in, counted from 0.
	Frame int
	// Marker is the marker's second byte: 0xFE for COM, 0xE0 to 0xEF for APP0
	// to APP15, 0xF0 to 0xFD for JPG0 to JPG13 (the extension markers, other
	// than 0xF7 and 0xF8, which JPEG-LS uses), 0xC8 for JPG, 0x02 to 0xBF for
	// the reserved markers (ITU-T T.81 Table B.1), and 0 for the bytes after
	// the end of the image, which the decoder does not read either.
	Marker byte
	// Offset is where the segment begins in the frame, at the first byte of
	// the marker.
	Offset int
	// Data is a copy of what the segment holds, without the marker and the
	// length.
	Data []byte
	// Text is what in Data reads as text: the whole of a comment, with what
	// is not printable replaced by a dot and trailing padding dropped, and
	// for any other segment the runs of four or more printable characters,
	// joined by a space. It is empty when there is none.
	Text string
	// J2K is set for a COM segment of a JPEG 2000 or HTJ2K codestream, whose
	// Marker is 0x64 (ISO/IEC 15444-1 A.9.2) and whose Data starts with the
	// two bytes of Rcom, which say whether the text is Latin.
	J2K bool
	// Box is the four-character type of a box of a JPEG XL container
	// (ISO/IEC 18181-2), such as "Exif" or "xml ", which Marker is 0 for;
	// Offset is where the box begins and Data what it holds. It is empty for
	// every other segment.
	Box string
	// Kept is set by RemoveJPEGText on the segments it left in the frame
	// because a decoder needs them, or, in a JPEG 2000 codestream that lists
	// the lengths of its parts, with their bytes set to zero; see there.
	Kept bool
}

// Name is the segment's marker name: COM, APP0 to APP15, JPG0 to JPG13, JPG
// for 0xC8, RES02 to RESBF for the reserved markers 0xFF02 to 0xFFBF, "box"
// and the type for a box of a JPEG XL container, or "trailing data".
func (s JPEGSegment) Name() string {
	switch {
	case s.Box != "":
		return "box " + s.Box
	case s.J2K:
		return "COM"
	case s.Marker == 0xFE:
		return "COM"
	case s.Marker >= 0xE0 && s.Marker <= 0xEF:
		return fmt.Sprintf("APP%d", s.Marker-0xE0)
	case isJPGn(s.Marker):
		return fmt.Sprintf("JPG%d", s.Marker-0xF0)
	case s.Marker == 0xC8:
		return "JPG"
	case isReservedMarker(s.Marker):
		return fmt.Sprintf("RES%02X", s.Marker)
	}
	return "trailing data"
}

// searchesSegments says whether ds's pixel data is one the segments are
// searched in. It is false with no error for pixel data that has no segments
// (native, RLE, deflated frames), and an error wrapping
// ErrJPEGSegmentsNotSearched for an encapsulated syntax that is not searched.
func searchesSegments(ds *dataset.Dataset) (bool, error) {
	if codedAsWritten(ds) {
		return false, nil
	}
	ts := ds.TransferSyntaxUID()
	if kindOf(ts) != kindNone {
		return true, nil
	}
	// RLE segments are packed samples and a deflated frame is the raw deflate
	// (RFC 1951) of native samples, which has no field that holds text;
	// native pixel data has no segments. Anything else that is encapsulated,
	// video, has some this does not read.
	if ts == "" || !compress.IsEncapsulated(ts) || ts == compress.RLELossless || ts == compress.DeflatedImageFrameCompression {
		return false, nil
	}
	return false, fmt.Errorf("%w: transfer syntax %s", ErrJPEGSegmentsNotSearched, ts)
}

// codedAsWritten reports whether ds's Pixel Data is coded as it is written:
// an image left in its file and cleaned in a lossless syntax, each frame
// decoded, filled and coded again by the library's coder as the output is
// written (CleanPixelData). The frames written are that coder's, which
// writes no text segment, and not the stored ones, which are not searched:
// what was found in them, cleaned and put back, would undo the filling.
func codedAsWritten(ds *dataset.Dataset) bool {
	elem, ok := ds.Get(tag.New(0x7FE0, 0x0010))
	if !ok {
		return false
	}
	stream, ok := elem.GetValue().(*dataelem.StreamedValue)
	return ok && stream.Encapsulated
}

// memoryFrames reads the frames of encapsulated Pixel Data held in memory,
// one at a time, from where they lie in the value: the fragments are not
// copied out ahead of the frame that is wanted.
type memoryFrames struct {
	raw    []byte
	src    *bytes.Reader
	ranges [][]encaps.Range
	frames int
}

// read returns frame i, its fragments joined.
func (m *memoryFrames) read(i int) ([]byte, error) {
	if len(m.ranges[i]) == 1 {
		// One fragment: the frame is where it lies in the value, which is
		// read and not changed.
		part := m.ranges[i][0]
		return m.raw[part.Offset : part.Offset+part.Length : part.Offset+part.Length], nil
	}
	var frame []byte
	for _, part := range m.ranges[i] {
		at := len(frame)
		frame = append(frame, make([]byte, part.Length)...)
		if _, err := m.src.ReadAt(frame[at:], part.Offset); err != nil {
			return nil, err
		}
	}
	return frame, nil
}

// itemsOf finds the items of an encapsulated value, the Basic Offset Table
// first, each as the bytes that follow its 8-byte header
// (encaps.ItemRanges).
func itemsOf(raw []byte) ([]encaps.Range, error) {
	return encaps.ItemRanges(bytes.NewReader(raw), 0, int64(len(raw)))
}

// jpegFrameReader returns a reader of the compressed frames of ds, or nil
// when its pixel data is not one the segments are searched in and that is
// not a reason to refuse.
func jpegFrameReader(ds *dataset.Dataset) (*memoryFrames, error) {
	elem, ok := ds.Get(tag.New(0x7FE0, 0x0010))
	if !ok {
		return nil, nil
	}
	if searched, err := searchesSegments(ds); err != nil || !searched {
		return nil, err
	}
	raw, ok := elem.Bytes()
	if !ok {
		return nil, fmt.Errorf("anonymize: Pixel Data holds no bytes to search")
	}
	ts := ds.TransferSyntaxUID()
	items, err := itemsOf(raw)
	if err != nil {
		return nil, fmt.Errorf("anonymize: Pixel Data is not encapsulated as %s says: %w", ts, err)
	}
	frames := 0
	if info, err := ds.GetPixelDataInfo(); err == nil {
		frames = info.NumberOfFrames
	}
	src := bytes.NewReader(raw)
	ranges, err := encaps.FrameRanges(src, items, nil, frames)
	if err != nil {
		return nil, fmt.Errorf("anonymize: Pixel Data is not encapsulated as %s says: %w", ts, err)
	}
	return &memoryFrames{raw: raw, src: src, ranges: ranges, frames: len(ranges)}, nil
}

// jpegFrames returns the compressed frames of ds, or nil when its pixel data
// is not one the segments are searched in and that is not a reason to refuse.
func jpegFrames(ds *dataset.Dataset) ([][]byte, error) {
	reader, err := jpegFrameReader(ds)
	if err != nil || reader == nil {
		return nil, err
	}
	frames := make([][]byte, reader.frames)
	for i := range frames {
		if frames[i], err = reader.read(i); err != nil {
			return nil, fmt.Errorf("anonymize: reading frame %d: %w", i, err)
		}
	}
	return frames, nil
}

// JPEGSegmentText reads the comment and application segments of every frame
// of encapsulated JPEG Pixel Data (Baseline, Extended, Lossless and JPEG-LS),
// the COM segments of the main header and of each tile-part header of JPEG
// 2000 and HTJ2K codestreams, and the metadata boxes of JPEG XL frames that are
// containers, and returns them in frame and file order, with the text they
// hold, so that a caller can show what travels in an image the profiles do not
// look at. Bytes after a frame's end-of-image marker (end-of-codestream for
// JPEG 2000), other than the pad byte that makes the fragment even, are
// returned too, as a segment named "trailing data".
//
// A JPEG XL frame that is a bare codestream has no boxes, and PS3.5 8.2.15
// does not exclude the container, so it is read when a frame has one. A JPEG
// 2000 COM zeroed by [RemoveJPEGText] is not returned.
//
// A data set with no Pixel Data, native pixel data, RLE or deflated frames has
// no such segments and returns none. A syntax this does not search, video,
// returns an error wrapping [ErrJPEGSegmentsNotSearched]. A frame that is not
// well formed JPEG returns an error naming it. The data set is not changed.
func JPEGSegmentText(ds *dataset.Dataset) ([]JPEGSegment, error) {
	if ds == nil {
		return nil, fmt.Errorf("dataset is nil")
	}
	reader, err := jpegFrameReader(ds)
	if err != nil || reader == nil {
		return nil, err
	}
	var out []JPEGSegment
	for i := 0; i < reader.frames; i++ {
		frame, err := reader.read(i)
		if err != nil {
			return nil, fmt.Errorf("anonymize: reading frame %d: %w", i, err)
		}
		parsed, err := scanFrame(kindOf(ds.TransferSyntaxUID()), frame)
		if err != nil {
			return nil, fmt.Errorf("anonymize: frame %d: %w", i, err)
		}
		out = append(out, parsed.interesting(frame, i)...)
	}
	return out, nil
}

// RemoveJPEGText removes the comment segments and the application segments
// that a decoder does not need from every frame of encapsulated JPEG Pixel
// Data, the COM segments of JPEG 2000 and HTJ2K codestreams, the metadata
// boxes of JPEG XL containers, and the bytes after each frame's end-of-image
// marker, and returns what it removed, with the segments it kept marked Kept.
// The entropy-coded image data is copied byte for byte, never decoded and
// coded again, so the frames decode to the same samples as before; the
// fragments are laid out again, one to a frame, with a Basic Offset Table, and
// an Extended Offset Table the image had is removed because it would no longer
// be right. The name is the first family's: it covers all of them.
//
// JPEG 2000 and HTJ2K (ISO/IEC 15444-1 A.9.2): every COM segment of the main
// header and of the tile-part headers is removed. Where the codestream has no
// TLM, PLM or PLT marker the segment is cut out and the Psot of its tile-part
// rewritten (a Psot of 0 stays 0), so the codestream is as short as if the
// text had never been written. Where it has one, the lengths those markers
// list would be wrong after a cut, so the segment stays at its length with
// its bytes, Rcom included, set to zero, and is returned marked Kept. A JPEG
// 2000 codestream in a JP2 container is refused with
// [ErrJPEGSegmentsNotSearched].
//
// JPEG XL: a frame that is a container (ISO/IEC 18181-2) keeps its signature,
// file type, level, frame index and codestream boxes and loses every other:
// Exif, XML, JUMBF, Brotli-compressed metadata and the JPEG reconstruction
// box of a recompressed JPEG (which holds that JPEG's own marker segments, so
// the original file can no longer be rebuilt from the frame; the samples are
// the same). A bare codestream has no boxes and is not changed. PS3.5 8.2.15
// says only that the JPEG XL bit stream is used, so a container is not
// excluded and its boxes are stripped.
//
// Kept, by marker, and why:
//
//   - APP0 holding JFIF is kept, because the JFIF header says the three
//     components are YCbCr, which a decoder takes as the color transform. Its
//     thumbnail, if it has one, is dropped (the segment is rewritten with a
//     thumbnail of 0 by 0), since a thumbnail is a small image that can carry
//     the text the full one does. Any other APP0, JFXX included, is removed.
//   - APP14 holding Adobe is kept, cut to its 12 defined bytes, because its
//     transform byte says whether three components are YCbCr or RGB.
//   - APP8 holding mrfx in a JPEG-LS frame is kept, cut to its 5 defined
//     bytes, because it is the HP color transform extension: a decoder undoes
//     the transform with it, and without it the samples come out as the
//     transformed ones.
//   - Every other APPn is removed: Exif and XMP (APP1), an ICC profile (APP2,
//     which no decoder applies to the samples; DICOM carries the profile in
//     ICC Profile (0028,2000)), SPIFF (APP8), Photoshop (APP13) and the rest
//     hold metadata, not samples. A decoder that does not know a segment
//     skips it by its length, which is the whole point of a segment.
//   - Every COM is removed, and so is every JPG0 to JPG13 extension marker
//     segment (0xF0 to 0xFD, other than the 0xF7 and 0xF8 JPEG-LS uses).
//
// A frame whose table or header segments (DQT, DHT, DRI, SOF, SOS, and the
// JPEG-LS preset parameters) are longer than what they define is refused
// with an error wrapping [ErrJPEGSegmentOverlong], for the extra bytes are
// room for text that a decoder does not read and that cannot be cut out
// without rewriting the header.
//
// The data set is changed only when something is removed, and then only its
// Pixel Data and Extended Offset Table; on an error it is left as it was.
// Errors are those of [JPEGSegmentText]. Run it before [Anonymizer.Anonymize]
// when the image is to be shared; [Anonymizer.SetRemoveJPEGText] does.
func RemoveJPEGText(ds *dataset.Dataset) ([]JPEGSegment, error) {
	if ds == nil {
		return nil, fmt.Errorf("dataset is nil")
	}
	reader, err := jpegFrameReader(ds)
	if err != nil || reader == nil {
		return nil, err
	}
	return removeJPEGText(ds, reader.frames, reader.read)
}

// RemoveJPEGTextFrom is RemoveJPEGText for a data set that does not hold its
// Pixel Data: it was read with filereader.ReadOptions.SkipBulkData and
// filereader.DICOMFile.GetDatasetWithValuesInFile, and frames
// (filereader.DICOMFile.FrameReader) reads each compressed frame from the
// file. A frame is read, cleaned and put in its place before the next is
// read, so beside the result, which is the image as one encapsulated value,
// memory holds one frame and its copy, not the fragments, the frames and the
// cleaned frames at once as holding the image does. The Pixel Data is read
// twice, once to find what to remove and once to write it, so that a frame
// that needs nothing removed costs no memory at all.
//
// It removes, keeps, reports and refuses what RemoveJPEGText does. When
// nothing is removed the data set is not changed, and its Pixel Data is still
// in the file. Pixel Data that CleanPixelData left to be filled and coded
// again in its lossless syntax as it is written is not searched: the frames
// written are the library coder's, which holds no text segment, not the
// stored ones.
func RemoveJPEGTextFrom(ds *dataset.Dataset, frames dataset.FrameReader) ([]JPEGSegment, error) {
	if ds == nil {
		return nil, fmt.Errorf("dataset is nil")
	}
	if frames == nil {
		return nil, fmt.Errorf("anonymize: no frames to read")
	}
	if _, ok := ds.Get(tag.New(0x7FE0, 0x0010)); !ok {
		return nil, nil
	}
	if searched, err := searchesSegments(ds); err != nil || !searched {
		return nil, err
	}
	info, err := ds.GetPixelDataInfo()
	if err != nil {
		return nil, fmt.Errorf("anonymize: the image's attributes: %w", err)
	}
	return removeJPEGText(ds, info.NumberOfFrames, frames.ReadFrame)
}

// removeJPEGText cleans count frames, read one at a time by read, and
// replaces ds's Pixel Data with the result when anything changed.
func removeJPEGText(ds *dataset.Dataset, count int, read func(int) ([]byte, error)) ([]JPEGSegment, error) {
	var report []JPEGSegment
	changed := false
	kind := kindOf(ds.TransferSyntaxUID())
	// The size of the encapsulated value: its Basic Offset Table and an item
	// for each frame, padded to an even length.
	sizes := make([]int, count)
	var scratch []byte
	for i := range sizes {
		frame, err := read(i)
		if err != nil {
			return nil, fmt.Errorf("anonymize: reading frame %d: %w", i, err)
		}
		parsed, err := scanFrame(kind, frame)
		if err != nil {
			return nil, fmt.Errorf("anonymize: frame %d: %w", i, err)
		}
		if overlong := parsed.overlongSegments(); len(overlong) > 0 {
			return nil, fmt.Errorf("%w: frame %d: %s", ErrJPEGSegmentOverlong, i, strings.Join(overlong, "; "))
		}
		out, segments := parsed.cleanInto(scratch[:0], frame, i)
		scratch = out
		report = append(report, segments...)
		if !bytes.Equal(out, frame) {
			changed = true
		}
		sizes[i] = len(out) + len(out)%2
	}
	if !changed {
		return report, nil
	}

	// Counted in int64, which a 32-bit int would overflow before the check
	// past 2 GiB; the value must also fit a 32-bit length and an int.
	total := int64(8 + 4*count)
	offsets := make([]uint32, count)
	for i, size := range sizes {
		if total-int64(8+4*count) > 0xFFFFFFFF {
			return nil, fmt.Errorf("anonymize: encapsulating the cleaned frames: total data size exceeds 32-bit limit")
		}
		offsets[i] = uint32(total - int64(8+4*count))
		total += 8 + int64(size)
	}
	if total > 0xFFFFFFFF || total > int64(math.MaxInt) {
		return nil, fmt.Errorf("anonymize: encapsulating the cleaned frames: total data size exceeds 32-bit limit")
	}
	value := make([]byte, 0, int(total))
	value = append(value, itemTagBytes...)
	value = binary.LittleEndian.AppendUint32(value, uint32(4*count))
	for _, offset := range offsets {
		value = binary.LittleEndian.AppendUint32(value, offset)
	}
	for i := range sizes {
		frame, err := read(i)
		if err != nil {
			return nil, fmt.Errorf("anonymize: reading frame %d: %w", i, err)
		}
		parsed, err := scanFrame(kind, frame)
		if err != nil {
			return nil, fmt.Errorf("anonymize: frame %d: %w", i, err)
		}
		value = append(value, itemTagBytes...)
		value = binary.LittleEndian.AppendUint32(value, uint32(sizes[i]))
		value, _ = parsed.cleanInto(value, frame, i)
		if len(value)%2 == 1 {
			value = append(value, 0x00)
		}
	}
	pixelData := tag.New(0x7FE0, 0x0010)
	elem, _ := ds.Get(pixelData)
	elem.SetVR(dataelem.OB) // encapsulated pixel data is OB (PS3.5 A.4)
	if err := ds.SetValue(pixelData, value); err != nil {
		return nil, fmt.Errorf("anonymize: replacing Pixel Data: %w", err)
	}
	ds.Remove(tag.New(0x7FE0, 0x0001))
	ds.Remove(tag.New(0x7FE0, 0x0002))
	return report, nil
}

// SetRemoveJPEGText makes Anonymize call [RemoveJPEGText] before it applies
// the profile, so that the comment and application segments of encapsulated
// JPEG Pixel Data do not travel with the de-identified image. It is off by
// default, which leaves the pixel data as it was. It covers JPEG, JPEG 2000,
// HTJ2K and JPEG XL as RemoveJPEGText does. When on, a syntax whose
// segments are not searched makes Anonymize return an error wrapping
// [ErrJPEGSegmentsNotSearched] and change nothing.
func (a *Anonymizer) SetRemoveJPEGText(remove bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.removeJPEGText = remove
}

// jpegSegment is a marker segment of a frame: where it starts at its marker,
// where it ends after its last byte.
type jpegSegment struct {
	marker     byte
	start, end int
}

// jpegScan is the structure of one frame.
type jpegScan struct {
	segments []jpegSegment
	// eoi is the offset of the end-of-image marker's first byte.
	eoi int
	// ls is set for JPEG-LS, which a start-of-frame of 0xF7 says.
	ls bool
	// overlong describes the table and header segments that declare more
	// bytes than they define.
	overlong []string
}

// definedLength is how many bytes of payload a table or header segment
// defines, and false for one whose layout is not checked or that is cut short.
func definedLength(marker byte, payload []byte) (int, bool) {
	switch {
	case marker == 0xDD: // DRI
		return 2, true
	case marker == 0xDA: // SOS: Ns, a pair for each component, Ss, Se, Ah/Al
		if len(payload) < 1 {
			return 0, false
		}
		return 1 + 2*int(payload[0]) + 3, true
	case marker >= 0xC0 && marker <= 0xCF && marker != 0xC4 && marker != 0xC8 && marker != 0xCC, marker == 0xF7, marker == 0xDE:
		// SOF: P, Y, X, Nf, and three bytes for each component.
		if len(payload) < 6 {
			return 0, false
		}
		return 6 + 3*int(payload[5]), true
	case marker == 0xDB: // DQT: Pq/Tq and 64 entries of one or two bytes, repeated
		// What does not make a whole table is not defined: the walk stops
		// at the first byte that is not a table's first, or whose table does
		// not fit.
		at := 0
		for at < len(payload) {
			precision, id := payload[at]>>4, payload[at]&0x0F
			if precision > 1 || id > 3 {
				break
			}
			size := 1 + 64*(1+int(precision))
			if at+size > len(payload) {
				break
			}
			at += size
		}
		return at, true
	case marker == 0xC4: // DHT: Tc/Th, 16 counts and that many values, repeated
		at := 0
		for at < len(payload) {
			class, id := payload[at]>>4, payload[at]&0x0F
			if class > 1 || id > 3 || at+17 > len(payload) {
				break
			}
			values := 0
			for _, count := range payload[at+1 : at+17] {
				values += int(count)
			}
			if at+17+values > len(payload) {
				break
			}
			at += 17 + values
		}
		return at, true
	case marker == 0xDC: // DNL: the number of lines
		return 2, true
	case marker == 0xDF: // EXP: the expand parameters
		return 1, true
	case marker == 0xCC: // DAC: two bytes for each conditioning entry
		// Tc/Tb then Cs: Tc is 0 for a DC or lossless table and 1 for an AC
		// one, Tb 0 to 3; Cs is L and U in its nibbles with L at most U for DC,
		// and Kx from 1 to 63 for AC (T.81 B.2.4.3). What is not an entry is
		// not defined.
		at := 0
		for at+2 <= len(payload) {
			class, id, value := payload[at]>>4, payload[at]&0x0F, payload[at+1]
			valid := class <= 1 && id <= 3
			if class == 0 {
				valid = valid && value&0x0F <= value>>4
			} else {
				valid = valid && value >= 1 && value <= 63
			}
			if !valid {
				break
			}
			at += 2
		}
		return at, true
	case marker == 0xF8 && len(payload) >= 1 && payload[0] == 1: // LSE preset coding parameters
		return 11, true
	case marker == 0xF8 && len(payload) >= 3 && (payload[0] == 2 || payload[0] == 3):
		// LSE mapping table specification (type 2) or continuation (type 3):
		// the type, a table identifier, the width Wt of an entry, and entries
		// of Wt bytes each. How many entries there are is not stated, so what
		// can be checked is that the bytes after the three are a whole number
		// of entries; a segment with bytes beyond the last whole entry has them
		// as its excess. Text that happens to fill a whole number of entries is
		// not told from a table.
		width := int(payload[2])
		if width == 0 {
			return 3, true
		}
		return 3 + (len(payload)-3)/width*width, true
	}
	return 0, false
}

// scanJPEG walks a frame's markers: each segment by its length, and the
// entropy-coded data after a scan header by the rule for byte stuffing. In
// JPEG a 0xFF in the data is followed by 0x00; in JPEG-LS by a byte whose top
// bit is 0, so a marker there is a 0xFF followed by a byte that has it set.
// Restart markers are inside the scan in both.
func scanJPEG(frame []byte) (*jpegScan, error) {
	n := len(frame)
	if n < 4 || frame[0] != 0xFF || frame[1] != 0xD8 {
		return nil, fmt.Errorf("does not begin with a start-of-image marker")
	}
	scan := &jpegScan{eoi: -1}
	pos, inScan := 2, false
	for pos < n {
		if inScan {
			// Entropy-coded data, to the next marker that is not stuffing or a
			// restart.
			for pos < n {
				if frame[pos] != 0xFF {
					pos++
					continue
				}
				if pos+1 >= n {
					return nil, fmt.Errorf("ends inside its image data")
				}
				next := frame[pos+1]
				switch {
				case next == 0xFF: // fill before a marker
					pos++
					continue
				case scan.ls && next&0x80 == 0:
					pos += 2
					continue
				case !scan.ls && next == 0x00:
					pos += 2
					continue
				case next >= 0xD0 && next <= 0xD7: // restart
					pos += 2
					continue
				}
				break
			}
			inScan = false
			if pos >= n {
				return nil, fmt.Errorf("ends inside its image data")
			}
		}
		if frame[pos] != 0xFF {
			return nil, fmt.Errorf("expected a marker at offset %d", pos)
		}
		for pos+1 < n && frame[pos+1] == 0xFF { // fill
			pos++
		}
		if pos+1 >= n {
			return nil, fmt.Errorf("ends inside a marker")
		}
		m := frame[pos+1]
		switch {
		case m == 0xD9:
			scan.eoi = pos
			return scan, nil
		case m == 0xD8 || m == 0x01 || (m >= 0xD0 && m <= 0xD7):
			pos += 2
			continue
		case m == 0x00:
			return nil, fmt.Errorf("a stuffed byte outside image data at offset %d", pos)
		}
		if pos+4 > n {
			return nil, fmt.Errorf("ends inside the segment at offset %d", pos)
		}
		length := int(binary.BigEndian.Uint16(frame[pos+2:]))
		if length < 2 || pos+2+length > n {
			return nil, fmt.Errorf("the segment at offset %d declares %d bytes and the frame has %d left",
				pos, length, n-pos-2)
		}
		if payload := frame[pos+4 : pos+2+length]; m == 0xF8 && (len(payload) == 0 || payload[0] == 0 || payload[0] > 3) {
			// A JPEG-LS extension (ISO/IEC 14495-2, such as LSE type 4) whose
			// layout is not one this knows, so that nothing can be said of
			// whether its length holds only what it defines.
			scan.overlong = append(scan.overlong, fmt.Sprintf("the LSE segment at offset %d is of a type whose layout is not checked", pos))
		}
		if want, ok := definedLength(m, frame[pos+4:pos+2+length]); ok && want < length-2 {
			scan.overlong = append(scan.overlong, fmt.Sprintf("the segment 0xFF%02X at offset %d holds %d bytes and defines %d",
				m, pos, length-2, want))
		}
		scan.segments = append(scan.segments, jpegSegment{marker: m, start: pos, end: pos + 2 + length})
		if m == 0xF7 {
			scan.ls = true
		}
		pos += 2 + length
		inScan = m == 0xDA
	}
	return nil, fmt.Errorf("has no end-of-image marker")
}

// isText says whether a segment is one this package searches for text.
func (s jpegSegment) isText() bool {
	return s.marker == 0xFE || (s.marker >= 0xE0 && s.marker <= 0xEF) || isJPGn(s.marker) ||
		s.marker == 0xC8 || isReservedMarker(s.marker)
}

// isReservedMarker says whether a marker is one of the reserved markers
// 0xFF02 to 0xFFBF (ITU-T T.81 Table B.1), which a decoder skips by their
// length when it meets one and which hold whatever their writer put there.
// 0xC8, JPG, is reserved for extensions and is treated alike, apart from this
// range.
func isReservedMarker(marker byte) bool {
	return marker >= 0x02 && marker <= 0xBF
}

// isJPGn says whether a marker is one of the JPEG extension markers JPG0 to
// JPG13, which a decoder skips by their length and which hold whatever their
// writer put there. 0xF7 and 0xF8 are not among them: JPEG-LS uses them for
// its frame header (SOF55) and its preset parameters (LSE).
func isJPGn(marker byte) bool {
	return marker >= 0xF0 && marker <= 0xFD && marker != 0xF7 && marker != 0xF8
}

// trailing returns the bytes after the end-of-image marker that are not the
// pad byte, or nil.
func (p *jpegScan) trailing(frame []byte) []byte {
	return trailingAfter(frame[p.eoi+2:])
}

// interesting lists the segments to report, as JPEGSegment values.
func (p *jpegScan) interesting(frame []byte, index int) []JPEGSegment {
	var out []JPEGSegment
	for _, s := range p.segments {
		if s.isText() {
			out = append(out, newJPEGSegment(index, s.marker, s.start, frame[s.start+4:s.end]))
		}
	}
	if rest := p.trailing(frame); rest != nil {
		out = append(out, newJPEGSegment(index, 0, p.eoi+2, rest))
	}
	return out
}

// newJPEGSegment builds the report entry for a segment's payload.
func newJPEGSegment(frame int, marker byte, offset int, data []byte) JPEGSegment {
	s := JPEGSegment{Frame: frame, Marker: marker, Offset: offset, Data: append([]byte{}, data...)}
	s.Text = segmentText(marker, data)
	return s
}

// segmentText is what a payload reads as: a comment whole, anything else as
// the runs of four or more printable characters.
func segmentText(marker byte, data []byte) string {
	printable := func(b byte) bool { return b >= 0x20 && b < 0x7F || b == '\t' || b == '\n' || b == '\r' }
	if marker == 0xFE {
		trimmed := bytes.TrimRight(data, "\x00 \r\n")
		out := make([]byte, len(trimmed))
		for i, b := range trimmed {
			if printable(b) {
				out[i] = b
			} else {
				out[i] = '.'
			}
		}
		return string(out)
	}
	var runs []string
	start := -1
	flush := func(end int) {
		if start >= 0 && end-start >= 4 {
			runs = append(runs, strings.TrimSpace(string(data[start:end])))
		}
		start = -1
	}
	for i, b := range data {
		if printable(b) {
			if start < 0 {
				start = i
			}
			continue
		}
		flush(i)
	}
	flush(len(data))
	return strings.Join(runs, " ")
}

// cleanInto appends the frame, without the segments a decoder does not need,
// to out, and returns it with the report. A caller that has room for it, or
// reuses one buffer for every frame, allocates nothing.
func (p *jpegScan) cleanInto(out, frame []byte, index int) ([]byte, []JPEGSegment) {
	var report []JPEGSegment
	at := 0
	for _, s := range p.segments {
		if !s.isText() {
			continue
		}
		payload := frame[s.start+4 : s.end]
		keep, replacement := p.keepSegment(s, payload)
		entry := newJPEGSegment(index, s.marker, s.start, payload)
		entry.Kept = keep
		report = append(report, entry)
		if !keep {
			out = append(out, frame[at:s.start]...)
			at = s.end
			continue
		}
		if replacement != nil {
			out = append(out, frame[at:s.start]...)
			out = append(out, replacement...)
			at = s.end
		}
	}
	// Everything after the last text segment, up to the end of the image. A
	// pad byte that kept the fragment even stays; a note after it does not.
	out = append(out, frame[at:p.eoi+2]...)
	if rest := p.trailing(frame); rest != nil {
		report = append(report, newJPEGSegment(index, 0, p.eoi+2, rest))
	} else {
		out = append(out, frame[p.eoi+2:]...)
	}
	return out, report
}

// keepSegment decides whether a text segment stays, and gives the bytes it is
// rewritten to when it stays in another form. The decisions are the ones the
// RemoveJPEGText documentation gives.
func (p *jpegScan) keepSegment(s jpegSegment, payload []byte) (keep bool, replacement []byte) {
	switch {
	case s.marker == 0xE0 && bytes.HasPrefix(payload, []byte("JFIF\x00")) && len(payload) >= 14:
		if len(payload) == 14 && payload[12] == 0 && payload[13] == 0 {
			return true, nil
		}
		// The 14 defined bytes with a thumbnail of 0 by 0.
		head := append([]byte{}, payload[:14]...)
		head[12], head[13] = 0, 0
		seg := []byte{0xFF, 0xE0, 0, 16}
		return true, append(seg, head...)
	case s.marker == 0xEE && bytes.HasPrefix(payload, []byte("Adobe")) && len(payload) >= 12:
		if len(payload) == 12 {
			return true, nil
		}
		return true, append([]byte{0xFF, 0xEE, 0, 14}, payload[:12]...)
	case s.marker == 0xE8 && p.ls && bytes.HasPrefix(payload, []byte("mrfx")):
		// "mrfx" and the one byte that names the transform: the 5 bytes
		// that are defined.
		if len(payload) <= 5 {
			return true, nil
		}
		return true, append([]byte{0xFF, 0xE8, 0, 7}, payload[:5]...)
	}
	return false, nil
}

// itemTagBytes is the Item tag (FFFE,E000) as encapsulated Pixel Data
// writes it.
var itemTagBytes = tag.ItemTag.ToBytes(true)
