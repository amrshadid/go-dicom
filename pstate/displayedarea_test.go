package pstate_test

import (
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/internal/testseries"
	"github.com/amrshadid/go-dicom/pstate"
	"github.com/amrshadid/go-dicom/tag"
)

// A state given no displayed area shows each image whole, at the shape of its
// own pixels: one area for each size and pixel shape among the images, not
// the first image's size and spacing for all of them.
func TestDefaultDisplayedAreasCoverEveryImage(t *testing.T) {
	imgs := ctImages(t, 3)
	// The second image is smaller, with pixels twice as tall as wide.
	testseries.Set(t, imgs[1], tag.New(0x0028, 0x0010), dataelem.US, uint16(12))
	testseries.Set(t, imgs[1], tag.New(0x0028, 0x0011), dataelem.US, uint16(16))
	testseries.Set(t, imgs[1], tag.New(0x0028, 0x0030), dataelem.DS, []float64{0.7, 0.35})
	// The third says the shape of its pixels only by Pixel Aspect Ratio.
	imgs[2].Remove(tag.New(0x0028, 0x0030))
	testseries.Set(t, imgs[2], tag.New(0x0028, 0x0034), dataelem.IS, []int{3, 2})

	p := basicGSPS(t, imgs)
	p.DisplayedAreas = nil
	ds, err := p.ToDataset(imgs, equipment())
	if err != nil {
		t.Fatal(err)
	}
	got, err := pstate.Read(ds)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		img    int
		brhc   [2]int
		aspect [2]int
	}{{0, [2]int{columns, rows}, [2]int{1, 1}}, {1, [2]int{16, 12}, [2]int{2, 1}}, {2, [2]int{columns, rows}, [2]int{3, 2}}}
	if len(got.DisplayedAreas) != len(want) {
		t.Fatalf("%d displayed areas, want %d: %+v", len(got.DisplayedAreas), len(want), got.DisplayedAreas)
	}
	for i, w := range want {
		a := got.DisplayedAreas[i]
		uid := imgs[w.img].TextOrEmpty(tag.New(0x0008, 0x0018))
		if len(a.Applies) != 1 || a.Applies[0].SOPInstanceUID != uid {
			t.Errorf("area %d applies to %+v, want image %d only", i, a.Applies, w.img)
		}
		if a.TLHC != [2]int{1, 1} || a.BRHC != w.brhc || a.Mode != "SCALE TO FIT" {
			t.Errorf("area %d is %v-%v %s, want (1,1)-%v SCALE TO FIT", i, a.TLHC, a.BRHC, a.Mode, w.brhc)
		}
		if a.AspectRatio == nil || *a.AspectRatio != w.aspect {
			t.Errorf("area %d aspect ratio %v, want %v", i, a.AspectRatio, w.aspect)
		}
	}
}

// An area given without a spacing or aspect takes the shape of the pixels of
// the image it applies to, not of the first source.
func TestGivenDisplayedAreaTakesTheAspectOfItsImage(t *testing.T) {
	imgs := ctImages(t, 2)
	testseries.Set(t, imgs[1], tag.New(0x0028, 0x0030), dataelem.DS, []float64{0.7, 0.35})
	p := basicGSPS(t, imgs)
	p.DisplayedAreas = []pstate.DisplayedArea{
		{TLHC: [2]int{1, 1}, BRHC: [2]int{columns, rows}, Mode: "SCALE TO FIT", Applies: p.References[:1]},
		{TLHC: [2]int{1, 1}, BRHC: [2]int{columns, rows}, Mode: "SCALE TO FIT", Applies: p.References[1:]},
	}
	ds, err := p.ToDataset(imgs, equipment())
	if err != nil {
		t.Fatal(err)
	}
	got, err := pstate.Read(ds)
	if err != nil {
		t.Fatal(err)
	}
	for i, w := range [][2]int{{1, 1}, {2, 1}} {
		if a := got.DisplayedAreas[i].AspectRatio; a == nil || *a != w {
			t.Errorf("area %d aspect ratio %v, want %v", i, a, w)
		}
	}
}
