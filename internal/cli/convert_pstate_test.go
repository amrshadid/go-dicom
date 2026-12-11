package cli

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/internal/testseries"
	"github.com/amrshadid/go-dicom/pstate"
	"github.com/amrshadid/go-dicom/tag"
)

// writeStateAndImages writes two CT images of a ramp and a grayscale state
// for the second, magnified 2 with a rotation, and returns the paths, the
// state and the images.
func writeStateAndImages(t *testing.T, dir string) (string, string, *pstate.PresentationState, []*dataset.Dataset) {
	t.Helper()
	imgs := testseries.Build(t, testseries.Spec{Modality: "CT", Rows: 12, Columns: 16, Slices: 2, PixelSpacing: 0.5, Gap: 1})
	for _, ds := range imgs {
		px := make([]byte, 12*16*2)
		for i := range 12 * 16 {
			px[2*i] = byte(i)
		}
		testseries.Set(t, ds, tag.New(0x7FE0, 0x0010), dataelem.OW, px)
	}
	refs, err := derive.RefsOf(imgs)
	if err != nil {
		t.Fatal(err)
	}
	p := &pstate.PresentationState{Kind: pstate.Grayscale, References: refs[1:], Rotation: 90,
		VOIs:           []pstate.VOI{{Window: &pstate.Window{Center: 96, Width: 192}}},
		DisplayedAreas: []pstate.DisplayedArea{{TLHC: [2]int{1, 1}, BRHC: [2]int{16, 12}, Mode: "MAGNIFY", Magnification: 2}}}
	ds, err := p.ToDataset(imgs, derive.Options{Equipment: derive.Equipment{Manufacturer: "m", ModelName: "m", SoftwareVersions: "1", DeviceSerialNumber: "1"}})
	if err != nil {
		t.Fatal(err)
	}
	write := func(name string, ds *dataset.Dataset) string {
		path := filepath.Join(dir, name)
		if err := filewriter.WriteFile(context.Background(), path, nil, ds, filewriter.WriteOptions{}); err != nil {
			t.Fatal(err)
		}
		return path
	}
	return write("ps.dcm", ds), write("img.dcm", imgs[1]), p, imgs
}

// TestConvertThroughAPresentationState: --pstate writes what pstate.Render
// draws, as a grayscale PNG, cut to --viewport; what does not go with it is
// refused.
func TestConvertThroughAPresentationState(t *testing.T) {
	dir := t.TempDir()
	ps, img, p, imgs := writeStateAndImages(t, dir)
	for _, c := range []struct {
		viewport string
		opts     pstate.RenderOptions
	}{{"", pstate.RenderOptions{}}, {"10,20", pstate.RenderOptions{Width: 10, Height: 20}}} {
		out := filepath.Join(dir, "out.png")
		args := []string{img, out, "--pstate", ps}
		if c.viewport != "" {
			args = append(args, "--viewport", c.viewport)
		}
		if err := runConvert(args...); err != nil {
			t.Fatal(err)
		}
		want, err := pstate.Render(p, imgs[1], 1, c.opts)
		if err != nil {
			t.Fatal(err)
		}
		got := decodeGray(t, out)
		if len(got) != want.Bounds().Dx()*want.Bounds().Dy() {
			t.Fatalf("viewport %q: %d pixels, Render %v", c.viewport, len(got), want.Bounds())
		}
		for i, g := range got {
			if g != want.Pix[4*i] {
				t.Fatalf("viewport %q: pixel %d is %d, Render %d", c.viewport, i, g, want.Pix[4*i])
			}
		}
	}
	for _, bad := range [][]string{
		{"--window", "40,400"},
		{"--overlays", "all"},
		{"--frame", "2"},
		{"--viewport", "0,5"},
		{"--pixel-pitch", "-1"},
		{"--format", "json"},
	} {
		err := runConvert(append([]string{img, filepath.Join(dir, "bad.png"), "--pstate", ps}, bad...)...)
		if err == nil {
			t.Errorf("%v was taken with --pstate", bad)
		}
	}
	// The state is not for the first image.
	other := filepath.Join(dir, "other.dcm")
	if err := filewriter.WriteFile(context.Background(), other, nil, imgs[0], filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := runConvert(other, filepath.Join(dir, "bad.png"), "--pstate", ps); err == nil || !strings.Contains(err.Error(), "does not refer") {
		t.Errorf("an image the state is not for: %v", err)
	}
	if err := runConvert(img, filepath.Join(dir, "bad.png"), "--viewport", "5,5"); err == nil {
		t.Error("--viewport was taken without --pstate")
	}
}
