package video

import (
	"errors"
	"fmt"
	"io"
)

// Stream is what a pass over a video bitstream finds: its container and
// coding, the parameters of its first sequence, and every picture.
type Stream struct {
	Codec     Codec
	Container Container
	// MPEG2, AVC and HEVC are the first sequence header or sequence
	// parameter set of the stream, whichever its coding has.
	MPEG2 *MPEG2Sequence
	AVC   *AVCSPS
	HEVC  *HEVCSPS
	// Pictures are the coded pictures in decoding order, and Frames the
	// frames they make, in output order.
	Pictures []Picture
	Frames   []Frame
	// Timescale is the clock of the stamps: 90000 for an MPEG-2 system
	// stream, the track's for MP4, 0 for a bare elementary stream.
	Timescale int64
	// AudioStreams counts the audio streams or tracks of the container,
	// and VideoStreams its video streams, the one read included.
	AudioStreams int
	VideoStreams int
	// DependentViewUnits counts the NAL units of a dependent view or layer
	// (H.264 Annex H, H.265 nuh_layer_id > 0), which are kept and not
	// counted as pictures.
	DependentViewUnits int
	// HEVCLayer is the nuh_layer_id of the H.265 pictures found: 0, the
	// layer asked of ScanHEVCLayer, or, for a multilayer stream with no
	// pictures of its base layer, the lowest layer that is predicted from
	// no other (an independent non-base layer, Annex F), which Scan finds
	// in its place.
	HEVCLayer int
	// ContinuityErrors counts the transport stream packets missing
	// before another (ISO/IEC 13818-1 2.4.3.3).
	ContinuityErrors int
	// Warnings are problems the pass went past.
	Warnings []string

	mp4   *mp4Track
	ts    tsLayout
	tsPID int
	// paramSets are the parameter set NAL units of an H.264 or H.265
	// stream by NAL unit type, the first of each identifier, in the order
	// they came: what a decoder configuration record is built from.
	paramSets map[int][][]byte
	seenSets  map[[2]int]bool
	// intra are the indexes of the intra coded frames, once InterFrame
	// has listed them.
	intra []int
	// independent is the layer Scan reads instead of an H.265 base layer
	// that has no pictures, 0 when there is none.
	independent int
}

// IntraCoded reports whether every picture of frame i is intra coded, so
// the frame decodes with intra prediction alone. That is narrower than
// Frame.Intra: the second field of an H.264 IDR picture's pair may be a P
// field, predicted from the first.
func (s *Stream) IntraCoded(i int) bool {
	if i < 0 || i >= len(s.Frames) || len(s.Frames[i].Pictures) == 0 {
		return false
	}
	for _, p := range s.Frames[i].Pictures {
		if p < 0 || p >= len(s.Pictures) || s.Pictures[p].Type != 'I' {
			return false
		}
	}
	return true
}

// InterFrame returns the InterFrameError of frame i, which is not
// IntraCoded, naming the intra coded frames nearest it; nil for an intra
// coded frame or an index out of range. It is not safe for use by several
// goroutines at once.
func (s *Stream) InterFrame(i int) *InterFrameError {
	if i < 0 || i >= len(s.Frames) || s.IntraCoded(i) {
		return nil
	}
	if s.intra == nil {
		s.intra = []int{}
		for k := range s.Frames {
			if s.IntraCoded(k) {
				s.intra = append(s.intra, k)
			}
		}
	}
	e := &InterFrameError{Frame: i, Previous: -1, Next: -1}
	for _, p := range s.Frames[i].Pictures {
		if p >= 0 && p < len(s.Pictures) && s.Pictures[p].Type != 'I' {
			e.Type, e.Switching = s.Pictures[p].Type, s.Pictures[p].Switching
			break
		}
	}
	lo, hi := 0, len(s.intra)
	for lo < hi {
		m := (lo + hi) / 2
		if s.intra[m] < i {
			lo = m + 1
		} else {
			hi = m
		}
	}
	if lo > 0 {
		e.Previous = s.intra[lo-1]
	}
	if lo < len(s.intra) {
		e.Next = s.intra[lo]
	}
	return e
}

// keepParamSet records a parameter set NAL unit with its identifier, unless
// one with the same type and identifier came before.
func (s *Stream) keepParamSet(nalType, id int, nal []byte) {
	if s.paramSets == nil {
		s.paramSets, s.seenSets = map[int][][]byte{}, map[[2]int]bool{}
	}
	if s.seenSets[[2]int{nalType, id}] || len(s.paramSets[nalType]) >= 32 {
		return
	}
	s.seenSets[[2]int{nalType, id}] = true
	s.paramSets[nalType] = append(s.paramSets[nalType], append([]byte(nil), nal...))
}

// demuxer is a container opened for its video stream.
type demuxer struct {
	s   *Stream
	run func(sink unitSink) error
}

// errSniffed stops a pass once the coding is known.
var errSniffed = errors.New("coding found")

// sniffLimit bounds the units a pass looks at to learn the coding of a
// stream whose container does not say.
const sniffLimit = 4096

// openDemuxer finds the container of a stream and its video coding.
func openDemuxer(src io.ReaderAt, size int64) (*demuxer, error) {
	head := make([]byte, min(size, 64<<10))
	if _, err := src.ReadAt(head, 0); err != nil && err != io.EOF {
		return nil, err
	}
	s := &Stream{}
	d := &demuxer{s: s}
	switch {
	case isMP4(head):
		s.Container = MP4
		f, err := readMP4(src, size)
		if err != nil {
			return nil, err
		}
		for _, t := range f.tracks {
			switch t.handler {
			case "soun":
				s.AudioStreams++
			case "vide":
				s.VideoStreams++
				if s.mp4 == nil && len(t.samples) > 0 {
					s.mp4 = t
				}
			}
		}
		if s.mp4 == nil {
			return nil, fmt.Errorf("MP4: %w track with samples", errNoVideo)
		}
		s.Codec, s.Timescale = s.mp4.codec, int64(s.mp4.timescale)
		d.run = func(sink unitSink) error { return mp4Units(src, s.mp4, sink) }
	default:
		if l, ok := detectTS(head); ok {
			s.Container, s.ts, s.Timescale = TS, l, 90000
			tables, err := readTSTables(src, size, l)
			if err != nil {
				return nil, err
			}
			for _, st := range tables.streams {
				switch {
				case st.audio:
					s.AudioStreams++
				case st.video:
					s.VideoStreams++
					if s.Codec == UnknownCodec {
						s.Codec, s.tsPID = st.codec, st.pid
					}
				}
			}
			if s.Codec == UnknownCodec {
				return nil, fmt.Errorf("transport stream: %w the tables name", errNoVideo)
			}
			d.run = func(sink unitSink) error {
				n, err := demuxTS(src, size, l, s.tsPID, newStartScanner(sink))
				s.ContinuityErrors = n
				return err
			}
			break
		}
		lead := 0
		for lead < len(head) && head[lead] == 0 {
			lead++
		}
		if lead >= 2 && lead < len(head) && head[lead] == 1 && lead+1 < len(head) &&
			(head[lead+1] == psPack || (head[lead+1] >= psAudioLow && head[lead+1] <= psVideoHigh) ||
				head[lead+1] == psPrivate1 || head[lead+1] == psPadding) {
			s.Container, s.Timescale = PES, 90000
			if head[lead+1] == psPack {
				s.Container = PS
			}
			info, err := demuxPS(src, size, nil, 32<<20)
			if err != nil {
				return nil, err
			}
			s.AudioStreams, s.VideoStreams, s.Codec = len(info.audio), len(info.videos), info.streamMap
			if info.videoID == 0 {
				return nil, fmt.Errorf("program stream: %w stream", errNoVideo)
			}
			d.run = func(sink unitSink) error {
				_, err := demuxPS(src, size, newStartScanner(sink), 0)
				return err
			}
			break
		}
		s.Container, s.VideoStreams = ES, 1
		d.run = func(sink unitSink) error {
			out := newStartScanner(sink)
			buf := make([]byte, 1<<16)
			for at := int64(0); at < size; {
				n, err := src.ReadAt(buf[:min(int64(len(buf)), size-at)], at)
				if n > 0 {
					if werr := out.write(buf[:n], nil); werr != nil {
						return werr
					}
					at += int64(n)
				}
				if err != nil && err != io.EOF {
					return err
				}
				if n == 0 {
					break
				}
			}
			return out.flush()
		}
	}
	if s.Codec == UnknownCodec {
		n := 0
		err := d.run(func(u unit) error {
			if c := sniffCodec(u.data); c != UnknownCodec {
				s.Codec = c
				return errSniffed
			}
			if n++; n >= sniffLimit {
				return errSniffed
			}
			return nil
		})
		if err != nil && err != errSniffed {
			return nil, err
		}
		if s.Codec == UnknownCodec {
			return nil, fmt.Errorf("%s: no MPEG-2 sequence header and no H.264 or H.265 parameter set in the first %d units",
				s.Container, sniffLimit)
		}
	}
	return d, nil
}

// sniffCodec names the coding a unit proves: an MPEG-2 sequence header, an
// H.264 sequence parameter set or an H.265 video or sequence parameter set
// that parses.
func sniffCodec(u []byte) Codec {
	if len(u) == 0 {
		return UnknownCodec
	}
	if u[0] == MPEG2StartSequence {
		if _, err := ParseMPEG2Sequence(u[1:]); err == nil {
			return MPEG2
		}
	}
	u = trimNAL(u)
	if len(u) == 0 {
		return UnknownCodec
	}
	if u[0]&0x9F == avcSPS {
		if _, err := parseAVCSPS(unescape(u[1:])); err == nil {
			return AVC
		}
	}
	if len(u) > 2 && u[0]&0x81 == 0 && u[1]&0xF8 == 0 && u[1]&7 != 0 {
		switch u[0] >> 1 {
		case hevcVPS:
			return HEVC
		case hevcSPS:
			if _, err := parseHEVCSPS(unescape(u[2:])); err == nil {
				return HEVC
			}
		}
	}
	return UnknownCodec
}

// mp4MaxSample bounds one sample read into memory.
const mp4MaxSample = 4 * MaxUnit

// mp4Units feeds the units of an MP4 video track: the parameter sets of its
// decoder configuration first, then each sample's NAL units, split at their
// length prefixes, or for MPEG-2 at its start codes.
func mp4Units(src io.ReaderAt, track *mp4Track, sink unitSink) error {
	t := track
	for _, p := range t.paramSets {
		if err := sink(unit{data: p, pos: -1}); err != nil {
			return err
		}
	}
	var scanner *startScanner
	if t.codec == MPEG2 {
		scanner = newStartScanner(sink)
	}
	buf := make([]byte, 0, 1<<16)
	for i, smp := range t.samples {
		if smp.size > mp4MaxSample {
			return fmt.Errorf("MP4: sample %d is %d bytes, more than %d", i+1, smp.size, mp4MaxSample)
		}
		if cap(buf) < int(smp.size) {
			buf = make([]byte, smp.size)
		}
		buf = buf[:smp.size]
		if _, err := src.ReadAt(buf, smp.offset); err != nil {
			return fmt.Errorf("MP4: reading sample %d: %w", i+1, err)
		}
		when := &Stamp{PTS: smp.dts + int64(smp.cto), DTS: smp.dts, HasPTS: true, HasDTS: true}
		if scanner != nil {
			if err := scanner.write(buf, when); err != nil {
				return err
			}
			continue
		}
		if t.lengthSize == 0 {
			return fmt.Errorf("MP4: a %s track with no decoder configuration record", t.codec)
		}
		first := true
		for at := 0; at < len(buf); {
			if at+t.lengthSize > len(buf) {
				return fmt.Errorf("MP4: sample %d ends inside a NAL unit length", i+1)
			}
			n := 0
			for k := 0; k < t.lengthSize; k++ {
				n = n<<8 | int(buf[at+k])
			}
			at += t.lengthSize
			if n > len(buf)-at {
				return fmt.Errorf("MP4: sample %d has a NAL unit of %d bytes and %d left", i+1, n, len(buf)-at)
			}
			u := unit{data: append([]byte(nil), buf[at:at+n]...), pos: int64(i)}
			if first {
				u.time, first = when, false
			}
			at += n
			if n == 0 {
				continue
			}
			if err := sink(u); err != nil {
				return err
			}
		}
	}
	if scanner != nil {
		return scanner.flush()
	}
	return nil
}

// newAssembler is the assembler of a coding.
func newAssembler(s *Stream, w *warnings) assembler {
	switch s.Codec {
	case AVC:
		return newAVCAssembler(s, w)
	case HEVC:
		return newHEVCAssembler(s, w)
	}
	return newMPEG2Assembler(s, w)
}

// EachUnit feeds fn every unit of the video stream of src, held in any
// container PS3.5 8.2.5 to 8.2.11 allow, in decoding order: for MPEG-2 the
// byte after each start code prefix and what follows up to the next prefix,
// for H.264 and H.265 each NAL unit, header first and still escaped. It is
// what a decoder reads. fn owns the bytes it is given. An error from fn
// stops the pass and is returned.
func EachUnit(src io.ReaderAt, size int64, fn func(data []byte) error) (Codec, error) {
	d, err := openDemuxer(src, size)
	if err != nil {
		return UnknownCodec, err
	}
	return d.s.Codec, d.run(func(u unit) error { return fn(u.data) })
}

// Scan reads a whole video bitstream, held in any container PS3.5 8.2.5 to
// 8.2.11 allow, and finds every picture. Memory is bounded by the largest
// unit, sample or table, never by the stream.
func Scan(src io.ReaderAt, size int64) (*Stream, error) {
	s, err := scan(src, size, newAssembler)
	if err == nil && s.independent > 0 {
		return ScanHEVCLayer(src, size, s.independent)
	}
	return s, err
}

// ScanHEVCLayer is Scan for the pictures of the layer of an H.265 stream
// whose nuh_layer_id is layer: those of a layer above the base layer of a
// multilayer stream (MV-HEVC, SHVC), whose parameter sets it reads with
// the stream's video parameter set. Frames are the layer's pictures in
// its output order.
func ScanHEVCLayer(src io.ReaderAt, size int64, layer int) (*Stream, error) {
	return scan(src, size, func(s *Stream, w *warnings) assembler {
		if s.Codec != HEVC {
			return newAssembler(s, w)
		}
		a := newHEVCAssembler(s, w)
		a.layer = layer
		return a
	})
}

func scan(src io.ReaderAt, size int64, newAssembler func(*Stream, *warnings) assembler) (*Stream, error) {
	d, err := openDemuxer(src, size)
	if err != nil {
		return nil, err
	}
	s := d.s
	w := &warnings{}
	a := newAssembler(s, w)
	if err := d.run(a.unit); err != nil {
		return nil, err
	}
	a.end()
	if s.ContinuityErrors > 0 {
		w.add("transport stream: %d continuity counter errors (ISO/IEC 13818-1 2.4.3.3): packets are missing",
			s.ContinuityErrors)
	}
	s.Warnings = w.done()
	switch {
	case s.Codec == MPEG2 && s.MPEG2 == nil:
		return nil, fmt.Errorf("%s: the MPEG-2 stream has no sequence header", s.Container)
	case s.Codec == AVC && s.AVC == nil:
		return nil, fmt.Errorf("%s: the H.264 stream has no sequence parameter set that reads", s.Container)
	case s.Codec == HEVC && s.HEVC == nil && s.independent == 0:
		return nil, fmt.Errorf("%s: the H.265 stream has no sequence parameter set that reads", s.Container)
	}
	return s, nil
}
