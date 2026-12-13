package pmap_test

import (
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/codes"
	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/pmap"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/volume"
)

// TestFloat32MapIsWrittenInPositionOrderAndReadBack: planes and sources given
// in a shuffled order are written sorted along the normal; each frame is the
// source's own frame (by its SOP Instance UID), holds exactly the values given
// and maps by the mapping given, in memory and after a file.
func TestFloat32MapIsWrittenInPositionOrderAndReadBack(t *testing.T) {
	src := series(t)
	order := []int{3, 0, 4, 2, 1}
	var shuffled []*dataset.Dataset
	for _, i := range order {
		shuffled = append(shuffled, src[i])
	}
	planes := f32Planes(src)
	var given []pmap.Plane
	for _, i := range order {
		given = append(given, planes[i])
	}
	ds, err := pmap.New(shuffled, given, options())
	if err != nil {
		t.Fatal(err)
	}
	for name, d := range map[string]*dataset.Dataset{"in memory": ds, "after a file": roundTrip(t, ds)} {
		m, err := pmap.Read(d)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(m.Issues) != 0 {
			t.Errorf("%s: issues %v", name, m.Issues)
		}
		if m.Sample != "float32" || len(m.Frames) != slices || m.Rows != rows || m.Columns != cols {
			t.Fatalf("%s: %s %d frames %dx%d", name, m.Sample, len(m.Frames), m.Rows, m.Columns)
		}
		if m.ContentLabel != "ADC_MAP" {
			t.Errorf("%s: label %q", name, m.ContentLabel)
		}
		for k := 0; k < slices; k++ {
			f := m.Frames[k]
			if f.Geometry == nil || math.Abs(f.Geometry.Position[2]-slicePosition(k)[2]) > 1e-6 || math.Abs(f.Geometry.Position[0]-slicePosition(k)[0]) > 1e-6 {
				t.Errorf("%s: frame %d at %v, want %v", name, k, f.Geometry, slicePosition(k))
			}
			if len(f.Sources) != 1 || f.Sources[0].SOPInstanceUID != sopInstance(src[k]) {
				t.Errorf("%s: frame %d sources %v, want the SOP Instance UID of slice %d", name, k, f.Sources, k)
			}
			if len(f.Mappings) != 1 || f.Mappings[0].Units != adc().Units || f.Mappings[0].Quantity != adc().Quantity {
				t.Errorf("%s: frame %d mappings %+v", name, k, f.Mappings)
			}
			stored, err := m.Stored(k)
			if err != nil {
				t.Fatal(err)
			}
			real, err := m.RealWorld(k)
			if err != nil {
				t.Fatal(err)
			}
			for i := range stored {
				if stored[i] != float64(value(k, i)) {
					t.Fatalf("%s: frame %d value %d = %v, want %v", name, k, i, stored[i], value(k, i))
				}
				if real[i] != stored[i] {
					t.Fatalf("%s: frame %d real world value %d = %v for stored %v; the mapping of a float map is the identity", name, k, i, real[i], stored[i])
				}
			}
		}
		m0 := m.Frames[0].Mappings[0]
		if m0.Slope != 1 || m0.Intercept != 0 || m0.First != float64(value(0, 0)) || m0.Last != float64(value(slices-1, rows*cols-1)) {
			t.Errorf("%s: mapping %+v; First and Last are the lowest and highest values", name, m0)
		}
	}
}

func sopInstance(ds *dataset.Dataset) string { return ds.TextOrEmpty(tag.New(0x0008, 0x0018)) }

func TestDoubleAndIntegerMaps(t *testing.T) {
	src := series(t)
	var f64, u16, i16 []pmap.Plane
	for k, s := range src {
		a := make([]float64, rows*cols)
		b := make([]uint16, rows*cols)
		c := make([]int16, rows*cols)
		for i := range a {
			a[i] = math.Pi*float64(k) + float64(i)/7 - 100
			b[i] = uint16(1000*k + i)
			c[i] = int16(i - 90 - 100*k)
		}
		f64 = append(f64, pmap.Plane{Source: s, Float64: a})
		u16 = append(u16, pmap.Plane{Source: s, Uint16: b})
		i16 = append(i16, pmap.Plane{Source: s, Int16: c})
	}
	o := options()
	ds, err := pmap.New(src, f64, o)
	if err != nil {
		t.Fatal(err)
	}
	m, err := pmap.Read(roundTrip(t, ds))
	if err != nil || m.Sample != "float64" {
		t.Fatalf("float64: %v %v", err, m)
	}
	got, _ := m.Stored(2)
	for i, v := range f64[2].Float64 {
		if got[i] != v {
			t.Fatalf("float64 value %d = %v, want %v", i, got[i], v)
		}
	}

	o.Mapping.Slope, o.Mapping.Intercept = 0.25, -10
	for name, planes := range map[string][]pmap.Plane{"uint16": u16, "int16": i16} {
		ds, err := pmap.New(src, planes, o)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		m, err := pmap.Read(roundTrip(t, ds))
		if err != nil || m.Sample != name {
			t.Fatalf("%s: %v %v", name, err, m)
		}
		for k := range src {
			stored, _ := m.Stored(k)
			real, err := m.RealWorld(k)
			if err != nil {
				t.Fatal(err)
			}
			for i := range stored {
				if real[i] != 0.25*stored[i]-10 {
					t.Fatalf("%s: frame %d value %d: real %v for stored %v", name, k, i, real[i], stored[i])
				}
			}
		}
		mp := m.Frames[0].Mappings[0]
		if name == "int16" && (mp.First != -90-400 || mp.Last != float64(rows*cols-1-90)) {
			t.Errorf("int16 First and Last %v %v", mp.First, mp.Last)
		}
	}

	// Integer pixels compress losslessly in the syntaxes that are lossless.
	for _, syntax := range []string{compress.DeflatedImageFrameCompression, compress.RLELossless, compress.JPEGLSLossless, compress.JPEG2000Lossless} {
		o := o
		o.TransferSyntax = syntax
		ds, err := pmap.New(src, u16, o)
		if err != nil {
			t.Fatalf("%s: %v", syntax, err)
		}
		if got := ds.TransferSyntaxUID(); got != syntax {
			t.Fatalf("transfer syntax %s, want %s", got, syntax)
		}
		m, err := pmap.Read(roundTrip(t, ds))
		if err != nil {
			t.Fatal(err)
		}
		stored, err := m.Stored(3)
		if err != nil {
			t.Fatalf("%s: %v", syntax, err)
		}
		for i := range stored {
			if stored[i] != float64(u16[3].Uint16[i]) {
				t.Fatalf("%s: value %d = %v, want %v", syntax, i, stored[i], u16[3].Uint16[i])
			}
		}
	}
}

func TestPerFrameMappingsAndGeometryOnly(t *testing.T) {
	src := series(t)
	planes := f32Planes(src)
	other := adc()
	other.Label, other.Explanation = "SCALED", "scaled"
	other.Slope = 2
	planes[1].Mapping = &other
	ds, err := pmap.New(src, planes, options())
	if err != nil {
		t.Fatal(err)
	}
	m, err := pmap.Read(roundTrip(t, ds))
	if err != nil {
		t.Fatal(err)
	}
	for k, want := range []string{"ADC", "SCALED", "ADC", "ADC", "ADC"} {
		if len(m.Frames[k].Mappings) != 1 || m.Frames[k].Mappings[0].Label != want {
			t.Errorf("frame %d mappings %+v, want label %s", k, m.Frames[k].Mappings, want)
		}
	}
	if r, _ := m.RealWorld(1); r[3] != 2*float64(value(1, 3)) {
		t.Errorf("frame 1 real world value %v", r[3])
	}

	// Planes with no source image, placed by their geometry: the sources only
	// give the patient, the study and the Frame of Reference.
	var explicit []pmap.Plane
	for k := 0; k < 3; k++ {
		g, err := volume.PlaneOf(src[k], 0)
		if err != nil {
			t.Fatal(err)
		}
		g.Position[2] += 100 // a place no source lies at
		v := make([]float32, rows*cols)
		for i := range v {
			v[i] = float32(k) + float32(i)/3
		}
		explicit = append(explicit, pmap.Plane{Geometry: &g, Float32: v})
	}
	o := options()
	o.Derivation = codes.Code{}
	ds, err = pmap.New(src[:1], explicit, o)
	if err != nil {
		t.Fatal(err)
	}
	m, err = pmap.Read(roundTrip(t, ds))
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Frames) != 3 || len(m.Frames[0].Sources) != 0 || m.Frames[2].Geometry.Position[2] != slicePosition(2)[2]+100 {
		t.Errorf("geometry-only map: %d frames, sources %v", len(m.Frames), m.Frames[0].Sources)
	}
}

func TestNewRefuses(t *testing.T) {
	src := series(t)
	good := func() ([]pmap.Plane, pmap.WriteOptions) { return f32Planes(src), options() }
	withNaN := func() []pmap.Plane {
		p := f32Planes(src)
		p[0].Float32[5] = float32(math.NaN())
		return p
	}
	cases := []struct {
		name string
		do   func() (*dataset.Dataset, error)
		want string
	}{
		{"no label", func() (*dataset.Dataset, error) {
			p, o := good()
			o.ContentLabel = "lower case"
			return pmap.New(src, p, o)
		}, "Content Label"},
		{"no series number", func() (*dataset.Dataset, error) {
			p, o := good()
			o.Series.Number = 0
			return pmap.New(src, p, o)
		}, "Series.Number"},
		{"no derivation", func() (*dataset.Dataset, error) {
			p, o := good()
			o.Derivation = codes.Code{}
			return pmap.New(src, p, o)
		}, "Derivation is required"},
		{"NaN", func() (*dataset.Dataset, error) { _, o := good(); return pmap.New(src, withNaN(), o) }, "AllowNonFinite"},
		{"mixed kinds", func() (*dataset.Dataset, error) {
			p, o := good()
			p[1] = pmap.Plane{Source: src[1], Uint16: make([]uint16, rows*cols)}
			return pmap.New(src, p, o)
		}, "one kind of pixel data"},
		{"two kinds in one plane", func() (*dataset.Dataset, error) {
			p, o := good()
			p[0].Float64 = make([]float64, rows*cols)
			return pmap.New(src, p, o)
		}, "exactly one of"},
		{"wrong size", func() (*dataset.Dataset, error) {
			p, o := good()
			p[2].Float32 = p[2].Float32[:10]
			return pmap.New(src, p, o)
		}, "10 values"},
		{"the same frame twice", func() (*dataset.Dataset, error) {
			p, o := good()
			p[1].Source = src[0]
			return pmap.New(src, p, o)
		}, "already on frame"},
		{"source not given", func() (*dataset.Dataset, error) {
			p, o := good()
			return pmap.New(src[:3], p, o)
		}, "not among the sources"},
		{"deflated float", func() (*dataset.Dataset, error) {
			p, o := good()
			o.TransferSyntax = compress.DeflatedImageFrameCompression
			return pmap.New(src, p, o)
		}, "PS3.5 8.2"},
		{"no units", func() (*dataset.Dataset, error) {
			p, o := good()
			o.Mapping.Units = codes.Code{}
			return pmap.New(src, p, o)
		}, "Units"},
		{"no slope for integers", func() (*dataset.Dataset, error) {
			_, o := good()
			var p []pmap.Plane
			for _, s := range src {
				p = append(p, pmap.Plane{Source: s, Uint16: make([]uint16, rows*cols)})
			}
			return pmap.New(src, p, o)
		}, "a slope is required"},
		{"range does not cover", func() (*dataset.Dataset, error) {
			p, o := good()
			o.Mapping.First, o.Mapping.Last = 0, 5
			return pmap.New(src, p, o)
		}, "do not cover"},
	}
	for _, c := range cases {
		_, err := c.do()
		var me *pmap.MappingError
		if err == nil || !errors.As(err, &me) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error %v, want a MappingError containing %q", c.name, err, c.want)
		}
	}

	// Non-finite values are written when asked for, and the range is the
	// finite one.
	p, o := good()
	o.AllowNonFinite = true
	p[0] = f32Planes(src)[0]
	p[0].Float32[5] = float32(math.NaN())
	p[0].Float32[6] = float32(math.Inf(1))
	ds, err := pmap.New(src, p, o)
	if err != nil {
		t.Fatal(err)
	}
	m, err := pmap.Read(roundTrip(t, ds))
	if err != nil {
		t.Fatal(err)
	}
	st, _ := m.Stored(0)
	if !math.IsNaN(st[5]) || !math.IsInf(st[6], 1) {
		t.Errorf("non-finite values were not kept: %v %v", st[5], st[6])
	}
	if mp := m.Frames[0].Mappings[0]; math.IsInf(mp.Last, 0) || math.IsNaN(mp.Last) || mp.Last != float64(value(slices-1, rows*cols-1)) {
		t.Errorf("Last Value Mapped %v is not the finite maximum", mp.Last)
	}
	if r, _ := m.RealWorld(0); !math.IsNaN(r[5]) {
		t.Errorf("a NaN has the real world value %v", r[5])
	}
}

func TestReadRefusesOtherClasses(t *testing.T) {
	if _, err := pmap.Read(series(t)[0]); !errors.Is(err, pmap.ErrNotParametricMap) {
		t.Errorf("an MR image: %v", err)
	}
	if _, err := pmap.Read(nil); err == nil {
		t.Error("nil was read")
	}
}

// A map's frames are its per-frame items (PS3.3 C.7.6.16): a Number of
// Frames beyond them is an issue, not an allocation. Before 1.13 three
// million declared frames allocated 4 GB.
func TestNumberOfFramesBeyondThePerFrameItemsIsAnIssue(t *testing.T) {
	ds, err := pmap.New(series(t), f32Planes(series(t)), options())
	if err != nil {
		t.Fatal(err)
	}
	ds.Remove(tag.New(0x0028, 0x0008))
	if err := ds.Add(dataelem.NewDataElement(tag.New(0x0028, 0x0008), dataelem.IS, "3000000")); err != nil {
		t.Fatal(err)
	}
	m, err := pmap.Read(ds)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Frames) != slices || len(m.Issues) == 0 {
		t.Errorf("%d frames, issues %v; want %d and an issue", len(m.Frames), m.Issues, slices)
	}
}
