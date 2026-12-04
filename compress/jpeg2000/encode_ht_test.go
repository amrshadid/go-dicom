package jpeg2000

import (
	"encoding/binary"
	"fmt"
	"math/rand"
	"os/exec"
	"testing"
)

// Tests of the HTJ2K encoder: EncodeWithOptions and EncodeLossy with
// HighThroughput, and RPCL. Lossless is held to equality through this
// package's decoder and through OpenJPEG's, which reads HT from 2.5 on and
// shares nothing with the encoder; the codestream is held to what DICOM's
// HTJ2K transfer syntaxes and T.814 ask of it.

// htEncodeForms are the lossless forms the tests write.
var htEncodeForms = map[string]EncodeOptions{
	"HT":      {HighThroughput: true},
	"HT RPCL": {HighThroughput: true, RPCL: true},
}

// TestHTEncodeIsLossless: the depths, signs, sizes, component counts and
// contents of TestEncodeIsLossless come back exactly, in both forms.
func TestHTEncodeIsLossless(t *testing.T) {
	random := rand.New(rand.NewSource(814))
	sizes := [][2]int{{1, 1}, {1, 5}, {5, 1}, {2, 2}, {3, 7}, {16, 16}, {33, 65}, {130, 70}}
	for _, depth := range []int{1, 8, 12, 15, 16} {
		for _, signed := range []bool{false, true} {
			lo, hi := sampleRange(Component{Signed: signed, Depth: depth})
			span := int64(hi) - int64(lo) + 1
			contents := map[string]func(c, x, y int) int32{
				"noise at full range": func(int, int, int) int32 { return lo + int32(random.Int63n(span)) },
				"a gradient": func(c, x, y int) int32 {
					return lo + int32((int64(x)*31+int64(y)*17+int64(c)*5)%span)
				},
				"extremes side by side": func(_, x, y int) int32 {
					if (x+y)%2 == 0 {
						return lo
					}
					return hi
				},
				"flat": func(int, int, int) int32 { return lo },
			}
			for name, value := range contents {
				for _, size := range sizes {
					for _, components := range []int{1, 3} {
						img := testImage(size[0], size[1], components, depth, signed, value)
						for form, options := range htEncodeForms {
							label := fmt.Sprintf("%s, %s %dx%dx%d at %d bits signed=%v",
								form, name, size[0], size[1], components, depth, signed)
							data, err := EncodeWithOptions(img, options)
							if err != nil {
								t.Fatalf("%s: %v", label, err)
							}
							c, err := ParseCodestream(data)
							if err != nil {
								t.Fatalf("%s: %v", label, err)
							}
							decoded, err := Decode(c)
							if err != nil {
								t.Fatalf("%s: %v", label, err)
							}
							sameImage(t, label, decoded, img)
						}
					}
				}
			}
		}
	}
}

// TestHTEncodeWritesWhatItSays: Rsiz bit 14, a CAP declaring Part 15 with a
// reversible HT-only Ccap15, the HT code-block style, the progression, and
// for RPCL one tile-part for each resolution, in order, each the length the
// TLM marker gives it.
func TestHTEncodeWritesWhatItSays(t *testing.T) {
	random := rand.New(rand.NewSource(202))
	img := testImage(300, 200, 3, 12, false, func(int, int, int) int32 { return int32(random.Intn(4096)) })
	for form, options := range htEncodeForms {
		data, err := EncodeWithOptions(img, options)
		if err != nil {
			t.Fatal(err)
		}
		c, err := ParseCodestream(data)
		if err != nil {
			t.Fatal(err)
		}
		if rsiz := binary.BigEndian.Uint16(data[6:]); rsiz != 0x4000 {
			t.Errorf("%s: Rsiz 0x%04X, want 0x4000", form, rsiz)
		}
		if !c.HasHTCapabilities || c.HTCapabilities&0xC020 != 0 {
			t.Errorf("%s: CAP declared=%v Ccap15=0x%04X, want HT-only and reversible", form, c.HasHTCapabilities, c.HTCapabilities)
		}
		if c.Coding.BlockStyle != BlockStyleHT || c.Coding.Wavelet != Wavelet53Reversible || c.Coding.Layers != 1 {
			t.Errorf("%s: coding style %+v", form, c.Coding)
		}
		want, parts := ProgressionLRCP, 1
		if options.RPCL {
			want, parts = ProgressionRPCL, c.Coding.Levels+1
		}
		if c.Coding.Progression != want || len(c.TileParts) != parts {
			t.Errorf("%s: progression %d in %d tile-parts, want %d in %d", form, c.Coding.Progression, len(c.TileParts), want, parts)
		}
		for i, part := range c.TileParts {
			if part.Tile != 0 || part.Index != i {
				t.Errorf("%s: tile-part %d is tile %d part %d", form, i, part.Tile, part.Index)
			}
		}
		if options.RPCL {
			checkTLM(t, data, len(c.TileParts))
		}
		packets, err := c.ReadTilePackets(0)
		if err != nil {
			t.Fatal(err)
		}
		if packets.BytesRead != packets.TileBytes {
			t.Errorf("%s: the packets account for %d of the tile's %d bytes", form, packets.BytesRead, packets.TileBytes)
		}
	}
}

// checkTLM finds the TLM segment in a main header and requires it to list
// parts tile-parts whose lengths are those of the SOT segments that follow.
func checkTLM(t *testing.T, data []byte, parts int) {
	t.Helper()
	be := binary.BigEndian
	var lengths []uint32
	at := 2
	for at+4 <= len(data) {
		m, n := be.Uint16(data[at:]), int(be.Uint16(data[at+2:]))
		if m == markerSOT {
			break
		}
		if m == markerTLM {
			if data[at+4] != 0 || data[at+5] != 0x40 || (n-4)%4 != 0 {
				t.Fatalf("TLM Ztlm %d Stlm 0x%02X length %d", data[at+4], data[at+5], n)
			}
			for i := at + 6; i < at+2+n; i += 4 {
				lengths = append(lengths, be.Uint32(data[i:]))
			}
		}
		at += 2 + n
	}
	if len(lengths) != parts {
		t.Fatalf("TLM lists %d tile-parts, want %d", len(lengths), parts)
	}
	for i, want := range lengths {
		if be.Uint16(data[at:]) != markerSOT {
			t.Fatalf("tile-part %d: no SOT where TLM puts it", i)
		}
		if got := be.Uint32(data[at+6:]); got != want {
			t.Errorf("tile-part %d: Psot %d, TLM %d", i, got, want)
		}
		at += int(want)
	}
	if be.Uint16(data[at:]) != markerEOC {
		t.Error("the tile-parts TLM lists do not end at EOC")
	}
}

// TestHTEncodeCompresses: HT is a little larger than Part 1's coder
// and still compresses a smooth image several times over.
func TestHTEncodeCompresses(t *testing.T) {
	img := smoothImage(256, 256, 1, 12, false)
	data, err := EncodeWithOptions(img, EncodeOptions{HighThroughput: true})
	if err != nil {
		t.Fatal(err)
	}
	if raw := 256 * 256 * 2; len(data)*2 > raw {
		t.Errorf("a smooth 12-bit image of %d bytes took %d", raw, len(data))
	}
}

// TestHTEncodeLossyMeetsItsTarget: a ratio and a PSNR are met with HT
// blocks, irreversibly, and the codestream says HT and irreversible.
func TestHTEncodeLossyMeetsItsTarget(t *testing.T) {
	img := smoothImage(160, 120, 3, 8, false)
	raw := float64(160 * 120 * 3)
	for _, options := range []LossyOptions{{Ratio: 10, HighThroughput: true}, {PSNR: 42, HighThroughput: true}} {
		data, err := EncodeLossy(img, options)
		if err != nil {
			t.Fatal(err)
		}
		c, err := ParseCodestream(data)
		if err != nil {
			t.Fatal(err)
		}
		if c.Coding.BlockStyle != BlockStyleHT || !c.HasHTCapabilities || c.HTCapabilities&0x0020 == 0 {
			t.Errorf("%+v: block style 0x%02X, Ccap15 0x%04X", options, c.Coding.BlockStyle, c.HTCapabilities)
		}
		got := psnrImages(img, lossyDecode(t, data))
		switch {
		case options.Ratio > 0 && float64(len(data)) > raw/options.Ratio:
			t.Errorf("ratio %g: %d bytes for %g", options.Ratio, len(data), raw)
		case options.Ratio > 0 && float64(len(data)) < 0.9*raw/options.Ratio:
			t.Errorf("ratio %g: %d bytes, well under the %g allowed", options.Ratio, len(data), raw/options.Ratio)
		case options.PSNR > 0 && got < options.PSNR:
			t.Errorf("PSNR %g: decoded at %.2f dB", options.PSNR, got)
		}
	}
}

// TestHTEncodeLossyRefuses: HT blocks are not cut short, so there is no
// reversible lossy HT and no layers.
func TestHTEncodeLossyRefuses(t *testing.T) {
	img := smoothImage(32, 32, 1, 8, false)
	for _, options := range []LossyOptions{
		{Ratio: 10, HighThroughput: true, Reversible: true},
		{Ratio: 10, HighThroughput: true, Layers: 3},
	} {
		if _, err := EncodeLossy(img, options); err == nil {
			t.Errorf("%+v was encoded", options)
		}
	}
}

// TestPartOneIsUnchangedByHT: without HighThroughput nothing in the
// codestream mentions Part 15.
func TestPartOneIsUnchangedByHT(t *testing.T) {
	img := smoothImage(70, 50, 1, 12, false)
	data, err := Encode(img)
	if err != nil {
		t.Fatal(err)
	}
	c, err := ParseCodestream(data)
	if err != nil {
		t.Fatal(err)
	}
	if binary.BigEndian.Uint16(data[6:]) != 0 || c.HasHTCapabilities || c.Coding.BlockStyle != 0 || len(c.TileParts) != 1 {
		t.Errorf("a Part 1 codestream with Rsiz 0x%04X, CAP %v, block style 0x%02X, %d tile-parts",
			binary.BigEndian.Uint16(data[6:]), c.HasHTCapabilities, c.Coding.BlockStyle, len(c.TileParts))
	}
}

// TestOpenJPEGDecodesWhatHTEncodeWrites is the HT encoder's outside check:
// OpenJPEG returns every sample of a lossless HT codestream, in both forms,
// and a lossy one within a step of this package's decoder.
func TestOpenJPEGDecodesWhatHTEncodeWrites(t *testing.T) {
	if _, err := exec.LookPath("opj_decompress"); err != nil {
		t.Skip("opj_decompress is not on PATH")
	}
	requireOpenJPEG(t)
	random := rand.New(rand.NewSource(15445))
	checked := 0
	for _, depth := range []int{1, 8, 12, 16} {
		for _, signed := range []bool{false, true} {
			lo, hi := sampleRange(Component{Signed: signed, Depth: depth})
			span := int64(hi) - int64(lo) + 1
			for _, size := range [][2]int{{1, 1}, {3, 7}, {65, 63}, {200, 130}} {
				for _, components := range []int{1, 3} {
					img := testImage(size[0], size[1], components, depth, signed,
						func(int, int, int) int32 { return lo + int32(random.Int63n(span)) })
					for form, options := range htEncodeForms {
						data, err := EncodeWithOptions(img, options)
						if err != nil {
							t.Fatal(err)
						}
						label := fmt.Sprintf("%s %dx%dx%d at %d bits signed=%v", form, size[0], size[1], components, depth, signed)
						planes := decodeWithOpenJPEG(t, t.TempDir(), data, components)
						for c := range img.Components {
							for i, v := range img.Components[c] {
								if i >= len(planes[c]) || planes[c][i] != v {
									t.Fatalf("%s: component %d sample %d differs from OpenJPEG's", label, c, i)
								}
							}
						}
						checked++
					}
				}
			}
		}
	}
	for _, options := range []LossyOptions{{Ratio: 10, HighThroughput: true}, {PSNR: 40, HighThroughput: true}} {
		img := smoothImage(97, 61, 3, 8, false)
		data, err := EncodeLossy(img, options)
		if err != nil {
			t.Fatal(err)
		}
		compareWithOpenJPEG(t, fmt.Sprintf("lossy HT %+v", options), data)
		checked++
	}
	t.Logf("OpenJPEG returned the samples of %d HT codestreams the encoder wrote", checked)
}
