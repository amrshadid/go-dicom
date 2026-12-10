package video

import (
	"encoding/binary"
	"fmt"
	"io"
)

// MPEG-2 Transport Stream (ISO/IEC 13818-1 2.4.3): 188-byte packets, or 192
// with the 4-byte timestamp a Blu-ray (BDAV) stream puts before each, or 204
// with 16 bytes of Reed-Solomon parity after.

const (
	tsSync        = 0x47
	tsPacket      = 188
	tsPATPID      = 0
	tsNullPID     = 0x1FFF
	tsMaxPrograms = 64
	// tsFindPMT bounds how far the tables are looked for: a multiplexer
	// repeats PAT and PMT at least every 100 ms (13818-1 2.4.4, ETSI TR
	// 101 290 1.3), so they are near the start of any real stream.
	tsFindPMT = 32 << 20
)

// Stream types of ISO/IEC 13818-1 Table 2-34 and the registered private
// values a Blu-ray or ATSC stream uses for audio.
const (
	stMPEG1Video = 0x01
	stMPEG2Video = 0x02
	stMPEG1Audio = 0x03
	stMPEG2Audio = 0x04
	stPrivatePES = 0x06
	stAAC        = 0x0F
	stLATM       = 0x11
	stAVC        = 0x1B
	stMVC        = 0x20
	stHEVC       = 0x24
	stBDLPCM     = 0x80
	stAC3        = 0x81
	stDTS        = 0x82
	stTrueHD     = 0x83
	stEAC3       = 0x84
	stDTSHD      = 0x85
	stDTSHDMA    = 0x86
	stEAC3ATSC   = 0x87
)

// tsLayout is how the packets of a stream are laid out.
type tsLayout struct {
	size   int // 188, 192 or 204
	prefix int // bytes before the sync byte in each: 4 for 192
	first  int64
}

// detectTS reports whether head is the start of a transport stream: a sync
// byte at the same spacing in each of the first five packets, or in as many
// as head holds when it is shorter (at least two).
func detectTS(head []byte) (tsLayout, bool) {
	for _, l := range []tsLayout{{size: 188}, {size: 192, prefix: 4}, {size: 204}} {
		n := 0
		for at := l.prefix; at < len(head) && n < 5; at += l.size {
			if head[at] != tsSync {
				n = -1
				break
			}
			n++
		}
		if n >= 5 || (n >= 2 && len(head) < 5*l.size) {
			return l, true
		}
	}
	return tsLayout{}, false
}

// tsStream is an elementary stream a PMT lists.
type tsStream struct {
	pid        int
	streamType int
	audio      bool
	video      bool
	codec      Codec
}

// tsTables are what PAT and PMT say.
type tsTables struct {
	streams  []tsStream
	programs int
}

// tsSection gathers one PSI section (2.4.4) from the packets of its PID.
type tsSection struct {
	buf  []byte
	want int
}

// add feeds a packet's payload; it returns a whole section when one is done.
func (s *tsSection) add(payload []byte, start bool) []byte {
	if start {
		if len(payload) == 0 {
			return nil
		}
		pointer := int(payload[0])
		if 1+pointer > len(payload) {
			s.buf = nil
			return nil
		}
		s.buf = append(s.buf[:0], payload[1+pointer:]...)
		s.want = 0
	} else if s.buf != nil {
		s.buf = append(s.buf, payload...)
	}
	if s.buf == nil || len(s.buf) < 3 {
		return nil
	}
	if s.want == 0 {
		s.want = 3 + int(binary.BigEndian.Uint16(s.buf[1:])&0x0FFF)
	}
	if len(s.buf) < s.want {
		if len(s.buf) > 4096 {
			s.buf = nil
		}
		return nil
	}
	section := s.buf[:s.want]
	s.buf = nil
	return section
}

// tsPacketsOf calls fn with each packet of the stream: its PID, flags and
// payload. It stops at the first error fn returns, or at limit bytes when
// limit > 0.
func tsPacketsOf(src io.ReaderAt, size int64, l tsLayout, limit int64,
	fn func(pid int, start bool, cc int, discontinuity bool, payload []byte) error) error {
	const batch = 1024
	buf := make([]byte, batch*l.size)
	for at := l.first; at < size; {
		if limit > 0 && at >= limit {
			return nil
		}
		n, err := src.ReadAt(buf[:min(int64(len(buf)), size-at)], at)
		if n < l.size {
			if err != nil && err != io.EOF {
				return err
			}
			return nil
		}
		whole := n / l.size * l.size
		for p := 0; p < whole; p += l.size {
			pkt := buf[p+l.prefix : p+l.prefix+tsPacket]
			if pkt[0] != tsSync {
				return fmt.Errorf("transport stream: no sync byte at offset %d", at+int64(p+l.prefix))
			}
			if pkt[1]&0x80 != 0 {
				continue // transport_error_indicator: the packet is known to be damaged
			}
			pid := int(binary.BigEndian.Uint16(pkt[1:]) & 0x1FFF)
			start := pkt[1]&0x40 != 0
			control := pkt[3] >> 4 & 3
			cc := int(pkt[3] & 0xF)
			payload := pkt[4:]
			discontinuity := false
			if control&2 != 0 {
				length := int(payload[0])
				if length > 183 {
					continue
				}
				if length > 0 {
					discontinuity = payload[1]&0x80 != 0
				}
				payload = payload[1+length:]
			}
			if control&1 == 0 {
				payload = nil
			}
			if err := fn(pid, start, cc, discontinuity, payload); err != nil {
				return err
			}
		}
		at += int64(whole)
	}
	return nil
}

// errTablesFound stops the search for the tables once they are read.
var errTablesFound = fmt.Errorf("tables found")

// readTSTables reads the PAT and the first PMT of each program from the
// start of the stream.
func readTSTables(src io.ReaderAt, size int64, l tsLayout) (*tsTables, error) {
	t := &tsTables{}
	pmtPIDs := map[int]bool{}
	sections := map[int]*tsSection{tsPATPID: {}}
	done := map[int]bool{}
	patRead := false
	err := tsPacketsOf(src, size, l, l.first+tsFindPMT, func(pid int, start bool, _ int, _ bool, payload []byte) error {
		s := sections[pid]
		if s == nil || payload == nil {
			return nil
		}
		section := s.add(payload, start)
		if section == nil || len(section) < 12 {
			return nil
		}
		body := section[8 : len(section)-4] // after the 8-byte header, before CRC_32
		switch {
		case pid == tsPATPID && section[0] == 0x00 && !patRead:
			patRead = true
			for i := 0; i+4 <= len(body) && len(pmtPIDs) < tsMaxPrograms; i += 4 {
				program := binary.BigEndian.Uint16(body[i:])
				p := int(binary.BigEndian.Uint16(body[i+2:]) & 0x1FFF)
				if program != 0 && p != tsPATPID && p != tsNullPID {
					pmtPIDs[p] = true
					sections[p] = &tsSection{}
				}
			}
			t.programs = len(pmtPIDs)
		case pmtPIDs[pid] && section[0] == 0x02 && !done[pid]:
			done[pid] = true
			t.streams = append(t.streams, parsePMT(body)...)
			if len(done) == len(pmtPIDs) {
				return errTablesFound
			}
		}
		return nil
	})
	if err != nil && err != errTablesFound {
		return nil, err
	}
	if !patRead {
		return nil, fmt.Errorf("transport stream: no Program Association Table in the first %d MiB", tsFindPMT>>20)
	}
	if len(done) == 0 {
		return nil, fmt.Errorf("transport stream: no Program Map Table in the first %d MiB", tsFindPMT>>20)
	}
	return t, nil
}

// parsePMT lists the streams of a TS_program_map_section body (2.4.4.8),
// the part after the section header and before CRC_32.
func parsePMT(body []byte) []tsStream {
	if len(body) < 4 {
		return nil
	}
	info := int(binary.BigEndian.Uint16(body[2:]) & 0x0FFF)
	i := 4 + info
	var out []tsStream
	for i+5 <= len(body) {
		st := int(body[i])
		pid := int(binary.BigEndian.Uint16(body[i+1:]) & 0x1FFF)
		esInfo := int(binary.BigEndian.Uint16(body[i+3:]) & 0x0FFF)
		end := min(i+5+esInfo, len(body))
		descriptors := body[i+5 : end]
		s := tsStream{pid: pid, streamType: st}
		switch st {
		case stMPEG1Video, stMPEG2Video:
			s.video, s.codec = true, MPEG2
		case stAVC:
			s.video, s.codec = true, AVC
		case stHEVC:
			s.video, s.codec = true, HEVC
		case stMVC:
			// The dependent view of a stereo stream, carried apart from
			// the base view (2.4.4.9, Annex H of H.264): counted, kept,
			// not a picture of its own.
		case stMPEG1Audio, stMPEG2Audio, stAAC, stLATM, stBDLPCM, stAC3, stDTS, stTrueHD, stEAC3, stDTSHD,
			stDTSHDMA, stEAC3ATSC:
			s.audio = true
		case stPrivatePES:
			s.audio = hasAudioDescriptor(descriptors)
		}
		out = append(out, s)
		i = end
	}
	return out
}

// hasAudioDescriptor reports whether a private PES stream's descriptors say
// it is audio: the AC-3, Enhanced AC-3, DTS or AAC descriptors of ETSI EN
// 300 468 Annex D (tags 0x6A, 0x7A, 0x7B, 0x7C), or a registration
// descriptor naming AC-3 or Opus.
func hasAudioDescriptor(d []byte) bool {
	for i := 0; i+2 <= len(d); {
		tag, length := d[i], int(d[i+1])
		if i+2+length > len(d) {
			return false
		}
		switch tag {
		case 0x6A, 0x7A, 0x7B, 0x7C:
			return true
		case 0x05:
			if length >= 4 {
				id := string(d[i+2 : i+6])
				if id == "AC-3" || id == "Opus" || id == "DTS1" || id == "DTS2" || id == "DTS3" {
					return true
				}
			}
		}
		i += 2 + length
	}
	return false
}

// pesReader reassembles PES packets (2.4.3.6) from the payloads of one PID
// and feeds their contents to a scanner.
type pesReader struct {
	out    *startScanner
	head   []byte // the start of a packet whose header is not yet whole
	inPES  bool
	remain int // bytes of the packet still to come, -1 when unbounded
}

// add takes a packet's payload; start says it begins a PES packet.
func (r *pesReader) add(payload []byte, start bool) error {
	if start {
		r.head = append(r.head[:0], payload...)
		r.inPES = false
		return r.header()
	}
	if r.head != nil {
		r.head = append(r.head, payload...)
		return r.header()
	}
	if !r.inPES {
		return nil
	}
	return r.body(payload, nil)
}

// header parses the PES header once enough of it has come.
func (r *pesReader) header() error {
	h := r.head
	if len(h) < 6 {
		return nil
	}
	if h[0] != 0 || h[1] != 0 || h[2] != 1 {
		r.head = nil
		return nil
	}
	length := int(binary.BigEndian.Uint16(h[4:]))
	body, t, ok := pesPayload(h)
	if !ok {
		if len(h) > 512 {
			r.head = nil
		}
		return nil
	}
	r.head = nil
	r.inPES = true
	r.remain = -1
	if length != 0 {
		r.remain = length - (len(h) - 6 - len(body))
	}
	return r.body(body, t)
}

// body passes on payload bytes of the current PES packet.
func (r *pesReader) body(p []byte, t *Stamp) error {
	if r.remain >= 0 {
		if len(p) > r.remain {
			p = p[:r.remain]
		}
		r.remain -= len(p)
		if r.remain == 0 {
			r.inPES = false
		}
	}
	if len(p) == 0 && t == nil {
		return nil
	}
	return r.out.write(p, t)
}

// pesPayload finds the payload of a PES packet whose first bytes are h,
// from the packet start code prefix, and reads its PTS and DTS. It reports
// false when h is too short to hold the whole header. Both the 13818-1
// header and the ISO/IEC 11172-1 (MPEG-1 system) one are read.
func pesPayload(h []byte) ([]byte, *Stamp, bool) {
	id := h[3]
	switch id {
	case 0xBC, 0xBE, 0xBF, 0xF0, 0xF1, 0xF2, 0xF8, 0xFF:
		// program_stream_map, padding, private_stream_2, ECM, EMM,
		// DSMCC, H.222.1 type E, directory: no header extension.
		return h[6:], nil, true
	}
	if len(h) < 7 {
		return nil, nil, false
	}
	if h[6]&0xC0 == 0x80 {
		if len(h) < 9 {
			return nil, nil, false
		}
		end := 9 + int(h[8])
		if len(h) < end {
			return nil, nil, false
		}
		var t *Stamp
		switch h[7] >> 6 {
		case 2:
			if end >= 14 {
				t = &Stamp{PTS: readTimestamp(h[9:]), HasPTS: true}
			}
		case 3:
			if end >= 19 {
				t = &Stamp{PTS: readTimestamp(h[9:]), DTS: readTimestamp(h[14:]), HasPTS: true, HasDTS: true}
			}
		}
		return h[end:], t, true
	}
	// ISO/IEC 11172-1 2.4.3.3: stuffing, the STD buffer, then the stamps.
	i := 6
	for i < len(h) && h[i] == 0xFF && i < 6+16 {
		i++
	}
	if i >= len(h) {
		return nil, nil, false
	}
	if h[i]&0xC0 == 0x40 {
		i += 2
	}
	if i >= len(h) {
		return nil, nil, false
	}
	switch h[i] >> 4 {
	case 2:
		if len(h) < i+5 {
			return nil, nil, false
		}
		return h[i+5:], &Stamp{PTS: readTimestamp(h[i:]), HasPTS: true}, true
	case 3:
		if len(h) < i+10 {
			return nil, nil, false
		}
		return h[i+10:], &Stamp{PTS: readTimestamp(h[i:]), DTS: readTimestamp(h[i+5:]), HasPTS: true, HasDTS: true}, true
	}
	return h[i+1:], nil, true
}

// readTimestamp reads a 33-bit PTS or DTS from its 5 coded bytes.
func readTimestamp(b []byte) int64 {
	return int64(b[0]>>1&7)<<30 | int64(b[1])<<22 | int64(b[2]>>1)<<15 | int64(b[3])<<7 | int64(b[4]>>1)
}

// demuxTS feeds the video stream pid of a transport stream to out, and
// counts the continuity errors of 2.4.3.3 on the way.
func demuxTS(src io.ReaderAt, size int64, l tsLayout, pid int, out *startScanner) (continuityErrors int, err error) {
	r := &pesReader{out: out}
	last := -1
	err = tsPacketsOf(src, size, l, 0, func(p int, start bool, cc int, discontinuity bool, payload []byte) error {
		if p != pid || payload == nil {
			return nil
		}
		switch {
		case last < 0, discontinuity:
		case cc == last:
			// A duplicate packet, allowed once (2.4.3.3): its payload is
			// sent already.
			return nil
		case cc != (last+1)&0xF:
			continuityErrors++
		}
		last = cc
		return r.add(payload, start)
	})
	if err != nil {
		return continuityErrors, err
	}
	return continuityErrors, out.flush()
}
