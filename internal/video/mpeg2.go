package video

import (
	"fmt"
	"strconv"
)

// The start codes of ISO/IEC 13818-2 Table 6-1 this package acts on, the
// byte after the 0x000001 prefix.
const (
	m2Picture       = 0x00
	m2SliceFirst    = 0x01
	m2SliceLast     = 0xAF
	m2UserData      = 0xB2
	m2SequenceHead  = 0xB3
	m2Extension     = 0xB5
	m2SequenceEnd   = 0xB7
	m2GOP           = 0xB8
	m2SystemFirst   = 0xB9 // 0xB9 to 0xFF are system start codes (13818-1)
	m2ExtSequence   = 1
	m2ExtDisplay    = 2
	m2ExtQuant      = 3
	m2ExtPicCoding  = 8
	m2PictureI      = 1
	m2PictureP      = 2
	m2PictureB      = 3
	m2PictureD      = 4 // MPEG-1 D-picture
	m2StructTop     = 1
	m2StructBottom  = 2
	m2StructFrame   = 3
	m2ChromaFormat  = 1 // 4:2:0, chroma_format of Table 6-5
	m2DefaultMatrix = 0
)

// MPEG2Sequence is a sequence header with its sequence extension and
// sequence display extension (ISO/IEC 13818-2 6.2.2.1 to 6.2.2.4). An
// ISO/IEC 11172-2 (MPEG-1) stream has no extension, and MPEG1 is set.
type MPEG2Sequence struct {
	MPEG1                bool
	Width, Height        int // horizontal_size and vertical_size, the extension bits included
	AspectRatio          int // aspect_ratio_information
	FrameRateCode        int
	FrameRateExtN        int
	FrameRateExtD        int
	BitRate              int // in units of 400 bit/s
	VBVBufferSize        int
	ConstrainedParams    bool
	IntraMatrix          [64]uint8 // in the zig-zag order coded; nil-loaded means the default
	NonIntraMatrix       [64]uint8
	LoadIntra            bool
	LoadNonIntra         bool
	ProfileLevel         int // profile_and_level_indication
	Progressive          bool
	ChromaFormat         int // 1 4:2:0, 2 4:2:2, 3 4:4:4
	LowDelay             bool
	VideoFormat          int // from the display extension, 5 (unspecified) when absent
	ColorPrimaries       int
	Transfer             int
	Matrix               int
	DisplayWidth         int
	DisplayHeight        int
	hasDisplayExtension  bool
	hasSequenceExtension bool
}

// parseMPEG2Sequence reads sequence_header() from its payload, the bytes
// after the start code.
func parseMPEG2Sequence(payload []byte) (*MPEG2Sequence, error) {
	b := newBits(payload)
	s := &MPEG2Sequence{MPEG1: true, Progressive: true, ChromaFormat: m2ChromaFormat, VideoFormat: 5,
		ColorPrimaries: 1, Transfer: 1, Matrix: 1}
	s.Width = int(b.u(12))
	s.Height = int(b.u(12))
	s.AspectRatio = int(b.u(4))
	s.FrameRateCode = int(b.u(4))
	s.BitRate = int(b.u(18))
	b.skip(1)
	s.VBVBufferSize = int(b.u(10))
	s.ConstrainedParams = b.flag()
	if s.LoadIntra = b.flag(); s.LoadIntra {
		for i := range s.IntraMatrix {
			s.IntraMatrix[i] = uint8(b.u(8))
		}
	}
	if s.LoadNonIntra = b.flag(); s.LoadNonIntra {
		for i := range s.NonIntraMatrix {
			s.NonIntraMatrix[i] = uint8(b.u(8))
		}
	}
	if b.err != nil {
		return nil, fmt.Errorf("MPEG-2 sequence header: %w", b.err)
	}
	if s.Width == 0 || s.Height == 0 {
		return nil, fmt.Errorf("MPEG-2 sequence header: a picture of %dx%d", s.Width, s.Height)
	}
	if s.FrameRateCode == 0 || s.FrameRateCode > 8 {
		return nil, fmt.Errorf("MPEG-2 sequence header: frame_rate_code %d is reserved", s.FrameRateCode)
	}
	return s, nil
}

// extend reads an extension that belongs to the sequence: sequence_extension
// or sequence_display_extension (6.2.2.3, 6.2.2.4). Any other is ignored.
func (s *MPEG2Sequence) extend(payload []byte) error {
	b := newBits(payload)
	switch b.u(4) {
	case m2ExtSequence:
		s.MPEG1 = false
		s.hasSequenceExtension = true
		s.ProfileLevel = int(b.u(8))
		s.Progressive = b.flag()
		s.ChromaFormat = int(b.u(2))
		s.Width = s.Width&0xFFF | int(b.u(2))<<12
		s.Height = s.Height&0xFFF | int(b.u(2))<<12
		s.BitRate = s.BitRate&0x3FFFF | int(b.u(12))<<18
		b.skip(1)
		s.VBVBufferSize = s.VBVBufferSize&0x3FF | int(b.u(8))<<10
		s.LowDelay = b.flag()
		s.FrameRateExtN = int(b.u(2))
		s.FrameRateExtD = int(b.u(5))
		if b.err == nil && s.ChromaFormat == 0 {
			return fmt.Errorf("MPEG-2 sequence extension: chroma_format 0 is reserved")
		}
	case m2ExtDisplay:
		s.hasDisplayExtension = true
		s.VideoFormat = int(b.u(3))
		if b.flag() {
			s.ColorPrimaries = int(b.u(8))
			s.Transfer = int(b.u(8))
			s.Matrix = int(b.u(8))
		}
		s.DisplayWidth = int(b.u(14))
		b.skip(1)
		s.DisplayHeight = int(b.u(14))
	}
	if b.err != nil {
		return fmt.Errorf("MPEG-2 sequence extension: %w", b.err)
	}
	return nil
}

// mpeg2FrameRates are the frame rates of frame_rate_code 1 to 8 (Table
// 6-4), as numerator and denominator.
var mpeg2FrameRates = [9][2]int{{}, {24000, 1001}, {24, 1}, {25, 1}, {30000, 1001}, {30, 1}, {50, 1},
	{60000, 1001}, {60, 1}}

// FrameRate is frame_rate_value of 6.3.3: the code's rate times
// (frame_rate_extension_n + 1) / (frame_rate_extension_d + 1).
func (s *MPEG2Sequence) FrameRate() (num, den int) {
	r := mpeg2FrameRates[s.FrameRateCode]
	return r[0] * (s.FrameRateExtN + 1), r[1] * (s.FrameRateExtD + 1)
}

// CodedSize is the size of the decoded picture, a whole number of
// macroblocks: 16 samples across and 16 down, or 32 down for a sequence
// that is not progressive (6.3.3).
func (s *MPEG2Sequence) CodedSize() (int, int) {
	h := 16
	if !s.Progressive {
		h = 32
	}
	return (s.Width + 15) / 16 * 16, (s.Height + h - 1) / h * h
}

// Profile names the profile of profile_and_level_indication (Table 8-2,
// 8-3), and the escaped combinations of the 4:2:2 and Multi-view profiles
// (Table 8-1).
func (s *MPEG2Sequence) Profile() string {
	if s.MPEG1 {
		return "MPEG-1"
	}
	if s.ProfileLevel&0x80 != 0 {
		switch s.ProfileLevel {
		case 0x82, 0x85:
			return "4:2:2"
		case 0x8A, 0x8B, 0x8D, 0x8E:
			return "Multi-view"
		}
		return "escape " + strconv.Itoa(s.ProfileLevel)
	}
	switch s.ProfileLevel >> 4 & 7 {
	case 1:
		return "High"
	case 2:
		return "Spatially Scalable"
	case 3:
		return "SNR Scalable"
	case 4:
		return "Main"
	case 5:
		return "Simple"
	}
	return "reserved " + strconv.Itoa(s.ProfileLevel>>4&7)
}

// Level names the level of profile_and_level_indication (Table 8-4).
func (s *MPEG2Sequence) Level() string {
	if s.MPEG1 {
		return ""
	}
	if s.ProfileLevel&0x80 != 0 {
		switch s.ProfileLevel {
		case 0x82, 0x8A:
			return "High"
		case 0x85, 0x8E:
			return "Main"
		case 0x8B:
			return "High-1440"
		case 0x8D:
			return "Main"
		}
		return ""
	}
	switch s.ProfileLevel & 0xF {
	case 4:
		return "High"
	case 6:
		return "High-1440"
	case 8:
		return "Main"
	case 10:
		return "Low"
	}
	return "reserved " + strconv.Itoa(s.ProfileLevel&0xF)
}

// mpeg2Picture is a picture header with its picture coding extension (6.2.3,
// 6.2.3.1).
type mpeg2Picture struct {
	temporalRef   int
	codingType    int
	fullPelFwd    bool
	fwdFCode      int
	fullPelBwd    bool
	bwdFCode      int
	fCode         [2][2]int
	dcPrecision   int
	structure     int
	topFirst      bool
	framePredDCT  bool
	concealment   bool
	qScaleType    bool
	intraVLC      bool
	alternateScan bool
	repeatFirst   bool
	progressive   bool
	hasCoding     bool
}

// parseMPEG2Picture reads picture_header().
func parseMPEG2Picture(payload []byte) (*mpeg2Picture, error) {
	b := newBits(payload)
	p := &mpeg2Picture{structure: m2StructFrame, progressive: true, framePredDCT: true}
	p.temporalRef = int(b.u(10))
	p.codingType = int(b.u(3))
	b.skip(16) // vbv_delay
	if p.codingType == m2PictureP || p.codingType == m2PictureB {
		p.fullPelFwd = b.flag()
		p.fwdFCode = int(b.u(3))
	}
	if p.codingType == m2PictureB {
		p.fullPelBwd = b.flag()
		p.bwdFCode = int(b.u(3))
	}
	if b.err != nil {
		return nil, fmt.Errorf("MPEG-2 picture header: %w", b.err)
	}
	if p.codingType < m2PictureI || p.codingType > m2PictureD {
		return nil, fmt.Errorf("MPEG-2 picture header: picture_coding_type %d is reserved", p.codingType)
	}
	return p, nil
}

// extend reads picture_coding_extension() into the picture; any other
// extension is ignored.
func (p *mpeg2Picture) extend(payload []byte) error {
	b := newBits(payload)
	if b.u(4) != m2ExtPicCoding {
		return nil
	}
	p.hasCoding = true
	for s := 0; s < 2; s++ {
		for t := 0; t < 2; t++ {
			p.fCode[s][t] = int(b.u(4))
		}
	}
	p.dcPrecision = int(b.u(2))
	p.structure = int(b.u(2))
	p.topFirst = b.flag()
	p.framePredDCT = b.flag()
	p.concealment = b.flag()
	p.qScaleType = b.flag()
	p.intraVLC = b.flag()
	p.alternateScan = b.flag()
	p.repeatFirst = b.flag()
	b.skip(1) // chroma_420_type
	p.progressive = b.flag()
	if b.err != nil {
		return fmt.Errorf("MPEG-2 picture coding extension: %w", b.err)
	}
	if p.structure == 0 {
		return fmt.Errorf("MPEG-2 picture coding extension: picture_structure 0 is reserved")
	}
	return nil
}
