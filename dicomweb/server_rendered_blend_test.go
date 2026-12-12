package dicomweb

import (
	"bytes"
	"context"
	"errors"
	"image/png"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/testseries"
	"github.com/amrshadid/go-dicom/pstate"
	"github.com/amrshadid/go-dicom/tag"
)

// blendImage is one 2 by 2 image of a series of its own in Frame of
// Reference 1.2.3.99, with the stored values given.
func blendImage(t *testing.T, base string, v ...uint16) *dataset.Dataset {
	t.Helper()
	ds := testseries.Build(t, testseries.Spec{UIDBase: base, Rows: 2, Columns: 2, Slices: 1, PixelSpacing: 1, Gap: 2})[0]
	testseries.Set(t, ds, tag.New(0x0020, 0x0052), dataelem.UI, "1.2.3.99")
	px := make([]byte, 0, 8)
	for _, x := range v {
		px = append(px, byte(x), byte(x>>8))
	}
	testseries.Set(t, ds, tag.New(0x7FE0, 0x0010), dataelem.OW, px)
	return ds
}

// blendingState is a Blending Softcopy Presentation State of the two
// images, as its attributes are written: a window of 0 to 255 on each, a
// palette of R = i, G = 255 - i, B = 0, Relative Opacity 0.25.
func blendingState(t *testing.T, under, over *dataset.Dataset) *dataset.Dataset {
	t.Helper()
	set := func(ds *dataset.Dataset, group, element uint16, vr dataelem.VR, v any) {
		testseries.Set(t, ds, tag.New(group, element), vr, v)
	}
	seq := func(ds *dataset.Dataset, group, element uint16, items ...*dataset.Dataset) {
		if err := ds.SetSequence(tag.New(group, element), items...); err != nil {
			t.Fatal(err)
		}
	}
	ps := dataset.NewDataset()
	set(ps, 0x0008, 0x0016, dataelem.UI, pstate.BlendingSOPClass)
	set(ps, 0x0008, 0x0018, dataelem.UI, "1.2.3.80.1")
	set(ps, 0x0008, 0x0060, dataelem.CS, "PR")
	set(ps, 0x0020, 0x000D, dataelem.UI, "1.2.3.100")
	set(ps, 0x0020, 0x000E, dataelem.UI, "1.2.3.80")
	var items []*dataset.Dataset
	for _, in := range []struct {
		position string
		img      *dataset.Dataset
	}{{"UNDERLYING", under}, {"SUPERIMPOSED", over}} {
		image := dataset.NewDataset()
		set(image, 0x0008, 0x1150, dataelem.UI, text(in.img, tag.New(0x0008, 0x0016)))
		set(image, 0x0008, 0x1155, dataelem.UI, text(in.img, tagSOPInstance))
		series := dataset.NewDataset()
		set(series, 0x0020, 0x000E, dataelem.UI, text(in.img, tagSeriesInstanceUID))
		seq(series, 0x0008, 0x1140, image)
		window := dataset.NewDataset()
		set(window, 0x0028, 0x1050, dataelem.DS, "127.5")
		set(window, 0x0028, 0x1051, dataelem.DS, "255")
		set(window, 0x0028, 0x1056, dataelem.CS, "LINEAR_EXACT")
		item := dataset.NewDataset()
		set(item, 0x0070, 0x0405, dataelem.CS, in.position)
		set(item, 0x0020, 0x000D, dataelem.UI, text(in.img, tag.New(0x0020, 0x000D)))
		seq(item, 0x0008, 0x1115, series)
		seq(item, 0x0028, 0x3110, window)
		items = append(items, item)
	}
	seq(ps, 0x0070, 0x0402, items...)
	set(ps, 0x0070, 0x0403, dataelem.FL, []float32{0.25})
	for c := uint16(0); c < 3; c++ {
		table := make([]byte, 512)
		for i := 0; i < 256; i++ {
			v := [3]int{i, 255 - i, 0}[c]
			table[2*i] = byte(v)
		}
		set(ps, 0x0028, 0x1101+c, dataelem.US, []uint16{256, 0, 8})
		set(ps, 0x0028, 0x1201+c, dataelem.OW, table)
	}
	return ps
}

// TestRenderedBlendingState: a Blending state's rendered resource is its
// underlying frames blended as pstate.RenderBlend blends them, the
// superimposed series read from the archive; without that series it is
// 501.
func TestRenderedBlendingState(t *testing.T) {
	under := blendImage(t, "1.2.3.70", 0, 100, 200, 255)
	over := blendImage(t, "1.2.3.71", 255, 52, 0, 128)
	stateSet := blendingState(t, under, over)
	state, err := pstate.Read(stateSet)
	if err != nil {
		t.Fatal(err)
	}
	want, err := pstate.RenderBlend(state, under, 1, pstate.MemorySource([]*dataset.Dataset{under, over}), pstate.RenderOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// The blend of PS3.4 N.2.4.3 worked by hand for the first pixel: a
	// quarter of the palette's red for 255, three quarters of black.
	if c := want.RGBAAt(0, 0); c.R != 64 || c.G != 0 || c.B != 0 {
		t.Fatalf("the first pixel blended is %v", c)
	}

	path := "/studies/1.2.3.100/series/1.2.3.80/instances/1.2.3.80.1/rendered"
	response, body := get(t, holding(t, under, over, stateSet), path, "Accept", acceptPNGs)
	bodies, _ := renderedParts(t, response, body)
	if len(bodies) != 1 {
		t.Fatalf("%d parts, want the one underlying frame: %s", len(bodies), body)
	}
	got, err := png.Decode(bytes.NewReader(bodies[0]))
	if err != nil || !samePicture(got, want) {
		t.Errorf("the part is not the blend: %v", err)
	}

	response, body = get(t, holding(t, under, stateSet), path, "Accept", acceptPNGs)
	if response.StatusCode != http.StatusNotImplemented || !strings.Contains(body, "does not hold") {
		t.Errorf("without the superimposed series: status %d, %s", response.StatusCode, body)
	}
}

// watching is a backend that records the instances opened and fails to
// open those it is told to.
type watching struct {
	*recorder
	opened map[string]bool
	broken map[string]bool
}

func (w *watching) Open(ctx context.Context, uid string) (io.ReadSeekCloser, error) {
	w.opened[uid] = true
	if w.broken[uid] {
		return nil, errors.New("disk error reading /srv/archive/" + uid)
	}
	return w.recorder.Open(ctx, uid)
}

// TestRenderedBlendingBoundsAndFailures: a superimposed series of more
// instances than a rendered response may have parts is refused with 413
// before any of it is opened; an archive that cannot open one of its
// instances is 500, not a state that cannot be drawn.
func TestRenderedBlendingBoundsAndFailures(t *testing.T) {
	under := blendImage(t, "1.2.3.70", 0, 100, 200, 255)
	over := blendImage(t, "1.2.3.71", 255, 52, 0, 128)
	stateSet := blendingState(t, under, over)
	path := "/studies/1.2.3.100/series/1.2.3.80/instances/1.2.3.80.1/rendered"
	overUID := text(over, tagSOPInstance)

	// The recorder's Locate names all three instances it holds for a
	// series: one more than a limit of two parts.
	backend := &watching{recorder: holding(t, under, over, stateSet), opened: map[string]bool{}, broken: map[string]bool{}}
	response, body := getWith(t, backend, []ServerOption{WithRenderLimit(2, 0)}, path, "Accept", acceptPNGs)
	if response.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("a series past the budget: status %d, %s", response.StatusCode, body)
	}
	if backend.opened[overUID] {
		t.Error("the superimposed series was opened before it was refused")
	}

	backend = &watching{recorder: holding(t, under, over, stateSet), opened: map[string]bool{}, broken: map[string]bool{overUID: true}}
	response, body = getWith(t, backend, nil, path, "Accept", acceptPNGs)
	if response.StatusCode != http.StatusInternalServerError || strings.Contains(body, "/srv/archive") {
		t.Errorf("an archive that cannot open the superimposed image: status %d, %s", response.StatusCode, body)
	}
}

// TestRenderedPlanarMPRState: a Planar MPR state's rendered resource is
// 501, before any image it names is opened.
func TestRenderedPlanarMPRState(t *testing.T) {
	img := blendImage(t, "1.2.3.70", 0, 100, 200, 255)
	set := func(ds *dataset.Dataset, group, element uint16, vr dataelem.VR, v any) {
		testseries.Set(t, ds, tag.New(group, element), vr, v)
	}
	ps := dataset.NewDataset()
	set(ps, 0x0008, 0x0016, dataelem.UI, pstate.GrayscalePlanarMPRSOPClass)
	set(ps, 0x0008, 0x0018, dataelem.UI, "1.2.3.80.1")
	set(ps, 0x0008, 0x0060, dataelem.CS, "PR")
	set(ps, 0x0020, 0x000D, dataelem.UI, "1.2.3.100")
	set(ps, 0x0020, 0x000E, dataelem.UI, "1.2.3.80")
	backend := &watching{recorder: holding(t, img, ps), opened: map[string]bool{}, broken: map[string]bool{}}
	path := "/studies/1.2.3.100/series/1.2.3.80/instances/1.2.3.80.1/rendered"
	response, body := getWith(t, backend, nil, path, "Accept", acceptPNGs)
	if response.StatusCode != http.StatusNotImplemented || !strings.Contains(body, "A.80.1") {
		t.Errorf("status %d, %s", response.StatusCode, body)
	}
	if backend.opened[text(img, tagSOPInstance)] {
		t.Error("an image was opened")
	}
}
