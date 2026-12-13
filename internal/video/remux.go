package video

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// ErrNoRemux is a stream that cannot be written in the form asked without
// decoding it: MPEG-2 video into MP4, which PS3.18 Table 8.7.3-5 does not
// pair (MPEG-2 is video/mpeg).
var ErrNoRemux = errors.New("the stream cannot be put in that container without decoding it")

// accessUnit is one access unit of an H.264 or H.265 stream: its NAL units,
// whether a decoder can start at it, and its stamp.
type accessUnit struct {
	nals [][]byte
	key  bool
	time Stamp
	// picture is the index of its picture in the scanned stream.
	picture int
}

// precedesAU reports whether a non-VCL NAL unit of this type, coming after
// the last VCL unit of an access unit, begins the next one (H.264
// 7.4.1.2.3, H.265 7.4.2.4.4). The others (end of sequence and stream,
// filler data, H.265 suffix SEI) end the access unit they follow.
func precedesAU(codec Codec, nal []byte) bool {
	if codec == HEVC {
		t := int(nal[0] >> 1 & 0x3F)
		return t == hevcVPS || t == hevcSPS || t == hevcPPS || t == hevcAUD || t == hevcPrefixSEI ||
			(t >= 41 && t <= 44) || (t >= 48 && t <= 55)
	}
	t := int(nal[0] & 0x1F)
	return t == avcSEI || t == avcSPS || t == avcPPS || t == avcAUD || (t >= 13 && t <= 18)
}

// isVCL reports whether a NAL unit is a coded slice of the base view.
func isVCL(codec Codec, nal []byte) bool {
	if codec == HEVC {
		return int(nal[0]>>1&0x3F) <= hevcVCLMax && (nal[0]&1 == 0 && nal[1]>>3 == 0)
	}
	t := int(nal[0] & 0x1F)
	return t >= avcSlice && t <= avcIDR
}

// accessUnits passes the access units of an H.264 or H.265 stream to fn, in
// decoding order, with the scanned stream they come from. Each NAL unit is
// exactly as the stream carries it, the zero bytes of the byte stream
// format left out.
func accessUnits(src io.ReaderAt, size int64, fn func(s *Stream, au *accessUnit) error) (*Stream, error) {
	d, err := openDemuxer(src, size)
	if err != nil {
		return nil, err
	}
	s := d.s
	if s.Codec != AVC && s.Codec != HEVC {
		return s, fmt.Errorf("%s video is not a stream of NAL units: %w", s.Codec, ErrNoRemux)
	}
	w := &warnings{}
	a := newAssembler(s, w)
	var cur *accessUnit
	var lead [][]byte // non-VCL units after the last VCL unit
	err = d.run(func(u unit) error {
		nal := trimNAL(u.data)
		if len(nal) < 2 && (s.Codec == HEVC || len(nal) < 1) {
			return nil
		}
		before := len(s.Pictures)
		if err := a.unit(unit{data: nal, pos: u.pos, time: u.time}); err != nil {
			return err
		}
		if len(s.Pictures) > before {
			if cur != nil {
				if err := fn(s, cur); err != nil {
					return err
				}
			}
			p := s.Pictures[len(s.Pictures)-1]
			cur = &accessUnit{nals: append(lead, nal), key: p.Key, time: p.Time, picture: len(s.Pictures) - 1}
			lead = nil
			return nil
		}
		switch {
		case cur == nil, precedesAU(s.Codec, nal) && !isVCL(s.Codec, nal):
			lead = append(lead, nal)
		case len(lead) > 0:
			// A unit that ends an access unit, or a slice of the same
			// picture, after units that would begin the next one: they
			// stay with this one, in order.
			cur.nals = append(cur.nals, lead...)
			cur.nals = append(cur.nals, nal)
			lead = nil
		default:
			cur.nals = append(cur.nals, nal)
		}
		return nil
	})
	if err != nil {
		return s, err
	}
	if cur != nil {
		cur.nals = append(cur.nals, lead...)
		if err := fn(s, cur); err != nil {
			return s, err
		}
	}
	a.end()
	return s, nil
}

// WriteElementaryStream writes the video of a stream as a bare elementary
// stream: the payloads of its PES packets joined for a transport, program or
// PES stream, the stream itself for one that is bare already, and for MP4
// each sample's NAL units behind start codes, after the parameter sets of
// its decoder configuration (the Annex B byte stream of H.264 and H.265, ISO/IEC
// 14496-15 converted back). Nothing is decoded: every NAL unit, and every
// MPEG-2 byte from the first start code, is as the stream carries it.
func WriteElementaryStream(dst io.Writer, src io.ReaderAt, size int64) error {
	d, err := openDemuxer(src, size)
	if err != nil {
		return err
	}
	out := bufio.NewWriterSize(dst, 1<<16)
	if d.s.Container != MP4 || d.s.Codec == MPEG2 {
		err = d.run(func(u unit) error {
			if _, err := out.Write([]byte{0, 0, 1}); err != nil {
				return err
			}
			_, err := out.Write(u.data)
			return err
		})
		if err != nil {
			return err
		}
		return out.Flush()
	}
	// From MP4, the decoder configuration's parameter sets go first, unless
	// the first sample carries its own, as a stream written from a
	// transport stream does: each NAL unit is then written once.
	var config, first [][]byte
	firstDone := false
	write := func(nals [][]byte) error {
		for _, n := range nals {
			if _, err := out.Write([]byte{0, 0, 0, 1}); err != nil {
				return err
			}
			if _, err := out.Write(n); err != nil {
				return err
			}
		}
		return nil
	}
	flushFirst := func() error {
		firstDone = true
		inBand := false
		for _, n := range first {
			inBand = inBand || isSPS(d.s.Codec, n)
		}
		if !inBand {
			if err := write(config); err != nil {
				return err
			}
		}
		return write(first)
	}
	err = d.run(func(u unit) error {
		switch {
		case u.pos < 0:
			config = append(config, u.data)
			return nil
		case !firstDone && u.pos == 0:
			first = append(first, u.data)
			return nil
		case !firstDone:
			if err := flushFirst(); err != nil {
				return err
			}
		}
		return write([][]byte{u.data})
	})
	if err == nil && !firstDone {
		err = flushFirst()
	}
	if err != nil {
		return err
	}
	return out.Flush()
}

// isSPS reports whether a NAL unit is a sequence parameter set.
func isSPS(codec Codec, nal []byte) bool {
	if len(nal) == 0 {
		return false
	}
	if codec == HEVC {
		return int(nal[0]>>1&0x3F) == hevcSPS
	}
	return int(nal[0]&0x1F) == avcSPS
}

// fragmentLimit bounds the samples a movie fragment holds in memory before it
// is written: a fragment normally ends at the next random-access picture.
const fragmentLimit = 32 << 20

// RemuxMP4 writes an H.264 or H.265 stream held in a transport, program or
// PES stream, or bare, as a fragmented MP4 file (ISO/IEC 14496-12 8.8, ISO/IEC
// 14496-15): a moov with the decoder configuration built from the stream's
// parameter sets, then a moof and mdat for each run of pictures from one
// random-access picture to the next. Each access unit is one sample, its
// NAL units byte for byte, behind 4-byte lengths; the times are the PES
// stamps, at 90 kHz. An MP4 is copied as it is. MPEG-2 is refused with
// ErrNoRemux.
func RemuxMP4(dst io.Writer, src io.ReaderAt, size int64) error {
	head := make([]byte, min(size, 16))
	if _, err := src.ReadAt(head, 0); err != nil && err != io.EOF {
		return err
	}
	if isMP4(head) {
		_, err := io.Copy(dst, io.NewSectionReader(src, 0, size))
		return err
	}
	m := &fmp4Writer{out: bufio.NewWriterSize(dst, 1<<16)}
	// A stream with no stamps, a bare one, is timed from its frame rate
	// and output order, found by a first pass.
	if scanned, err := Scan(src, size); err == nil && scanned.Timescale == 0 {
		m.synthetic = syntheticTimes(scanned)
	}
	s, err := accessUnits(src, size, m.add)
	if err != nil {
		return err
	}
	if err := m.finish(s); err != nil {
		return err
	}
	return m.out.Flush()
}

// fmp4Writer writes access units as a fragmented MP4.
type fmp4Writer struct {
	out      *bufio.Writer
	started  bool
	sequence uint32
	pending  []*accessUnit
	bytes    int
	lastDTS  int64
	lastDur  int64
	haveDTS  bool
	frameDur int64 // the frame duration at 90 kHz, for units with no stamp
	timed    []sampleTime
	// synthetic are the times of the pictures of a stream with no stamps,
	// by picture index.
	synthetic []sampleTime
}

// syntheticTimes times the pictures of a stream that carries no stamps, at
// 90 kHz: each frame lasts one frame period of the stream's own rate (25
// frames per second when it codes none) and each field half of one;
// decoding times run in decoding order and presentation times in output
// order, all moved later by the same amount so that none is presented
// before it is decoded.
func syntheticTimes(s *Stream) []sampleTime {
	period := int64(3600)
	switch {
	case s.AVC != nil && s.AVC.VUI.TimingPresent && s.AVC.VUI.TimeScale != 0:
		period = 90000 * 2 * int64(s.AVC.VUI.NumUnitsInTick) / int64(s.AVC.VUI.TimeScale)
	case s.HEVC != nil && s.HEVC.VUI.TimingPresent && s.HEVC.VUI.TimeScale != 0:
		period = 90000 * int64(s.HEVC.VUI.NumUnitsInTick) / int64(s.HEVC.VUI.TimeScale)
	}
	if period <= 0 {
		period = 3600
	}
	times := make([]sampleTime, len(s.Pictures))
	var dts int64
	for i, p := range s.Pictures {
		times[i].dts = dts
		if p.Field != 0 {
			dts += period / 2
		} else {
			dts += period
		}
	}
	var pts, delay int64
	for _, f := range s.Frames {
		for k, i := range f.Pictures {
			times[i].pts = pts + int64(k)*period/2
			delay = max(delay, times[i].dts-times[i].pts)
		}
		pts += period
	}
	for i := range times {
		times[i].pts += delay
	}
	return times
}

type sampleTime struct{ dts, pts int64 }

// add takes the next access unit.
func (m *fmp4Writer) add(s *Stream, au *accessUnit) error {
	if !m.started {
		if err := m.header(s); err != nil {
			return err
		}
		m.started = true
	}
	if len(m.pending) > 0 && (au.key || m.bytes >= fragmentLimit) {
		if err := m.fragment(au); err != nil {
			return err
		}
	}
	m.pending = append(m.pending, au)
	for _, n := range au.nals {
		m.bytes += 4 + len(n)
	}
	return nil
}

// finish writes the last fragment.
func (m *fmp4Writer) finish(s *Stream) error {
	if !m.started {
		return fmt.Errorf("the stream holds no picture")
	}
	if len(m.pending) > 0 {
		return m.fragment(nil)
	}
	return nil
}

// times works out a sample's decoding and presentation times, from its
// stamp, or from the previous sample's when it has none.
func (m *fmp4Writer) times(au *accessUnit) (dts, pts int64) {
	if au.picture < len(m.synthetic) {
		st := m.synthetic[au.picture]
		return st.dts, st.pts
	}
	t := au.time
	switch {
	case t.HasDTS:
		dts, pts = t.DTS, t.PTS
	case t.HasPTS:
		dts, pts = t.PTS, t.PTS
		if m.haveDTS && dts <= m.lastDTS {
			// A stream that stamps only PTS and reorders: the decoding time
			// follows on, and the composition offset keeps the PTS.
			dts = m.lastDTS + m.duration()
		}
	default:
		dts = 0
		if m.haveDTS {
			dts = m.lastDTS + m.duration()
		}
		pts = dts
	}
	if m.haveDTS && dts > m.lastDTS {
		m.lastDur = dts - m.lastDTS
	}
	m.lastDTS, m.haveDTS = dts, true
	return dts, pts
}

// duration is the step from one sample to the next when the stream does not
// say.
func (m *fmp4Writer) duration() int64 {
	if m.lastDur > 0 {
		return m.lastDur
	}
	if m.frameDur > 0 {
		return m.frameDur
	}
	return 3600 // 25 frames per second at 90 kHz
}

// header writes ftyp and moov.
func (m *fmp4Writer) header(s *Stream) error {
	var entry []byte
	var width, height int
	switch s.Codec {
	case AVC:
		if s.AVC == nil {
			return fmt.Errorf("the H.264 stream has no sequence parameter set before its first picture")
		}
		width, height = s.AVC.Width, s.AVC.Height
		if v := s.AVC.VUI; v.TimingPresent && v.TimeScale != 0 {
			m.frameDur = 90000 * 2 * int64(v.NumUnitsInTick) / int64(v.TimeScale)
		}
		config, err := avcConfig(s)
		if err != nil {
			return err
		}
		entry = visualEntry("avc1", width, height, box("avcC", config))
	case HEVC:
		if s.HEVC == nil {
			return fmt.Errorf("the H.265 stream has no sequence parameter set before its first picture")
		}
		width, height = s.HEVC.Width, s.HEVC.Height
		if v := s.HEVC.VUI; v.TimingPresent && v.TimeScale != 0 {
			m.frameDur = 90000 * int64(v.NumUnitsInTick) / int64(v.TimeScale)
		}
		config, err := hevcConfig(s)
		if err != nil {
			return err
		}
		entry = visualEntry("hvc1", width, height, box("hvcC", config))
	}
	ftyp := box("ftyp", []byte("isom"), u32(0x200), []byte("isomiso6mp41"))
	identity := []byte{0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
		0, 0, 0x40, 0, 0, 0}
	mvhd := fullBox("mvhd", 0, 0, u32(0), u32(0), u32(90000), u32(0), u32(0x00010000), []byte{1, 0}, make([]byte, 10),
		identity, make([]byte, 24), u32(2))
	tkhd := fullBox("tkhd", 0, 3, u32(0), u32(0), u32(1), u32(0), u32(0), make([]byte, 8), []byte{0, 0, 0, 0, 0, 0, 0, 0},
		identity, u32(uint32(width)<<16), u32(uint32(height)<<16))
	mdhd := fullBox("mdhd", 0, 0, u32(0), u32(0), u32(90000), u32(0), []byte{0x55, 0xC4, 0, 0})
	hdlr := fullBox("hdlr", 0, 0, u32(0), []byte("vide"), make([]byte, 12), []byte("VideoHandler\x00"))
	vmhd := fullBox("vmhd", 0, 1, make([]byte, 8))
	dinf := box("dinf", fullBox("dref", 0, 0, u32(1), fullBox("url ", 0, 1)))
	stbl := box("stbl", fullBox("stsd", 0, 0, u32(1), entry), fullBox("stts", 0, 0, u32(0)),
		fullBox("stsc", 0, 0, u32(0)), fullBox("stsz", 0, 0, u32(0), u32(0)), fullBox("stco", 0, 0, u32(0)))
	trak := box("trak", tkhd, box("mdia", mdhd, hdlr, box("minf", vmhd, dinf, stbl)))
	mvex := box("mvex", fullBox("trex", 0, 0, u32(1), u32(1), u32(0), u32(0), u32(0)))
	moov := box("moov", mvhd, trak, mvex)
	if _, err := m.out.Write(ftyp); err != nil {
		return err
	}
	_, err := m.out.Write(moov)
	return err
}

// fragment writes the pending samples as one moof and mdat. next is the
// access unit after them, whose time gives the last one's duration.
func (m *fmp4Writer) fragment(next *accessUnit) error {
	times := make([]sampleTime, 0, len(m.pending)+1)
	if len(m.timed) > 0 {
		times = append(times, m.timed...)
		m.timed = nil
	}
	for len(times) < len(m.pending) {
		dts, pts := m.times(m.pending[len(times)])
		times = append(times, sampleTime{dts, pts})
	}
	var after int64
	if next != nil {
		dts, pts := m.times(next)
		m.timed = []sampleTime{{dts, pts}}
		after = dts
	} else {
		after = times[len(times)-1].dts + m.duration()
	}
	m.sequence++
	n := len(m.pending)
	const trunFlags = 0x1 | 0x100 | 0x200 | 0x400 | 0x800
	trun := make([]byte, 0, 12+16*n)
	trun = append(trun, u32(uint32(n))...)
	trun = append(trun, u32(0)...) // data_offset, set below
	for i, au := range m.pending {
		end := after
		if i+1 < n {
			end = times[i+1].dts
		}
		size := 0
		for _, nal := range au.nals {
			size += 4 + len(nal)
		}
		flags := uint32(0x01010000) // depends on others, not a sync sample
		if au.key {
			flags = 0x02000000
		}
		trun = append(trun, u32(uint32(max(end-times[i].dts, 0)))...)
		trun = append(trun, u32(uint32(size))...)
		trun = append(trun, u32(flags)...)
		trun = append(trun, u32(uint32(int32(times[i].pts-times[i].dts)))...)
	}
	trunBox := fullBox("trun", 1, trunFlags, trun)
	traf := box("traf", fullBox("tfhd", 0, 0x020000, u32(1)), fullBox("tfdt", 1, 0, u64(uint64(times[0].dts))), trunBox)
	moof := box("moof", fullBox("mfhd", 0, 0, u32(m.sequence)), traf)
	// data_offset counts from the start of the moof to the first sample,
	// after the mdat header.
	at := len(moof) - len(trunBox) + 12 + 4
	binary.BigEndian.PutUint32(moof[at:], uint32(len(moof)+8))
	mdatSize := 8
	for _, au := range m.pending {
		for _, nal := range au.nals {
			mdatSize += 4 + len(nal)
		}
	}
	if _, err := m.out.Write(moof); err != nil {
		return err
	}
	if _, err := m.out.Write(append(u32(uint32(mdatSize)), "mdat"...)); err != nil {
		return err
	}
	for _, au := range m.pending {
		for _, nal := range au.nals {
			if _, err := m.out.Write(u32(uint32(len(nal)))); err != nil {
				return err
			}
			if _, err := m.out.Write(nal); err != nil {
				return err
			}
		}
	}
	m.pending, m.bytes = nil, 0
	return nil
}

// avcConfig builds an AVCDecoderConfigurationRecord (14496-15 5.3.3.1) from
// the first sequence and picture parameter sets of the stream.
func avcConfig(s *Stream) ([]byte, error) {
	spss, ppss := s.paramSets[avcSPS], s.paramSets[avcPPS]
	if len(spss) == 0 || len(ppss) == 0 {
		return nil, fmt.Errorf("the H.264 stream has no sequence or picture parameter set")
	}
	sps := spss[0]
	if len(sps) < 4 {
		return nil, fmt.Errorf("a short H.264 sequence parameter set")
	}
	out := []byte{1, sps[1], sps[2], sps[3], 0xFC | 3, 0xE0 | byte(len(spss))}
	for _, p := range spss {
		out = append(out, byte(len(p)>>8), byte(len(p)))
		out = append(out, p...)
	}
	out = append(out, byte(len(ppss)))
	for _, p := range ppss {
		out = append(out, byte(len(p)>>8), byte(len(p)))
		out = append(out, p...)
	}
	if q := s.AVC; q.ProfileIDC == 100 || q.ProfileIDC == 110 || q.ProfileIDC == 122 || q.ProfileIDC == 144 {
		out = append(out, 0xFC|byte(q.ChromaFormatIDC), 0xF8|byte(q.BitDepthLuma-8), 0xF8|byte(q.BitDepthChroma-8), 0)
	}
	return out, nil
}

// hevcConfig builds an HEVCDecoderConfigurationRecord (14496-15 8.3.3.1)
// from the first parameter sets of the stream.
func hevcConfig(s *Stream) ([]byte, error) {
	vpss, spss, ppss := s.paramSets[hevcVPS], s.paramSets[hevcSPS], s.paramSets[hevcPPS]
	if len(vpss) == 0 || len(spss) == 0 || len(ppss) == 0 {
		return nil, fmt.Errorf("the H.265 stream has no video, sequence or picture parameter set")
	}
	rbsp := unescape(spss[0][2:])
	if len(rbsp) < 13 {
		return nil, fmt.Errorf("a short H.265 sequence parameter set")
	}
	q := s.HEVC
	out := []byte{1}
	out = append(out, rbsp[1:13]...) // general_profile_space to general_level_idc, as the SPS codes them
	nested := byte(0)
	if q.TemporalIDNesting {
		nested = 1
	}
	out = append(out, 0xF0, 0, 0xFC, 0xFC|byte(q.ChromaFormatIDC), 0xF8|byte(q.BitDepthLuma-8),
		0xF8|byte(q.BitDepthChroma-8), 0, 0, byte(q.MaxSubLayers&7)<<3|nested<<2|3, 3)
	for _, set := range []struct {
		t    int
		nals [][]byte
	}{{hevcVPS, vpss}, {hevcSPS, spss}, {hevcPPS, ppss}} {
		out = append(out, 0x80|byte(set.t), byte(len(set.nals)>>8), byte(len(set.nals)))
		for _, p := range set.nals {
			out = append(out, byte(len(p)>>8), byte(len(p)))
			out = append(out, p...)
		}
	}
	return out, nil
}

// visualEntry is a VisualSampleEntry (14496-12 12.1.3) with its child boxes.
func visualEntry(format string, width, height int, children ...[]byte) []byte {
	body := make([]byte, 0, 78)
	body = append(body, 0, 0, 0, 0, 0, 0, 0, 1) // reserved, data_reference_index
	body = append(body, make([]byte, 16)...)    // pre_defined, reserved
	body = append(body, byte(width>>8), byte(width), byte(height>>8), byte(height))
	body = append(body, 0, 0x48, 0, 0, 0, 0x48, 0, 0, 0, 0, 0, 0, 0, 1) // 72 dpi, reserved, frame_count
	body = append(body, make([]byte, 32)...)                            // compressorname
	body = append(body, 0, 0x18, 0xFF, 0xFF)                            // depth, pre_defined
	for _, c := range children {
		body = append(body, c...)
	}
	return box(format, body)
}

// box writes a box of the type with the parts as its body.
func box(typ string, parts ...[]byte) []byte {
	n := 8
	for _, p := range parts {
		n += len(p)
	}
	out := make([]byte, 0, n)
	out = append(out, u32(uint32(n))...)
	out = append(out, typ...)
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// fullBox writes a box with a version and flags.
func fullBox(typ string, version byte, flags uint32, parts ...[]byte) []byte {
	return box(typ, append([][]byte{{version, byte(flags >> 16), byte(flags >> 8), byte(flags)}}, parts...)...)
}

func u32(v uint32) []byte { return binary.BigEndian.AppendUint32(nil, v) }
func u64(v uint64) []byte { return binary.BigEndian.AppendUint64(nil, v) }
