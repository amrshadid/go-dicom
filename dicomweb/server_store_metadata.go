package dicomweb

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	raster "image"
	"image/color"
	paint "image/draw"
	"image/gif"
	"image/png"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/amrshadid/go-dicom/capture"
	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/compress/jpeg2000"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
)

// A store request of metadata and bulk data (PS3.18 10.5.1.4): the
// attributes of each instance as DICOM JSON (one array in one part) or the
// Native DICOM Model (one document a part), and every value they hold by
// BulkDataURI in a part of its own whose Content-Location is that URI
// (8.6.1.2). Uncompressed values are application/octet-stream; compressed
// pixel data is a part a frame, or one part for a video, in its own media
// type (Table 8.7.3-5); an Encapsulated Document is in the media type of its
// document.
//
// An instance is kept once the whole request has been read, since a
// multi-frame image's frames are parts that say nothing of how many follow.
// Until then each part of bulk data waits in a temporary file, and is read
// back only when an instance that references it is put together: memory
// holds one instance's values at a time, and a part nothing references is
// never read again. The request is bounded by WithMaxStoreBytes.

// reasonCannotUnderstand is the failure reason of an instance whose
// representations could not be put together into one (PS3.18 Table
// 10.5.3-1, PS3.4 B.2.3 Cxxx, "cannot understand"): a value it references
// was not sent, or was sent in a form it cannot be held in.
const reasonCannotUnderstand = 0xC000

// The media types of the bulk data that 10.5.2 names besides those of
// frames (Table 10.5.2-1, Table 8.7.3-5).
const (
	mediaGIF     = "image/gif"
	mediaDeflate = "application/x-deflate"
	// mediaJPH is HTJ2K as Table 10.5.2-1 names it; Table 8.7.3-5 names
	// it image/jphc, as frameMedia does.
	mediaJPH = "image/jph"
)

// metadataStore reports whether the type of a store request is one of the
// metadata and bulk data form: the type of its root, the metadata, or of
// the bulk data that follows (Table 10.5.4-1).
func metadataStore(kind string) bool {
	switch kind {
	case mediaDICOMJSON, mediaDICOMXML, mediaOctetStream:
		return true
	}
	_, ok := bulkDefault(kind)
	return ok
}

// bulkPart is a part of bulk data, held until the request has been read:
// in spool as it arrives, and in data once read back (loaded). tooLarge is
// a part larger than the part bound, of which nothing is held.
type bulkPart struct {
	media, syntax string
	spool         *os.File
	data          []byte
	tooLarge      bool
}

// loaded is parts with each one's bytes read back from its spool file.
func loaded(parts []bulkPart) ([]bulkPart, error) {
	out := make([]bulkPart, len(parts))
	for i, part := range parts {
		if part.spool != nil && part.data == nil {
			data, err := os.ReadFile(part.spool.Name())
			if err != nil {
				return nil, fmt.Errorf("reading back a part of bulk data: %w", err)
			}
			part.data = data
		}
		out[i] = part
	}
	return out, nil
}

// spoolPart writes a part of bulk data to a temporary file, up to the part
// bound. over reports a part larger than it, of which nothing is kept and
// the rest has been read and passed over, so the next part can be read.
func (s *Server) spoolPart(part io.Reader) (spool *os.File, over bool, err error) {
	bound := s.partBound()
	spool, err = os.CreateTemp("", "dicomweb-bulk-*")
	if err != nil {
		return nil, false, fmt.Errorf("making a file to hold a part of bulk data: %w", err)
	}
	n, err := io.Copy(spool, io.LimitReader(part, bound+1))
	if err == nil && n > bound {
		over = true
		_, err = io.Copy(io.Discard, part)
	}
	if err != nil || over {
		removeSpool(spool)
		return nil, over, err
	}
	return spool, false, nil
}

// removeSpool closes and removes a spool file.
func removeSpool(spool *os.File) {
	_ = spool.Close()
	_ = os.Remove(spool.Name())
}

// errBulkTooLarge is an instance whose bulk data was larger than the part
// bound.
var errBulkTooLarge = errors.New("a part of the bulk data is larger than the server holds")

// storeMetadata reads a request of metadata and bulk data and keeps each
// instance it describes. A part of application/dicom is kept as a Part 10
// file, as storeInstances keeps one. The first part, when it gives no type,
// is of the type the request names for its root (8.6.1.2).
func (s *Server) storeMetadata(r *http.Request, target storeTarget, reader *multipart.Reader,
	kind string) ([]stored, partsNotRead, error) {
	var outcomes []stored
	var instances []*dataset.Dataset
	bulk := map[string][]bulkPart{}
	defer func() {
		for _, parts := range bulk {
			for _, part := range parts {
				if part.spool != nil {
					removeSpool(part.spool)
				}
			}
		}
	}()
	var unreadable partsNotRead
	for first := true; ; first = false {
		part, err := reader.NextRawPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, partsNotRead{}, err
		}
		media, params, _ := mime.ParseMediaType(part.Header.Get("Content-Type"))
		media = strings.ToLower(media)
		if media == "" && first {
			media = kind
		}
		if media == mediaDICOM {
			outcome, ok, err := s.storePart(r, target, part)
			if err != nil {
				return nil, partsNotRead{}, err
			}
			if ok {
				outcomes = append(outcomes, outcome)
			} else {
				unreadable.add(outcome)
			}
			continue
		}
		if media != mediaDICOMJSON && media != mediaDICOMXML {
			// Bulk data is known by its Content-Location, and one without
			// it is nothing any metadata can name.
			location := part.Header.Get("Content-Location")
			if location == "" {
				if _, err := io.Copy(io.Discard, part); err != nil {
					return nil, partsNotRead{}, err
				}
				unreadable.count++
				continue
			}
			spool, over, err := s.spoolPart(part)
			if err != nil {
				return nil, partsNotRead{}, err
			}
			key := bulkLocation(r, location)
			bulk[key] = append(bulk[key], bulkPart{media: media, syntax: params["transfer-syntax"], spool: spool, tooLarge: over})
			continue
		}
		data, over, err := s.readPart(part)
		if err != nil {
			return nil, partsNotRead{}, err
		}
		if over {
			// Metadata larger than the bound names no instance that can
			// be listed.
			s.log(r, slog.LevelWarn, "dicomweb: metadata larger than the part bound was not read",
				"bound", s.partBound())
			unreadable.add(stored{overBound: true})
			continue
		}
		switch media {
		case mediaDICOMJSON:
			got, err := metadataJSON(data)
			if err != nil {
				unreadable.count++
				continue
			}
			instances = append(instances, got...)
		case mediaDICOMXML:
			ds := dataset.NewDataset()
			if err := ds.FromDICOMXML(data); err != nil {
				unreadable.count++
				continue
			}
			instances = append(instances, ds)
		}
	}
	for _, ds := range instances {
		outcome, ok := s.storeDescribed(r, target, ds, bulk)
		if !ok {
			unreadable.count++
			continue
		}
		outcomes = append(outcomes, outcome)
	}
	return outcomes, unreadable, nil
}

// metadataJSON reads a part of DICOM JSON: an array of objects, or one.
func metadataJSON(data []byte) ([]*dataset.Dataset, error) {
	data = bytes.TrimSpace(data)
	var objects []json.RawMessage
	if len(data) > 0 && data[0] == '{' {
		objects = []json.RawMessage{data}
	} else if err := json.Unmarshal(data, &objects); err != nil {
		return nil, err
	}
	return jsonToDatasets(objects)
}

// bulkLocation is a Content-Location or BulkDataURI resolved against the
// request (RFC 3986 5.1), so that a relative one and an absolute one name
// the same part.
func bulkLocation(r *http.Request, location string) string {
	base, err := url.Parse(serviceRoot(r) + r.URL.EscapedPath())
	if err != nil {
		return location
	}
	resolved, err := base.Parse(strings.TrimSpace(location))
	if err != nil {
		return location
	}
	return resolved.String()
}

// storeDescribed keeps one instance read from metadata, its bulk data put
// back from the parts that hold it. It reports false for metadata that does
// not name an instance.
func (s *Server) storeDescribed(r *http.Request, target storeTarget, ds *dataset.Dataset,
	bulk map[string][]bulkPart) (stored, bool) {
	// The metadata holds no File Meta Information (10.5.1.4); the server
	// makes its own, so any sent is not kept.
	for _, elem := range ds.GetByGroup(0x0002) {
		if at, ok := elem.Tag(); ok {
			ds.Remove(at)
		}
	}
	outcome := stored{
		class:    text(ds, tag.New(0x0008, 0x0016)),
		instance: text(ds, tag.New(0x0008, 0x0018)),
		study:    text(ds, tagStudyInstanceUID),
		series:   text(ds, tagSeriesInstanceUID),
	}
	if !validUID(outcome.class) || !validUID(outcome.instance) {
		return stored{}, false
	}
	switch {
	case target.refuses(outcome):
		outcome.reason = reasonDoesNotMatch
	default:
		if err := assembleInstance(r, ds, bulk); err != nil {
			outcome.reason = reasonCannotUnderstand
			if errors.Is(err, errBulkTooLarge) {
				outcome.reason = reasonOutOfResources
			}
		} else if err := s.backend.Put(r.Context(), ds); err != nil {
			s.notKept(r, &outcome, err)
		}
	}
	return outcome, true
}

// assembleInstance puts each value the metadata holds by BulkDataURI back
// in its element, from the parts sent for it, and gives the data set the
// transfer syntax its pixel data is in.
func assembleInstance(r *http.Request, ds *dataset.Dataset, bulk map[string][]bulkPart) error {
	var refs []bulkReference
	bulkReferences(ds, nil, &refs)
	syntax := compress.ExplicitVRLittleEndian
	var changed coercions
	for _, ref := range refs {
		parts := bulk[bulkLocation(r, ref.uri)]
		if len(parts) == 0 {
			return fmt.Errorf("no part holds %s", ref.uri)
		}
		for _, part := range parts {
			if part.tooLarge {
				return fmt.Errorf("%s: %w", ref.uri, errBulkTooLarge)
			}
		}
		parts, err := loaded(parts)
		if err != nil {
			return err
		}
		top := len(ref.path) == 1
		if top && ref.path[0].tag == tagPixelData && parts[0].media != mediaOctetStream {
			var stream compress.FrameDescription
			var err error
			if syntax, stream, err = pixelsFromParts(ds, parts, &changed); err != nil {
				return fmt.Errorf("%s: %w", ref, err)
			}
			markLossy(ds, syntax, stream.TransferSyntax, &changed)
			continue
		}
		var value []byte
		for _, part := range parts {
			// Uncompressed values are octet streams (8.7.3.3.1); an
			// Encapsulated Document is in its document's own type.
			if part.media != mediaOctetStream && (!top || ref.path[0].tag != tagEncapsulatedDocument) {
				return fmt.Errorf("%s: a value sent as %s, which only compressed pixel data may be", ref, part.media)
			}
			value = append(value, part.data...)
		}
		if err := ref.set(ds, dataelem.PadToEven(dataelem.VR(ref.vr), value)); err != nil {
			return fmt.Errorf("%s: %w", ref, err)
		}
	}
	ds.SetTransferSyntaxUID(syntax)
	return changed.record(ds, time.Now())
}

var tagEncapsulatedDocument = tag.New(0x0042, 0x0011)

// The Image Pixel Description Macro (PS3.3 Table C.7-11c), which metadata
// may leave out for pixel data of the media types of Table 10.5.2-1.
var (
	tagSamplesPerPixel     = tag.New(0x0028, 0x0002)
	tagPhotometric         = tag.New(0x0028, 0x0004)
	tagPlanarConfiguration = tag.New(0x0028, 0x0006)
	tagRows                = tag.New(0x0028, 0x0010)
	tagColumns             = tag.New(0x0028, 0x0011)
	tagBitsAllocated       = tag.New(0x0028, 0x0100)
	tagBitsStored          = tag.New(0x0028, 0x0101)
	tagHighBit             = tag.New(0x0028, 0x0102)
	tagPixelRepresentation = tag.New(0x0028, 0x0103)
)

// bulkDefault is the transfer syntax of compressed bulk data of a media
// type when its part names none: the default of Table 8.7.3-5, the frame
// types' as frameMedia's, and for video and deflated frames theirs. It
// reports false for a type that is not compressed bulk data.
func bulkDefault(media string) (string, bool) {
	switch media {
	case "video/mpeg":
		return uid.MustTransferSyntaxUID("MPEG2MPHL"), true
	case "video/mp4":
		return uid.MustTransferSyntaxUID("MPEG4HP41"), true
	case "video/h265":
		return uid.MustTransferSyntaxUID("HEVCMP51"), true
	case mediaDeflate:
		return compress.DeflatedImageFrameCompression, true
	case mediaJPH, "image/x-dicom-rle", "image/x-jls":
		return bulkDefault(bulkAlias(media))
	case mediaPNG, mediaGIF:
		return compress.ExplicitVRLittleEndian, true
	}
	syntax, ok := mediaDefault[media]
	return syntax, ok
}

// bulkAlias is the type Table 8.7.3-5 names for one known by another name:
// HTJ2K as Table 10.5.2-1 names it, and the experimental RLE and JPEG-LS
// types (8.7.3.3.2).
func bulkAlias(media string) string {
	switch media {
	case mediaJPH:
		return "image/jphc"
	case "image/x-dicom-rle":
		return mediaRLE
	case "image/x-jls":
		return "image/jls"
	}
	return media
}

// bulkMediaOf is the media type of Table 8.7.3-5 a transfer syntax of
// compressed bulk data is sent in, or "".
func bulkMediaOf(syntax string) string {
	if media, ok := frameMedia[syntax]; ok {
		return media
	}
	if syntax == compress.DeflatedImageFrameCompression {
		return mediaDeflate
	}
	facts, ok := uid.GetTransferSyntaxFacts(syntax)
	switch {
	case !ok || !facts.Video:
	case strings.HasPrefix(facts.Keyword, "MPEG2"):
		return "video/mpeg"
	case strings.HasPrefix(facts.Keyword, "MPEG4"):
		return "video/mp4"
	case strings.HasPrefix(facts.Keyword, "HEVC"):
		return "video/h265"
	}
	return ""
}

// pixelsFromParts makes the Pixel Data of an instance from the parts of
// compressed bulk data sent for it, and returns its transfer syntax and
// what the first frame's stream says of itself (nothing, for a stream that
// is not read: a picture, a video, RLE or deflate). What it changes of the
// metadata it records in changed.
//
// Pictures of image/png and image/gif are decoded into native pixels, as
// the 10.5.2 Transform requirement has them, their transparency dropped.
// Any other type is encapsulated as it came, a fragment a frame, in the
// syntax its part names or, naming none, the one its stream is read to be
// in (or the type's default when its stream has no header to read). The
// Image Pixel Description is read from the first frame for any attribute
// the metadata leaves out, and every frame is held to it.
func pixelsFromParts(ds *dataset.Dataset, parts []bulkPart, changed *coercions) (string, compress.FrameDescription, error) {
	var first compress.FrameDescription
	media := bulkAlias(parts[0].media)
	for _, part := range parts[1:] {
		if bulkAlias(part.media) != media {
			return "", first, fmt.Errorf("frames sent as %s and %s", parts[0].media, part.media)
		}
	}
	if media == mediaPNG || media == mediaGIF {
		return compress.ExplicitVRLittleEndian, first, transformPictures(ds, parts, changed)
	}
	fallback, ok := bulkDefault(media)
	if !ok {
		return "", first, fmt.Errorf("pixel data sent as %s, which is not a type of compressed bulk data", parts[0].media)
	}
	syntax := parts[0].syntax
	if syntax == "" {
		syntax = fallback
	} else if bulkMediaOf(syntax) != media {
		return "", first, fmt.Errorf("pixel data sent as %s in transfer syntax %s, which is not one of that type", media, syntax)
	}
	if strings.HasPrefix(media, "video/") {
		return syntax, first, encapsulateVideo(ds, parts, syntax)
	}

	frames := make([][]byte, len(parts))
	for i, part := range parts {
		data := part.data
		if strings.HasPrefix(media, "image/jp") && media != mediaJPEG {
			// A JP2 file's codestream; a fragment holds no JP2 header
			// (PS3.5 A.4.4).
			var err error
			if data, err = jpeg2000.BareCodestream(data); err != nil {
				return "", first, fmt.Errorf("frame %d: %w", i+1, err)
			}
		}
		frames[i] = data
		if media == mediaRLE || media == mediaDeflate {
			continue
		}
		d, err := compress.DescribeFrame(data)
		if err != nil {
			return "", first, fmt.Errorf("frame %d: %w", i+1, err)
		}
		if i == 0 {
			first = d
			if parts[0].syntax == "" {
				if bulkMediaOf(d.TransferSyntax) != media {
					return "", first, fmt.Errorf("frame 1 is sent as %s and is a stream of transfer syntax %s", media, d.TransferSyntax)
				}
				syntax = d.TransferSyntax
			}
		}
		if err := d.Check(first.Columns, first.Rows, first.Components, 0); err != nil {
			return "", first, fmt.Errorf("frame %d is not of the image frame 1 is: %w", i+1, err)
		}
	}
	if first.Columns > 0 {
		if err := describeMissing(ds, first); err != nil {
			return "", first, err
		}
	}
	if err := describedImage(ds, len(frames)); err != nil {
		return "", first, err
	}
	if first.Columns > 0 {
		if err := first.Check(int(number(ds, tagColumns)), int(number(ds, tagRows)),
			int(number(ds, tagSamplesPerPixel)), int(number(ds, tagBitsAllocated))); err != nil {
			return "", first, err
		}
	}
	encapsulated, err := compress.EncapsulateFrames(frames, 1, true)
	if err != nil {
		return "", first, err
	}
	return syntax, first, ds.Add(dataelem.NewDataElement(tagPixelData, dataelem.OB, encapsulated))
}

// encapsulateVideo encapsulates a video, which is one part (10.5.1.4) and
// one fragment, with an empty Basic Offset Table since no frame of it can
// be read on its own. Its stream is not read here, so the metadata must
// describe the image and count its frames.
func encapsulateVideo(ds *dataset.Dataset, parts []bulkPart, syntax string) error {
	if len(parts) != 1 {
		return fmt.Errorf("a video sent in %d parts; it is sent in one (PS3.18 10.5.1.4)", len(parts))
	}
	if err := describedImage(ds, 0); err != nil {
		return fmt.Errorf("%w; a video stream of %s is not read for it", err, syntax)
	}
	encapsulated, err := compress.EncapsulateFrames([][]byte{parts[0].data}, 1, false)
	if err != nil {
		return err
	}
	return ds.Add(dataelem.NewDataElement(tagPixelData, dataelem.OB, encapsulated))
}

// present reports whether a data set holds an element with a value.
func present(ds *dataset.Dataset, t tag.Tag) bool {
	elem, ok := ds.Get(t)
	if !ok {
		return false
	}
	if raw, ok := elem.Bytes(); ok {
		// A number of 0 is a value; text of padding alone is not.
		return len(raw) > 0 && (elem.GetVR() == dataelem.US || len(bytes.Trim(raw, " \x00")) > 0)
	}
	return elem.GetValue() != nil
}

// describeMissing writes each attribute of the Image Pixel Description
// that the metadata left out from what the first frame's stream says. Bits
// Allocated is the least of 8, 16 and 32 that holds the stream's precision,
// and a precision above 32, which no Bits Allocated holds, is refused.
func describeMissing(ds *dataset.Dataset, d compress.FrameDescription) error {
	var bits int
	switch {
	case d.Precision > 32:
		return fmt.Errorf("the stream has a precision of %d bits, more than the 32 a sample is allocated at most", d.Precision)
	case d.Precision > 16:
		bits = 32
	case d.Precision > 8:
		bits = 16
	default:
		bits = 8
	}
	signed := 0
	if d.Signed {
		signed = 1
	}
	values := []struct {
		at    tag.Tag
		value int
	}{
		{tagSamplesPerPixel, d.Components}, {tagRows, d.Rows}, {tagColumns, d.Columns},
		{tagBitsAllocated, bits}, {tagBitsStored, d.Precision}, {tagHighBit, d.Precision - 1},
		{tagPixelRepresentation, signed},
	}
	if d.Components > 1 {
		values = append(values, struct {
			at    tag.Tag
			value int
		}{tagPlanarConfiguration, 0})
	}
	for _, v := range values {
		if !present(ds, v.at) {
			_ = ds.Add(dataelem.NewDataElement(v.at, dataelem.US, binary.LittleEndian.AppendUint16(nil, uint16(v.value))))
		}
	}
	if !present(ds, tagPhotometric) {
		_ = ds.Add(dataelem.NewDataElement(tagPhotometric, dataelem.CS, dataelem.PadToEven(dataelem.CS, []byte(d.Photometric))))
	}
	return nil
}

// describedImage refuses a data set whose Image Pixel Description is not
// whole, or whose Number of Frames is not the count of frames sent (a count
// of 0 is not compared). An image of several frames whose metadata gives no
// count is given one.
func describedImage(ds *dataset.Dataset, frames int) error {
	for _, at := range []tag.Tag{tagSamplesPerPixel, tagPhotometric, tagRows, tagColumns, tagBitsAllocated,
		tagBitsStored, tagHighBit, tagPixelRepresentation} {
		if !present(ds, at) {
			return fmt.Errorf("the metadata does not give %s of the Image Pixel Description", at)
		}
	}
	if frames == 0 {
		return nil
	}
	if !present(ds, tagNumberOfFrames) {
		if frames > 1 {
			_ = ds.Add(dataelem.NewDataElement(tagNumberOfFrames, dataelem.IS, dataelem.PadToEven(dataelem.IS, []byte(strconv.Itoa(frames)))))
		}
		return nil
	}
	if n, err := strconv.Atoi(text(ds, tagNumberOfFrames)); err != nil || n != frames {
		return fmt.Errorf("the metadata gives %q as Number of Frames, and %d frames were sent", text(ds, tagNumberOfFrames), frames)
	}
	return nil
}

// transformPictures decodes image/png and image/gif parts, a frame each
// (an animated GIF's frames each a frame), into native pixels, and writes
// the Image Pixel Description they have: the description is what the
// server made the pixels, so it replaces one the metadata gave (10.5.2:
// such a picture "shall be transformed by the origin server"). A palette
// becomes RGB and transparency is dropped, both as 10.5.2 allows.
//
// What the metadata gave and the server replaced or removed is recorded as
// coerced (10.5.2: "If any Attribute is coerced or corrected, the Original
// Attribute Sequence (0400,0561) shall be included"): the description and
// Number of Frames where they differ from what is written, and the Palette
// Color Lookup Table (PS3.3 Table C.7-22a), which the pixels made are not
// indexed by. Pixel Padding Value and its Range Limit are removed too when
// the pixels made are RGB: PS3.3 C.7.5.1.1.2 has them pad MONOCHROME1,
// MONOCHROME2 and PALETTE COLOR images, a value "in the original stored
// pixel data", which a palette index no longer is.
//
// A transparent pixel made black is not recorded in Pixel Padding Value,
// which 10.5.2 suggests "if the value used does not appear elsewhere in
// the image": a picture with transparency is made RGB (opaque), and
// C.7.5.1.1.2 gives a padding value only to the three Photometric
// Interpretations above, a single stored value where an RGB pixel is three.
func transformPictures(ds *dataset.Dataset, parts []bulkPart, changed *coercions) error {
	var pictures []raster.Image
	left := int64(maxPicturePixels)
	for i, part := range parts {
		var got []raster.Image
		var err error
		if bulkAlias(part.media) == mediaGIF {
			got, err = gifFrames(part.data, &left)
		} else {
			var img raster.Image
			if err = spend(png.DecodeConfig(bytes.NewReader(part.data))).from(&left); err == nil {
				img, err = png.Decode(bytes.NewReader(part.data))
			}
			got = []raster.Image{img}
		}
		if err != nil {
			return fmt.Errorf("picture %d: %w", i+1, err)
		}
		for _, img := range got {
			pictures = append(pictures, opaque(img))
		}
	}
	samples, err := capture.SamplesOfImages(pictures)
	if err != nil {
		return err
	}
	description := []tag.Tag{tagSamplesPerPixel, tagPhotometric, tagPlanarConfiguration, tagRows, tagColumns,
		tagBitsAllocated, tagBitsStored, tagHighBit, tagPixelRepresentation}
	removed := paletteTags
	if samples.Photometric == "RGB" {
		removed = append(slices.Clone(paletteTags), tagPixelPaddingValue, tagPixelPaddingRangeLimit)
	}
	before := snapshot(ds, slices.Concat(description, removed, []tag.Tag{tagNumberOfFrames})...)
	n := len(samples.Frames)
	if present(ds, tagNumberOfFrames) || n > 1 {
		_ = ds.Add(dataelem.NewDataElement(tagNumberOfFrames, dataelem.IS, dataelem.PadToEven(dataelem.IS, []byte(strconv.Itoa(n)))))
	}
	ds.RemoveElements(slices.Concat(description, removed)...)
	if err := describeMissing(ds, compress.FrameDescription{
		FrameHeader: compress.FrameHeader{Columns: samples.Columns, Rows: samples.Rows,
			Components: samples.SamplesPerPixel, Precision: samples.BitsAllocated},
		Photometric: samples.Photometric,
	}); err != nil {
		return err
	}
	changed.since(reasonCoerce, ds, before)
	pixels := make([]byte, 0, n*len(samples.Frames[0]))
	for _, frame := range samples.Frames {
		pixels = append(pixels, frame...)
	}
	vr := dataelem.OB
	if samples.BitsAllocated > 8 {
		vr = dataelem.OW
	}
	return ds.Add(dataelem.NewDataElement(tagPixelData, vr, compress.PadToEven(pixels)))
}

// gifFrames decodes a GIF into its frames, each drawn whole: an animated
// GIF's frames are the changes from the frame before (10.5.2: "transforming
// the Frame deltas into fully decoded Frames"), drawn over it and disposed
// of as each says.
func gifFrames(data []byte, left *int64) ([]raster.Image, error) {
	if err := spend(gif.DecodeConfig(bytes.NewReader(data))).from(left); err != nil {
		return nil, err
	}
	all, err := gif.DecodeAll(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	// The first frame was counted with the screen; the rest are drawn whole
	// too.
	for range len(all.Image) - 1 {
		if err := spend(all.Config, nil).from(left); err != nil {
			return nil, err
		}
	}
	bounds := raster.Rect(0, 0, all.Config.Width, all.Config.Height)
	canvas := raster.NewNRGBA(bounds)
	frames := make([]raster.Image, 0, len(all.Image))
	for i, frame := range all.Image {
		before := raster.NewNRGBA(bounds)
		copy(before.Pix, canvas.Pix)
		paint.Draw(canvas, frame.Bounds(), frame, frame.Bounds().Min, paint.Over)
		whole := raster.NewNRGBA(bounds)
		copy(whole.Pix, canvas.Pix)
		frames = append(frames, whole)
		disposal := byte(0)
		if i < len(all.Disposal) {
			disposal = all.Disposal[i]
		}
		switch disposal {
		case gif.DisposalBackground:
			paint.Draw(canvas, frame.Bounds(), raster.Transparent, raster.Point{}, paint.Src)
		case gif.DisposalPrevious:
			canvas = before
		}
	}
	return frames, nil
}

// maxPicturePixels bounds the pixels the pictures of one instance decode
// to, every frame of an animated GIF counted whole: 2^28, as a JPEG 2000
// image is bounded, so a small file that describes a large picture is
// refused before it is decoded.
const maxPicturePixels = 1 << 28

// pictureSize is a picture's size, as its header gives it, for spending
// against the bound.
type pictureSize struct {
	config raster.Config
	err    error
}

func spend(config raster.Config, err error) pictureSize { return pictureSize{config, err} }

// from takes the picture's pixels from what is left of the bound.
func (p pictureSize) from(left *int64) error {
	if p.err != nil {
		return p.err
	}
	n := int64(p.config.Width) * int64(p.config.Height)
	if p.config.Width <= 0 || p.config.Height <= 0 || n > *left {
		return fmt.Errorf("a picture of %dx%d is more than the %d pixels an instance's pictures may decode to",
			p.config.Width, p.config.Height, int64(maxPicturePixels))
	}
	*left -= n
	return nil
}

// opaque drops a picture's transparency (10.5.2): each pixel keeps its own
// color, a fully transparent one black, so the picture is as it would be
// shown on black. A picture with no transparent pixel is returned as it is.
func opaque(img raster.Image) raster.Image {
	if o, ok := img.(interface{ Opaque() bool }); ok && o.Opaque() {
		return img
	}
	bounds := img.Bounds()
	wide := false
	switch img.(type) {
	case *raster.NRGBA64, *raster.RGBA64, *raster.Gray16:
		wide = true
	}
	if wide {
		out := raster.NewRGBA64(bounds)
		for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
			for x := bounds.Min.X; x < bounds.Max.X; x++ {
				c := color.NRGBA64Model.Convert(img.At(x, y)).(color.NRGBA64)
				if c.A == 0 {
					c.R, c.G, c.B = 0, 0, 0
				}
				out.SetRGBA64(x, y, color.RGBA64{R: c.R, G: c.G, B: c.B, A: 0xFFFF})
			}
		}
		return out
	}
	out := raster.NewRGBA(bounds)
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			if c.A == 0 {
				c.R, c.G, c.B = 0, 0, 0
			}
			out.SetRGBA(x, y, color.RGBA{R: c.R, G: c.G, B: c.B, A: 0xFF})
		}
	}
	return out
}
