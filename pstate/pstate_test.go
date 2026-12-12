package pstate_test

import (
	"os/exec"
	"reflect"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/pstate"
)

func TestWriteAndReadBack(t *testing.T) {
	imgs := ctImages(t, 3)
	want := basicGSPS(t, imgs)
	ds, err := want.ToDataset(imgs, equipment())
	if err != nil {
		t.Fatal(err)
	}
	got, err := pstate.Read(ds)
	if err != nil {
		t.Fatal(err)
	}
	if got.SOPInstanceUID == "" || got.SOPClassUID != pstate.GrayscaleSOPClass || got.Date == "" || got.Time == "" {
		t.Errorf("identity: %q %q %q %q", got.SOPInstanceUID, got.SOPClassUID, got.Date, got.Time)
	}
	if got.Kind != pstate.Grayscale || got.Label != "TEST_PS" || got.Description != "a state" || got.Creator != "Doe^Jane" {
		t.Errorf("identification: %+v", got)
	}
	if !reflect.DeepEqual(got.References, want.References) {
		t.Errorf("references: %+v, want %+v", got.References, want.References)
	}
	// The aspect ratio the writer adds says the images' pixels are square.
	if a := got.DisplayedAreas[0].AspectRatio; a == nil || *a != [2]int{1, 1} {
		t.Errorf("aspect ratio %v", a)
	}
	got.DisplayedAreas[0].AspectRatio = nil
	if !reflect.DeepEqual(got.ModalityLUT, want.ModalityLUT) || !reflect.DeepEqual(got.VOIs, want.VOIs) ||
		!reflect.DeepEqual(got.PresentationLUT, want.PresentationLUT) || !reflect.DeepEqual(got.DisplayedAreas, want.DisplayedAreas) {
		t.Errorf("LUTs or areas differ:\n%+v\n%+v", got, want)
	}
	if !reflect.DeepEqual(got.Layers, want.Layers) || !reflect.DeepEqual(got.Graphics, want.Graphics) || !reflect.DeepEqual(got.Texts, want.Texts) {
		t.Errorf("annotations differ:\n%+v\n%+v", got, want)
	}
	if len(got.Unmodeled) != 0 {
		t.Errorf("unmodeled tags: %v", got.Unmodeled)
	}
}

func TestWriteRefuses(t *testing.T) {
	imgs := ctImages(t, 2)
	refs, _ := derive.RefsOf(imgs)
	other := derive.InstanceRef{SOPClassUID: refs[0].SOPClassUID, SOPInstanceUID: "1.2.3"}
	cases := map[string]func(p *pstate.PresentationState){
		"a VOI of an image not referenced":    func(p *pstate.PresentationState) { p.VOIs[1].Applies = []derive.InstanceRef{other} },
		"a layer that is not in Layers":       func(p *pstate.PresentationState) { p.Graphics[0].Layer = "NOPE" },
		"too few points for a circle":         func(p *pstate.PresentationState) { p.Graphics[0].Type = "CIRCLE" },
		"an ICC profile in a grayscale state": func(p *pstate.PresentationState) { p.ICCProfile = []byte{1} },
		"a rotation of 45 degrees":            func(p *pstate.PresentationState) { p.Rotation = 45 },
		"a label that is not a code string":   func(p *pstate.PresentationState) { p.Label = "lower case" },
		"a window of width zero":              func(p *pstate.PresentationState) { p.VOIs[0].Window.Width = 0 },
		"a color shutter in grayscale": func(p *pstate.PresentationState) {
			p.Shutter = &pstate.Shutter{Rect: &[4]int{1, 2, 1, 2}, CIELab: &[3]uint16{1, 2, 3}}
		},
		"a read-only kind": func(p *pstate.PresentationState) { p.Kind = pstate.Blending },
	}
	for name, mutate := range cases {
		p := basicGSPS(t, imgs)
		mutate(p)
		if _, err := p.ToDataset(imgs, equipment()); err == nil {
			t.Errorf("%s was written", name)
		}
	}
	color := &pstate.PresentationState{Kind: pstate.Color, VOIs: []pstate.VOI{{Window: &pstate.Window{Center: 1, Width: 2}}}}
	if _, err := color.ToDataset(imgs, equipment()); err == nil || !strings.Contains(err.Error(), "color presentation state") {
		t.Errorf("a color state with a VOI LUT: %v", err)
	}
}

// TestDCMTKAndDciodvfyAcceptTheState: DCMTK's dcmpschk, which checks a state
// against the standard, and dciodvfy report nothing wrong.
func TestDCMTKAndDciodvfyAcceptTheState(t *testing.T) {
	dcmpschk := outsidetools.Dcmtk(t, "dcmpschk")
	outsidetools.Dciodvfy(t)
	imgs := ctImages(t, 3)
	dir := t.TempDir()
	p := basicGSPS(t, imgs)
	p.Shutter = &pstate.Shutter{Circle: &pstate.Circle{Center: [2]int{16, 12}, Radius: 10}}
	// An overlay of the image activated, and one the state holds (C.11.7).
	p.Overlays = []pstate.OverlayActivation{{Group: 0x6002, Layer: "ANNOT"},
		{Group: 0x6000, Layer: "ANNOT", Origin: [2]int{2, 3}, Plane: &pstate.Bitmap{Rows: 2, Columns: 8, Bits: make([]bool, 16)}}}
	p.Overlays[1].Plane.Bits[3] = true
	ds, err := p.ToDataset(imgs, equipment())
	if err != nil {
		t.Fatal(err)
	}
	path := writeTo(t, dir, "ps.dcm", ds)
	out, err := exec.Command(dcmpschk, path).CombinedOutput()
	if err != nil || strings.Contains(strings.ToLower(string(out)), "error") || strings.Contains(strings.ToLower(string(out)), "warning") {
		t.Errorf("dcmpschk: %v\n%s", err, out)
	}
	r := outsidetools.Verify(t, path)
	if !r.Known {
		t.Errorf("dciodvfy does not know the IOD: %s", r.Output)
	}
	for _, e := range r.Errors {
		// The verifier asks for Laterality of every object (upstream-bugs U16).
		if strings.Contains(e, "Laterality") && strings.Contains(e, "Type 2C") {
			continue
		}
		t.Errorf("dciodvfy: %s", e)
	}
	for _, w := range r.Warnings {
		t.Logf("dciodvfy: %s", w)
	}
}
