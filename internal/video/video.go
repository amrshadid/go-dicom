// Package video reads the video bitstreams of the transfer syntaxes of
// PS3.5 8.2.5 to 8.2.11 (MPEG-2, MPEG-4 AVC/H.264 and HEVC/H.265; their
// transfer syntaxes are PS3.5 10.7 and 10.9 to 10.14, encapsulated as
// A.4.5 to A.4.10). Their Pixel Data is one bitstream for all frames, split
// into fragments with no regard to where a frame ends, so no frame can be
// read on its own; this package finds the frames inside the stream.
//
// It demultiplexes every container PS3.5 allows (MPEG-2 Transport and
// Program Streams, PES, MP4 and bare elementary streams), parses the
// sequence and picture headers of the three codings, and counts pictures
// and frames as a decoder outputs them. Every length it reads is bounded by
// the stream's own, and no stream is held whole.
package video

import (
	"strings"

	"github.com/amrshadid/go-dicom/uid"
)

// IsSyntax reports whether syntax is a video transfer syntax of PS3.6 Table
// A-1, a fragmentable variant included. The list is uid.TransferSyntaxFacts's
// Video fact, so the library has one.
func IsSyntax(syntax string) bool {
	f, ok := uid.GetTransferSyntaxFacts(syntax)
	return ok && f.Video
}

// CodecOfSyntax is the coding a video transfer syntax names, by the
// registry keyword PS3.6 Table A-1 gives it: MPEG2* (PS3.5 8.2.5, 8.2.6),
// MPEG4* (8.2.7 to 8.2.9) or HEVC* (8.2.10, 8.2.11). It is UnknownCodec for
// any other syntax.
func CodecOfSyntax(syntax string) Codec {
	f, ok := uid.GetTransferSyntaxFacts(syntax)
	if !ok || !f.Video {
		return UnknownCodec
	}
	switch {
	case strings.HasPrefix(f.Keyword, "MPEG2"):
		return MPEG2
	case strings.HasPrefix(f.Keyword, "MPEG4"):
		return AVC
	case strings.HasPrefix(f.Keyword, "HEVC"):
		return HEVC
	}
	return UnknownCodec
}
