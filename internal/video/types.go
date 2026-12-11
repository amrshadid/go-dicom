package video

// Codec is the video coding of a stream.
type Codec int

// The codings the video transfer syntaxes of PS3.5 8.2.5 to 8.2.11 name.
const (
	UnknownCodec Codec = iota
	// MPEG2 is ISO/IEC 13818-2 video, which includes ISO/IEC 11172-2
	// (MPEG-1) streams.
	MPEG2
	// AVC is ITU-T H.264 | ISO/IEC 14496-10.
	AVC
	// HEVC is ITU-T H.265 | ISO/IEC 23008-2.
	HEVC
)

// String names the codec.
func (c Codec) String() string {
	switch c {
	case MPEG2:
		return "MPEG-2"
	case AVC:
		return "H.264"
	case HEVC:
		return "HEVC"
	}
	return "unknown"
}

// Container is how the video bitstream is carried, which PS3.5 8.2.5 leaves
// open for MPEG-2 and 8.2.7 to 8.2.11 restrict to TS or MP4.
type Container int

// The containers of ISO/IEC 13818-1 and ISO/IEC 14496-12/14, and the bare
// elementary stream.
const (
	UnknownContainer Container = iota
	// ES is a bare elementary stream: MPEG-2 video start codes, or the
	// Annex B byte stream of H.264 and H.265.
	ES
	// PES is a sequence of PES packets with no pack layer (13818-1 2.4.3.6).
	PES
	// PS is an MPEG-2 Program Stream, or an MPEG-1 system stream (13818-1
	// 2.5, ISO/IEC 11172-1).
	PS
	// TS is an MPEG-2 Transport Stream (13818-1 2.4), of 188, 192 or 204
	// byte packets.
	TS
	// MP4 is the ISO base media file format (ISO/IEC 14496-12, 14496-14).
	MP4
)

// String names the container.
func (c Container) String() string {
	switch c {
	case ES:
		return "ES"
	case PES:
		return "PES"
	case PS:
		return "PS"
	case TS:
		return "TS"
	case MP4:
		return "MP4"
	}
	return "unknown"
}
