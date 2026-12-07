package multiframe_test

import (
	"math"
	"strconv"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/multiframe"
	"github.com/amrshadid/go-dicom/tag"
)

// stored16 is the 16-bit value at g,e of the enhanced image: at the top level,
// or in the shared Unassigned Converted Attributes. The second result is
// false when it is in neither.
func stored16(t *testing.T, enh *dataset.Dataset, g, e uint16) (uint16, bool) {
	t.Helper()
	places := []*dataset.Dataset{enh}
	for _, shared := range items(t, enh, 0x5200, 0x9229) {
		places = append(places, shared.Items(tag.New(0x0020, 0x9170))...)
	}
	for _, ds := range places {
		if el, ok := ds.Get(tag.New(g, e)); ok {
			b, _ := el.Bytes()
			if len(b) != 2 {
				t.Fatalf("(%04X,%04X) holds %d bytes", g, e, len(b))
			}
			return uint16(b[0]) | uint16(b[1])<<8, true
		}
	}
	return 0, false
}

// TestMonochrome1WindowKeepsItsPrecision: the inverted Window Center is
// written as a Decimal String of at most 16 characters (PS3.5 Table 6.2-1)
// with as many significant digits as fit, the rendering dataelem gives DS,
// so 65535 - 1.2345678901234 + 1 is not cut to ten digits.
func TestMonochrome1WindowKeepsItsPrecision(t *testing.T) {
	var frames []*dataset.Dataset
	for i := 1; i <= 2; i++ {
		frames = append(frames, synth(t, image{class: multiframe.MR.ClassicSOPClass(), modality: "MR", photometric: "MONOCHROME1",
			z: float64(i), number: i, stored: 16, window: `1.2345678901234\500`, samples: []uint16{0, 1, 2, 3, 4, uint16(i)}}))
	}
	enh, err := multiframe.ToEnhanced(frames, multiframe.Options{})
	if err != nil {
		t.Fatal(err)
	}
	voi := items(t, items(t, enh, 0x5200, 0x9229)[0], 0x0028, 0x9132)
	if len(voi) != 1 {
		t.Fatalf("Frame VOI LUT %v", voi)
	}
	got := get(voi[0], 0x0028, 0x1050)
	f, err := strconv.ParseFloat(got, 64)
	want := 65535 - 1.2345678901234 + 1
	if err != nil || len(got) > 16 || math.Abs(f-want) > 1e-10 {
		t.Errorf("Window Center %q, want %v in at most 16 characters", got, want)
	}
}

// TestMonochrome1Inverts32BitSamples:a MONOCHROME1 image of 32 bits
// allocated is inverted sample by sample, each of four bytes, and not as
// pairs of 16-bit halves.
func TestMonochrome1Inverts32BitSamples(t *testing.T) {
	var frames []*dataset.Dataset
	for i := 1; i <= 2; i++ {
		frames = append(frames, synth(t, image{class: multiframe.MR.ClassicSOPClass(), modality: "MR", photometric: "MONOCHROME1",
			z: float64(i), number: i, stored: 20, allocated: 32, samples: []uint16{0, 1, 100, 4095, 65535, uint16(i)}}))
	}
	enh, err := multiframe.ToEnhanced(frames, multiframe.Options{})
	if err != nil {
		t.Fatal(err)
	}
	px := pixels(t, enh)
	const top = 1<<20 - 1
	want := []uint32{top, top - 1, top - 100, top - 4095, top - 65535, top - 1, top, top - 1, top - 100, top - 4095, top - 65535, top - 2}
	if len(px) != 4*len(want) {
		t.Fatalf("%d bytes of pixel data, want %d", len(px), 4*len(want))
	}
	for i, w := range want {
		if got := uint32(px[4*i]) | uint32(px[4*i+1])<<8 | uint32(px[4*i+2])<<16 | uint32(px[4*i+3])<<24; got != w {
			t.Errorf("sample %d is %d, want %d", i, got, w)
		}
	}
}

// TestMonochrome1InvertsPixelPadding:Pixel Padding Value (0028,0120) and
// Pixel Padding Range Limit (0028,0121) are values of the stored samples
// (PS3.3 C.7.5.1.1.2), so when MONOCHROME1 samples are inverted they are
// inverted with them, and still mark the padded samples. Each keeps its
// role: for MONOCHROME1 the Value is the greater of the two, for MONOCHROME2
// the lesser, which inverting both gives.
func TestMonochrome1InvertsPixelPadding(t *testing.T) {
	for _, c := range []struct {
		name                 string
		signed               bool
		padding              []uint16
		wantValue, wantLimit uint16
	}{
		{"unsigned", false, []uint16{4095, 4000}, 0, 95},
		// Two's complement: 2047 becomes -2048, 2000 becomes -2001.
		{"signed", true, []uint16{2047, 2000}, 0xF800, 0xF82F},
	} {
		t.Run(c.name, func(t *testing.T) {
			var frames []*dataset.Dataset
			for i := 1; i <= 2; i++ {
				frames = append(frames, synth(t, image{class: multiframe.MR.ClassicSOPClass(), modality: "MR", photometric: "MONOCHROME1",
					z: float64(i), number: i, stored: 12, signed: c.signed, padding: c.padding, samples: []uint16{0, 1, 2, 3, 4, uint16(i)}}))
			}
			enh, err := multiframe.ToEnhanced(frames, multiframe.Options{})
			if err != nil {
				t.Fatal(err)
			}
			if v, ok := stored16(t, enh, 0x0028, 0x0120); !ok || v != c.wantValue {
				t.Errorf("Pixel Padding Value %#04x (present %v), want %#04x", v, ok, c.wantValue)
			}
			if v, ok := stored16(t, enh, 0x0028, 0x0121); !ok || v != c.wantLimit {
				t.Errorf("Pixel Padding Range Limit %#04x (present %v), want %#04x", v, ok, c.wantLimit)
			}
		})
	}
}
