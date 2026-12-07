// Package video knows which transfer syntaxes hold a video stream: MPEG-2,
// MPEG-4 AVC/H.264 and HEVC/H.265 (PS3.5 8.2.5 to 8.2.8, 10.12 to 10.16).
// Their Pixel Data is one bitstream for all frames, split into fragments
// with no regard to where a frame ends, so no frame can be read on its own.
package video

import "github.com/amrshadid/go-dicom/uid"

// IsSyntax reports whether syntax is a video transfer syntax of PS3.6 Table
// A-1, a fragmentable variant included. The list is uid.TransferSyntaxFacts's
// Video fact, so the library has one.
func IsSyntax(syntax string) bool {
	f, ok := uid.GetTransferSyntaxFacts(syntax)
	return ok && f.Video
}
