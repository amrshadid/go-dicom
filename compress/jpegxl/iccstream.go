// Copyright 2026 Go DICOM authors. See LICENSE file for details.

package jpegxl

import (
	"encoding/binary"
	"errors"
)

// An ICC profile is sent in a predicted form (ISO/IEC 18181-1 E.4.3, libjxl's
// UnpredictICC): the output size and a stream of commands, then data. The
// 128-byte header is predicted from a typical one, the tag table from
// commands naming common tags, and the tag contents are inserted, shuffled
// or predicted from earlier bytes. unpredictICC rebuilds the profile.

var errICCStream = errors.New("jpegxl: malformed ICC profile stream")

// iccTagStrings are the tags the tag table commands name from 4 on, and
// iccTypeStrings the types the content commands name from 16 on.
var (
	iccTagStrings = [...]string{"cprt", "wtpt", "bkpt", "rXYZ", "gXYZ", "bXYZ", "kXYZ", "rTRC", "gTRC",
		"bTRC", "kTRC", "chad", "desc", "chrm", "dmnd", "dmdd", "lumi"}
	iccTypeStrings = [...]string{"XYZ ", "desc", "text", "mluc", "para", "curv", "sf32", "gbd "}
)

// iccVarInt reads a LEB128 integer at *pos of enc, moving *pos past it.
func iccVarInt(enc []byte, pos *int) uint64 {
	var v uint64
	i := 0
	for ; *pos+i < len(enc) && i < 10; i++ {
		v |= uint64(enc[*pos+i]&127) << (7 * i)
		if enc[*pos+i]&128 == 0 {
			break
		}
	}
	*pos += i + 1
	return v
}

// iccShuffle undoes the transpose of a block of n bytes into width columns.
func iccShuffle(data []byte, width int) {
	n := len(data)
	height := (n + width - 1) / width
	out := make([]byte, n)
	s, j := 0, 0
	for i := 0; i < n; i++ {
		out[i] = data[j]
		j += height
		if j >= n {
			s++
			j = s
		}
	}
	copy(data, out)
}

// predictValue is the prediction of order 0, 1 or 2 from the three values
// before.
func predictValue(p1, p2, p3 uint32, order int) uint32 {
	switch order {
	case 0:
		return p1
	case 1:
		return 2*p1 - p2
	case 2:
		return 3*p1 - 3*p2 + p3
	}
	return 0
}

// iccPredict predicts byte i of a run that starts at start in out, from
// the values stride bytes apart before it, read width bytes big endian.
func iccPredict(out []byte, start, i, stride, width, order int) byte {
	switch width {
	case 1:
		pos := start + i
		return byte(predictValue(uint32(out[pos-stride]), uint32(out[pos-2*stride]), uint32(out[pos-3*stride]), order))
	case 2:
		p := start + i&^1
		u := func(at int) uint32 { return uint32(binary.BigEndian.Uint16(out[at:])) }
		pred := uint16(predictValue(u(p-stride), u(p-2*stride), u(p-3*stride), order))
		if i&1 != 0 {
			return byte(pred)
		}
		return byte(pred >> 8)
	}
	p := start + i&^3
	u := func(at int) uint32 { return binary.BigEndian.Uint32(out[at:]) }
	pred := predictValue(u(p-stride), u(p-2*stride), u(p-3*stride), order)
	return byte(pred >> (8 * (3 - i&3)))
}

// unpredictICC rebuilds an ICC profile from its predicted form.
func unpredictICC(enc []byte) ([]byte, error) {
	pos := 0
	osize := iccVarInt(enc, &pos)
	if pos >= len(enc) || osize > maxICCSize {
		return nil, errICCStream
	}
	csize := iccVarInt(enc, &pos)
	if csize > uint64(len(enc)) || pos > len(enc) || uint64(pos)+csize > uint64(len(enc)) {
		return nil, errICCStream
	}
	cpos := pos
	cend := cpos + int(csize)
	pos = cend
	size := int(osize)
	out := make([]byte, 0, min(size, 1<<16))

	// The header.
	header := make([]byte, 128)
	binary.BigEndian.PutUint32(header, uint32(osize))
	header[8] = 4
	copy(header[12:], "mntrRGB XYZ ")
	copy(header[36:], "acsp")
	copy(header[68:], []byte{0, 0, 246, 214, 0, 1, 0, 0, 0, 0, 211, 45})
	for i := 0; i <= 128; i++ {
		if len(out) == size {
			if cpos != cend || pos != len(enc) {
				return nil, errICCStream
			}
			return out, nil
		}
		if i == 128 {
			break
		}
		switch {
		case i == 8 && len(out) >= 8:
			copy(header[80:84], out[4:8])
		case i == 41 && len(out) >= 41:
			if out[40] == 'A' {
				copy(header[41:44], "PPL")
			}
			if out[40] == 'M' {
				copy(header[41:44], "SFT")
			}
		case i == 42 && len(out) >= 42:
			if out[40] == 'S' && out[41] == 'G' {
				copy(header[42:44], "I ")
			}
			if out[40] == 'S' && out[41] == 'U' {
				copy(header[42:44], "NW")
			}
		}
		if pos >= len(enc) {
			return nil, errICCStream
		}
		out = append(out, enc[pos]+header[i])
		pos++
	}
	if cpos >= cend {
		return nil, errICCStream
	}
	u32 := func(v uint64) error {
		if v > 0xFFFFFFFF {
			return errICCStream
		}
		out = binary.BigEndian.AppendUint32(out, uint32(v))
		return nil
	}

	// The tag table.
	numTags := iccVarInt(enc, &cpos)
	if numTags != 0 {
		numTags--
		if err := u32(numTags); err != nil {
			return nil, err
		}
		prevStart := 128 + numTags*12
		var prevSize uint64
		for {
			if len(out) > size || cpos > cend {
				return nil, errICCStream
			}
			if cpos == cend {
				break
			}
			command := enc[cpos]
			cpos++
			code := int(command & 63)
			var tag string
			switch {
			case code == 0:
			case code == 1:
				if pos+4 > len(enc) {
					return nil, errICCStream
				}
				tag = string(enc[pos : pos+4])
				pos += 4
			case code == 2:
				tag = "rTRC"
			case code == 3:
				tag = "rXYZ"
			case code-4 < len(iccTagStrings):
				tag = iccTagStrings[code-4]
			default:
				return nil, errICCStream
			}
			if code == 0 {
				break
			}
			out = append(out, tag...)
			tagSize := prevSize
			switch tag {
			case "rXYZ", "gXYZ", "bXYZ", "kXYZ", "wtpt", "bkpt", "lumi":
				tagSize = 20
			}
			tagStart := prevStart + prevSize
			if command&64 != 0 {
				if cpos >= cend {
					return nil, errICCStream
				}
				tagStart = iccVarInt(enc, &cpos)
			}
			if err := u32(tagStart); err != nil {
				return nil, err
			}
			if command&128 != 0 {
				if cpos >= cend {
					return nil, errICCStream
				}
				tagSize = iccVarInt(enc, &cpos)
			}
			if err := u32(tagSize); err != nil {
				return nil, err
			}
			prevStart, prevSize = tagStart, tagSize
			if code == 2 {
				for _, t := range []string{"gTRC", "bTRC"} {
					out = append(out, t...)
					_ = u32(tagStart)
					_ = u32(tagSize)
				}
			}
			if code == 3 {
				if tagStart+2*tagSize > 0xFFFFFFFF {
					return nil, errICCStream
				}
				for k, t := range []string{"gXYZ", "bXYZ"} {
					out = append(out, t...)
					_ = u32(tagStart + uint64(k+1)*tagSize)
					_ = u32(tagSize)
				}
			}
		}
	}

	// The content.
	for {
		if len(out) > size || cpos > cend {
			return nil, errICCStream
		}
		if cpos == cend {
			break
		}
		command := enc[cpos]
		cpos++
		switch {
		case command == 1, command == 2, command == 3:
			if cpos >= cend {
				return nil, errICCStream
			}
			n := iccVarInt(enc, &cpos)
			if n > uint64(len(enc)-pos) {
				return nil, errICCStream
			}
			block := append([]byte(nil), enc[pos:pos+int(n)]...)
			pos += int(n)
			switch command {
			case 2:
				iccShuffle(block, 2)
			case 3:
				iccShuffle(block, 4)
			}
			out = append(out, block...)
		case command == 4:
			if cpos+2 > cend {
				return nil, errICCStream
			}
			flags := enc[cpos]
			cpos++
			width := int(flags&3) + 1
			order := int(flags&12) >> 2
			if width == 3 || order == 3 {
				return nil, errICCStream
			}
			stride := uint64(width)
			if flags&16 != 0 {
				stride = iccVarInt(enc, &cpos)
				if stride < uint64(width) {
					return nil, errICCStream
				}
			}
			if len(out) == 0 || uint64(len(out)-1)>>2 < stride {
				return nil, errICCStream
			}
			if cpos >= cend {
				return nil, errICCStream
			}
			n := iccVarInt(enc, &cpos)
			if n > uint64(len(enc)-pos) || uint64(len(out))+n > uint64(size) {
				return nil, errICCStream
			}
			block := append([]byte(nil), enc[pos:pos+int(n)]...)
			pos += int(n)
			if width > 1 {
				iccShuffle(block, width)
			}
			start := len(out)
			for i, b := range block {
				out = append(out, iccPredict(out, start, i, int(stride), width, order)+b)
			}
		case command == 10:
			if pos+12 > len(enc) {
				return nil, errICCStream
			}
			out = append(out, "XYZ \x00\x00\x00\x00"...)
			out = append(out, enc[pos:pos+12]...)
			pos += 12
		case command >= 16 && int(command)-16 < len(iccTypeStrings):
			out = append(out, iccTypeStrings[command-16]...)
			out = append(out, 0, 0, 0, 0)
		default:
			return nil, errICCStream
		}
	}
	if pos != len(enc) || len(out) != size {
		return nil, errICCStream
	}
	return out, nil
}
