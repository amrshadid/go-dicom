package dicomweb

import (
	"context"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/dataset"
)

// MediaPart is one part of a WADO-RS response that is not a DICOM file: a
// frame, a rendered picture, or a bulk data value.
type MediaPart struct {
	// Data is the part's body, as the server sent it.
	Data []byte
	// ContentType is the part's Content-Type as sent, with its parameters.
	// A part sent without one is of the type the multipart response names.
	ContentType string
	// MediaType is ContentType without its parameters, in lower case:
	// application/octet-stream, image/jpeg, image/png.
	MediaType string
	// TransferSyntax is the transfer-syntax parameter of ContentType, the
	// UID of the syntax the bytes are in, when the server names one.
	TransferSyntax string
	// Location is the part's Content-Location, the resource it is, when the
	// server says.
	Location string
}

// mediaPart describes a body by its headers.
func mediaPart(data []byte, contentType, location string) MediaPart {
	part := MediaPart{Data: data, ContentType: contentType, Location: location}
	media, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		// Kept as sent: the caller has the bytes, and the type is the
		// server's to have got wrong.
		media, _, _ = strings.Cut(contentType, ";")
		media = strings.ToLower(strings.TrimSpace(media))
	}
	part.MediaType, part.TransferSyntax = media, params["transfer-syntax"]
	return part
}

// mediaParts reads a response of frames, pictures or bulk data into its
// parts, and closes it. A multipart/related body is split on the boundary
// its Content-Type gives; any other body is one part, which is how a server
// may send a single picture or value.
//
// The body is read through the client's bound, which covers every part
// together, so a server cannot make the client hold more than one bounded
// response however it divides it.
func (c *Client) mediaParts(response *http.Response) ([]MediaPart, error) {
	defer func() { _ = response.Body.Close() }()
	contentType := response.Header.Get("Content-Type")
	body := c.limited(response.Body)
	media, params, err := mime.ParseMediaType(contentType)
	if err != nil && contentType != "" {
		return nil, fmt.Errorf("dicomweb: the response's Content-Type %q: %w", contentType, err)
	}
	if !strings.HasPrefix(media, "multipart/") {
		data, err := io.ReadAll(body)
		if err != nil {
			return nil, fmt.Errorf("dicomweb: reading the response: %w", err)
		}
		return []MediaPart{mediaPart(data, contentType, response.Header.Get("Content-Location"))}, nil
	}
	boundary := params["boundary"]
	if boundary == "" {
		return nil, fmt.Errorf("dicomweb: the response is %q, which has no boundary to divide its parts by", contentType)
	}

	var parts []MediaPart
	reader := multipart.NewReader(body, boundary)
	for {
		// NextRawPart, since NextPart would undo a Content-Transfer-Encoding
		// that HTTP does not use and a frame's bytes must not lose.
		part, err := reader.NextRawPart()
		if err == io.EOF {
			return parts, nil
		}
		if err != nil {
			return nil, fmt.Errorf("dicomweb: reading part %d of the response: %w", len(parts)+1, err)
		}
		data, err := io.ReadAll(part)
		if err != nil {
			return nil, fmt.Errorf("dicomweb: reading part %d of the response: %w", len(parts)+1, err)
		}
		partType := part.Header.Get("Content-Type")
		if partType == "" {
			// RFC 2387: the type parameter is the type of the parts.
			partType = params["type"]
		}
		parts = append(parts, mediaPart(data, partType, part.Header.Get("Content-Location")))
	}
}

// FrameOptions choose the form frames are retrieved in (PS3.18 8.7.3.3.2
// and Table 8.7.3-5).
type FrameOptions struct {
	// MediaType is the type to ask for: application/octet-stream for frames
	// uncompressed, the default, or a compressed type such as image/jpeg,
	// image/jls, image/jp2, image/jphc or image/dicom-rle.
	MediaType string
	// TransferSyntax names the syntax by UID, or "*" for each frame as the
	// server holds it. Empty asks for the media type's default: Explicit VR
	// Little Endian for application/octet-stream.
	TransferSyntax string
}

// accept is the Accept header for frames, a multipart of the type asked
// for, since PS3.18 10.4.1.1.4 sends frames only in multipart.
func (o FrameOptions) accept() string {
	media := o.MediaType
	if media == "" {
		media = mediaOctetStream
	}
	accept := `multipart/related; type="` + media + `"`
	if o.TransferSyntax != "" {
		accept += "; transfer-syntax=" + o.TransferSyntax
	}
	return accept
}

// framesSegment is the {frames} path segment: frame numbers, counted from 1,
// joined by commas (PS3.18 10.4.1.1.4).
func framesSegment(frames []int) (string, error) {
	numbers := make([]string, len(frames))
	for i, n := range frames {
		if n < 1 {
			return "", fmt.Errorf("dicomweb: frame %d asked for; frames are counted from 1", n)
		}
		numbers[i] = strconv.Itoa(n)
	}
	return strings.Join(numbers, ","), nil
}

// RetrieveFrames retrieves frames of an instance by number, counted from 1,
// and returns them in the order asked: frame frames[i] is part i. Each
// part's MediaType and TransferSyntax say what its bytes are, which is what
// a decoder needs: uncompressed pixels, little endian, or a codestream.
//
// A frame the instance does not have is the server's 404, a *StatusError.
func (c *Client) RetrieveFrames(ctx context.Context, studyUID, seriesUID, instanceUID string, frames []int,
	options FrameOptions) ([]MediaPart, error) {
	response, err := c.framesResponse(ctx, studyUID, seriesUID, instanceUID, frames, options)
	if err != nil {
		return nil, err
	}
	parts, err := c.mediaParts(response)
	if err != nil {
		return nil, err
	}
	// A count that does not match would leave every frame after the gap
	// under another's number.
	if len(parts) != len(frames) {
		return nil, fmt.Errorf("dicomweb: %d frames asked for and the server sent %d", len(frames), len(parts))
	}
	return parts, nil
}

// framesResponse asks for frames of an instance.
func (c *Client) framesResponse(ctx context.Context, studyUID, seriesUID, instanceUID string, frames []int,
	options FrameOptions) (*http.Response, error) {
	if seriesUID == "" || instanceUID == "" {
		return nil, fmt.Errorf("dicomweb: frames are of an instance, named by its study, series and instance UIDs")
	}
	if len(frames) == 0 {
		return nil, fmt.Errorf("dicomweb: no frames asked for")
	}
	segments, err := instancePath(studyUID, seriesUID, instanceUID)
	if err != nil {
		return nil, err
	}
	list, err := framesSegment(frames)
	if err != nil {
		return nil, err
	}
	return c.do(ctx, http.MethodGet, c.resource(append(segments, "frames", list)...),
		options.accept(), "", nil, http.StatusOK)
}

// RenderedOptions choose how a rendered resource or a thumbnail is drawn
// (PS3.18 8.3.5.1). The zero value leaves each choice to the server.
type RenderedOptions struct {
	// MediaType is the picture's type: image/jpeg, the default, image/png,
	// image/gif or another the server writes.
	MediaType string
	// Quality is the JPEG quality, from 1 to 100; 0 is the server's.
	Quality int
	// Window replaces the image's own VOI window: its center, its width,
	// and its function, LINEAR (the default), LINEAR_EXACT or SIGMOID.
	Window *dataset.Window
	// Viewport is the box the picture is fitted in, and the region of the
	// image drawn into it.
	Viewport *Viewport
	// ICCProfile is the iccprofile parameter: no, yes (the instance's own
	// profile embedded), or a color space to convert to, such as srgb.
	ICCProfile string
	// Annotation asks for patient, technique, or both ("patient,technique")
	// burned in, which a server may decline.
	Annotation string
}

// Viewport is the viewport parameter (PS3.18 8.3.5.1.3): the width and
// height of the picture, and the region of the image to draw, in the
// image's pixels. A region of zero width and height is the whole image.
type Viewport struct {
	Width, Height int
	// X and Y are the region's top left corner. A negative RegionWidth or
	// RegionHeight asks for the region flipped, which a server may decline.
	X, Y, RegionWidth, RegionHeight int
}

func (v Viewport) String() string {
	if v.X == 0 && v.Y == 0 && v.RegionWidth == 0 && v.RegionHeight == 0 {
		return fmt.Sprintf("%d,%d", v.Width, v.Height)
	}
	return fmt.Sprintf("%d,%d,%d,%d,%d,%d", v.Width, v.Height, v.X, v.Y, v.RegionWidth, v.RegionHeight)
}

// query is the options as the query of a rendered request; a thumbnail
// takes its viewport alone (PS3.18 Table 8.3.5-1), and another parameter
// may be refused by a server that checks.
func (o RenderedOptions) query(thumbnail bool) string {
	values := url.Values{}
	if port := o.Viewport; port != nil && thumbnail {
		// A thumbnail's viewport is its size alone (PS3.18 8.3.5.1.3).
		values.Set("viewport", Viewport{Width: port.Width, Height: port.Height}.String())
	} else if port != nil {
		values.Set("viewport", port.String())
	}
	if !thumbnail {
		if o.Quality > 0 {
			values.Set("quality", strconv.Itoa(o.Quality))
		}
		if w := o.Window; w != nil {
			function := strings.ReplaceAll(strings.ToLower(w.Function), "_", "-")
			if function == "" {
				function = "linear"
			}
			values.Set("window", strconv.FormatFloat(w.Center, 'g', -1, 64)+","+
				strconv.FormatFloat(w.Width, 'g', -1, 64)+","+function)
		}
		if o.ICCProfile != "" {
			values.Set("iccprofile", o.ICCProfile)
		}
		if o.Annotation != "" {
			values.Set("annotation", o.Annotation)
		}
	}
	return values.Encode()
}

// renderedResource is the path of a rendered or thumbnail resource: of a
// study, a series, an instance, or frames of an instance.
func renderedResource(studyUID, seriesUID, instanceUID string, frames []int, kind string) ([]string, error) {
	segments, err := instancePath(studyUID, seriesUID, instanceUID)
	if err != nil {
		return nil, err
	}
	if len(frames) > 0 {
		if instanceUID == "" {
			return nil, fmt.Errorf("dicomweb: frames are of an instance, and no instance is named")
		}
		list, err := framesSegment(frames)
		if err != nil {
			return nil, err
		}
		segments = append(segments, "frames", list)
	}
	return append(segments, kind), nil
}

// RetrieveRendered retrieves pictures of a study, a series, an instance, or
// frames of an instance when frames are given (PS3.18 10.4.1.1.3), drawn as
// options say. A single picture may come back bare and several in a
// multipart response, as the server chooses; either way each is a part, in
// the order the server sent them, with its media type.
func (c *Client) RetrieveRendered(ctx context.Context, studyUID, seriesUID, instanceUID string, frames []int,
	options RenderedOptions) ([]MediaPart, error) {
	response, err := c.renderedResponse(ctx, studyUID, seriesUID, instanceUID, frames, options)
	if err != nil {
		return nil, err
	}
	return c.mediaParts(response)
}

// renderedResponse asks for pictures of a resource, as RetrieveRendered
// describes.
func (c *Client) renderedResponse(ctx context.Context, studyUID, seriesUID, instanceUID string, frames []int,
	options RenderedOptions) (*http.Response, error) {
	segments, err := renderedResource(studyUID, seriesUID, instanceUID, frames, "rendered")
	if err != nil {
		return nil, err
	}
	media := options.MediaType
	if media == "" {
		media = mediaJPEG
	}
	// One frame is asked for bare first, as a single picture is sent, with
	// multipart beside it. Anything else may be several pictures, which come
	// in multipart, so that comes first: a server that reads Accept by its
	// first entry would refuse several pictures asked for bare.
	bare, several := media, `multipart/related; type="`+media+`"`
	accept := several + ", " + bare
	if len(frames) == 1 {
		accept = bare + ", " + several
	}
	u := c.resource(segments...)
	u.RawQuery = options.query(false)
	return c.do(ctx, http.MethodGet, u, accept, "", nil, http.StatusOK)
}

// RetrieveThumbnail retrieves the thumbnail of a study, a series, an
// instance, or frames of an instance (PS3.18 10.4.1.1.6): one small picture
// that stands for the resource. Of options, only MediaType and Viewport
// apply to a thumbnail, and only they are sent.
func (c *Client) RetrieveThumbnail(ctx context.Context, studyUID, seriesUID, instanceUID string, frames []int,
	options RenderedOptions) (MediaPart, error) {
	segments, err := renderedResource(studyUID, seriesUID, instanceUID, frames, "thumbnail")
	if err != nil {
		return MediaPart{}, err
	}
	media := options.MediaType
	if media == "" {
		media = mediaJPEG
	}
	u := c.resource(segments...)
	u.RawQuery = options.query(true)
	response, err := c.do(ctx, http.MethodGet, u, media, "", nil, http.StatusOK)
	if err != nil {
		return MediaPart{}, err
	}
	parts, err := c.mediaParts(response)
	if err != nil {
		return MediaPart{}, err
	}
	if len(parts) != 1 {
		return MediaPart{}, fmt.Errorf("dicomweb: the server sent %d pictures for a thumbnail", len(parts))
	}
	return parts[0], nil
}
