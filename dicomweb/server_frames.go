package dicomweb

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/internal/video"
	"github.com/amrshadid/go-dicom/tag"
)

// The frames of an instance (PS3.18 10.4.1.1.4, "Frame Pixel Data"):
//
//	GET /studies/{study}/series/{series}/instances/{instance}/frames/{list}
//
// which is how a web viewer loads an image. A frame is read from the file
// by where it lies, so one frame of a long multi-frame image costs that
// frame and the attributes, not the instance: the file is read with its bulk
// data left in place, filereader.DICOMFile.FrameRanges says which bytes hold
// each frame, and those are all that is read of the pixel data.

// mediaOctetStream is uncompressed pixel data (PS3.18 8.7.3.3.1). Its one
// transfer syntax for frames is Explicit VR Little Endian.
const mediaOctetStream = "application/octet-stream"

// frameMedia is the media type of a compressed frame in each transfer
// syntax (PS3.18 8.7.3.3.2). A syntax missing here is not served as a frame
// as stored: a part needs a type a client can read it by.
var frameMedia = map[string]string{
	compress.JPEGBaseline:            "image/jpeg",
	compress.JPEGExtended:            "image/jpeg",
	compress.JPEGLosslessNonHierarch: "image/jpeg",
	compress.JPEGLossless:            "image/jpeg",
	compress.JPEGLSLossless:          "image/jls",
	compress.JPEGLSNearLossless:      "image/jls",
	compress.JPEG2000Lossless:        "image/jp2",
	compress.JPEG2000Lossy:           "image/jp2",
	compress.JPEG2000Part2MCLossless: "image/jpx",
	compress.JPEG2000Part2MC:         "image/jpx",
	// JPEG XL: lossless, the lossless recompression of a JPEG Baseline
	// image, and lossless or lossy. Carried, not decoded, so served as
	// stored only.
	compress.JPEGXLLossless:          "image/jxl",
	compress.JPEGXLJPEGRecompression: "image/jxl",
	compress.JPEGXL:                  "image/jxl",
	// A single HTJ2K codestream (T.814 Annex E.3).
	compress.HTJ2KLossless:     "image/jphc",
	compress.HTJ2KLosslessRPCL: "image/jphc",
	compress.HTJ2K:             "image/jphc",
	compress.RLELossless:       mediaRLE,
}

// mediaRLE is RLE Lossless as IANA registered it. The standard's text has
// also called it image/x-dicom-rle, and a request may still say that.
const mediaRLE = "image/dicom-rle"

// frameWant is one form a request accepts frames in.
type frameWant struct {
	// asStored takes each frame as the archive holds it.
	asStored bool
	// media is a compressed type the stored syntax has to be one of, and
	// syntax, when it is not empty, the one syntax of it that will do. With
	// neither this nor asStored, the frames are wanted uncompressed.
	media, syntax string
}

// frameWantsOf reads what a request for frames accepts, in its order of
// preference (acceptList, PS3.18 8.7.3.3).
//
// A request that says nothing, accepts anything, or asks for
// application/octet-stream is given the standard's default: uncompressed,
// Explicit VR Little Endian. This differs from an instance, which is sent
// as stored when nothing is said. A frame carries no header to say how its
// bytes are coded, and the standard names the default for it.
//
// application/octet-stream with transfer-syntax=* is, in the standard, any
// uncompressed syntax. It is what viewers send to mean "as stored, whatever
// it is", and Orthanc and dcm4chee answer it so, each part typed by its
// syntax; so it is answered so here.
func frameWantsOf(r *http.Request) ([]frameWant, string) {
	accept := acceptText(r)
	if strings.TrimSpace(accept) == "" {
		return []frameWant{{}}, accept
	}
	var wants []frameWant
	for _, entry := range acceptList(r) {
		media, syntax := entry.media, entry.params["transfer-syntax"]
		if media == "multipart/related" {
			media = strings.ToLower(entry.params["type"])
		} else if media != "*/*" && media != "multipart/*" {
			// A frame is sent in a multipart body whatever its type
			// (PS3.18 8.7.3.3); a type on its own is not something this
			// resource answers.
			continue
		}
		switch media {
		case "", "*/*", "multipart/*":
			wants = append(wants, frameWant{})
		case mediaOctetStream:
			switch syntax {
			case "*":
				wants = append(wants, frameWant{asStored: true})
			case "", explicitVRLittleEndian:
				wants = append(wants, frameWant{})
			}
		case "image/x-dicom-rle":
			wants = append(wants, frameWant{media: mediaRLE, syntax: strings.TrimPrefix(syntax, "*")})
		default:
			wants = append(wants, frameWant{media: media, syntax: strings.TrimPrefix(syntax, "*")})
		}
	}
	return wants, accept
}

// frameList reads a list of frame numbers: counted from 1, separated by
// commas, in the order they are to be sent.
func frameList(list string) ([]int, *requestError) {
	var frames []int
	for _, item := range strings.Split(list, ",") {
		n, err := strconv.Atoi(item)
		if err != nil || n < 1 || strings.HasPrefix(item, "+") {
			return nil, refuse(http.StatusBadRequest,
				"%q is not a list of frame numbers counted from 1, separated by commas", list)
		}
		frames = append(frames, n)
	}
	return frames, nil
}

// framesHeld checks a list of frame numbers against the count an instance
// has. A frame the image does not have is a resource that does not exist
// (PS3.18 10.4.3, Table 10.4.3-1). PS3.18 8.2 asks for the frames in
// ascending order, so each once; a list in another order, or with a frame
// twice, is still answered, in its order, but one longer than the instance
// has frames is refused, so that a short URL repeating a frame cannot ask
// for many times the instance.
func framesHeld(numbers []int, count int) *requestError {
	for _, n := range numbers {
		if n > count {
			return refuse(http.StatusNotFound, "frame %d does not exist; the instance has %d", n, count)
		}
	}
	if len(numbers) > count {
		return refuse(http.StatusBadRequest,
			"%d frames are listed and the instance has %d; list each frame once, in ascending order (PS3.18 8.2)",
			len(numbers), count)
	}
	return nil
}

// readerAt reads at an offset from a file opened for reading in order, for
// a backend whose files are not io.ReaderAt. It is not safe for concurrent
// use, and a request is served on one goroutine.
type readerAt struct{ file io.ReadSeeker }

func (r readerAt) ReadAt(p []byte, offset int64) (int, error) {
	if _, err := r.file.Seek(offset, io.SeekStart); err != nil {
		return 0, err
	}
	return io.ReadFull(r.file, p)
}

// frameSource is an instance opened for its frames: what reads them by
// position, and the attributes that say how.
type frameSource struct {
	frames frameStore
	// attributes are the data set without its bulk data, which knows its
	// transfer syntax.
	attributes *dataset.Dataset
	syntax     string
}

// tagPixelData is Pixel Data (7FE0,0010). Float Pixel Data (7FE0,0008) and
// Double Float Pixel Data (7FE0,0009), which an image holds instead of it
// when its values are not integers, have frames as well, found by
// filereader.DICOMFile.PixelDataElement.
var (
	tagPixelData            = tag.New(0x7FE0, 0x0010)
	tagFloatPixelData       = tag.New(0x7FE0, 0x0008)
	tagDoubleFloatPixelData = tag.New(0x7FE0, 0x0009)
)

// errNoFrames is an instance with no Pixel Data, which has no frames.
var errNoFrames = refuse(http.StatusNotFound, "the instance has no Pixel Data, so no frames")

// attributeThreshold is the longest binary value openFrames keeps. Drawing a
// frame needs the lookup tables (a palette or a modality table is up to
// 128 KiB a channel), and the bulk data skipped by default includes them.
const attributeThreshold = 1 << 20

// openFrames reads an instance's structure and where its frames lie.
func openFrames(file io.ReadSeeker) (*frameSource, error) {
	parsed, err := filereader.ReadDICOMFileWithOptions(filebase.NewFileReader(file),
		filereader.ReadOptions{SkipBulkData: true, BulkDataThreshold: attributeThreshold})
	if err != nil {
		return nil, err
	}
	pixels := parsed.PixelDataElement()
	if pixels == nil {
		return nil, errNoFrames
	}
	source := &frameSource{attributes: parsed.GetDataset()}
	source.syntax = source.attributes.TransferSyntaxUID()
	// The frames are read from the file by position, or for a deflated one,
	// whose positions count inflated bytes, from a source that inflates the
	// stream up to the frame, so that no whole inflated data set is held.
	src := parsed.ValueSource(readerAtOf(file))
	if source.frames, err = parsed.FrameReader(src); err != nil {
		if errors.Is(err, filereader.ErrVideoFrames) {
			// The instance is whole; its frames are one stream, and no form
			// of a frame the request may ask for can be made of it.
			refused := refuse(http.StatusNotAcceptable,
				"the instance is a video in transfer syntax %s; its frames are one stream "+
					"and are not served one at a time", source.syntax)
			refused.cause = err
			return nil, refused
		}
		return nil, err
	}
	return source, nil
}

// count is how many frames the instance has.
func (f *frameSource) count() int {
	return f.frames.Frames()
}

// read returns a frame, counted from 0, as the file holds it, and native
// samples little endian (filereader.FrameReader.ReadFrame).
func (f *frameSource) read(frame int) ([]byte, error) {
	return f.frames.ReadFrame(frame)
}

// frame returns frame n, counted from 1, as read, or decoded when decode
// is set, under ctx: a request's, so a client that goes away stops the
// decode.
func (f *frameSource) frame(ctx context.Context, n int, decode bool) ([]byte, error) {
	data, err := f.read(n - 1)
	if err != nil || !decode {
		return data, err
	}
	return f.attributes.DecodeFrameContext(ctx, data)
}

// FrameForm is the form a request for frames is answered in.
type FrameForm struct {
	// Media and Syntax are the media type of each frame part and its
	// transfer-syntax parameter. Uncompressed frames are
	// application/octet-stream in Explicit VR Little Endian.
	Media, Syntax string
	// Decode is set when the frames are held compressed and are sent
	// uncompressed, so each has to be decoded.
	Decode bool
}

// ChooseFrames picks the form a request for frames is answered in (PS3.18
// 8.7.3), from its Accept header or accept parameter, for frames held in
// storedSyntax. The frames of a video whose syntax has a decoder
// (compress.VideoDecoderFor) are decoded as any compressed frames are. It takes the first form the request lists that the frames
// can be sent in: as stored, decoded to Explicit VR Little Endian, or
// encoded into the compressed syntax the request names. A form whose Media
// is compressed and whose Syntax is not storedSyntax means the frames are to
// be encoded into that syntax.
//
// lossy says the frames have been through a lossy coding, which Lossy Image
// Compression (0028,2110) records. They are not encoded again, whether or
// not storedSyntax is lossy itself. The refusal, when no form will do, is a
// *RequestError of status 406. When storedSyntax is one whose frames are
// not decoded here it is also dataset.ErrUndecodedSyntax to errors.Is, and
// when storedSyntax is a video — MPEG-2, MPEG-4 AVC/H.264 or HEVC/H.265,
// whose frames are one stream, with no decoder here — it is
// filereader.ErrVideoFrames as well: no frame of such a video is served
// alone. The server sends the whole stream
// instead when the request accepts the video's own media type (video/mpeg,
// video/mp4, video/H265); ChooseFrames chooses among the forms of a frame
// only.
func ChooseFrames(r *http.Request, storedSyntax string, lossy bool) (FrameForm, error) {
	wants, accept := frameWantsOf(r)
	form, _, err := pickForm(wants, accept, storedSyntax, lossy)
	return form, err
}

// pickForm is ChooseFrames over wants already read. It says as well which
// syntax to encode into, empty when the frames are sent as they are or
// decoded.
func pickForm(wants []frameWant, accept, stored string, lossy bool) (FrameForm, string, error) {
	// Each form in the order the request lists them: as held or decoded
	// when that will do, else encoded, so a viewer that prefers a type it
	// decodes is given that type.
	var why []string
	for _, want := range wants {
		if form, ok := chooseForm([]frameWant{want}, stored); ok {
			return form, "", nil
		}
		if want.media == "" || want.asStored {
			continue
		}
		target, err := encodeTarget(want, stored, lossy)
		if err != nil {
			why = append(why, err.Error())
			continue
		}
		return FrameForm{Media: want.media, Syntax: target}, target, nil
	}
	reason := "it cannot be sent in any form the request accepts"
	if len(why) > 0 {
		reason = strings.Join(why, "; ")
	}
	refused := refuse(http.StatusNotAcceptable,
		"the frames are held in transfer syntax %s, and %s; the request accepts %q", stored, reason, accept)
	refused.cause = undecodedCause(stored)
	return FrameForm{}, "", refused
}

// undecodedCause is what a refusal of frames held in stored stands for:
// filereader.ErrVideoFrames and dataset.ErrUndecodedSyntax for a video,
// dataset.ErrUndecodedSyntax for another syntax no frame of is decoded
// here, and nil for a syntax whose frames are.
func undecodedCause(stored string) error {
	if !compress.IsEncapsulated(stored) {
		return nil
	}
	if _, err := compress.TransferSyntaxToCompressionType(stored); err == nil {
		return nil
	}
	if _, ok := compress.VideoDecoderFor(stored); ok {
		return nil
	}
	if video.IsSyntax(stored) {
		return fmt.Errorf("transfer syntax %s: %w (%w)", stored, filereader.ErrVideoFrames, dataset.ErrUndecodedSyntax)
	}
	return fmt.Errorf("transfer syntax %s: %w", stored, dataset.ErrUndecodedSyntax)
}

// choose picks the first form the request accepts that this instance can
// be sent in, without encoding: its media type and transfer syntax, and
// whether the frames are to be decoded for it. It reports false when there
// is none.
func (f *frameSource) choose(wants []frameWant) (media, syntax string, decode, ok bool) {
	form, ok := chooseForm(wants, f.syntax)
	return form.Media, form.Syntax, form.Decode, ok
}

// chooseForm is choose for frames held in the syntax stored.
func chooseForm(wants []frameWant, stored string) (FrameForm, bool) {
	encapsulated := compress.IsEncapsulated(stored)
	media, known := frameMedia[stored]
	if !encapsulated {
		media, known = mediaOctetStream, true
	}
	_, decodable := compress.TransferSyntaxToCompressionType(stored)
	if _, ok := compress.VideoDecoderFor(stored); ok {
		decodable = nil
	}
	for _, want := range wants {
		switch {
		case want.asStored && known && !encapsulated:
			return FrameForm{Media: mediaOctetStream, Syntax: explicitVRLittleEndian}, true
		case want.asStored && known:
			return FrameForm{Media: media, Syntax: stored}, true
		case want.media != "" && encapsulated && want.media == media && (want.syntax == "" || want.syntax == stored):
			return FrameForm{Media: media, Syntax: stored}, true
		case want.media == "" && !want.asStored && (!encapsulated || decodable == nil):
			return FrameForm{Media: mediaOctetStream, Syntax: explicitVRLittleEndian, Decode: encapsulated}, true
		}
	}
	return FrameForm{}, false
}

// frames answers a request for frames of an instance.
func (s *Server) frames(w http.ResponseWriter, r *http.Request, target retrieveTarget) {
	numbers, refused := frameList(target.frames)
	if refused != nil {
		s.fail(w, r, refused)
		return
	}
	file, err := s.openInstance(r, target)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer func() { _ = file.Close() }()

	source, err := openFrames(file)
	if errors.Is(err, filereader.ErrVideoFrames) && s.serveVideo(w, r, file, false, true, false) {
		// The frames of a video are its one stream, sent once whatever
		// frames are listed, when the request accepts its media type.
		return
	}
	if err != nil {
		// Otherwise they are decoded, when they can be.
		source, err = openVideoFrames(r.Context(), file, err)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer source.close()
	if refused := framesHeld(numbers, source.count()); refused != nil {
		s.fail(w, r, refused)
		return
	}
	s.sendFrames(w, r, source, numbers, false)
}

// openInstance opens the file of the one instance a target names.
func (s *Server) openInstance(r *http.Request, target retrieveTarget) (io.ReadSeekCloser, error) {
	uids, err := s.backend.Locate(r.Context(), target.study, target.series, target.instance)
	if err != nil {
		return nil, err
	}
	if len(uids) == 0 {
		return nil, refuse(http.StatusNotFound, "the archive holds no such instance")
	}
	return s.backend.Open(r.Context(), uids[0])
}

// sendFrames writes frames, counted from 1, in the form the request
// accepts: one part each, or, when joined is set and they are sent
// uncompressed, one part holding them all, which is how Pixel Data is sent
// as bulk data.
func (s *Server) sendFrames(w http.ResponseWriter, r *http.Request, source *frameSource, numbers []int, joined bool) {
	wants, accept := frameWantsOf(r)
	form, encode, err := pickForm(wants, accept, source.syntax, source.lossy())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	media, decode := form.Media, form.Decode
	syntax := form.Syntax
	joined = joined && media == mediaOctetStream

	// The first frame is made ready before anything is written, so a frame
	// that cannot be read, decoded or encoded can still be answered with a
	// status.
	frame := func(n int) ([]byte, error) {
		if encode != "" {
			return source.encode(r.Context(), n, encode, s.encoding)
		}
		return source.frame(r.Context(), n, decode)
	}
	// The frames of a video come from one stream: when several are asked
	// for, each is decoded once before anything is written, so that one
	// that is not decoded is a 406 rather than a body cut off.
	if len(numbers) > 1 {
		if err := source.checkVideoFrames(r.Context(), numbers); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	first, err := frame(numbers[0])
	if err != nil {
		s.fail(w, r, err)
		return
	}

	body := multipart.NewWriter(w)
	w.Header().Set("Content-Type", `multipart/related; type="`+media+`"; boundary=`+body.Boundary())
	w.WriteHeader(http.StatusOK)
	header := textproto.MIMEHeader{}
	header.Set("Content-Type", media+"; transfer-syntax="+syntax)
	var out io.Writer
	for i, n := range numbers {
		data := first
		if i > 0 {
			if data, err = frame(n); err != nil {
				// The status has gone. Cutting the connection is the one
				// way left to say the body is not whole.
				panic(http.ErrAbortHandler)
			}
		}
		if out == nil || !joined {
			if out, err = body.CreatePart(header); err != nil {
				panic(http.ErrAbortHandler)
			}
		}
		if _, err := io.Copy(out, bytes.NewReader(data)); err != nil {
			panic(http.ErrAbortHandler)
		}
	}
	if err := body.Close(); err != nil {
		panic(http.ErrAbortHandler)
	}
}
