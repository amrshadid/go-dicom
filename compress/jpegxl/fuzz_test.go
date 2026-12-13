// Copyright 2026 Go DICOM authors. See LICENSE file for details.

package jpegxl

import (
	"os"
	"path/filepath"
	"testing"
)

// addFixtureSeeds seeds a fuzz target with every committed fixture.
func addFixtureSeeds(f *testing.F) {
	files, _ := filepath.Glob(filepath.Join("testdata", "*.jxl"))
	for _, name := range files {
		data, err := os.ReadFile(name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(data)
	}
	f.Add([]byte{0xFF, 0x0A})
	f.Add(containerSignature)
}

// lowerLimits shrinks the size limits for the duration of a fuzz run. At the
// real limits a mutated header may properly ask for half a gigabyte, and a
// few of those in parallel workers starve the fuzzer; the code paths are the
// same at any limit.
func lowerLimits(f *testing.F) {
	px, sm := maxPixels, maxSamples
	maxPixels, maxSamples = 1<<20, 1<<21
	f.Cleanup(func() { maxPixels, maxSamples = px, sm })
}

// FuzzDecode feeds arbitrary bytes to Decode. Whatever the input, decoding
// must return an image or an error: no panic, no hang, and allocation
// bounded by the size limits rather than by numbers in the stream.
func FuzzDecode(f *testing.F) {
	addFixtureSeeds(f)
	for _, c := range chromaCases {
		f.Add(chromaCodestream(f, c)) // Modular chroma subsampling
	}
	lowerLimits(f)
	f.Fuzz(func(t *testing.T, data []byte) {
		if fl, err := DecodeFloat(data); err == nil {
			for _, p := range fl.Planes {
				if len(p) != fl.Width*fl.Height {
					t.Fatalf("float plane of %d samples for %d x %d", len(p), fl.Width, fl.Height)
				}
			}
		}
		img, err := Decode(data)
		if err != nil {
			return
		}
		if len(img.Planes) != img.ColorChannels+img.ExtraChannels {
			t.Fatalf("%d planes for %d color and %d extra channels", len(img.Planes), img.ColorChannels, img.ExtraChannels)
		}
		for i, p := range img.Planes {
			if p == nil && i >= img.ColorChannels && img.ExtraBitDepth[i-img.ColorChannels] == 0 {
				continue // a floating point extra channel
			}
			if len(p) != img.Width*img.Height {
				t.Fatalf("plane of %d samples for %d x %d", len(p), img.Width, img.Height)
			}
		}
	})
}

// FuzzUnpredictICC feeds arbitrary bytes to the ICC profile stream's
// decoder, seeded with the stream of a committed fixture: an error or a
// profile of the size the stream declares, no panic.
func FuzzUnpredictICC(f *testing.F) {
	data, err := os.ReadFile(filepath.Join("testdata", "color_rgb_icc_romm.jxl"))
	if err != nil {
		f.Fatal(err)
	}
	cs, err := codestream(data)
	if err != nil {
		f.Fatal(err)
	}
	hd, err := readHeader(newBitReader(cs))
	if err != nil || len(hd.icc) == 0 {
		f.Fatalf("no ICC stream in the fixture: %v", err)
	}
	f.Add(hd.icc)
	f.Add([]byte{0x80, 0x01, 0x00})
	f.Fuzz(func(t *testing.T, enc []byte) {
		out, err := unpredictICC(enc)
		if err != nil {
			return
		}
		pos := 0
		if size := iccVarInt(enc, &pos); uint64(len(out)) != size {
			t.Fatalf("profile of %d bytes, the stream says %d", len(out), size)
		}
	})
}

// FuzzDecodeConfig checks the header parser alone the same way.
func FuzzDecodeConfig(f *testing.F) {
	addFixtureSeeds(f)
	lowerLimits(f)
	f.Fuzz(func(t *testing.T, data []byte) {
		cfg, err := DecodeConfig(data)
		if err != nil {
			return
		}
		if cfg.Width <= 0 || cfg.Height <= 0 || uint64(cfg.Width)*uint64(cfg.Height) > maxPixels {
			t.Fatalf("accepted a %d x %d image", cfg.Width, cfg.Height)
		}
	})
}
