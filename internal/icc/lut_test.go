package icc_test

import (
	"encoding/binary"
	"errors"
	"math"
	"runtime"
	"testing"

	"github.com/amrshadid/go-dicom/internal/icc"
	"github.com/amrshadid/go-dicom/internal/icctest"
)

// tableProfiles are the profiles of lookup tables icctest builds, each of
// the device its matrix profile describes.
var tableProfiles = []struct {
	name string
	data func() []byte
	gray bool
	// pulled is a PCS to device table that is not the inverse of the
	// device to PCS one (ModularXYZ pulls each channel toward the mean).
	pulled bool
}{
	{name: "lut16 Lab", data: icctest.Lut16Lab},
	{name: "lut8 XYZ", data: icctest.Lut8XYZ},
	{name: "modular XYZ", data: icctest.ModularXYZ, pulled: true},
	{name: "modular gray Lab", data: icctest.GrayLab, gray: true},
	{name: "float XYZ", data: icctest.FloatXYZ, pulled: true},
	{name: "float Lab", data: icctest.FloatLab},
	{name: "float gray Lab", data: icctest.FloatGrayLab, gray: true},
}

// TestTablesAgreeWithTheMatrix: each profile of lookup tables takes device
// values to the XYZ its matrix profile does, to within what its grid
// holds, and its PCS to device table takes that XYZ back to the device
// values; it converts into sRGB within a few levels of the matrix profile.
// The tables' own agreement with Little CMS is checked through JPEG XL
// (compress/jpegxl TestReferenceColor).
func TestTablesAgreeWithTheMatrix(t *testing.T) {
	matrix, err := icc.Parse(icctest.Matrix())
	if err != nil {
		t.Fatal(err)
	}
	srgbTF := func(x float64) float64 {
		if x < 0.04045 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	for _, c := range tableProfiles {
		p, err := icc.Parse(c.data())
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if !p.Tables || !p.Destination() || !p.FromTable() || p.Gray != c.gray {
			t.Fatalf("%s read as %+v", c.name, p)
		}
		worstXYZ, worstBack := 0.0, 0.0
		for _, v := range [][3]float64{{0.2, 0.5, 0.8}, {0.9, 0.1, 0.4}, {0.5, 0.5, 0.5}, {1, 1, 1}, {0.05, 0.3, 0.6}, {0.7, 0.7, 0.2}} {
			if c.gray {
				v = [3]float64{v[0], v[0], v[0]}
			}
			got := p.ToXYZ(v)
			var want [3]float64
			if c.gray {
				// The gray model is sRGB's transfer function.
				y := srgbTF(v[0])
				want = [3]float64{y * icc.D50[0], y, y * icc.D50[2]}
			} else {
				want = matrix.ToXYZ(v)
			}
			for i := range 3 {
				worstXYZ = math.Max(worstXYZ, math.Abs(got[i]-want[i]))
			}
			if c.pulled {
				continue
			}
			back := p.FromXYZ(got)
			n := 3
			if c.gray {
				n = 1
			}
			for i := range n {
				worstBack = math.Max(worstBack, math.Abs(back[i]-v[i]))
			}
		}
		t.Logf("%s: XYZ within %.4f, back within %.4f", c.name, worstXYZ, worstBack)
		// What a grid of 9 or 17 points holds: the way back crosses cells
		// at the gamut's edge, where the grid's values are clipped.
		if worstXYZ > 0.005 || worstBack > 0.05 {
			t.Errorf("%s: XYZ off by %.4f, the way back by %.4f", c.name, worstXYZ, worstBack)
		}

		// Rendered into sRGB, as a DICOM picture's profile is.
		tr, err := icc.NewTransform(p, icc.SRGB, c.gray)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		ref, _ := icc.NewTransform(matrix, icc.SRGB, false)
		for _, px := range [][3]byte{{40, 120, 200}, {250, 10, 90}, {128, 128, 128}, {255, 255, 255}, {0, 0, 0}} {
			if c.gray {
				if got := int(tr.Gray(px[0])); math.Abs(float64(got)-float64(px[0])) > 2 {
					t.Errorf("%s: gray %d rendered as %d; the profile is sRGB's curve", c.name, px[0], got)
				}
				continue
			}
			got, want := px, px
			tr.RGB(got[:])
			ref.RGB(want[:])
			for i := range 3 {
				if d := int(got[i]) - int(want[i]); d < -3 || d > 3 {
					t.Errorf("%s: %v rendered as %v; the matrix profile gives %v", c.name, px, got, want)
					break
				}
			}
		}
	}
}

// TestTablesMalformed: a table profile cut short anywhere, or with any
// byte changed, is an error or a profile that converts, never a panic, and
// a table that claims a huge grid is refused before anything is allocated
// for it.
func TestTablesMalformed(t *testing.T) {
	for _, c := range tableProfiles {
		good := c.data()
		for n := 0; n < len(good); n += 1 + n/64 {
			cut := append([]byte(nil), good[:n]...)
			if n >= 4 {
				binary.BigEndian.PutUint32(cut, uint32(n))
			}
			use(icc.Parse(cut))
		}
		for i := 128; i < len(good); i += 1 + i/256 {
			bad := append([]byte(nil), good...)
			bad[i] ^= 0xA5
			use(icc.Parse(bad))
		}
	}
	// A lutAtoBType of a 255-point grid on three inputs, its data absent.
	huge := []byte("mAB \x00\x00\x00\x00\x03\x03\x00\x00")
	huge = binary.BigEndian.AppendUint32(huge, 32)    // B curves
	huge = binary.BigEndian.AppendUint32(huge, 0)     // matrix
	huge = binary.BigEndian.AppendUint32(huge, 0)     // M curves
	huge = binary.BigEndian.AppendUint32(huge, 32+36) // CLUT
	huge = binary.BigEndian.AppendUint32(huge, 32+36+20)
	ident := icc.ParaTag(0, 1)
	huge = append(huge, ident...)
	huge = append(huge, ident...)
	huge = append(huge, ident...)
	huge = append(huge, 255, 255, 255, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 2, 0, 0, 0)
	huge = append(huge, ident...)
	huge = append(huge, ident...)
	huge = append(huge, ident...)
	var m0, m1 runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m0)
	_, err := icc.Parse(icc.Assemble(0x04300000, "scnr", "RGB ", "XYZ ", []icc.Tag{{Sig: "A2B0", Data: huge}}))
	runtime.ReadMemStats(&m1)
	if !errors.Is(err, icc.ErrUnsupported) {
		t.Errorf("a grid of 255 points on three inputs: %v", err)
	}
	if grown := m1.TotalAlloc - m0.TotalAlloc; grown > 1<<20 {
		t.Errorf("refusing it allocated %d bytes", grown)
	}
}

// use converts a few colors through a profile that parsed, so a table that
// reads but does not hold together panics here if it can.
func use(p *icc.Profile, err error) {
	if err != nil {
		return
	}
	for _, v := range [][3]float64{{0, 0, 0}, {1, 1, 1}, {0.3, 0.6, 0.9}, {-1, 2, 0.5}} {
		p.ToXYZ(v)
		if p.Destination() {
			p.FromXYZ(v)
		}
	}
	if tr, err := icc.NewTransform(p, icc.SRGB, p.Gray); err == nil {
		px := []byte{1, 128, 255}
		tr.RGB(px)
		tr.Gray(77)
	}
}

// FuzzParse parses any bytes as a profile and converts colors through what
// parses: errors, never a panic.
func FuzzParse(f *testing.F) {
	for _, c := range tableProfiles {
		f.Add(c.data())
	}
	f.Add(icctest.Matrix())
	f.Add(icc.Builtin(icc.SRGB, true))
	f.Fuzz(func(t *testing.T, data []byte) {
		use(icc.Parse(data))
	})
}
