package dataset

import (
	"context"
	"fmt"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/internal/pixelcodec"
)

// JPEG 2000 Part 2 Multi-component (1.2.840.10008.1.2.4.92 and .93) lets a
// multi-frame image be one codestream: "the frames are treated as
// components" of it, so that a multiple component transformation can
// decorrelate them, and if component collections are used "each Fragment
// shall contain encoded data from a single component collection" (PS3.5
// A.4.4). Such Pixel Data has fewer codestreams than frames, and a fragment
// is then neither a frame nor necessarily a whole codestream.

// isJPEG2000Part2 reports whether syntax is one of the two Part 2 syntaxes.
func isJPEG2000Part2(syntax string) bool {
	return syntax == compress.JPEG2000Part2MCLossless || syntax == compress.JPEG2000Part2MC
}

// part2VolumeFrames decodes Pixel Data in a Part 2 syntax whose codestreams
// hold several frames each, and returns the frames' samples in order. It
// returns nil, nil when each frame is a codestream of its own, which the
// ordinary frame path decodes.
func part2VolumeFrames(ctx context.Context, encData *compress.EncapsulatedData, info *PixelDataInfo) ([]byte, error) {
	if encData == nil || info.NumberOfFrames <= 1 {
		return nil, nil
	}
	streams, err := pixelcodec.Part2Codestreams(encData.Fragments)
	if err != nil || len(streams) == info.NumberOfFrames {
		return nil, nil
	}
	if len(streams) > info.NumberOfFrames {
		return nil, fmt.Errorf("the pixel data holds %d JPEG 2000 codestreams for %d frames",
			len(streams), info.NumberOfFrames)
	}
	decoder := compress.NewJPEG2000Decompressor()
	var out []byte
	frames := 0
	for i, stream := range streams {
		// The header is held to the data set before anything is decoded,
		// as each frame's is on the ordinary path: here its components are
		// a whole number of frames rather than one frame's samples.
		header, err := decoder.FrameHeader(stream)
		if err != nil {
			return nil, fmt.Errorf("failed to decode JPEG 2000 codestream %d: %w", i, err)
		}
		if info.SamplesPerPixel < 1 || header.Components%info.SamplesPerPixel != 0 {
			return nil, fmt.Errorf("JPEG 2000 codestream %d has %d components, not frames of %d samples",
				i, header.Components, info.SamplesPerPixel)
		}
		held := header
		held.Components = info.SamplesPerPixel
		if err := held.Check(info.Columns, info.Rows, info.SamplesPerPixel, info.BitsAllocated); err != nil {
			return nil, fmt.Errorf("JPEG 2000 codestream %d: %w", i, err)
		}
		frames += header.Components / info.SamplesPerPixel
		if frames > info.NumberOfFrames {
			return nil, fmt.Errorf("the pixel data's JPEG 2000 codestreams hold more than its %d frames",
				info.NumberOfFrames)
		}
		decoded, err := decoder.DecompressVolumeContext(ctx, stream, info.SamplesPerPixel, info.BitsAllocated,
			info.BitsStored, info.PixelRepresentation)
		if err != nil {
			return nil, fmt.Errorf("failed to decode JPEG 2000 codestream %d: %w", i, err)
		}
		for _, frame := range decoded {
			if err := checkFrameSize(frame, info); err != nil {
				return nil, err
			}
			out = append(out, frame...)
		}
	}
	if frames != info.NumberOfFrames {
		return nil, fmt.Errorf("the pixel data's JPEG 2000 codestreams hold %d frames and Number of Frames is %d",
			frames, info.NumberOfFrames)
	}
	return out, nil
}
