package encaps

import (
	"encoding/binary"
	"fmt"
	"io"
	"sort"
)

// ItemRanges finds the items of an encapsulated Pixel Data value of length
// bytes at offset in src, the Basic Offset Table first, each as the bytes
// that follow its 8-byte item header (PS3.5 A.4). The value is the items
// from the first item's tag, without the Sequence Delimitation Item, which
// ends the walk if it is there. An element other than an item, an item
// that runs past the value, or bytes after the last item too few for an item
// header are refused: A.4 allows nothing in the value but items.
func ItemRanges(src io.ReaderAt, offset, length int64) ([]Range, error) {
	var items []Range
	header := make([]byte, 8)
	at := int64(0)
	for at < length {
		if at+8 > length {
			return nil, fmt.Errorf("the Pixel Data ends with %d bytes after its last item, at offset %d",
				length-at, offset+at)
		}
		if _, err := src.ReadAt(header, offset+at); err != nil {
			return nil, fmt.Errorf("reading an item of the Pixel Data at offset %d: %w", offset+at, err)
		}
		group, element := binary.LittleEndian.Uint16(header), binary.LittleEndian.Uint16(header[2:])
		if group == 0xFFFE && element == 0xE0DD {
			break // the delimiter, which the value does not include
		}
		if group != 0xFFFE || element != 0xE000 {
			return nil, fmt.Errorf("the Pixel Data holds (%04X,%04X) where an item should be, at offset %d",
				group, element, offset+at)
		}
		n := int64(binary.LittleEndian.Uint32(header[4:]))
		if n == 0xFFFFFFFF || at+8+n > length {
			return nil, fmt.Errorf("the item of the Pixel Data at offset %d is %d bytes and runs past the value",
				offset+at, n)
		}
		items = append(items, Range{Offset: offset + at + 8, Length: n})
		at += 8 + n
	}
	return items, nil
}

// Joined reads several ranges of a source as one run of bytes, in order:
// the fragments of a video's Pixel Data, which are one bitstream cut with no
// regard to its frames (PS3.5 8.2.5), read as that bitstream without being
// copied together.
type Joined struct {
	src    io.ReaderAt
	ranges []Range
	starts []int64 // where each range begins in the joined bytes
	size   int64
}

// Join returns the ranges of src read as one. A range of no bytes is
// passed over.
func Join(src io.ReaderAt, ranges []Range) *Joined {
	j := &Joined{src: src}
	for _, r := range ranges {
		if r.Length <= 0 {
			continue
		}
		j.ranges = append(j.ranges, r)
		j.starts = append(j.starts, j.size)
		j.size += r.Length
	}
	return j
}

// Size is the number of bytes joined.
func (j *Joined) Size() int64 { return j.size }

// ReadAt reads the joined bytes from off, as io.ReaderAt does.
func (j *Joined) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, fmt.Errorf("encaps: a read at negative offset %d", off)
	}
	if off >= j.size {
		return 0, io.EOF
	}
	// The last range that starts at or before off.
	i := sort.Search(len(j.starts), func(i int) bool { return j.starts[i] > off }) - 1
	n := 0
	for n < len(p) && i < len(j.ranges) {
		r := j.ranges[i]
		within := off + int64(n) - j.starts[i]
		want := min(int64(len(p)-n), r.Length-within)
		got, err := j.src.ReadAt(p[n:n+int(want)], r.Offset+within)
		n += got
		if err != nil && (err != io.EOF || int64(got) != want) {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return n, err
		}
		i++
	}
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}
