package jpeg2000

import (
	"bytes"
	"encoding/binary"
	"testing"
)

// part2Sources are the images DICOM's Part 2 syntaxes carry a frame of:
// grayscale at 8 and 16 bits, signed, and color.
func part2Sources() map[string]*Image {
	return map[string]*Image{
		"8-bit gray":         ppmSource(1, 8),
		"16-bit gray":        ppmSource(1, 16),
		"12-bit signed gray": testImage(45, 38, 1, 12, true, func(c, x, y int) int32 { return int32((x*97+y*31)%4096 - 2048) }),
		"8-bit color":        ppmSource(3, 8),
	}
}

// TestPart2EncodeIsPart1WithPart2Rsiz proves what EncodeOptions.Part2 and
// LossyOptions.Part2 write: the codestream written without them, byte for
// byte, but for Rsiz, which declares Part 2 and no extension; and that it
// decodes, exactly when lossless.
func TestPart2EncodeIsPart1WithPart2Rsiz(t *testing.T) {
	for name, img := range part2Sources() {
		color := len(img.Components) == 3
		for _, lossless := range []bool{true, false} {
			var part1, part2 []byte
			var err error
			if lossless {
				part1, err = EncodeWithOptions(img, EncodeOptions{NoComponentTransform: !color})
				if err == nil {
					part2, err = EncodeWithOptions(img, EncodeOptions{NoComponentTransform: !color, Part2: true})
				}
			} else {
				part1, err = EncodeLossy(img, LossyOptions{NoComponentTransform: !color, Ratio: 6})
				if err == nil {
					part2, err = EncodeLossy(img, LossyOptions{NoComponentTransform: !color, Ratio: 6, Part2: true})
				}
			}
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if got := binary.BigEndian.Uint16(part2[6:]); got != rsizPart2 {
				t.Errorf("%s: Rsiz %04X, want %04X", name, got, rsizPart2)
			}
			if len(part1) != len(part2) || !bytes.Equal(part1[:6], part2[:6]) || !bytes.Equal(part1[8:], part2[8:]) {
				t.Errorf("%s, lossless %v: the Part 2 codestream differs from Part 1's beyond Rsiz", name, lossless)
			}
			got := decodeStream(t, part2)
			if lossless {
				samePlanes(t, got, img.Components)
			}
		}
	}
	if _, err := EncodeWithOptions(ppmSource(1, 8), EncodeOptions{Part2: true, HighThroughput: true}); err == nil {
		t.Error("a Part 2 codestream with HT code-blocks was written")
	}
	if _, err := EncodeLossy(ppmSource(1, 8), LossyOptions{Part2: true, HighThroughput: true, Ratio: 5}); err == nil {
		t.Error("a lossy Part 2 codestream with HT code-blocks was written")
	}
}

// TestOpenJPEGDecodesPart2Encode proves OpenJPEG reads what Part2 writes:
// the lossless codestreams to the image exactly, and the lossy ones exactly
// as it reads the same codestream declared Part 1, and up to 12 bits to the
// samples this package decodes within one, compareWithOpenJPEG's tolerance
// for the 9/7 wavelet. At 16 bits OpenJPEG's own 9/7 filter is off by more
// than that (#360), Part 1 or Part 2.
func TestOpenJPEGDecodesPart2Encode(t *testing.T) {
	requireOpenJPEG(t)
	for name, img := range part2Sources() {
		color := len(img.Components) == 3
		lossless, err := EncodeWithOptions(img, EncodeOptions{NoComponentTransform: !color, Part2: true})
		if err != nil {
			t.Fatal(err)
		}
		for c, plane := range decodeWithOpenJPEG(t, t.TempDir(), lossless, len(img.Components)) {
			for i, v := range plane {
				if v != img.Components[c][i] {
					t.Fatalf("%s: OpenJPEG decodes component %d sample %d to %d, want %d", name, c, i, v, img.Components[c][i])
				}
			}
		}
		lossy, err := EncodeLossy(img, LossyOptions{NoComponentTransform: !color, Ratio: 6, Part2: true})
		if err != nil {
			t.Fatal(err)
		}
		part1, err := EncodeLossy(img, LossyOptions{NoComponentTransform: !color, Ratio: 6})
		if err != nil {
			t.Fatal(err)
		}
		n := len(img.Components)
		want := decodeWithOpenJPEG(t, t.TempDir(), part1, n)
		for c, plane := range decodeWithOpenJPEG(t, t.TempDir(), lossy, n) {
			for i, v := range plane {
				if v != want[c][i] {
					t.Fatalf("%s, lossy: OpenJPEG decodes the Part 2 codestream to %d at %d, the Part 1 one to %d",
						name, v, i, want[c][i])
				}
			}
		}
		if img.Depths[0] <= 12 {
			compareWithOpenJPEG(t, name+", lossy", lossy)
		}
	}
}
