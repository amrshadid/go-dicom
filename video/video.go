package video

import (
	"fmt"
	"io"
	"strconv"

	ivideo "github.com/amrshadid/go-dicom/internal/video"
)

// Codec is the video coding of a stream: MPEG2, AVC or HEVC.
type Codec = ivideo.Codec

// The codings the video transfer syntaxes name (PS3.5 8.2.5 to 8.2.11).
const (
	UnknownCodec = ivideo.UnknownCodec
	// MPEG2 is ISO/IEC 13818-2 video, ISO/IEC 11172-2 (MPEG-1) included.
	MPEG2 = ivideo.MPEG2
	// AVC is ITU-T H.264 | ISO/IEC 14496-10.
	AVC = ivideo.AVC
	// HEVC is ITU-T H.265 | ISO/IEC 23008-2.
	HEVC = ivideo.HEVC
)

// Container is how a video bitstream is carried.
type Container = ivideo.Container

// The containers of ISO/IEC 13818-1 and ISO/IEC 14496-12/14, and the bare
// elementary stream.
const (
	UnknownContainer = ivideo.UnknownContainer
	// ES is a bare elementary stream: MPEG-2 video start codes, or the
	// Annex B byte stream of H.264 and H.265.
	ES = ivideo.ES
	// PES is a sequence of PES packets with no pack layer.
	PES = ivideo.PES
	// PS is an MPEG-2 Program Stream or an MPEG-1 system stream.
	PS = ivideo.PS
	// TS is an MPEG-2 Transport Stream (188, 192 or 204-byte packets).
	TS = ivideo.TS
	// MP4 is the ISO base media file format.
	MP4 = ivideo.MP4
)

// Info is what Probe finds in a video bitstream.
type Info struct {
	Codec     Codec
	Container Container
	// Profile and Level name what the stream says it conforms to:
	// "Main" and "High" for MPEG-2 (ISO/IEC 13818-2 Table 8-2, 8-4), "High"
	// and "4.1" for H.264 (Annex A), "Main 10" and "5.1" for H.265 (Annex
	// A), whose Tier is "Main" or "High". An MPEG-1 stream's Profile is
	// "MPEG-1".
	Profile, Level, Tier string
	// Width and Height are the size of the picture as output: H.264's
	// cropping rectangle, H.265's conformance window, MPEG-2's
	// horizontal_size and vertical_size. CodedWidth and CodedHeight are
	// the size as coded, whole macroblocks or coding blocks.
	Width, Height           int
	CodedWidth, CodedHeight int
	// ChromaFormat is "4:2:0", "4:2:2", "4:4:4" or "4:0:0".
	ChromaFormat string
	// BitDepth is the luma sample bit depth.
	BitDepth int
	// Interlaced is set for a stream coded as fields or as interlaced
	// frames: MPEG-2 progressive_sequence 0, H.264 frame_mbs_only_flag 0,
	// H.265 field_seq_flag 1.
	Interlaced bool
	// FrameRate is the frames per second the stream codes: MPEG-2's
	// frame_rate_code and extension, the VUI timing of H.264 (time_scale
	// / (2 num_units_in_tick)) and H.265 (time_scale / num_units_in_tick),
	// or else the container's timestamps. FrameRateNum and FrameRateDen
	// are the same as a fraction. All are 0 when nothing says.
	FrameRate                  float64
	FrameRateNum, FrameRateDen int
	// AspectRatioCode is MPEG-2's aspect_ratio_information, or the
	// aspect_ratio_idc of H.264 and H.265 when aspect_ratio_info_present_flag
	// is set; 0 when the stream does not code one.
	AspectRatioCode int
	// Frames counts the frames a decoder outputs: a frame picture, or two
	// fields of a complementary pair, count once. Pictures counts the
	// coded pictures, fields one by one.
	Frames   int
	Pictures int
	// RandomAccess lists the frames, counted from 0 in output order,
	// decoding can start at: IDR pictures of H.264, IRAP pictures of
	// H.265, I-frames of MPEG-2. IntraFrames lists every frame coded
	// without reference to another, which decodes on its own: the
	// random-access frames and, for H.264 and H.265, I-frames that are not
	// IDR or IRAP. Of an H.264 field pair, the pair of an IDR field is
	// intra; a non-IDR I field paired with a P field is not, as the P field
	// may refer to other frames.
	RandomAccess []int
	IntraFrames  []int
	// AudioStreams counts the audio streams or tracks of the container
	// (PS3.5 8.2.12), and VideoStreams its video streams, the one read
	// included.
	AudioStreams int
	VideoStreams int
	// DependentViewUnits counts the NAL units of a dependent view or layer
	// (the second view of a stereo stream, H.264 Annex H), which are kept
	// and not counted as pictures.
	DependentViewUnits int
	// Warnings are problems in the stream that did not stop the probe:
	// missing transport stream packets, headers that do not parse.
	Warnings []string
}

// Probe reads a whole video bitstream, in any container PS3.5 8.2.5 to
// 8.2.11 allow, and says what it holds. stream is the Pixel Data of a video
// instance, as dataset.Dataset.VideoStream or
// filereader.DICOMFile.VideoStream give it, or any MPEG-2, H.264 or H.265
// stream. Memory is bounded by the largest NAL unit, sample or sample
// table (ivideo.MaxUnit), never by the stream.
func Probe(stream io.ReaderAt, size int64) (*Info, error) {
	s, err := ivideo.Scan(stream, size)
	if err != nil {
		return nil, fmt.Errorf("video: %w", err)
	}
	return infoOf(s), nil
}

// infoOf describes a scanned stream.
func infoOf(s *ivideo.Stream) *Info {
	in := &Info{Codec: s.Codec, Container: s.Container, Pictures: len(s.Pictures), Frames: len(s.Frames),
		AudioStreams: s.AudioStreams, VideoStreams: s.VideoStreams, DependentViewUnits: s.DependentViewUnits,
		Warnings: s.Warnings}
	for i, f := range s.Frames {
		if f.Key {
			in.RandomAccess = append(in.RandomAccess, i)
		}
		if f.Intra {
			in.IntraFrames = append(in.IntraFrames, i)
		}
	}
	chroma := [...]string{"4:0:0", "4:2:0", "4:2:2", "4:4:4"}
	switch {
	case s.MPEG2 != nil:
		q := s.MPEG2
		in.Profile, in.Level = q.Profile(), q.Level()
		in.Width, in.Height = q.Width, q.Height
		in.CodedWidth, in.CodedHeight = q.CodedSize()
		in.ChromaFormat = chroma[q.ChromaFormat&3]
		in.BitDepth = 8
		in.Interlaced = !q.Progressive
		in.FrameRateNum, in.FrameRateDen = q.FrameRate()
		in.AspectRatioCode = q.AspectRatio
	case s.AVC != nil:
		q := s.AVC
		in.Profile = ivideo.AVCProfileName(q.ProfileIDC, q.ConstraintFlags)
		in.Level = ivideo.AVCLevelName(q.ProfileIDC, q.ConstraintFlags, q.LevelIDC)
		in.Width, in.Height = q.Width, q.Height
		in.CodedWidth, in.CodedHeight = q.CodedWidth, q.CodedHeight
		in.ChromaFormat = chroma[q.ChromaFormatIDC&3]
		in.BitDepth = q.BitDepthLuma
		in.Interlaced = !q.FrameMbsOnly
		if v := q.VUI; v.TimingPresent && v.NumUnitsInTick != 0 && v.TimeScale != 0 {
			in.FrameRateNum, in.FrameRateDen = int(v.TimeScale), 2*int(v.NumUnitsInTick)
		}
		if q.VUI.AspectRatioPresent {
			in.AspectRatioCode = q.VUI.AspectRatioIDC
		}
	case s.HEVC != nil:
		q := s.HEVC
		in.Profile = ivideo.HEVCProfileName(q.PTL)
		in.Level = ivideo.HEVCLevelName(q.PTL.LevelIDC)
		in.Tier = "Main"
		if q.PTL.Tier {
			in.Tier = "High"
		}
		in.Width, in.Height = q.Width, q.Height
		in.CodedWidth, in.CodedHeight = q.PicWidth, q.PicHeight
		in.ChromaFormat = chroma[q.ChromaFormatIDC&3]
		in.BitDepth = q.BitDepthLuma
		in.Interlaced = q.VUI.FieldSeq
		if v := q.VUI; v.TimingPresent && v.NumUnitsInTick != 0 && v.TimeScale != 0 {
			in.FrameRateNum, in.FrameRateDen = int(v.TimeScale), int(v.NumUnitsInTick)
			if v.FieldSeq {
				in.FrameRateDen *= 2
			}
		}
		if q.VUI.AspectRatioPresent {
			in.AspectRatioCode = q.VUI.AspectRatioIDC
		}
	}
	if in.FrameRateDen == 0 {
		in.FrameRateNum, in.FrameRateDen = rateFromStamps(s)
	}
	if in.FrameRateDen != 0 {
		g := gcd(in.FrameRateNum, in.FrameRateDen)
		in.FrameRateNum, in.FrameRateDen = in.FrameRateNum/g, in.FrameRateDen/g
		in.FrameRate = float64(in.FrameRateNum) / float64(in.FrameRateDen)
	}
	return in
}

// rateFromStamps is the frame rate the container's decoding times give: the
// timescale over the most common distance between frames.
func rateFromStamps(s *ivideo.Stream) (int, int) {
	if s.Timescale == 0 {
		return 0, 0
	}
	counts := map[int64]int{}
	var last int64
	have := false
	for _, f := range s.Frames {
		p := s.Pictures[f.Pictures[0]]
		t := p.Time
		if !t.HasDTS && !t.HasPTS {
			continue
		}
		d := t.DecodeTime()
		if have && d > last {
			counts[d-last]++
		}
		last, have = d, true
	}
	best, n := int64(0), 0
	for d, c := range counts {
		if c > n || (c == n && d < best) {
			best, n = d, c
		}
	}
	if best == 0 {
		return 0, 0
	}
	return int(s.Timescale), int(best)
}

func gcd(a, b int) int {
	for b != 0 {
		a, b = b, a%b
	}
	if a == 0 {
		return 1
	}
	return a
}

// CodecOfSyntax is the coding a video transfer syntax names: MPEG2 for
// PS3.5 8.2.5 and 8.2.6, AVC for 8.2.7 to 8.2.9, HEVC for 8.2.10 and
// 8.2.11, UnknownCodec for a syntax that is not video.
func CodecOfSyntax(syntax string) Codec { return ivideo.CodecOfSyntax(syntax) }

// MediaType is the media type PS3.18 Table 8.7.3-5 gives the bulk data of a
// video in the transfer syntax: video/mpeg for MPEG-2, video/mp4 for MPEG-4
// AVC/H.264 and video/H265 for HEVC/H.265. It is "" for a syntax that is not
// video.
func MediaType(syntax string) string {
	switch ivideo.CodecOfSyntax(syntax) {
	case MPEG2:
		return "video/mpeg"
	case AVC:
		return "video/mp4"
	case HEVC:
		return "video/H265"
	}
	return ""
}

// String describes the stream on one line: "H.264 High 4.1, 1920x1080, 25
// fps, 250 frames (TS)".
func (in *Info) String() string {
	s := in.Codec.String()
	if in.Profile != "" {
		s += " " + in.Profile
	}
	if in.Level != "" {
		s += " " + in.Level
	}
	s += fmt.Sprintf(", %dx%d", in.Width, in.Height)
	if in.Interlaced {
		s += " interlaced"
	}
	if in.FrameRate > 0 {
		s += ", " + strconv.FormatFloat(in.FrameRate, 'f', -1, 64) + " fps"
	}
	s += fmt.Sprintf(", %d frames (%s)", in.Frames, in.Container)
	return s
}

// ErrNoRemux is what RemuxMP4 reports for MPEG-2 video, which goes into an
// MP4 file only by being decoded and coded again: PS3.18 Table 8.7.3-5
// gives MPEG-2 the media type video/mpeg.
var ErrNoRemux = ivideo.ErrNoRemux

// ErrInterFrame is what decoding reports for a frame of an H.264 or H.265
// video that is predicted from a frame the stream does not hold, such as
// a stream that begins after its intra frame: it cannot be decoded
// exactly, and is told by this error rather than decoded wrongly. Every
// other frame, intra or inter, is decoded. The stream itself is still
// read, stored, remuxed and served whole.
var ErrInterFrame = ivideo.ErrInterFrame

// InterFrameError is the ErrInterFrame of one frame: its index, its
// coding, and the nearest frames on either side that decode, for a viewer
// to offer instead.
type InterFrameError = ivideo.InterFrameError

// RemuxMP4 writes an H.264 or H.265 stream held in an MPEG-2 transport,
// program or PES stream, or bare, as a fragmented MP4 file (ISO/IEC
// 14496-12 8.8, 14496-15), which is what PS3.18 Table 8.7.3-5 names
// video/mp4. Nothing is decoded: every access unit is one sample with its
// NAL units byte for byte, the decoder configuration is built from the
// stream's parameter sets, and the times are the stream's PES stamps (a
// bare stream, which has none, is timed from its frame rate and picture
// order). The
// output is written as it is made, a fragment from one random-access
// picture to the next, so the stream is never held whole. A stream that is
// MP4 already is copied as it is.
func RemuxMP4(dst io.Writer, src io.ReaderAt, size int64) error {
	if err := ivideo.RemuxMP4(dst, src, size); err != nil {
		return fmt.Errorf("video: %w", err)
	}
	return nil
}

// WriteElementaryStream writes the video of a stream as a bare elementary
// stream: for MPEG-2 the video start codes as the stream carries them, and
// for H.264 and H.265 the Annex B byte stream, which is what video/H265
// carries (PS3.18 Table 8.7.3-5; RFC 7798 registers the name). From an MP4
// file, the decoder configuration's parameter sets come first and each
// sample's NAL units follow behind start codes. Nothing is decoded or
// changed.
func WriteElementaryStream(dst io.Writer, src io.ReaderAt, size int64) error {
	if err := ivideo.WriteElementaryStream(dst, src, size); err != nil {
		return fmt.Errorf("video: %w", err)
	}
	return nil
}
