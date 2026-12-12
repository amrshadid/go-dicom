// Copyright 2026 Go DICOM authors. See LICENSE file for details.

package jpegxl

import "fmt"

// Features is what a codestream's frames use, read from the image header
// and every frame header without decoding the frames: what a viewer, a
// validator or an error message can name before any pixel is decoded.
type Features struct {
	// Animation reports that the image header declares an animation.
	Animation bool
	// Frames counts the frames shown: one for a still image, one for each
	// frame with a duration in an animation. DecodeOptions.Frame picks one.
	Frames int
	// Layers reports frames drawn onto the image over others: cropped to a
	// part of it, blended with another frame, or not shown themselves.
	Layers bool
	// Patches, Splines and Noise report frames that use them (ISO/IEC
	// 18181-1 K.3, K.5 and K.6).
	Patches, Splines, Noise bool
	// Lossy reports a frame coded with VarDCT or in XYB, so the samples are
	// not exactly those the encoder was given.
	Lossy bool
	// ICCProfile reports that the image's color is described by an ICC
	// profile rather than by an enumerated color encoding.
	ICCProfile bool
	// Transfer names the transfer function of an enumerated color encoding:
	// "sRGB", "linear", "BT.709", "PQ", "HLG", "DCI", "gamma", or "" for an
	// ICC profile or one the header leaves unknown.
	Transfer string
	// FloatExtraChannels reports an extra channel coded as floating point.
	FloatExtraChannels bool
}

// transferName names the transfer function of hd's color encoding.
func transferName(hd *header) string {
	if hd.wantICC {
		return ""
	}
	if hd.haveGamma {
		return "gamma"
	}
	switch hd.transfer {
	case tfSRGB:
		return "sRGB"
	case tfLinear:
		return "linear"
	case tf709:
		return "BT.709"
	case tfPQ:
		return "PQ"
	case tfHLG:
		return "HLG"
	case tfDCI:
		return "DCI"
	}
	return ""
}

// readFeatures reads every frame header of the codestream br is positioned
// in, after the image header, skipping each frame through its table of
// contents.
func readFeatures(br *bitReader, cs []byte, hd *header) (Features, error) {
	f := Features{
		Animation:  hd.haveAnimation,
		ICCProfile: hd.wantICC,
		Transfer:   transferName(hd),
		Lossy:      hd.xybEncoded,
	}
	for _, ec := range hd.extra {
		if ec.depth.floatSample {
			f.FloatExtraChannels = true
		}
	}
	br.zeroPadToByte()
	if hd.havePreview {
		fh, err := readFrameHeader(br, hd, hd.previewW, hd.previewH)
		if err != nil {
			return f, err
		}
		if _, err := sectionReaders(br, cs, fh); err != nil {
			return f, err
		}
	}
	for frames := 0; ; frames++ {
		if frames >= maxFrames {
			return f, fmt.Errorf("jpegxl: more than %d frames", maxFrames)
		}
		fh, err := readFrameHeader(br, hd, hd.width, hd.height)
		if err != nil {
			return f, err
		}
		if _, err := sectionReaders(br, cs, fh); err != nil {
			return f, err
		}
		f.Patches = f.Patches || fh.flags&flagPatches != 0
		f.Splines = f.Splines || fh.flags&flagSplines != 0
		f.Noise = f.Noise || fh.flags&flagNoise != 0
		f.Lossy = f.Lossy || !fh.modular
		if fh.frameType == frameRegular || fh.frameType == frameSkipProgressive {
			shown := fh.isLast || fh.duration > 0
			if shown {
				f.Frames++
			}
			partial := fh.haveCrop && (fh.x0 != 0 || fh.y0 != 0 ||
				fh.widthUp != int(hd.width) || fh.heightUp != int(hd.height))
			if !shown || partial || fh.blend.mode != blendReplace {
				f.Layers = true
			}
			for _, b := range fh.ecBlend {
				if b.mode != blendReplace {
					f.Layers = true
				}
			}
		}
		if fh.isLast {
			return f, nil
		}
		br.zeroPadToByte()
	}
}
