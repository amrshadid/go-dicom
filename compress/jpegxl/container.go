// Copyright 2026 Go DICOM authors. See LICENSE file for details.

package jpegxl

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
)

// The container (ISO/IEC 18181-2): ISO BMFF boxes around the codestream,
// which sits whole in a jxlc box or split over jxlp boxes. DICOM may carry
// either form (PS3.5 §8.2.15 says only that the bit stream is used), so both
// are accepted.

// containerSignature is the 12-byte JPEG XL signature box.
var containerSignature = []byte{0, 0, 0, 0x0C, 'J', 'X', 'L', ' ', 0x0D, 0x0A, 0x87, 0x0A}

// IsJPEGXL reports whether data opens like JPEG XL: a bare codestream
// (0xFF 0x0A) or the container's signature box.
func IsJPEGXL(data []byte) bool {
	if len(data) >= 2 && data[0] == 0xFF && data[1] == 0x0A {
		return true
	}
	return bytes.HasPrefix(data, containerSignature)
}

// Box is one ISO BMFF box of a JPEG XL container: its four-character type and
// where it lies. Start is the offset of the box's header, Body of its
// contents, and End of the byte after them.
type Box struct {
	Type             string
	Start, Body, End int
}

// Boxes lists the boxes of a container, the signature box first. A single
// zero byte after the last box is the pad that makes a DICOM fragment even
// (PS3.5 A.4) and is not a box. It returns an error for data that is not a
// container or whose boxes are cut short or overlong.
func Boxes(data []byte) ([]Box, error) {
	if !bytes.HasPrefix(data, containerSignature) {
		return nil, errors.New("jpegxl: not a JPEG XL codestream or container")
	}
	var boxes []Box
	for at := 0; at < len(data); {
		rest := data[at:]
		// A DICOM fragment is of even length (PS3.5 §A.4), so a container
		// of odd length arrives with a zero byte after its last box. One
		// trailing zero is that padding, not a truncated box.
		if len(rest) == 1 && rest[0] == 0 {
			break
		}
		if len(rest) < 8 {
			return nil, errors.New("jpegxl: truncated container box header")
		}
		size := uint64(binary.BigEndian.Uint32(rest))
		typ := string(rest[4:8])
		hdr := uint64(8)
		switch size {
		case 1:
			if len(rest) < 16 {
				return nil, errors.New("jpegxl: truncated container box header")
			}
			size = binary.BigEndian.Uint64(rest[8:])
			hdr = 16
		case 0:
			// A box of size 0 runs to the end of the file (ISO/IEC 14496-12
			// §4.2).
			size = uint64(len(rest))
		}
		if size < hdr || size > uint64(len(rest)) {
			return nil, fmt.Errorf("jpegxl: container box %q has an invalid size", typ)
		}
		boxes = append(boxes, Box{Type: typ, Start: at, Body: at + int(hdr), End: at + int(size)})
		at += int(size)
	}
	return boxes, nil
}

// codestream returns the bare codestream of a container or of a codestream.
func codestream(data []byte) ([]byte, error) {
	if len(data) >= 2 && data[0] == 0xFF && data[1] == 0x0A {
		return data, nil
	}
	boxes, err := Boxes(data)
	if err != nil {
		return nil, err
	}
	var parts [][]byte
	sawJXLC := false
	lastPart := false
	expectIndex := uint32(0)
	for _, box := range boxes {
		typ, body := box.Type, data[box.Body:box.End]
		switch typ {
		case "jxlc":
			if sawJXLC || len(parts) > 0 {
				return nil, errors.New("jpegxl: container has more than one codestream")
			}
			sawJXLC = true
			parts = append(parts, body)
		case "jxlp":
			if sawJXLC || lastPart {
				return nil, errors.New("jpegxl: unexpected jxlp box")
			}
			if len(body) < 4 {
				return nil, errors.New("jpegxl: truncated jxlp box")
			}
			// A 31-bit counter numbering the parts, the top bit marking the
			// last (18181-2 §9.8).
			idx := binary.BigEndian.Uint32(body)
			if idx&0x7FFFFFFF != expectIndex {
				return nil, errors.New("jpegxl: jxlp boxes out of order")
			}
			expectIndex++
			lastPart = idx&0x80000000 != 0
			parts = append(parts, body[4:])
		}
	}
	switch len(parts) {
	case 0:
		return nil, errors.New("jpegxl: container holds no codestream")
	case 1:
		return parts[0], nil
	}
	return bytes.Join(parts, nil), nil
}
