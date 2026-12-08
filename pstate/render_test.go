package pstate_test

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/pstate"
)

// readPGM reads a binary PGM (P5, 8 bits).
func readPGM(t testing.TB, path string) (w, h int, pix []byte) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var magic string
	var maxv int
	r := bytes.NewReader(b)
	if _, err := fmt.Fscan(r, &magic, &w, &h, &maxv); err != nil || magic != "P5" || maxv != 255 {
		t.Fatalf("%s: not an 8-bit P5 (%q %d): %v", path, magic, maxv, err)
	}
	return w, h, b[len(b)-w*h:]
}

// TestRenderEqualsDcmp2pgm: DCMTK's dcmp2pgm applies a presentation state to an
// image (the modality, VOI and presentation LUTs, the shutter, the flip and the
// rotation) and writes the pixels; Render of the whole image gives the same
// picture. DCMTK floors where Render rounds a window to eight bits, so a pixel
// may differ by one level and no more. (dcmp2pgm does not apply the shutter or
// the displayed area; those are tested on their own.)
func TestRenderEqualsDcmp2pgm(t *testing.T) {
	dcmp2pgm := outsidetools.Dcmtk(t, "dcmp2pgm")
	imgs := ctImages(t, 2)
	dir := t.TempDir()
	imgPath := writeTo(t, dir, "img.dcm", imgs[1])
	refs, _ := derive.RefsOf(imgs)
	cases := []struct {
		name   string
		mutate func(p *pstate.PresentationState)
	}{
		{"plain", func(p *pstate.PresentationState) {}},
		{"window of the image", func(p *pstate.PresentationState) {
			p.VOIs = []pstate.VOI{{Applies: []derive.InstanceRef{refs[1]}, Window: &pstate.Window{Center: 300, Width: 200}}}
		}},
		{"inverse", func(p *pstate.PresentationState) { p.PresentationLUT = &pstate.PresentationLUT{Shape: "INVERSE"} }},
		{"rotation 90", func(p *pstate.PresentationState) { p.Rotation = 90 }},
		{"rotation 180", func(p *pstate.PresentationState) { p.Rotation = 180 }},
		{"rotation 270 and flip", func(p *pstate.PresentationState) { p.Rotation = 270; p.Flip = true }},
		{"flip", func(p *pstate.PresentationState) { p.Flip = true; p.HasTransform = true }},
		{"VOI LUT", func(p *pstate.PresentationState) {
			data := make([]uint16, 1024)
			for i := range data {
				data[i] = uint16(i * 4)
			}
			p.VOIs = []pstate.VOI{{LUT: &pstate.LUT{FirstMapped: 0, Bits: 12, Data: data}}}
		}},
		{"presentation LUT", func(p *pstate.PresentationState) {
			data := make([]uint16, 256)
			for i := range data {
				data[i] = uint16(255-i) * 257
			}
			p.PresentationLUT = &pstate.PresentationLUT{LUT: &pstate.LUT{Bits: 16, Data: data}}
		}},
	}
	for _, c := range cases {
		p := basicGSPS(t, imgs)
		p.Graphics, p.Texts, p.Layers = nil, nil, nil
		// The item for the image first: DCMTK takes the first item that applies.
		p.VOIs[0], p.VOIs[1] = p.VOIs[1], p.VOIs[0]
		c.mutate(p)
		ds, err := p.ToDataset(imgs, equipment())
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		psPath := writeTo(t, dir, "ps.dcm", ds)
		out := filepath.Join(dir, "out.pgm")
		if b, err := exec.Command(dcmp2pgm, "-p", psPath, imgPath, out).CombinedOutput(); err != nil {
			t.Errorf("%s: dcmp2pgm: %v\n%s", c.name, err, b)
			continue
		}
		w, h, want := readPGM(t, out)
		got, err := pstate.Render(p, imgs[1], 1, pstate.RenderOptions{WholeImage: true, NoAnnotations: true})
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if got.Bounds().Dx() != w || got.Bounds().Dy() != h {
			t.Errorf("%s: %dx%d, dcmp2pgm %dx%d", c.name, got.Bounds().Dx(), got.Bounds().Dy(), w, h)
			continue
		}
		bad, first := 0, ""
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				g, wv := int(got.RGBAAt(x, y).R), int(want[y*w+x])
				if d := g - wv; d > 1 || d < -1 {
					if bad == 0 {
						first = "first at (" + strconv.Itoa(x) + "," + strconv.Itoa(y) + "): " + strconv.Itoa(int(g)) + " against " + strconv.Itoa(int(wv))
					}
					bad++
				}
			}
		}
		if bad > 0 {
			t.Errorf("%s: %d of %d pixels differ from dcmp2pgm; %s", c.name, bad, w*h, first)
		}
	}
}
