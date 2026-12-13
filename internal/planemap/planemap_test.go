package planemap_test

import (
	"math/rand"
	"reflect"
	"testing"

	"github.com/amrshadid/go-dicom/internal/planemap"
	"github.com/amrshadid/go-dicom/volume"
)

func plane(z float64) volume.Plane {
	return volume.Plane{Position: [3]float64{1, 2, z}, Orientation: [6]float64{1, 0, 0, 0, 1, 0}, PixelSpacing: [2]float64{0.5, 0.5}, Rows: 4, Columns: 5}
}

// TestArrangeSortsByGroupThenPositionWhateverTheOrderGiven: the same planes in
// any order are written in the same order, by group and then along the normal,
// and the rank of a position is the same for every group.
func TestArrangeSortsByGroupThenPositionWhateverTheOrderGiven(t *testing.T) {
	var items []planemap.Item
	for _, g := range []int{2, 1} {
		for _, z := range []float64{4, 0, 2.5, 7.5} {
			items = append(items, planemap.Item{Group: g, Geometry: plane(z)})
		}
	}
	want := func(l planemap.Layout, items []planemap.Item) [][2]float64 {
		var out [][2]float64
		for _, i := range l.Order {
			out = append(out, [2]float64{float64(items[i].Group), items[i].Geometry.Position[2]})
		}
		return out
	}
	base, err := planemap.Arrange(items)
	if err != nil {
		t.Fatal(err)
	}
	expected := [][2]float64{{1, 0}, {1, 2.5}, {1, 4}, {1, 7.5}, {2, 0}, {2, 2.5}, {2, 4}, {2, 7.5}}
	if got := want(base, items); !reflect.DeepEqual(got, expected) {
		t.Fatalf("order %v", got)
	}
	rng := rand.New(rand.NewSource(1))
	for n := 0; n < 20; n++ {
		shuffled := append([]planemap.Item(nil), items...)
		rng.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
		l, err := planemap.Arrange(shuffled)
		if err != nil {
			t.Fatal(err)
		}
		if got := want(l, shuffled); !reflect.DeepEqual(got, expected) {
			t.Errorf("shuffle %d: %v", n, got)
		}
		for i, it := range shuffled {
			rank := map[float64]int{0: 1, 2.5: 2, 4: 3, 7.5: 4}[it.Geometry.Position[2]]
			if l.Position[i] != rank {
				t.Errorf("position of %v is %d, want %d", it.Geometry.Position, l.Position[i], rank)
			}
		}
	}
	if base.Normal != [3]float64{0, 0, 1} || base.PerFrameOrientation {
		t.Errorf("normal %v, per frame %v", base.Normal, base.PerFrameOrientation)
	}
}

// TestArrangeRefusesPlanesThatCannotBeWrittenTogether: a size or spacing that
// differs, or no direction to speak of, names the item; orientations that differ
// are reported, not refused; planes a hundredth of a millimeter apart are one
// position.
func TestArrangeRefusesPlanesThatCannotBeWrittenTogether(t *testing.T) {
	a, b := plane(0), plane(1)
	b.Columns = 6
	if _, err := planemap.Arrange([]planemap.Item{{Geometry: a}, {Geometry: b}}); err == nil || err.(*planemap.Error).Item != 1 {
		t.Errorf("a different size: %v", err)
	}
	b = plane(1)
	b.PixelSpacing = [2]float64{0.5, 0.6}
	if _, err := planemap.Arrange([]planemap.Item{{Geometry: a}, {Geometry: b}}); err == nil {
		t.Error("a different spacing was accepted")
	}
	flat := plane(0)
	flat.Orientation = [6]float64{1, 0, 0, 1, 0, 0}
	if _, err := planemap.Arrange([]planemap.Item{{Geometry: flat}}); err == nil {
		t.Error("two parallel directions were accepted")
	}
	if _, err := planemap.Arrange(nil); err == nil {
		t.Error("no plane was accepted")
	}
	b = plane(1)
	b.Orientation = [6]float64{0, 1, 0, 1, 0, 0}
	if l, err := planemap.Arrange([]planemap.Item{{Geometry: a}, {Geometry: b}}); err != nil || !l.PerFrameOrientation {
		t.Errorf("different orientations: %v %v", l.PerFrameOrientation, err)
	}
	near := plane(0.005)
	l, _ := planemap.Arrange([]planemap.Item{{Geometry: a}, {Geometry: near}, {Geometry: plane(3)}})
	if l.Position[0] != 1 || l.Position[1] != 1 || l.Position[2] != 2 {
		t.Errorf("positions %v", l.Position)
	}
}

// TestFitsComparesPositionAndOrientation.
func TestFitsComparesPositionAndOrientation(t *testing.T) {
	p := plane(5)
	if !planemap.Fits(p.Position, p.Orientation, p, 0, 0) {
		t.Error("a plane does not fit itself")
	}
	moved := p.Position
	moved[2] += 0.02
	if planemap.Fits(moved, p.Orientation, p, 0, 0) || !planemap.Fits(moved, p.Orientation, p, 0.05, 0) {
		t.Error("the position tolerance is not applied")
	}
	turned := p.Orientation
	turned[0], turned[1] = 0.999, 0.0447
	if planemap.Fits(p.Position, turned, p, 0, 0) {
		t.Error("a turned plane fits")
	}
}
