package video

import (
	"bytes"
	"fmt"
)

// MaxUnit bounds one NAL unit or MPEG-2 start code unit. No level of
// H.264 or H.265 allows a coded picture near it (the largest, level 6.2,
// caps a picture at a few tens of MiB only at its highest bit rates, split
// into slices), and it keeps a stream with no start code from being held
// whole.
const MaxUnit = 16 << 20

// Stamp is a presentation and decoding time, in the stream's timescale:
// 90 kHz for an MPEG-2 system stream (ISO/IEC 13818-1 2.4.3.7), the track's
// for MP4.
type Stamp struct {
	PTS, DTS       int64
	HasPTS, HasDTS bool
}

// DecodeTime is the decoding time: DTS when there is one, else PTS, which
// is also the decoding time of a picture without a DTS (2.4.3.7).
func (t Stamp) DecodeTime() int64 {
	if t.HasDTS {
		return t.DTS
	}
	return t.PTS
}

// unit is one NAL unit (H.264 7.3.1, H.265 7.3.1) or one MPEG-2 start code
// unit: for a NAL unit its header and escaped payload, for MPEG-2 the byte
// after the start code prefix and what follows up to the next prefix.
type unit struct {
	data []byte
	// pos is where the unit begins in the elementary stream (its start
	// code prefix), or for a unit of an MP4 sample, the sample's index.
	pos int64
	// time is the stamp of the PES packet or sample in which this unit is
	// the first to begin, if it is.
	time *Stamp
}

// unitSink takes the units of a stream in order.
type unitSink func(u unit) error

// mark is a stamp and the position in the elementary stream where the PES
// packet that carried it began.
type mark struct {
	at int64
	t  Stamp
}

// startScanner splits an elementary stream, fed in chunks, into units at
// each 0x000001 start code prefix (H.264 B.2, H.265 B.2, ISO/IEC 13818-2
// 5.3). A unit keeps the zero bytes before the next prefix: in an H.264 or
// H.265 byte stream they are zero_byte and trailing_zero_8bits, which
// trimNAL leaves out, and in MPEG-2 they may be the last bytes of a header
// (a sequence extension whose last byte codes low_delay 0 and
// frame_rate_extension_d 0) as well as stuffing, so the prefix and the units
// joined again are the stream as it was. It holds at most one unit and a
// little more.
type startScanner struct {
	sink   unitSink
	buf    []byte
	base   int64 // position of buf[0] in the elementary stream
	start  int   // index in buf of the current unit's prefix, -1 before the first
	scan   int   // index from which the next prefix is looked for
	marks  []mark
	length int64 // bytes fed so far
}

func newStartScanner(sink unitSink) *startScanner { return &startScanner{sink: sink, start: -1} }

// write feeds the next bytes of the stream. t is the stamp of a PES packet
// whose payload begins with these bytes, or nil.
func (s *startScanner) write(chunk []byte, t *Stamp) error {
	if t != nil {
		s.marks = append(s.marks, mark{at: s.length, t: *t})
	}
	s.length += int64(len(chunk))
	s.buf = append(s.buf, chunk...)
	for {
		i := bytes.Index(s.buf[s.scan:], []byte{0, 0, 1})
		if i < 0 {
			if len(s.buf) >= 2 {
				s.scan = len(s.buf) - 2
			}
			break
		}
		at := s.scan + i
		if s.start >= 0 {
			if err := s.emit(at); err != nil {
				return err
			}
		}
		s.start = at
		s.scan = s.start + 3
	}
	if s.start > 0 {
		n := s.start
		s.drop(n)
		s.start = 0
	}
	if s.start >= 0 && len(s.buf)-s.start > MaxUnit+3 {
		return fmt.Errorf("a unit of the stream runs past %d bytes without a start code", MaxUnit)
	}
	if s.start < 0 && len(s.buf) > 2 {
		// Nothing before the first prefix belongs to a unit.
		s.drop(len(s.buf) - 2)
		s.scan = 0
	}
	return nil
}

// drop removes the first n bytes of the buffer.
func (s *startScanner) drop(n int) {
	if n <= 0 {
		return
	}
	s.base += int64(n)
	s.buf = append(s.buf[:0], s.buf[n:]...)
	if s.scan -= n; s.scan < 0 {
		s.scan = 0
	}
}

// emit passes on the unit from the current prefix up to end.
func (s *startScanner) emit(end int) error {
	data := s.buf[s.start+3 : end]
	pos := s.base + int64(s.start)
	u := unit{data: append([]byte(nil), data...), pos: pos}
	// The stamp of a PES packet is that of the first unit whose prefix
	// ends inside its payload (ISO/IEC 13818-1 2.4.3.7: the access unit
	// that commences in the packet). A newer one replaces an older one no
	// unit has taken.
	var taken *Stamp
	keep := s.marks[:0]
	for _, m := range s.marks {
		if m.at < pos+3 {
			t := m.t
			taken = &t
			continue
		}
		keep = append(keep, m)
	}
	s.marks = keep
	u.time = taken
	if len(u.data) == 0 || (len(u.data) == 1 && u.data[0] == 0) {
		return nil
	}
	return s.sink(u)
}

// flush passes on the last unit.
func (s *startScanner) flush() error {
	if s.start < 0 {
		return nil
	}
	err := s.emit(len(s.buf))
	s.buf, s.start, s.scan = s.buf[:0], -1, 0
	return err
}

// trimNAL leaves out the zero bytes at the end of a unit of an Annex B byte
// stream, which belong to no NAL unit (H.264 B.2, H.265 B.2): a NAL unit
// ends with rbsp_trailing_bits, whose stop bit is a 1.
func trimNAL(data []byte) []byte {
	for len(data) > 0 && data[len(data)-1] == 0 {
		data = data[:len(data)-1]
	}
	return data
}
