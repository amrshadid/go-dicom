package icc

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// build lays out a profile of the tags given, in order, with a header of
// version, class, space and pcs.
func build(version byte, class, space, pcs string, tags ...[2]any) []byte {
	offset := 128 + 4 + 12*len(tags)
	var table, data bytes.Buffer
	_ = binary.Write(&table, binary.BigEndian, uint32(len(tags)))
	for _, t := range tags {
		for (offset+data.Len())%4 != 0 {
			data.WriteByte(0)
		}
		body := t[1].([]byte)
		table.WriteString(t[0].(string))
		_ = binary.Write(&table, binary.BigEndian, uint32(offset+data.Len()))
		_ = binary.Write(&table, binary.BigEndian, uint32(len(body)))
		data.Write(body)
	}
	h := make([]byte, 128)
	binary.BigEndian.PutUint32(h, uint32(128+table.Len()+data.Len()))
	h[8] = version
	copy(h[12:], class)
	copy(h[16:], space)
	copy(h[20:], pcs)
	copy(h[36:], "acsp")
	return append(append(h, table.Bytes()...), data.Bytes()...)
}

func fixed(v float64) []byte {
	b := make([]byte, 4)
	binary.BigEndian.PutUint32(b, uint32(int32(math.Round(v*65536))))
	return b
}

func xyzTag(x, y, z float64) []byte {
	out := []byte("XYZ \x00\x00\x00\x00")
	return append(append(append(out, fixed(x)...), fixed(y)...), fixed(z)...)
}

func paraTag(fn uint16, params ...float64) []byte {
	b := []byte("para\x00\x00\x00\x00\x00\x00\x00\x00")
	binary.BigEndian.PutUint16(b[8:], fn)
	for _, p := range params {
		b = append(b, fixed(p)...)
	}
	return b
}

// rgbTags are the matrix tags of sRGB with curve as each tone curve.
func rgbTags(curve []byte) [][2]any {
	return [][2]any{
		{"rXYZ", xyzTag(0.4361, 0.2225, 0.0139)},
		{"gXYZ", xyzTag(0.3851, 0.7169, 0.0971)},
		{"bXYZ", xyzTag(0.1431, 0.0606, 0.7141)},
		{"rTRC", curve}, {"gTRC", curve}, {"bTRC", curve},
	}
}

// TestBuiltinColorants: the D50 colorants of the built-in sRGB are those
// Bruce Lindbloom publishes for sRGB adapted to D50 by Bradford, to within
// what his D50 of 0.96422, 1, 0.82521 against the ICC's 0.9642, 1, 0.8249
// moves them, and the
// colorants of every built-in space add up to D50, as relative
// colorimetric needs.
func TestBuiltinColorants(t *testing.T) {
	p, err := Parse(Builtin(SRGB, false))
	if err != nil {
		t.Fatal(err)
	}
	want := [3][3]float64{
		{0.4360747, 0.3850649, 0.1430804},
		{0.2225045, 0.7168786, 0.0606169},
		{0.0139322, 0.0971045, 0.7141733},
	}
	for i := range 3 {
		for j := range 3 {
			if math.Abs(p.Matrix[i][j]-want[i][j]) > 3e-4 {
				t.Errorf("sRGB colorant [%d][%d] is %.6f; want %.6f", i, j, p.Matrix[i][j], want[i][j])
			}
		}
	}
	for _, s := range Spaces {
		for _, gray := range []bool{false, true} {
			p, err := Parse(Builtin(s, gray))
			if err != nil {
				t.Fatalf("%s (gray %v): %v", s, gray, err)
			}
			if p.Gray != gray || p.Version != 2 || p.Class != "mntr" {
				t.Errorf("%s (gray %v) reads as %+v", s, gray, p)
			}
			if gray {
				continue
			}
			for row := range 3 {
				sum := p.Matrix[row][0] + p.Matrix[row][1] + p.Matrix[row][2]
				if math.Abs(sum-d50[row]) > 3e-4 {
					t.Errorf("%s: row %d of the colorants adds to %.5f; D50 is %.4f", s, row, sum, d50[row])
				}
			}
		}
	}
	if Builtin("cmyk", false) != nil {
		t.Error("a space not built in gave a profile")
	}
}

// TestIdentity: each built-in space converted into itself leaves every
// sample within one level of what it was, gray and color.
func TestIdentity(t *testing.T) {
	for _, s := range Spaces {
		for _, gray := range []bool{false, true} {
			src, _ := Parse(Builtin(s, gray))
			tr, err := NewTransform(src, s, gray)
			if err != nil {
				t.Fatal(err)
			}
			for v := range 256 {
				if gray {
					if got := int(tr.Gray(uint8(v))); got < v-1 || got > v+1 {
						t.Errorf("%s gray %d became %d", s, v, got)
					}
					continue
				}
				px := []byte{uint8(v), uint8(255 - v), uint8(v / 2)}
				tr.rgb(px)
				for c, want := range []int{v, 255 - v, v / 2} {
					if got := int(px[c]); got < want-1 || got > want+1 {
						t.Errorf("%s: channel %d of %d became %d", s, c, want, got)
					}
				}
			}
			if !gray && !tr.Identity() {
				t.Errorf("%s into itself is not found to be the identity", s)
			}
		}
	}
}

// TestSRGBIntoDisplayP3: the sRGB primaries land where CSS Color 4 puts
// them in Display P3: red at color(display-p3 0.9175 0.2003 0.1386),
// green at 0.4584 0.9853 0.2983 and blue at 0 0 0.9596, to within a level.
func TestSRGBIntoDisplayP3(t *testing.T) {
	src, _ := Parse(Builtin(SRGB, false))
	tr, err := NewTransform(src, DisplayP3, false)
	if err != nil {
		t.Fatal(err)
	}
	if tr.Identity() {
		t.Fatal("sRGB into Display P3 is taken for the identity")
	}
	cases := []struct{ in, want [3]float64 }{
		{[3]float64{255, 0, 0}, [3]float64{0.9175, 0.2003, 0.1386}},
		{[3]float64{0, 255, 0}, [3]float64{0.4584, 0.9853, 0.2983}},
		{[3]float64{0, 0, 255}, [3]float64{0, 0, 0.9596}},
		{[3]float64{255, 255, 255}, [3]float64{1, 1, 1}},
		{[3]float64{0, 0, 0}, [3]float64{0, 0, 0}},
	}
	for _, c := range cases {
		px := []byte{byte(c.in[0]), byte(c.in[1]), byte(c.in[2])}
		tr.RGB(px)
		for i := range 3 {
			if d := math.Abs(float64(px[i]) - c.want[i]*255); d > 1 {
				t.Errorf("sRGB %v: channel %d is %d; want %.1f", c.in, i, px[i], c.want[i]*255)
			}
		}
	}
	// And back: Display P3 red is outside sRGB, clipped.
	p3, _ := Parse(Builtin(DisplayP3, false))
	back, _ := NewTransform(p3, SRGB, false)
	px := []byte{255, 0, 0}
	back.RGB(px)
	if px[0] != 255 || px[1] != 0 || px[2] != 0 {
		t.Errorf("Display P3 red in sRGB is %v; want 255,0,0 clipped", px)
	}
}

// TestCurves: each kind of tone curve evaluates as ICC.1 defines it.
func TestCurves(t *testing.T) {
	type curveCase struct {
		name string
		tag  []byte
		f    func(x float64) float64
	}
	srgb := func(x float64) float64 {
		if x < 0.04045 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	table := []byte("curv\x00\x00\x00\x00\x00\x00\x00\x03\x00\x00\x40\x00\xff\xff")
	cases := []curveCase{
		{"identity", []byte("curv\x00\x00\x00\x00\x00\x00\x00\x00"), func(x float64) float64 { return x }},
		{"gamma 2.2", []byte("curv\x00\x00\x00\x00\x00\x00\x00\x01\x02\x33"), func(x float64) float64 { return math.Pow(x, 563.0/256) }},
		{"table", table, func(x float64) float64 {
			if x < 0.5 {
				return x * 2 * 0x4000 / 65535.0
			}
			return (0x4000 + (x-0.5)*2*(65535-0x4000)) / 65535
		}},
		{"para 0", paraTag(0, 1.8), func(x float64) float64 { return math.Pow(x, 1.8) }},
		{"para 1", paraTag(1, 2.0, 1.25, -0.25), func(x float64) float64 {
			if x >= 0.2 {
				v := 1.25*x - 0.25
				return v * v
			}
			return 0
		}},
		{"para 2", paraTag(2, 2.0, 1.25, -0.25, 0.1), func(x float64) float64 {
			if x >= 0.2 {
				v := 1.25*x - 0.25
				return math.Min(1, v*v+0.1)
			}
			return 0.1
		}},
		{"para 3 (sRGB)", paraTag(3, 2.4, 1/1.055, 0.055/1.055, 1/12.92, 0.04045), srgb},
		{"para 4", paraTag(4, 2.4, 1/1.055, 0.055/1.055, 1/12.92, 0.04045, 0.01, 0.02), func(x float64) float64 {
			if x >= 0.04045 {
				return math.Min(1, math.Pow((x+0.055)/1.055, 2.4)+0.01)
			}
			return x/12.92 + 0.02
		}},
	}
	for _, c := range cases {
		curve, err := readCurve(c.tag, "test")
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		for i := 0; i <= 100; i++ {
			x := float64(i) / 100
			if got, want := curve.Eval(x), c.f(x); math.Abs(got-want) > 2e-4 {
				t.Errorf("%s at %.2f is %.5f; want %.5f", c.name, x, got, want)
				break
			}
		}
	}
}

// TestParseKinds: version 4 profiles with parametric curves and a gray
// profile read; profiles of lookup tables, of CMYK, of a device link, of
// version 5, and an RGB profile of Lab PCS are unsupported, not guessed.
func TestParseKinds(t *testing.T) {
	srgbPara := paraTag(3, 2.4, 1/1.055, 0.055/1.055, 1/12.92, 0.04045)
	v4 := build(4, "mntr", "RGB ", "XYZ ", append(rgbTags(srgbPara),
		[2]any{"wtpt", xyzTag(0.9642, 1, 0.8249)},
		[2]any{"chad", append([]byte("sf32\x00\x00\x00\x00"), bytes.Repeat(fixed(1), 9)...)})...)
	p, err := Parse(v4)
	if err != nil {
		t.Fatalf("a version 4 profile: %v", err)
	}
	if p.WhitePoint == nil || p.Adaptation == nil || p.Version != 4 {
		t.Errorf("version 4 profile read as %+v", p)
	}
	// It is sRGB, so into sRGB it is the identity, within a level.
	tr, err := NewTransform(p, SRGB, false)
	if err != nil {
		t.Fatal(err)
	}
	for v := 0; v < 256; v += 5 {
		px := []byte{byte(v), byte(v), byte(v)}
		tr.rgb(px)
		if d := int(px[1]) - v; d < -1 || d > 1 {
			t.Errorf("a v4 sRGB profile's gray %d came out %v", v, px)
		}
	}
	if _, err := Parse(build(2, "scnr", "GRAY", "XYZ ", [2]any{"kTRC", paraTag(0, 1)})); err != nil {
		t.Errorf("a gray input profile: %v", err)
	}

	lut := []byte("mft2\x00\x00\x00\x00")
	for name, data := range map[string][]byte{
		"lookup tables":   build(2, "scnr", "RGB ", "Lab ", [2]any{"A2B0", lut}),
		"tables + matrix": build(4, "mntr", "RGB ", "XYZ ", append(rgbTags(srgbPara), [2]any{"A2B0", lut})...),
		"CMYK":            build(2, "prtr", "CMYK", "Lab "),
		"output CMYK":     build(2, "mntr", "CMYK", "Lab "),
		"device link":     build(4, "link", "RGB ", "RGB "),
		"version 5":       build(5, "mntr", "RGB ", "XYZ ", rgbTags(srgbPara)...),
		"Lab PCS matrix":  build(2, "mntr", "RGB ", "Lab ", rgbTags(srgbPara)...),
		"no matrix":       build(2, "mntr", "RGB ", "XYZ "),
		"para type 5":     build(4, "mntr", "RGB ", "XYZ ", rgbTags(paraTag(5, 1, 1, 1, 1, 1, 1, 1, 1))...),
		"sf32 curve":      build(4, "mntr", "RGB ", "XYZ ", rgbTags([]byte("sf32\x00\x00\x00\x00\x00\x00\x00\x00"))...),
	} {
		if _, err := Parse(data); !errors.Is(err, ErrUnsupported) {
			t.Errorf("%s: got %v; want ErrUnsupported", name, err)
		}
	}
	// A gray profile does not convert a color picture.
	g, _ := Parse(Builtin(SRGB, true))
	if _, err := NewTransform(g, SRGB, false); !errors.Is(err, ErrUnsupported) {
		t.Errorf("a gray profile for a color picture: %v", err)
	}
	if _, err := NewTransform(g, "cmyk", true); err == nil {
		t.Error("a destination not built in was taken")
	}
}

// TestMalformed: a profile cut short anywhere, and one whose counts,
// offsets and lengths point past its end or ask for huge tables, is an
// error, without a panic and without allocating for what it claims.
func TestMalformed(t *testing.T) {
	good := Builtin(SRGB, false)
	for n := 0; n < len(good); n++ {
		cut := append([]byte(nil), good[:n]...)
		if n >= 4 {
			binary.BigEndian.PutUint32(cut, uint32(n)) // claims only what is there
		}
		if _, err := Parse(cut); err == nil && n < len(good)-3 {
			t.Errorf("a profile cut to %d of %d bytes parsed", n, len(good))
		}
	}
	// Every byte flipped in turn: errors, not panics.
	for i := range good {
		bad := append([]byte(nil), good...)
		bad[i] ^= 0xFF
		if p, err := Parse(bad); err == nil {
			for _, gray := range []bool{false, true} {
				if tr, err := NewTransform(p, SRGB, gray); err == nil {
					px := []byte{1, 128, 255}
					tr.RGB(px)
					tr.Gray(77)
				}
			}
		}
	}

	huge := func(mutate func(b []byte)) []byte {
		b := append([]byte(nil), good...)
		mutate(b)
		return b
	}
	var m0, m1 runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m0)
	cases := map[string][]byte{
		"tag count":        huge(func(b []byte) { binary.BigEndian.PutUint32(b[128:], 0xFFFFFFFF) }),
		"size":             huge(func(b []byte) { binary.BigEndian.PutUint32(b, 0xFFFFFFFF) }),
		"tag offset":       huge(func(b []byte) { binary.BigEndian.PutUint32(b[132+4:], 0xFFFFFFF0) }),
		"tag length":       huge(func(b []byte) { binary.BigEndian.PutUint32(b[132+8:], 0xFFFFFFF0) }),
		"curve count huge": build(2, "mntr", "RGB ", "XYZ ", rgbTags([]byte("curv\x00\x00\x00\x00\xff\xff\xff\xff\x00\x00"))...),
		"curve count long": build(2, "mntr", "RGB ", "XYZ ", rgbTags([]byte("curv\x00\x00\x00\x00\x00\x00\x10\x00\x00\x00"))...),
		"para short":       build(4, "mntr", "RGB ", "XYZ ", rgbTags(paraTag(4, 2.4))...),
		"gamma 0":          build(2, "mntr", "RGB ", "XYZ ", rgbTags([]byte("curv\x00\x00\x00\x00\x00\x00\x00\x01\x00\x00"))...),
		"para gamma 0":     build(4, "mntr", "RGB ", "XYZ ", rgbTags(paraTag(0, 0))...),
		"XYZ short":        build(2, "mntr", "RGB ", "XYZ ", append([][2]any{{"rXYZ", []byte("XYZ \x00\x00\x00\x00")}}, rgbTags(paraTag(0, 1))...)...),
		"singular":         build(2, "mntr", "RGB ", "XYZ ", [2]any{"rXYZ", xyzTag(0, 0, 0)}, [2]any{"gXYZ", xyzTag(0, 0, 0)}, [2]any{"bXYZ", xyzTag(0, 0, 0)}, [2]any{"rTRC", paraTag(0, 1)}, [2]any{"gTRC", paraTag(0, 1)}, [2]any{"bTRC", paraTag(0, 1)}),
		"no acsp":          huge(func(b []byte) { copy(b[36:], "xxxx") }),
	}
	for name, data := range cases {
		if _, err := Parse(data); err == nil {
			t.Errorf("%s: parsed", name)
		}
	}
	runtime.ReadMemStats(&m1)
	if grown := m1.TotalAlloc - m0.TotalAlloc; grown > 4<<20 {
		t.Errorf("parsing the malformed profiles allocated %d bytes", grown)
	}
}

// TestSystemProfiles parses the profiles the system has, where it has the
// usual folder of them: the RGB matrix ones read, and the others are
// unsupported rather than wrong. Nothing of them is kept in the module.
func TestSystemProfiles(t *testing.T) {
	files, _ := filepath.Glob("/System/Library/ColorSync/Profiles/*.icc")
	files2, _ := filepath.Glob("/usr/share/color/icc/*/*.icc")
	files = append(files, files2...)
	if len(files) == 0 {
		t.Skip("no system ICC profiles here")
	}
	read := 0
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		p, err := Parse(data)
		if err != nil {
			if !errors.Is(err, ErrUnsupported) {
				t.Errorf("%s: %v", filepath.Base(f), err)
			}
			continue
		}
		read++
		if _, err := NewTransform(p, SRGB, p.Gray); err != nil {
			t.Errorf("%s: %v", filepath.Base(f), err)
		}
		if strings.HasPrefix(filepath.Base(f), "sRGB") && !p.Gray {
			tr, _ := NewTransform(p, SRGB, false)
			for v := 0; v < 256; v++ {
				px := []byte{byte(v), byte(v), byte(v)}
				tr.rgb(px)
				for c := range 3 {
					if d := int(px[c]) - v; d < -1 || d > 1 {
						t.Fatalf("%s gray %d came out %v in the built-in sRGB", filepath.Base(f), v, px)
					}
				}
			}
		}
	}
	t.Logf("%d of %d system profiles read", read, len(files))
}

func BenchmarkRGB(b *testing.B) {
	src, _ := Parse(Builtin(AdobeRGB, false))
	tr, _ := NewTransform(src, SRGB, false)
	px := make([]byte, 4*1024*1024)
	for i := range px {
		px[i] = byte(i * 7)
	}
	b.SetBytes(int64(len(px)))
	for b.Loop() {
		for i := 0; i < len(px); i += 4 {
			tr.RGB(px[i : i+3])
		}
	}
}
