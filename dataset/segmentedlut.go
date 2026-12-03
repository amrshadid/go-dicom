package dataset

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/amrshadid/go-dicom/dataelem"
)

// Segmented Palette Color Lookup Table Data (PS3.3 C.7.9.2) describes a
// palette as segments rather than entries: discrete (opcode 0) lists entries,
// linear (opcode 1) draws a line from the last entry to a new one, and
// indirect (opcode 2) copies segments from elsewhere in the same data. It is
// expanded here into the ordinary table its descriptor describes.
//
// The data is written by whoever made the file, so expanding it is held to
// two bounds. The table is never longer than its descriptor's entries, which
// are at most 65536: entries past them are never looked up, and are not made.
// And the segments visited, copies included, are at most maxSegmentVisits:
// an indirect segment may copy up to 65535 segments, each of them adding no
// entry at all, and a table of such segments would otherwise take as long as
// its author liked. An indirect segment copying another indirect segment, the
// one way to recurse, is refused, as the standard forbids it.

// maxSegmentVisits is the most segments one table's expansion visits. A
// table of 65536 entries made of one-entry segments, every one of them
// copied once more, visits 131072; this is eight times that.
const maxSegmentVisits = 1 << 20

// segmentedPaletteTable is the palette table of a Segmented Palette Color
// Lookup Table Data element, its descriptor already read, as 8-bit entries
// by the rule an ordinary table follows: 16-bit entries keep their high
// byte, unless none of them is above 255, which is a table of 8-bit values
// declared as 16.
func segmentedPaletteTable(element *dataelem.DataElement, name string, first, count, bits int) (paletteTable, error) {
	raw, err := extractBytesValue(element)
	if err != nil {
		return paletteTable{}, fmt.Errorf("render: Segmented %s Palette Color Lookup Table Data: %w", name, err)
	}
	entries, err := expandSegmentedLUT(raw, count, bits)
	if err != nil {
		return paletteTable{}, fmt.Errorf("render: Segmented %s Palette Color Lookup Table Data: %w", name, err)
	}
	shift := uint(8)
	if bits == 8 || slices.Max(entries) < 256 {
		shift = 0
	}
	table := paletteTable{first: first, entries: make([]uint8, count)}
	for i, v := range entries {
		table.entries[i] = uint8(v >> shift)
	}
	return table, nil
}

// segmentExpansion is the state of expanding one table.
type segmentExpansion struct {
	data   []int // the segment data, one value a word, or a byte for 8-bit entries
	wide   bool  // 16-bit entries, whose indirect offsets count two bytes a value
	out    []int
	count  int
	visits int
}

// errSegmentTableFull stops expansion once the table has its entries.
var errSegmentTableFull = errors.New("the table is full")

// expandSegmentedLUT expands segmented table data, little endian, into the
// count entries its descriptor gives. bits is the descriptor's bits per
// entry: 8 has a byte an entry, segment headers included, and anything else
// a 16-bit word.
func expandSegmentedLUT(raw []byte, count, bits int) ([]int, error) {
	e := &segmentExpansion{count: count, wide: bits != 8}
	if e.wide {
		e.data = make([]int, len(raw)/2)
		for i := range e.data {
			e.data[i] = int(binary.LittleEndian.Uint16(raw[2*i:]))
		}
	} else {
		e.data = make([]int, len(raw))
		for i, b := range raw {
			e.data[i] = int(b)
		}
	}
	// A trailing value too short to be a segment is padding, the null that
	// makes the value an even length.
	for at := 0; at+1 < len(e.data); {
		next, err := e.segment(at, true)
		if errors.Is(err, errSegmentTableFull) {
			break
		}
		if err != nil {
			return nil, err
		}
		at = next
	}
	if len(e.out) < count {
		return nil, fmt.Errorf("its segments expand to %d entries and its descriptor says %d", len(e.out), count)
	}
	return e.out, nil
}

// segment expands the segment that starts at value at and returns where the
// next one starts. indirect is false for a segment an indirect one copies.
func (e *segmentExpansion) segment(at int, indirect bool) (int, error) {
	e.visits++
	if e.visits > maxSegmentVisits {
		return 0, fmt.Errorf("its segments, copies included, number more than %d", maxSegmentVisits)
	}
	if at+1 >= len(e.data) {
		return 0, fmt.Errorf("a segment at value %d runs past the end of the data", at)
	}
	opcode, length := e.data[at], e.data[at+1]
	switch opcode {
	case 0: // discrete: length entries follow
		end := at + 2 + length
		if end > len(e.data) {
			return 0, fmt.Errorf("a discrete segment of %d entries at value %d runs past the end of the data", length, at)
		}
		return end, e.add(e.data[at+2 : end]...)
	case 1: // linear: a line of length entries from the last entry to y1
		if at+2 >= len(e.data) {
			return 0, fmt.Errorf("a linear segment at value %d runs past the end of the data", at)
		}
		if len(e.out) == 0 {
			return 0, fmt.Errorf("a linear segment comes first, with no entry to draw its line from")
		}
		y0, y1 := e.out[len(e.out)-1], e.data[at+2]
		return at + 3, e.line(y0, y1, length)
	case 2: // indirect: copy length segments from a byte offset
		size := 4 // the offset is 32 bits, low 16 first
		if e.wide {
			size = 2
		}
		if at+2+size > len(e.data) {
			return 0, fmt.Errorf("an indirect segment at value %d runs past the end of the data", at)
		}
		if !indirect {
			return 0, fmt.Errorf("an indirect segment copies another indirect segment, which PS3.3 C.7.9.2.3 forbids")
		}
		if len(e.out) == 0 {
			return 0, fmt.Errorf("an indirect segment comes first, with nothing to copy before it")
		}
		var offset int
		if e.wide {
			offset = e.data[at+2] | e.data[at+3]<<16
			if offset%2 != 0 {
				return 0, fmt.Errorf("an indirect segment's offset, %d bytes, is inside a 16-bit entry", offset)
			}
			offset /= 2
		} else {
			offset = e.data[at+2] | e.data[at+3]<<8 | e.data[at+4]<<16 | e.data[at+5]<<24
		}
		if offset >= len(e.data) {
			return 0, fmt.Errorf("an indirect segment's offset points past the end of the data")
		}
		from := offset
		for copied := 0; copied < length; copied++ {
			next, err := e.segment(from, false)
			if err != nil {
				return 0, err
			}
			from = next
		}
		return at + 2 + size, nil
	default:
		return 0, fmt.Errorf("a segment at value %d has opcode %d, which is reserved", at, opcode)
	}
}

// add appends entries, up to the table's count.
func (e *segmentExpansion) add(entries ...int) error {
	room := e.count - len(e.out)
	if len(entries) >= room {
		e.out = append(e.out, entries[:room]...)
		return errSegmentTableFull
	}
	e.out = append(e.out, entries...)
	return nil
}

// line appends the n entries of a linear segment, from just after y0 to y1
// (PS3.3 C.7.9.2.2: the previous segment's last entry is the line's start,
// and is not repeated).
//
// The points are worked out as the reference implementation of this
// expansion works them out, an evenly spaced range from y0 plus one step to
// y1, rounded half to even, so that the two give the same table: a line
// that falls exactly between two values is where they could differ.
func (e *segmentExpansion) line(y0, y1, n int) error {
	if n == 0 {
		return nil
	}
	room := min(n, e.count-len(e.out))
	points := make([]int, room)
	if y0 == y1 {
		for i := range points {
			points[i] = y1
		}
	} else {
		step := float64(y1-y0) / float64(n)
		start := float64(y0) + step
		var delta float64
		if n > 1 {
			delta = (float64(y1) - start) / float64(n-1)
		}
		for i := range points {
			v := start + float64(i)*delta
			if i == n-1 {
				v = float64(y1)
			}
			points[i] = int(math.RoundToEven(v))
		}
	}
	return e.add(points...)
}
