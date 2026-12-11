package dicomweb

import (
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strings"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	ivideo "github.com/amrshadid/go-dicom/internal/video"
	"github.com/amrshadid/go-dicom/uid"
	"github.com/amrshadid/go-dicom/video"
)

// A video (MPEG-2, MPEG-4 AVC/H.264, HEVC/H.265; PS3.5 8.2.5 to 8.2.11) is
// served whole: its Pixel Data is one stream for all frames, "encoded as a
// single video representation" (PS3.18 Table 8.7.3-5), so its frames, its
// Pixel Data bulk data and its rendered form are that stream, in the media
// type PS3.18 gives its syntax: video/mpeg for MPEG-2, video/mp4 for H.264
// and video/H265 for HEVC (Table 8.7.3-5, Table 8.7.4-1). H.264 held in a
// transport stream, or bare, is remuxed into a fragmented MP4 for
// video/mp4 (video.RemuxMP4); HEVC is sent as its Annex B elementary stream
// for video/H265 (video.WriteElementaryStream), the form RFC 7798 names.
// Nothing is decoded, and the stream is read where it lies in the file.

// videoStream is a video instance opened for its stream.
type videoStream struct {
	syntax     string
	attributes *dataset.Dataset
	src        io.ReaderAt
	size       int64
}

// openVideo opens the instance in file for its stream, and reports false,
// with the file back at its start, when it is not a video.
func openVideo(file io.ReadSeeker) (*videoStream, bool, error) {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, false, err
	}
	parsed, err := filereader.ReadDICOMFileWithOptions(filebase.NewFileReader(file),
		filereader.ReadOptions{SkipBulkData: true, BulkDataThreshold: metadataThreshold})
	if err != nil {
		return nil, false, err
	}
	attributes := parsed.GetDataset()
	syntax := attributes.TransferSyntaxUID()
	if !ivideo.IsSyntax(syntax) {
		_, err := file.Seek(0, io.SeekStart)
		return nil, false, err
	}
	src, size, err := parsed.VideoStream(parsed.ValueSource(readerAtOf(file)))
	if err != nil {
		return nil, true, err
	}
	return &videoStream{syntax: syntax, attributes: attributes, src: src, size: size}, true, nil
}

// videoForm is how a video is answered: its media type, and whether in a
// multipart/related body or bare.
type videoForm struct {
	media     string
	multipart bool
}

// sameVideoSyntax reports whether a transfer-syntax parameter names the
// syntax a video is stored in: it, or the fragmentable or non-fragmentable
// variant of it, which differ only in how the stream is cut into fragments,
// not in the stream sent.
func sameVideoSyntax(param, stored string) bool {
	if param == "" || param == "*" || param == stored {
		return true
	}
	a, okA := uid.GetTransferSyntaxFacts(param)
	b, okB := uid.GetTransferSyntaxFacts(stored)
	return okA && okB && a.Video && b.Video &&
		strings.TrimSuffix(a.Keyword, "F") == strings.TrimSuffix(b.Keyword, "F")
}

// chooseVideo picks the first form the request lists that a video stored
// in syntax is served in: its media type (video.MediaType), bare when bare
// is allowed, or as the type of a multipart/related body when multi is.
// byDefault answers a request that says nothing or accepts anything with
// the stream too, in a multipart body when multi is allowed.
func chooseVideo(r *http.Request, stored string, bare, multi, byDefault bool) (videoForm, bool) {
	media := video.MediaType(stored)
	if media == "" {
		return videoForm{}, false
	}
	if strings.TrimSpace(acceptText(r)) == "" {
		return videoForm{media: media, multipart: multi}, byDefault
	}
	for _, entry := range acceptList(r) {
		syntax := entry.params["transfer-syntax"]
		switch {
		case entry.media == "multipart/related" && strings.EqualFold(entry.params["type"], media):
			if multi && sameVideoSyntax(syntax, stored) {
				return videoForm{media: media, multipart: true}, true
			}
		case strings.EqualFold(entry.media, media):
			if bare && sameVideoSyntax(syntax, stored) {
				return videoForm{media: media}, true
			}
		case byDefault && (entry.media == "*/*" || entry.media == "multipart/*" ||
			(entry.media == "multipart/related" && (entry.params["type"] == "" || entry.params["type"] == "*/*"))):
			return videoForm{media: media, multipart: multi}, true
		}
	}
	return videoForm{}, false
}

// acceptsVideo reports whether a request lists a video media type, bare or
// as the type of a multipart body.
func acceptsVideo(r *http.Request) bool {
	for _, entry := range acceptList(r) {
		if strings.HasPrefix(entry.media, "video/") ||
			(entry.media == "multipart/related" && strings.HasPrefix(strings.ToLower(entry.params["type"]), "video/")) {
			return true
		}
	}
	return false
}

// writeVideo writes the stream in the media type given: MP4 for video/mp4
// (remuxed unless it is MP4 already), the Annex B stream for video/H265,
// and the stream as stored for video/mpeg.
func writeVideo(w io.Writer, v *videoStream, media string) error {
	switch media {
	case "video/mp4":
		return video.RemuxMP4(w, v.src, v.size)
	case "video/H265":
		return video.WriteElementaryStream(w, v.src, v.size)
	}
	_, err := io.Copy(w, io.NewSectionReader(v.src, 0, v.size))
	return err
}

// startOnWrite begins the response at the first byte written, so a stream
// that fails before any is made can still be answered with a status.
type startOnWrite struct {
	start func() (io.Writer, error)
	out   io.Writer
}

func (s *startOnWrite) Write(p []byte) (int, error) {
	if s.out == nil {
		out, err := s.start()
		if err != nil {
			return 0, err
		}
		s.out = out
	}
	return s.out.Write(p)
}

// sendVideo answers with the whole stream of v in form; location is the
// Content-Location of the part, when it has one.
func (s *Server) sendVideo(w http.ResponseWriter, r *http.Request, v *videoStream, form videoForm, location string) {
	typed := form.media + "; transfer-syntax=" + v.syntax
	var body *multipart.Writer
	out := &startOnWrite{start: func() (io.Writer, error) {
		if !form.multipart {
			w.Header().Set("Content-Type", typed)
			w.WriteHeader(http.StatusOK)
			return w, nil
		}
		body = multipart.NewWriter(w)
		w.Header().Set("Content-Type", `multipart/related; type="`+form.media+`"; boundary=`+body.Boundary())
		w.WriteHeader(http.StatusOK)
		header := textproto.MIMEHeader{}
		header.Set("Content-Type", typed)
		if location != "" {
			header.Set("Content-Location", location)
		}
		return body.CreatePart(header)
	}}
	err := writeVideo(out, v, form.media)
	if err == nil && out.out == nil {
		_, err = out.start() // a stream of no bytes is still an answer
	}
	switch {
	case err != nil && out.out == nil:
		s.fail(w, r, videoRefusal(err, v, form.media))
		return
	case err != nil:
		// The status has gone; cutting the connection says the body is
		// not whole.
		panic(http.ErrAbortHandler)
	}
	if body != nil {
		if err := body.Close(); err != nil {
			panic(http.ErrAbortHandler)
		}
	}
}

// videoRefusal is the answer for a stream that cannot be given in media:
// 406 for one that cannot be put in that form (MPEG-2 stored under an H.264
// syntax), the error itself otherwise.
func videoRefusal(err error, v *videoStream, media string) error {
	if errors.Is(err, video.ErrNoRemux) {
		refused := refuse(http.StatusNotAcceptable, "the video in transfer syntax %s cannot be given as %s: %v", v.syntax, media, err)
		refused.cause = err
		return refused
	}
	return err
}

// videoLocation is the bulk data URI of the stream of a video instance.
func videoLocation(r *http.Request, attributes *dataset.Dataset) string {
	base := retrieveURL(serviceRoot(r), attributes, levelInstance)
	if base == "" {
		return ""
	}
	return base + "/bulkdata/7FE00010"
}

// refuseVideoFrames is the 406 for a request for frames of a video in a
// form no video is given in: it names where the stream is, and in which
// type.
func refuseVideoFrames(r *http.Request, v *videoStream, cause error) error {
	where := "its Pixel Data bulk data"
	if location := videoLocation(r, v.attributes); location != "" {
		where = location
	}
	refused := refuse(http.StatusNotAcceptable,
		"the instance is a video in transfer syntax %s; its frames are one stream, which is not decoded here "+
			"and is served whole as %s, at %s or as the frames with Accept: multipart/related; type=%q",
		v.syntax, video.MediaType(v.syntax), where, video.MediaType(v.syntax))
	refused.cause = cause
	return refused
}

// serveVideo answers a request for the frames, the Pixel Data bulk data or
// the rendered form of the instance in file when it is a video, and reports
// false, touching nothing, when it is not. cause is the refusal openFrames
// gave, which stays the error when the request accepts no video form.
func (s *Server) serveVideo(w http.ResponseWriter, r *http.Request, file io.ReadSeeker, bare, multi, byDefault bool) bool {
	v, isVideo, err := openVideo(file)
	if !isVideo {
		if err != nil {
			s.fail(w, r, err)
			return true
		}
		return false
	}
	if err != nil {
		s.fail(w, r, err)
		return true
	}
	form, ok := chooseVideo(r, v.syntax, bare, multi, byDefault)
	if !ok {
		if _, decodes := compress.VideoDecoderFor(v.syntax); decodes {
			// The frames are decoded instead (openVideoFrames).
			return false
		}
		s.fail(w, r, refuseVideoFrames(r, v, fmt.Errorf("transfer syntax %s: %w (%w)",
			v.syntax, filereader.ErrVideoFrames, dataset.ErrUndecodedSyntax)))
		return true
	}
	location := ""
	if form.multipart {
		location = videoLocation(r, v.attributes)
	}
	s.sendVideo(w, r, v, form, location)
	return true
}
