// Copyright 2026 Go DICOM authors. See LICENSE file for details.

package jpegxl

import (
	"context"
	"fmt"

	"github.com/amrshadid/go-dicom/internal/ctxcheck"
)

// UnsupportedError reports a valid JPEG XL feature this decoder does not
// implement, as distinct from a corrupt stream.
type UnsupportedError struct {
	Feature string
}

func (e *UnsupportedError) Error() string {
	return "jpegxl: unsupported feature: " + e.Feature
}

func unsupported(format string, args ...any) error {
	return &UnsupportedError{Feature: fmt.Sprintf(format, args...)}
}

// Config is what the image header says, available without decoding the
// pixels.
type Config struct {
	Width, Height int
	// BitDepth is the bits per sample of the color channels.
	BitDepth int
	// FloatSamples reports samples coded as floating point.
	FloatSamples bool
	// ColorChannels is 1 for grayscale and 3 for color.
	ColorChannels int
	// ExtraChannels counts the extra channels (alpha and others).
	ExtraChannels int
	// HasAlpha reports that one of the extra channels is alpha.
	HasAlpha bool
	// XYB reports that the image is coded in the XYB color space, which is
	// only used for lossy coding.
	XYB bool
}

// Image is a decoded image: integer samples, one plane per channel, rows
// top to bottom.
type Image struct {
	Config
	// Planes holds ColorChannels color planes (gray, or red, green and blue)
	// followed by the extra channels, each Width*Height samples in the range
	// 0 to 2^BitDepth-1 (an extra channel at its own depth, ExtraBitDepth).
	Planes [][]int32
	// ExtraBitDepth is the bits per sample of each extra channel.
	ExtraBitDepth []int
	// Lossless reports that every frame was coded in modular mode without
	// XYB, so the samples are exactly those the encoder was given.
	Lossless bool
}

// DecodeConfig reads the image header of a codestream or container.
func DecodeConfig(data []byte) (Config, error) {
	cs, err := codestream(data)
	if err != nil {
		return Config{}, err
	}
	hd, err := readHeader(newBitReader(cs))
	if err != nil {
		return Config{}, err
	}
	return hd.config(), nil
}

func (hd *header) config() Config {
	c := Config{
		Width: int(hd.width), Height: int(hd.height),
		BitDepth: int(hd.depth.bits), FloatSamples: hd.depth.floatSample,
		ColorChannels: 3, ExtraChannels: len(hd.extra), XYB: hd.xybEncoded,
	}
	if hd.colorSpace == csGrey {
		c.ColorChannels = 1
	}
	for _, ec := range hd.extra {
		if ec.typ == ecAlpha {
			c.HasAlpha = true
		}
	}
	return c
}

// Decode decodes a JPEG XL codestream or container (ISO/IEC 18181-1 and -2)
// to integer samples.
func Decode(data []byte) (*Image, error) {
	return DecodeContext(context.Background(), data)
}

// DecodeContext is Decode, stopped once ctx is done: it returns ctx's error,
// as errors.Is reports it, and no image. It looks before each frame, each
// LF group and each pass group, between the inverse modular transforms, and
// before a frame is rendered, so a large image stops within a group's time
// of the cancel. An image of one group, 1024 by 1024 samples at most, is
// looked at only around it.
func DecodeContext(ctx context.Context, data []byte) (*Image, error) {
	check := ctxcheck.New(ctx)
	if err := check.Now(); err != nil {
		return nil, err
	}
	cs, err := codestream(data)
	if err != nil {
		return nil, err
	}
	br := newBitReader(cs)
	hd, err := readHeader(br)
	if err != nil {
		return nil, err
	}
	if hd.depth.floatSample {
		return nil, unsupported("floating point samples")
	}
	cfg := hd.config()
	if uint64(cfg.ColorChannels+cfg.ExtraChannels)*uint64(hd.width)*uint64(hd.height) > maxSamples {
		return nil, fmt.Errorf("jpegxl: image of %d x %d with %d channels is too large", hd.width, hd.height, cfg.ColorChannels+cfg.ExtraChannels)
	}
	br.zeroPadToByte()
	if hd.havePreview {
		// The preview is a complete frame of its own; its sections are
		// skipped through the TOC.
		fh, err := readFrameHeader(br, hd, hd.previewW, hd.previewH)
		if err != nil {
			return nil, err
		}
		if _, err := sectionReaders(br, cs, fh); err != nil {
			return nil, err
		}
	}
	st := &decodeState{hd: hd, check: check}
	for frames := 0; ; frames++ {
		if frames >= maxFrames {
			return nil, fmt.Errorf("jpegxl: more than %d frames", maxFrames)
		}
		if err := check.Now(); err != nil {
			return nil, err
		}
		fh, err := readFrameHeader(br, hd, hd.width, hd.height)
		if err != nil {
			return nil, err
		}
		fr, err := decodeFrame(br, cs, st, fh)
		if err != nil {
			if check.Err() != nil {
				return nil, check.Err()
			}
			return nil, err
		}
		done, err := st.compose(fh, fr)
		if err != nil {
			return nil, err
		}
		if done {
			img, err := st.output()
			if err != nil {
				return nil, err
			}
			img.Config = cfg
			return img, nil
		}
		br.zeroPadToByte()
	}
}
