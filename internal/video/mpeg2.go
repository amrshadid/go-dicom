package video

import (
	"fmt"
	"strconv"
)

// The start codes of ISO/IEC 13818-2 Table 6-1 this package acts on, the
// byte after the 0x000001 prefix; the extension_start_code_identifier
// values of Table 6-2; picture_coding_type (Table 6-12); picture_structure
// (Table 6-14); and chroma_format 4:2:0 (Table 6-5).
const (
	MPEG2StartPicture              = 0x00
	MPEG2StartSliceFirst           = 0x01
	MPEG2StartSliceLast            = 0xAF
	MPEG2StartUserData             = 0xB2
	MPEG2StartSequence             = 0xB3
	MPEG2StartExtension            = 0xB5
	MPEG2StartSequenceEnd          = 0xB7
	MPEG2StartGOP                  = 0xB8
	MPEG2StartSystemFirst          = 0xB9 // 0xB9 to 0xFF are system start codes (13818-1)
	MPEG2ExtSequence               = 1
	MPEG2ExtDisplay                = 2
	MPEG2ExtQuantMatrix            = 3
	MPEG2ExtCopyright              = 4
	MPEG2ExtSequenceScalable       = 5
	MPEG2ExtPictureDisplay         = 7
	MPEG2ExtPictureCoding          = 8
	MPEG2ExtPictureSpatialScalable = 9
	MPEG2ExtPictureTemporal        = 10
	MPEG2TypeI                     = 1
	MPEG2TypeP                     = 2
	MPEG2TypeB                     = 3
	MPEG2TypeD                     = 4 // ISO/IEC 11172-2 D-picture
	MPEG2TopField                  = 1
	MPEG2BottomField               = 2
	MPEG2FramePicture              = 3
	MPEG2Chroma420                 = 1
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
	ColorDescribed       bool // the display extension's color description flag
	DisplayWidth         int
	DisplayHeight        int
	hasDisplayExtension  bool
	hasSequenceExtension bool
}

// ParseMPEG2Sequence reads sequence_header() from its payload, the bytes
// after the start code.
func ParseMPEG2Sequence(payload []byte) (*MPEG2Sequence, error) {
	b := newBits(payload)
	s := &MPEG2Sequence{MPEG1: true, Progressive: true, ChromaFormat: MPEG2Chroma420, VideoFormat: 5,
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

// Extend reads an extension that belongs to the sequence: sequence_extension
// or sequence_display_extension (6.2.2.3, 6.2.2.4). Any other is ignored.
func (s *MPEG2Sequence) Extend(payload []byte) error {
	b := newBits(payload)
	switch b.u(4) {
	case MPEG2ExtSequence:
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
	case MPEG2ExtDisplay:
		s.hasDisplayExtension = true
		s.VideoFormat = int(b.u(3))
		if s.ColorDescribed = b.flag(); s.ColorDescribed {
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

// MPEG2Picture is a picture header with its picture coding extension (6.2.3,
// 6.2.3.1). A picture of an ISO/IEC 11172-2 stream has no extension; its
// values are then those 13818-2 gives such a picture (frame structure,
// progressive, frame prediction and DCT).
type MPEG2Picture struct {
	TemporalReference  int
	CodingType         int
	FullPelForward     bool
	ForwardFCode       int
	FullPelBackward    bool
	BackwardFCode      int
	FCode              [2][2]int
	IntraDCPrecision   int
	Structure          int
	TopFieldFirst      bool
	FramePredFrameDCT  bool
	ConcealmentVectors bool
	QScaleType         bool
	IntraVLCFormat     bool
	AlternateScan      bool
	RepeatFirstField   bool
	ProgressiveFrame   bool
	HasCodingExtension bool
}

// ParseMPEG2Picture reads picture_header() from its payload, the bytes after
// the start code.
func ParseMPEG2Picture(payload []byte) (*MPEG2Picture, error) {
	b := newBits(payload)
	p := &MPEG2Picture{Structure: MPEG2FramePicture, ProgressiveFrame: true, FramePredFrameDCT: true}
	p.TemporalReference = int(b.u(10))
	p.CodingType = int(b.u(3))
	b.skip(16) // vbv_delay
	if p.CodingType == MPEG2TypeP || p.CodingType == MPEG2TypeB {
		p.FullPelForward = b.flag()
		p.ForwardFCode = int(b.u(3))
	}
	if p.CodingType == MPEG2TypeB {
		p.FullPelBackward = b.flag()
		p.BackwardFCode = int(b.u(3))
	}
	if b.err != nil {
		return nil, fmt.Errorf("MPEG-2 picture header: %w", b.err)
	}
	if p.CodingType < MPEG2TypeI || p.CodingType > MPEG2TypeD {
		return nil, fmt.Errorf("MPEG-2 picture header: picture_coding_type %d is reserved", p.CodingType)
	}
	return p, nil
}

// Extend reads picture_coding_extension() into the picture; any other
// extension is ignored.
func (p *MPEG2Picture) Extend(payload []byte) error {
	b := newBits(payload)
	if b.u(4) != MPEG2ExtPictureCoding {
		return nil
	}
	p.HasCodingExtension = true
	for s := 0; s < 2; s++ {
		for t := 0; t < 2; t++ {
			p.FCode[s][t] = int(b.u(4))
		}
	}
	p.IntraDCPrecision = int(b.u(2))
	p.Structure = int(b.u(2))
	p.TopFieldFirst = b.flag()
	p.FramePredFrameDCT = b.flag()
	p.ConcealmentVectors = b.flag()
	p.QScaleType = b.flag()
	p.IntraVLCFormat = b.flag()
	p.AlternateScan = b.flag()
	p.RepeatFirstField = b.flag()
	b.skip(1) // chroma_420_type
	p.ProgressiveFrame = b.flag()
	if b.err != nil {
		return fmt.Errorf("MPEG-2 picture coding extension: %w", b.err)
	}
	if p.Structure == 0 {
		return fmt.Errorf("MPEG-2 picture coding extension: picture_structure 0 is reserved")
	}
	return nil
}

// MPEG2QuantMatrix is quant_matrix_extension() (6.2.3.2): the matrices it
// loads, each in the zig-zag order coded, and which it loads.
type MPEG2QuantMatrix struct {
	Intra, NonIntra, ChromaIntra, ChromaNonIntra                 [64]uint8
	LoadIntra, LoadNonIntra, LoadChromaIntra, LoadChromaNonIntra bool
}

// ParseMPEG2QuantMatrix reads quant_matrix_extension() from the payload of
// an extension start code whose identifier is MPEG2ExtQuantMatrix.
func ParseMPEG2QuantMatrix(payload []byte) (*MPEG2QuantMatrix, error) {
	b := newBits(payload)
	if b.u(4) != MPEG2ExtQuantMatrix {
		return nil, fmt.Errorf("MPEG-2 quant matrix extension: not a quant_matrix_extension")
	}
	q := &MPEG2QuantMatrix{}
	for _, m := range []struct {
		load *bool
		to   *[64]uint8
	}{{&q.LoadIntra, &q.Intra}, {&q.LoadNonIntra, &q.NonIntra}, {&q.LoadChromaIntra, &q.ChromaIntra},
		{&q.LoadChromaNonIntra, &q.ChromaNonIntra}} {
		if *m.load = b.flag(); *m.load {
			for i := range m.to {
				m.to[i] = uint8(b.u(8))
			}
		}
	}
	if b.err != nil {
		return nil, fmt.Errorf("MPEG-2 quant matrix extension: %w", b.err)
	}
	return q, nil
}
