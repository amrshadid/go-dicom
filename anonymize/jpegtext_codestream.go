package anonymize

import (
	"encoding/binary"
	"fmt"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/compress/jpeg2000"
	"github.com/amrshadid/go-dicom/compress/jpegxl"
)

// A JPEG 2000 or HTJ2K codestream holds text in its COM segments (ISO/IEC
// 15444-1 A.9.2) as a JPEG frame does, in the main header and in the header
// of each tile-part. A JPEG XL file holds it in the boxes of its container
// (ISO/IEC 18181-2) that are not the codestream: Exif, XML, JUMBF and the
// reconstruction data of a recompressed JPEG. A decoder reads none of it.

// segmentKind says which of the formats whose segments are searched a
// transfer syntax holds.
type segmentKind int

const (
	kindNone segmentKind = iota
	kindJPEG
	kindJ2K
	kindJXL
)

// kindOf is the kind of a transfer syntax whose frames are searched, or
// kindNone.
func kindOf(ts string) segmentKind {
	switch ts {
	case compress.JPEGBaseline, compress.JPEGExtended,
		compress.JPEGLosslessNonHierarch, compress.JPEGLossless,
		compress.JPEGLSLossless, compress.JPEGLSNearLossless:
		return kindJPEG
	case compress.JPEG2000Lossless, compress.JPEG2000Lossy,
		compress.JPEG2000Part2MCLossless, compress.JPEG2000Part2MC,
		compress.HTJ2KLossless, compress.HTJ2KLosslessRPCL, compress.HTJ2K:
		return kindJ2K
	case compress.JPEGXLLossless, compress.JPEGXLJPEGRecompression, compress.JPEGXL:
		return kindJXL
	}
	return kindNone
}

// frameScan is what the removal and the report need of one scanned frame,
// whatever its format.
type frameScan interface {
	// interesting lists the segments to report.
	interesting(frame []byte, index int) []JPEGSegment
	// cleanInto appends the cleaned frame to out and returns it with the
	// report.
	cleanInto(out, frame []byte, index int) ([]byte, []JPEGSegment)
	// overlongSegments describes the segments that cannot be cut out
	// without rewriting a header, which is a refusal.
	overlongSegments() []string
}

// scanFrame scans one frame of the given kind.
func scanFrame(kind segmentKind, frame []byte) (frameScan, error) {
	switch kind {
	case kindJ2K:
		return scanJ2K(frame)
	case kindJXL:
		return scanJXL(frame)
	}
	return scanJPEG(frame)
}

func (p *jpegScan) overlongSegments() []string { return p.overlong }

// j2kScan is a JPEG 2000 frame's comments, found by the codestream parser of
// compress/jpeg2000, which is the one marker walk there is.
type j2kScan struct {
	cs *jpeg2000.Codestream
}

// scanJ2K parses a frame. A codestream inside a JP2 container is refused as
// not searched: PS3.5 8.2.4 has the data stream without the container, and
// the container's boxes are not read here.
func scanJ2K(frame []byte) (*j2kScan, error) {
	cs, err := jpeg2000.ParseCodestream(frame)
	if err != nil {
		return nil, err
	}
	if cs.InJP2 {
		return nil, fmt.Errorf("%w: a JPEG 2000 codestream in a JP2 container", ErrJPEGSegmentsNotSearched)
	}
	return &j2kScan{cs: cs}, nil
}

func (*j2kScan) overlongSegments() []string { return nil }

// isZero says whether b is all zero bytes.
func isZero(b []byte) bool {
	for _, v := range b {
		if v != 0 {
			return false
		}
	}
	return true
}

// newJ2KSegment is the report entry for a COM segment at offset: data is what
// follows its length, Rcom and the text.
func newJ2KSegment(frame, offset int, data []byte) JPEGSegment {
	s := JPEGSegment{Frame: frame, Marker: 0x64, J2K: true, Offset: offset, Data: append([]byte{}, data...)}
	if len(data) >= 2 {
		s.Text = segmentText(0xFE, data[2:])
	}
	return s
}

// trailingAfter returns the bytes after the end of an image that are not the
// pad that makes the fragment even, or nil.
func trailingAfter(rest []byte) []byte {
	// One byte is the pad that makes the fragment even, whatever its value:
	// a writer's choice, and no room for text.
	if len(rest) <= 1 || isZero(rest) {
		return nil
	}
	return rest
}

func (p *j2kScan) interesting(frame []byte, index int) []JPEGSegment {
	var out []JPEGSegment
	for _, c := range p.cs.Comments {
		data := frame[c.Offset+4 : c.Offset+c.Length]
		// With a TLM, PLM or PLT marker a comment is zeroed and stays, and
		// one that holds only zeros holds nothing.
		if p.cs.LengthIndex && isZero(data) {
			continue
		}
		out = append(out, newJ2KSegment(index, c.Offset, data))
	}
	if rest := trailingAfter(frame[p.cs.End:]); rest != nil {
		out = append(out, newJPEGSegment(index, 0, p.cs.End, rest))
	}
	return out
}

// cleanInto removes every COM segment. When the codestream has a TLM, PLM or
// PLT marker, which list lengths a removal would leave wrong, the segment
// stays at its length with its bytes zeroed (Kept in the report). Otherwise
// it is cut out and the Psot of the tile-part it was in is rewritten: Psot
// counts from the SOT marker to the end of the tile-part (A.4.2), or is 0
// for the last tile-part, which then needs no change.
func (p *j2kScan) cleanInto(out, frame []byte, index int) ([]byte, []JPEGSegment) {
	var report []JPEGSegment
	base := len(out)
	end := p.cs.End
	if p.cs.LengthIndex {
		out = append(out, frame[:end]...)
		for _, c := range p.cs.Comments {
			data := out[base+c.Offset+4 : base+c.Offset+c.Length]
			if isZero(data) {
				continue
			}
			entry := newJ2KSegment(index, c.Offset, data)
			entry.Kept = true
			report = append(report, entry)
			clear(data)
		}
	} else {
		at, removed := 0, 0
		type shrink struct{ orig, sot, by int } // a SOT marker where it was and where it goes, and the bytes cut from its part
		var shrinks []shrink
		for _, c := range p.cs.Comments {
			out = append(out, frame[at:c.Offset]...)
			at = c.Offset + c.Length
			report = append(report, newJ2KSegment(index, c.Offset, frame[c.Offset+4:at]))
			if c.TilePart >= 0 {
				if n := len(shrinks); n > 0 && shrinks[n-1].orig == c.TilePart {
					shrinks[n-1].by += c.Length
				} else {
					shrinks = append(shrinks, shrink{orig: c.TilePart, sot: c.TilePart - removed, by: c.Length})
				}
			}
			removed += c.Length
		}
		out = append(out, frame[at:end]...)
		for _, s := range shrinks {
			psot := out[base+s.sot+6:]
			if v := binary.BigEndian.Uint32(psot); v != 0 {
				binary.BigEndian.PutUint32(psot, v-uint32(s.by))
			}
		}
	}
	if rest := trailingAfter(frame[end:]); rest != nil {
		report = append(report, newJPEGSegment(index, 0, end, rest))
	} else {
		out = append(out, frame[end:]...)
	}
	return out, report
}

// jxlScan is a JPEG XL frame's container boxes. A bare codestream has none.
type jxlScan struct {
	boxes []jpegxl.Box
}

// scanJXL lists the boxes of a frame that is a container.
func scanJXL(frame []byte) (*jxlScan, error) {
	if len(frame) >= 2 && frame[0] == 0xFF && frame[1] == 0x0A {
		return &jxlScan{}, nil
	}
	boxes, err := jpegxl.Boxes(frame)
	if err != nil {
		return nil, err
	}
	return &jxlScan{boxes: boxes}, nil
}

func (*jxlScan) overlongSegments() []string { return nil }

// keepsBox says whether a box stays: the signature, the file type, the level
// and frame index boxes, and the codestream, whole or in parts. Every other
// box is metadata or unknown and goes.
func keepsBox(typ string) bool {
	switch typ {
	case "JXL ", "ftyp", "jxll", "jxli", "jxlc", "jxlp":
		return true
	}
	return false
}

// newJXLSegment is the report entry for a box.
func newJXLSegment(frame int, box jpegxl.Box, body []byte) JPEGSegment {
	s := newJPEGSegment(frame, 0, box.Start, body)
	s.Box = box.Type
	return s
}

func (p *jxlScan) interesting(frame []byte, index int) []JPEGSegment {
	var out []JPEGSegment
	for _, b := range p.boxes {
		if !keepsBox(b.Type) {
			out = append(out, newJXLSegment(index, b, frame[b.Body:b.End]))
		}
	}
	return out
}

func (p *jxlScan) cleanInto(out, frame []byte, index int) ([]byte, []JPEGSegment) {
	if len(p.boxes) == 0 {
		return append(out, frame...), nil
	}
	var report []JPEGSegment
	at := 0
	for _, b := range p.boxes {
		if keepsBox(b.Type) {
			continue
		}
		out = append(out, frame[at:b.Start]...)
		at = b.End
		report = append(report, newJXLSegment(index, b, frame[b.Body:b.End]))
	}
	// What follows the last box is the pad byte, if there is one.
	return append(out, frame[at:]...), report
}
