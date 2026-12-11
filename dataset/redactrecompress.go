package dataset

import (
	"bytes"
	"context"
	"fmt"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/encaps"
	"github.com/amrshadid/go-dicom/tag"
)

// RecompressRedactingRegionsWith fills the regions in every frame, as
// DecompressRedactingRegionsWith does, and codes each filled frame again in
// the transfer syntax it is held in, losslessly, so that the image keeps its
// compression (PS3.15 E.3.1 asks only that the pixels be cleaned). It
// reports whether the syntax was kept.
//
// The work is a frame at a time: a frame is decoded, filled, coded by the
// library's coder for the syntax (PixelEncoderFor), the same one
// CompressRLELosslessInPlace and the others use, and only its coded bytes
// are kept before the next is decoded. Beside the stored image and the coded
// result, about one decoded frame is held, where decoding the image whole
// holds all of them.
//
// The syntaxes kept are those with a lossless coder: RLE Lossless, JPEG-LS
// Lossless, JPEG-LS Near-Lossless (coded at NEAR 0), JPEG Lossless
// (Process 14 and Selection Value 1), JPEG 2000 and HTJ2K lossless (Part 1
// and Part 2), JPEG XL Lossless and JPEG XL (at distance 0), and Deflated
// Image Frame Compression. Each frame's codestream declares the depth its
// own samples need, as the coder chooses it for a whole image. For any
// other encapsulated syntax, a lossy one that cannot be coded again without
// a second loss (JPEG Baseline, JPEG 2000 .91, HTJ2K .203) or one with no
// coder, the image is left native, exactly as
// DecompressRedactingRegionsWith leaves it, and false is returned. Native
// Pixel Data is filled in place, and true is returned: its syntax is kept.
//
// Pixel Data left in the file the data set was read from
// (filereader.DICOMFile.GetDatasetWithValuesInFile) is not read here: it
// becomes a dataelem.StreamedValue, and filewriter, given the file, reads,
// decodes, fills and codes each frame as it writes the element, holding
// about one frame's work and neither the stored image nor the result. The
// file written is the one the same data set held in memory writes, byte for
// byte: in both, the coded image has an empty Basic Offset Table, since
// written a frame at a time its offsets are not known until its frames are
// coded, and one fragment a frame finds them (PS3.5 A.4). The attributes
// are set here, from a frame of zeros coded once, and a frame that will not
// decode is found when the element is written.
//
// The attributes change as the syntax's coder changes them (a color JPEG
// 2000 image becomes YBR_RCT, Planar Configuration 0); Lossy Image
// Compression and the UIDs are not touched. On an error nothing is changed.
func (ds *Dataset) RecompressRedactingRegionsWith(options RedactOptions, regions ...PixelRegion) (bool, error) {
	return ds.recompressRedacting(context.Background(), regions, &options)
}

// recompressRedacting is RecompressRedactingRegionsWith under ctx.
func (ds *Dataset) recompressRedacting(ctx context.Context, regions []PixelRegion, options *RedactOptions) (bool, error) {
	syntax := ds.TransferSyntaxUID()
	elem, ok := ds.Get(pixelDataTag)
	if !ok || pendingOf(elem) != nil {
		return true, ds.redactWith(-1, regions, options)
	}
	info, err := ds.GetPixelDataInfo()
	if err != nil {
		return false, fmt.Errorf("redact: %w", err)
	}
	ref, inFile := elem.GetValue().(dataelem.ValueInFile)
	var (
		stored      []byte
		compression compress.CompressionType
		compressed  bool
	)
	if inFile {
		if compression, compressed, err = ds.compressionOfValueInFile(); err != nil {
			return false, fmt.Errorf("redact: %w", err)
		}
	} else {
		if stored, err = extractBytesValue(elem); err != nil {
			return false, fmt.Errorf("redact: %w", err)
		}
		compression, compressed = ds.pixelCompression(stored, info)
	}
	if !compressed {
		return true, ds.redactWith(-1, regions, options)
	}
	encoder, ok := PixelEncoderFor(syntax)
	if compression == "" || compression == compress.DEFLATE || !ok || encoder.Loses(EncoderParams{}) {
		return false, ds.decompressRedacting(regions, options)
	}
	if len(regions) == 0 && (options == nil || len(options.Masks) == 0) {
		return false, fmt.Errorf("redact: no region given")
	}

	// The image as one frame decodes, which is what the regions are placed
	// in and what the coder is given.
	described := ds.cloneWithoutPixelData()
	describeDecompressed(described, info)
	after, err := described.GetPixelDataInfo()
	if err != nil {
		return false, fmt.Errorf("redact: %w", err)
	}
	size := int64(after.BytesPerFrame) * int64(after.NumberOfFrames)
	fill, err := newRegionFill(described, after, -1, regions, size, options)
	if err != nil {
		return false, err
	}
	rec := newFrameRecoder(described, after, encoder)

	if inFile {
		// Left in the file, the frames are decoded, filled and coded as
		// the value is written, and nothing is read here. The attributes
		// the coder sets are those it sets for any frame of the image, so
		// a frame of zeros is coded for them, which also finds here a coder
		// that will not take the image.
		_, coded, err := rec.code(ctx, 0, make([]byte, after.BytesPerFrame))
		if err != nil {
			return false, err
		}
		pending := &pendingRedaction{
			ref: ref, vr: dataelem.OB, before: ds.cloneWithoutPixelData(), infoBefore: info,
			compression: compression, compressed: true,
			view: described, infoAfter: after,
			extended: ds.extendedOffsetTable(),
			fills:    []*regionFill{fill},
			recode:   rec,
		}
		elem.SetVR(dataelem.OB)
		elem.SetValue(pending.stream())
		ds.Remove(tag.New(0x7FE0, 0x0001)) // the Extended Offset Table, which no longer applies
		ds.Remove(tag.New(0x7FE0, 0x0002))
		ds.describeCoded(coded, info, "")
		return true, nil
	}

	// The stored frames, found in the stored bytes without copying them
	// (a frame cut into several fragments is joined, one at a time).
	src := bytes.NewReader(stored)
	items, err := encaps.ItemRanges(src, 0, int64(len(stored)))
	if err != nil {
		return false, err
	}
	extended, err := ds.extendedOffsetTable()(src)
	if err != nil {
		return false, fmt.Errorf("redact: %w", err)
	}
	ranges, err := encaps.FrameRanges(src, items, extended, info.NumberOfFrames)
	if err != nil {
		return false, fmt.Errorf("redact: %w", err)
	}
	storedFrame := func(i int) []byte {
		if parts := ranges[i]; len(parts) == 1 {
			return stored[parts[0].Offset : parts[0].Offset+parts[0].Length]
		}
		var joined []byte
		for _, part := range ranges[i] {
			joined = append(joined, stored[part.Offset:part.Offset+part.Length]...)
		}
		return joined
	}

	// The result is written as it is coded, by the encapsulator every coder
	// writes with. Its room is the stored size, which a lossless coding of
	// nearly the same samples comes close to (a filled region codes
	// smaller). Its Basic Offset Table is empty, as it is when the image is
	// left in the file and coded as it is written, before the offsets are
	// known: the two give the same bytes.
	n := info.NumberOfFrames
	enc := compress.NewFrameEncapsulator(n, 1, uint64(len(stored)))
	var last *Dataset
	for i := 0; i < n; i++ {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		frame, err := decompressPixelFrameContext(ctx, compression, storedFrame(i), info)
		if err != nil {
			return false, fmt.Errorf("redact: decoding %s frame %d: %w", compression, i, err)
		}
		if len(frame) < after.BytesPerFrame {
			return false, fmt.Errorf("redact: frame %d decodes to %d bytes and a frame is %d", i, len(frame), after.BytesPerFrame)
		}
		frame = frame[:after.BytesPerFrame]
		fill.apply(frame, int64(i)*int64(after.BytesPerFrame))
		recodeStep()
		var coded []byte
		if coded, last, err = rec.code(ctx, i, frame); err != nil {
			return false, err
		}
		recodeStep()
		if err := enc.Add(coded); err != nil {
			return false, fmt.Errorf("redact: %w", err)
		}
		recodeStep()
	}
	encapsulated, err := enc.Bytes(false)
	if err != nil {
		return false, fmt.Errorf("redact: %w", err)
	}

	// Everything that can fail has; from here the data set changes.
	// The result is handed over, not copied: it is not shared.
	replaceElement(ds, pixelDataTag, dataelem.OB, encapsulated)
	ds.Remove(tag.New(0x7FE0, 0x0001)) // the Extended Offset Table, which no longer applies
	ds.Remove(tag.New(0x7FE0, 0x0002))
	ds.describeCoded(last, info, "")
	return true, nil
}

// frameRecoder codes the decoded, filled frames of an image again, one at a
// time, with the library's coder for the syntax it was stored in.
type frameRecoder struct {
	encoder PixelEncoder
	// one is the decoded image's attributes as one frame, and vr the VR of
	// its native Pixel Data.
	one *Dataset
	vr  dataelem.VR
}

// newFrameRecoder is the recoder of the image described (decoded) and
// after, with encoder.
func newFrameRecoder(described *Dataset, after *PixelDataInfo, encoder PixelEncoder) *frameRecoder {
	one := described.Clone()
	one.Remove(tag.New(0x0028, 0x0008))
	vr := dataelem.OB
	if after.BitsAllocated > 8 {
		vr = dataelem.OW
	}
	return &frameRecoder{encoder: encoder, one: one, vr: vr}
}

// code codes frame i, counted from 0, and returns its codestream and the
// data set it was coded in, without its pixels: the attributes the coder
// set.
func (r *frameRecoder) code(ctx context.Context, i int, frame []byte) ([]byte, *Dataset, error) {
	last := r.one.Clone()
	_ = last.Add(dataelem.NewDataElement(pixelDataTag, r.vr, frame))
	if err := r.encoder.EncodeInPlaceContext(ctx, last, EncoderParams{}); err != nil {
		return nil, nil, fmt.Errorf("redact: coding frame %d as %s again: %w", i, r.encoder.Name, err)
	}
	coded, err := codedFrame(last)
	if err != nil {
		return nil, nil, fmt.Errorf("redact: frame %d: %w", i, err)
	}
	// Only the coded bytes stay: the decoded frame and the data set that
	// held it are let go before the next frame is decoded.
	return coded, last.cloneWithoutPixelData(), nil
}

// codedFrame returns the codestream of a one-frame data set a coder has
// just encapsulated, one fragment as every coder here writes it, without
// copying it.
func codedFrame(one *Dataset) ([]byte, error) {
	elem, ok := one.Get(pixelDataTag)
	if !ok {
		return nil, fmt.Errorf("the coder left no Pixel Data")
	}
	value, err := extractBytesValue(elem)
	if err != nil {
		return nil, err
	}
	src := bytes.NewReader(value)
	items, err := encaps.ItemRanges(src, 0, int64(len(value)))
	if err != nil {
		return nil, err
	}
	if len(items) != 2 {
		return nil, fmt.Errorf("the coder wrote %d fragments for one frame", len(items)-1)
	}
	return value[items[1].Offset : items[1].Offset+items[1].Length], nil
}

// recodeStep is called at each step of a frame's recoding: once it is
// decoded and filled, once it is coded, and once its codestream is in the
// result. It does nothing; a test sets it to weigh what is held there.
var recodeStep = func() {}
