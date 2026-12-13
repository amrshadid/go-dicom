package dataset

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/encaps"
	"github.com/amrshadid/go-dicom/internal/video"
	"github.com/amrshadid/go-dicom/tag"
)

// ErrNotVideo is what VideoStream reports for a data set whose transfer
// syntax is not one of the video syntaxes of PS3.5 8.2.5 to 8.2.11.
var ErrNotVideo = errors.New("the transfer syntax is not a video syntax")

// VideoStream returns the video bitstream of a data set in an MPEG-2, MPEG-4
// AVC/H.264 or HEVC/H.265 transfer syntax: the fragments of its Pixel Data
// joined in order, without the Basic Offset Table, which PS3.5 8.2.5 to
// 8.2.11 require to be empty. The fragments are one stream cut with no
// regard to its frames; the reader joins them where they lie, copying
// nothing. video.Probe reads what the stream holds.
//
// The Pixel Data has to be in the data set; VideoStreamIn reads one left in
// the file it was read from. The error is ErrNotVideo, through errors.Is,
// for a data set in another syntax.
func (ds *Dataset) VideoStream() (io.ReaderAt, int64, error) {
	return ds.VideoStreamIn(nil)
}

// VideoStreamIn is VideoStream for a data set whose Pixel Data may be left
// in the file it was read from (dataelem.ValueInFile, as
// filereader.ReadOptions.SkipBulkData leaves it): src is that file, or for
// a deflated file its inflated bytes, and the stream is read from it where
// it lies, so a stream of several gigabytes costs only the reads made of
// it. With a nil src only Pixel Data held in the data set is read.
func (ds *Dataset) VideoStreamIn(src io.ReaderAt) (io.ReaderAt, int64, error) {
	syntax := ds.TransferSyntaxUID()
	if !video.IsSyntax(syntax) {
		return nil, 0, fmt.Errorf("transfer syntax %q: %w", syntax, ErrNotVideo)
	}
	elem, ok := ds.Get(tag.New(0x7FE0, 0x0010))
	if !ok {
		return nil, 0, fmt.Errorf("the data set has no Pixel Data")
	}
	var items []encaps.Range
	if ref, inFile := elem.GetValue().(dataelem.ValueInFile); inFile {
		if src == nil {
			return nil, 0, fmt.Errorf("the Pixel Data is left in the file (%v) and no source was given to read it from", ref)
		}
		found, err := encaps.ItemRanges(src, ref.Offset, ref.Length)
		if err != nil {
			return nil, 0, err
		}
		items = found
	} else {
		value, err := extractBytesValue(elem)
		if err != nil {
			return nil, 0, err
		}
		src = bytes.NewReader(value)
		if items, err = encaps.ItemRanges(src, 0, int64(len(value))); err != nil {
			return nil, 0, err
		}
	}
	if len(items) < 2 {
		return nil, 0, fmt.Errorf("the encapsulated Pixel Data holds no fragment")
	}
	stream := encaps.Join(src, items[1:])
	return stream, stream.Size(), nil
}
