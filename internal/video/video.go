// Package video knows which transfer syntaxes hold a video stream: MPEG-2,
// MPEG-4 AVC/H.264 and HEVC/H.265 (PS3.5 8.2.5 to 8.2.8, 10.12 to 10.16).
// Their Pixel Data is one bitstream for all frames, split into fragments
// with no regard to where a frame ends, so no frame can be read on its own.
package video

// syntaxes are the video transfer syntaxes of PS3.6 Table A-1, each with
// its fragmentable variant where the standard defines one.
var syntaxes = map[string]bool{
	"1.2.840.10008.1.2.4.100": true, "1.2.840.10008.1.2.4.100.1": true, // MPEG2 Main Profile / Main Level
	"1.2.840.10008.1.2.4.101": true, "1.2.840.10008.1.2.4.101.1": true, // MPEG2 Main Profile / High Level
	"1.2.840.10008.1.2.4.102": true, "1.2.840.10008.1.2.4.102.1": true, // MPEG-4 AVC/H.264 High Profile / Level 4.1
	"1.2.840.10008.1.2.4.103": true, "1.2.840.10008.1.2.4.103.1": true, // MPEG-4 AVC/H.264 BD-compatible
	"1.2.840.10008.1.2.4.104": true, "1.2.840.10008.1.2.4.104.1": true, // MPEG-4 AVC/H.264 High Profile For 2D Video
	"1.2.840.10008.1.2.4.105": true, "1.2.840.10008.1.2.4.105.1": true, // MPEG-4 AVC/H.264 High Profile For 3D Video
	"1.2.840.10008.1.2.4.106": true, "1.2.840.10008.1.2.4.106.1": true, // MPEG-4 AVC/H.264 Stereo High Profile
	"1.2.840.10008.1.2.4.107": true, // HEVC/H.265 Main Profile / Level 5.1
	"1.2.840.10008.1.2.4.108": true, // HEVC/H.265 Main 10 Profile / Level 5.1
}

// IsSyntax reports whether uid is a video transfer syntax.
func IsSyntax(uid string) bool { return syntaxes[uid] }
