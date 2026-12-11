package dataset_test

import (
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// PS3.3 C.11.2 lets an image hold several windows and several VOI LUT
// Sequence items as "multiple alternative views" and expects a renderer to
// let the user choose among them. RenderFrame only ever took the first table,
// else the first window, and GetWindowingParameters answered 40/400 for an
// image with no window at all, which a caller could not tell from a real CT
// window.

// voiTable is a VOI LUT Sequence item of four 8-bit entries.
func voiTable(explanation string, entries ...int) *dataset.Dataset {
	item := dataset.NewDataset()
	_ = item.Add(dataelem.NewDataElement(tag.New(0x0028, 0x3002), dataelem.US, words(len(entries), 0, 8)))
	_ = item.Add(dataelem.NewDataElement(tag.New(0x0028, 0x3006), dataelem.OW, words(entries...)))
	if explanation != "" {
		if len(explanation)%2 == 1 {
			explanation += " "
		}
		_ = item.Add(dataelem.NewDataElement(tag.New(0x0028, 0x3003), dataelem.LO, []byte(explanation)))
	}
	return item
}

// threeWindowsTwoTables is a one-row 8-bit image with three windows and two
// tables.
func threeWindowsTwoTables(t *testing.T) *dataset.Dataset {
	t.Helper()
	ds := picture{allocated: 8, stored: 8, photometric: "MONOCHROME2", px: []byte{0, 1, 2, 3},
		text: map[tag.Tag]string{
			tagWindowCenter: `2\2\100.25`,
			tagWindowWidth:  `5\2\50.5`,
		}}.dataset()
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0028, 0x1055), dataelem.LO, []byte(`WHOLE\NARROW\FAR`)))
	seq := sequence.New()
	for _, item := range []*dataset.Dataset{
		voiTable("REVERSED", 255, 170, 85, 0),
		voiTable("", 0, 0, 255, 255),
	} {
		if err := seq.Append(item); err != nil {
			t.Fatal(err)
		}
	}
	if err := ds.AddSequence(tag.New(0x0028, 0x3010), seq); err != nil {
		t.Fatal(err)
	}
	return ds
}

// TestVOIChoicesListsEveryTableThenEveryWindow: every item and every pair,
// with its explanation, in the data set's order, tables first so that the
// first choice is the one RenderFrame applies by default.
func TestVOIChoicesListsEveryTableThenEveryWindow(t *testing.T) {
	choices, err := threeWindowsTwoTables(t).VOIChoices(0)
	if err != nil {
		t.Fatalf("VOIChoices: %v", err)
	}
	type row struct {
		kind          dataset.VOIKind
		index         int
		center, width float64
		explanation   string
	}
	want := []row{
		{dataset.VOITable, 0, 0, 0, "REVERSED"},
		{dataset.VOITable, 1, 0, 0, ""},
		{dataset.VOIWindow, 0, 2, 5, "WHOLE"},
		{dataset.VOIWindow, 1, 2, 2, "NARROW"},
		{dataset.VOIWindow, 2, 100.25, 50.5, "FAR"},
	}
	if len(choices) != len(want) {
		t.Fatalf("%d choices, want %d: %+v", len(choices), len(want), choices)
	}
	for i, c := range choices {
		w := want[i]
		got := row{kind: c.Kind, index: c.Index, explanation: c.Explanation}
		if c.Window != nil {
			got.center, got.width = c.Window.Center, c.Window.Width
			if c.Window.Function != "LINEAR" {
				t.Errorf("choice %d: function %q, want LINEAR", i, c.Window.Function)
			}
		} else if c.Kind == dataset.VOIWindow {
			t.Errorf("choice %d: a window with no values", i)
		}
		if got != w {
			t.Errorf("choice %d: %+v, want %+v", i, got, w)
		}
	}
}

// TestRenderWithEachVOIChoice renders every choice, worked by hand: the two
// tables as they are, and the windows by PS3.3 C.11.2.1.2.
func TestRenderWithEachVOIChoice(t *testing.T) {
	ds := threeWindowsTwoTables(t)
	for _, c := range []struct {
		choice dataset.VOIChoice
		want   []uint8
	}{
		{dataset.VOIChoice{Kind: dataset.VOITable, Index: 0}, []uint8{255, 170, 85, 0}},
		{dataset.VOIChoice{Kind: dataset.VOITable, Index: 1}, []uint8{0, 0, 255, 255}},
		// Center 2, width 5: ((x-1.5)/4+0.5)*255 over 0..3.
		{dataset.VOIChoice{Kind: dataset.VOIWindow, Index: 0}, []uint8{32, 96, 159, 223}},
		// Center 2, width 2: 0 at or below 1, and 255 from 2 on.
		{dataset.VOIChoice{Kind: dataset.VOIWindow, Index: 1}, []uint8{0, 0, 255, 255}},
		// Center 100.25, width 50.5: every value below the window.
		{dataset.VOIChoice{Kind: dataset.VOIWindow, Index: 2}, []uint8{0, 0, 0, 0}},
	} {
		choice := c.choice
		got := grays(t, ds, &dataset.RenderOptions{VOI: &choice})
		if !sameLevels(got, c.want) {
			t.Errorf("%v %d: %v, want %v", choice.Kind, choice.Index, got, c.want)
		}
	}
	// No choice: the first table, as before. PreferWindow: the first window.
	if got := grays(t, ds, nil); !sameLevels(got, []uint8{255, 170, 85, 0}) {
		t.Errorf("no choice: %v, want the first table", got)
	}
	if got := grays(t, ds, &dataset.RenderOptions{PreferWindow: true}); !sameLevels(got, []uint8{32, 96, 159, 223}) {
		t.Errorf("PreferWindow: %v, want the first window", got)
	}
	// The caller's own window still wins over a choice.
	got := grays(t, ds, &dataset.RenderOptions{Window: &dataset.Window{Center: 128, Width: 256},
		VOI: &dataset.VOIChoice{Kind: dataset.VOITable, Index: 1}})
	if !sameLevels(got, []uint8{0, 1, 2, 3}) {
		t.Errorf("Window with a VOI choice: %v, want the window's", got)
	}
}

// TestRenderRefusesAVOIChoiceTheImageDoesNotHave: a choice past the image's
// own is an error naming what the frame has, not a silent fallback.
func TestRenderRefusesAVOIChoiceTheImageDoesNotHave(t *testing.T) {
	ds := threeWindowsTwoTables(t)
	for _, c := range []struct {
		choice dataset.VOIChoice
		words  string
	}{
		{dataset.VOIChoice{Kind: dataset.VOITable, Index: 2}, "has 2"},
		{dataset.VOIChoice{Kind: dataset.VOIWindow, Index: 3}, "has 3"},
		{dataset.VOIChoice{Kind: dataset.VOIWindow, Index: -1}, "count from 0"},
		{dataset.VOIChoice{Index: 0}, "VOIWindow or VOITable"},
	} {
		choice := c.choice
		_, err := ds.RenderFrame(0, &dataset.RenderOptions{VOI: &choice})
		if err == nil || !strings.Contains(err.Error(), c.words) {
			t.Errorf("%+v: %v, want an error saying %q", choice, err, c.words)
		}
	}
}

// TestVOIChoicesRefusesUnpairedWindows: PS3.3 C.11.2.1.2 requires as many
// widths as centers, so pairing three centers with two widths would be a
// guess. The default rendering, which reads only the first pair, is unchanged.
func TestVOIChoicesRefusesUnpairedWindows(t *testing.T) {
	ds := picture{allocated: 8, stored: 8, photometric: "MONOCHROME2", px: []byte{0, 255},
		text: map[tag.Tag]string{tagWindowCenter: `128\40\60`, tagWindowWidth: `256\80`}}.dataset()
	_, err := ds.VOIChoices(0)
	var count *dataset.VOICountError
	if !errors.As(err, &count) || count.Centers != 3 || count.Widths != 2 {
		t.Fatalf("VOIChoices: %v, want a *VOICountError of 3 and 2", err)
	}
	_, err = ds.RenderFrame(0, &dataset.RenderOptions{VOI: &dataset.VOIChoice{Kind: dataset.VOIWindow, Index: 1}})
	if !errors.As(err, &count) {
		t.Errorf("rendering window 1: %v, want a *VOICountError", err)
	}
	if got := grays(t, ds, nil); !sameLevels(got, []uint8{0, 255}) {
		t.Errorf("default rendering: %v, want the first pair's", got)
	}
}

// TestVOIChoicesLeavesOutAWindowItCannotUse: a center that is not a number
// and a width below 1, among good windows, are left out rather than listed
// with no Window; the good windows keep their indexes in the data set, and
// rendering by the left-out index is an error naming it.
func TestVOIChoicesLeavesOutAWindowItCannotUse(t *testing.T) {
	ds := picture{allocated: 8, stored: 8, photometric: "MONOCHROME2", px: []byte{0, 255},
		text: map[tag.Tag]string{tagWindowCenter: `128\x\60\40`, tagWindowWidth: `256\80\0\20`}}.dataset()
	choices, err := ds.VOIChoices(0)
	if err != nil {
		t.Fatalf("VOIChoices: %v", err)
	}
	var indexes []int
	for _, c := range choices {
		if c.Window == nil {
			t.Errorf("window %d is listed with no Window", c.Index)
			continue
		}
		indexes = append(indexes, c.Index)
	}
	if len(indexes) != 2 || indexes[0] != 0 || indexes[1] != 3 {
		t.Fatalf("listed windows %v, want 0 and 3", indexes)
	}
	if w := choices[1].Window; w.Center != 40 || w.Width != 20 {
		t.Errorf("window 3 is %+v, want center 40 and width 20", *w)
	}
	_, err = ds.RenderFrame(0, &dataset.RenderOptions{VOI: &dataset.VOIChoice{Kind: dataset.VOIWindow, Index: 1}})
	if err == nil || !strings.Contains(err.Error(), "window 1") {
		t.Errorf("rendering window 1: %v, want an error naming it", err)
	}
}

// TestVOIChoicesOfAnEnhancedFrame: a frame's own Frame VOI LUT functional
// group is the one listed for it, and a frame without one lists the shared
// window.
func TestVOIChoicesOfAnEnhancedFrame(t *testing.T) {
	ds := picture{allocated: 8, stored: 8, photometric: "MONOCHROME2", frames: 2, px: []byte{0, 1, 0, 1},
		text: map[tag.Tag]string{tagWindowCenter: "128", tagWindowWidth: "256"}}.dataset()
	frameVOI := dataset.NewDataset()
	_ = frameVOI.Add(dataelem.NewDataElement(tagWindowCenter, dataelem.DS, []byte(`10\20 `)))
	_ = frameVOI.Add(dataelem.NewDataElement(tagWindowWidth, dataelem.DS, []byte(`30\40 `)))
	own := dataset.NewDataset()
	if err := own.AddSequence(tag.New(0x0028, 0x9132), itemIn(t, frameVOI)); err != nil {
		t.Fatal(err)
	}
	perFrame := sequence.New()
	for _, item := range []*dataset.Dataset{own, dataset.NewDataset()} {
		if err := perFrame.Append(item); err != nil {
			t.Fatal(err)
		}
	}
	if err := ds.AddSequence(tag.New(0x5200, 0x9230), perFrame); err != nil {
		t.Fatal(err)
	}
	first, err := ds.VOIChoices(0)
	if err != nil || len(first) != 2 || first[1].Window.Center != 20 || first[1].Window.Width != 40 {
		t.Errorf("frame 0: %+v, %v; want its own two windows", first, err)
	}
	second, err := ds.VOIChoices(1)
	if err != nil || len(second) != 1 || second[0].Window.Center != 128 {
		t.Errorf("frame 1: %+v, %v; want the image's one window", second, err)
	}
	if w, ok := ds.WindowingParameters(); !ok || w.Center != 10 || w.Width != 30 {
		t.Errorf("WindowingParameters: %+v, %v; want frame 0's first window", w, ok)
	}
}

// TestWindowingParametersTellsNoWindowFromCTWindow: GetWindowingParameters
// still answers 40/400 for an image with no window, and WindowingParameters
// says there is none; with a window it keeps the fraction GetWindowingParameters
// rounds away.
func TestWindowingParametersTellsNoWindowFromCTWindow(t *testing.T) {
	none := picture{allocated: 8, stored: 8, photometric: "MONOCHROME2", px: []byte{0}}.dataset()
	if w, ok := none.WindowingParameters(); ok {
		t.Errorf("no window: %+v, true; want false", w)
	}
	if p := none.GetWindowingParameters(); p.Center != 40 || p.Width != 400 {
		t.Errorf("GetWindowingParameters with no window: %+v, want 40/400 as before", p)
	}
	ct := picture{allocated: 8, stored: 8, photometric: "MONOCHROME2", px: []byte{0},
		text: map[tag.Tag]string{tagWindowCenter: `40.4\300`, tagWindowWidth: `400.6\1500`, tagVOIFunction: "SIGMOID"}}.dataset()
	w, ok := ct.WindowingParameters()
	if !ok || w.Center != 40.4 || w.Width != 400.6 || w.Function != "SIGMOID" {
		t.Errorf("WindowingParameters: %+v, %v; want 40.4/400.6 SIGMOID", w, ok)
	}
	if p := ct.GetWindowingParameters(); p.Center != 40 || p.Width != 401 {
		t.Errorf("GetWindowingParameters: %+v, want 40/401", p)
	}
	narrow := picture{allocated: 8, stored: 8, photometric: "MONOCHROME2", px: []byte{0},
		text: map[tag.Tag]string{tagWindowCenter: "10", tagWindowWidth: "0.5"}}.dataset()
	if w, ok := narrow.WindowingParameters(); ok {
		t.Errorf("a width below 1: %+v, true; want false (PS3.3 C.11.2.1.2)", w)
	}
}

// voiOracleScript writes, with pydicom, an image of three windows and two
// VOI LUT Sequence items under the VOI LUT Function given, and prints for
// each choice the picture pydicom's apply_windowing(index=n) and
// apply_voi_lut(index=n, prefer_lut=...) make of it, brought to 8 bits as
// scripts/fixtures/render-lut.py does: "<kind> <index> <hex>" a line, then
// the same for vlut_04.dcm of pydicom-data, which has one table.
const voiOracleScript = `
import sys
import numpy as np
from pydicom.dataset import Dataset, FileMetaDataset
from pydicom.sequence import Sequence
from pydicom.uid import ExplicitVRLittleEndian
from pydicom import dcmread
from pydicom.data import get_testdata_file
from pydicom.pixels.processing import apply_voi_lut, apply_windowing

out, function = sys.argv[1], sys.argv[2]
ds = Dataset()
ds.file_meta = FileMetaDataset()
ds.file_meta.TransferSyntaxUID = ExplicitVRLittleEndian
ds.file_meta.MediaStorageSOPClassUID = "1.2.840.10008.5.1.4.1.1.7"
ds.file_meta.MediaStorageSOPInstanceUID = "1.2.3.4.5.6.7"
ds.SOPClassUID, ds.SOPInstanceUID = ds.file_meta.MediaStorageSOPClassUID, ds.file_meta.MediaStorageSOPInstanceUID
ds.Rows, ds.Columns = 4, 64
ds.SamplesPerPixel, ds.PhotometricInterpretation = 1, "MONOCHROME2"
ds.BitsAllocated, ds.BitsStored, ds.HighBit, ds.PixelRepresentation = 16, 12, 11, 0
ds.WindowCenter = [2048, 1000.5, 3000]
ds.WindowWidth = [4096, 500, 1201.25]
ds.WindowCenterWidthExplanation = ["FULL", "LOW", "HIGH"]
if function:
    ds.VOILUTFunction = function
items = []
for k, curve in enumerate([np.sqrt(np.arange(4096) / 4095), (np.arange(4096) / 4095) ** 2]):
    it = Dataset()
    it.LUTDescriptor = [4096, 0, 16]
    it.add_new(0x00283006, "OW", np.asarray((curve * 65535).round(), "<u2").tobytes())
    it.LUTExplanation = "CURVE%d" % k
    items.append(it)
ds.VOILUTSequence = Sequence(items)
stored = np.tile(np.linspace(0, 4095, 64).round().astype(np.int64), (4, 1))
ds.PixelData = stored.astype("<u2").tobytes()
ds.save_as(out, enforce_file_format=True)

def to8(v, top):
    return np.floor(np.clip(np.asarray(v, np.float64) / top * 255, 0, 255) + 0.5).astype(np.uint8)

for n in range(3):
    print("window", n, to8(apply_windowing(stored, ds, index=n), 4095).tobytes().hex())
for n in range(2):
    print("table", n, to8(apply_voi_lut(stored, ds, index=n, prefer_lut=True), 65535).tobytes().hex())
print("prefer-window", 0, to8(apply_voi_lut(stored, ds, prefer_lut=False), 4095).tobytes().hex())

path = get_testdata_file("vlut_04.dcm")
v = dcmread(path)
top = 2 ** v.VOILUTSequence[0].LUTDescriptor[2] - 1
print("vlut_04", 0, to8(apply_voi_lut(v.pixel_array, v, index=0), top).tobytes().hex(), path)
`

// TestRenderVOIChoicesMatchPydicom renders every window and table of a
// pydicom-written image, LINEAR and SIGMOID, and pydicom's vlut_04.dcm,
// with RenderOptions.VOI, and compares each pixel with what pydicom's
// apply_windowing and apply_voi_lut make of the same choice.
func TestRenderVOIChoicesMatchPydicom(t *testing.T) {
	python := outsidetools.PythonWith(t, "pydicom", "numpy")
	for _, function := range []string{"", "SIGMOID"} {
		path := filepath.Join(t.TempDir(), "voi.dcm")
		out := outsidetools.RunPython(t, python, voiOracleScript, path, function)
		for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
			fields := strings.Fields(line)
			if len(fields) < 3 {
				t.Fatalf("pydicom printed %q", line)
			}
			want, err := hex.DecodeString(fields[2])
			if err != nil {
				t.Fatal(err)
			}
			file := path
			opts := &dataset.RenderOptions{}
			switch fields[0] {
			case "window":
				opts.VOI = &dataset.VOIChoice{Kind: dataset.VOIWindow, Index: int(fields[1][0] - '0')}
			case "table":
				opts.VOI = &dataset.VOIChoice{Kind: dataset.VOITable, Index: int(fields[1][0] - '0')}
			case "prefer-window":
				opts.PreferWindow = true
			case "vlut_04":
				file = fields[3]
				opts.VOI = &dataset.VOIChoice{Kind: dataset.VOITable}
			}
			got := grays(t, readFile(t, file), opts)
			differ := 0
			for i := range got {
				if i >= len(want) || got[i] != want[i] {
					differ++
				}
			}
			if differ > 0 || len(got) != len(want) {
				t.Errorf("%q %s %s: %d of %d pixels differ from pydicom's", function, fields[0], fields[1], differ, len(want))
			}
		}
	}
}

// readFile reads a DICOM file whole.
func readFile(t *testing.T, path string) *dataset.Dataset {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = f.Close() }()
	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(f))
	if err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	return df.GetDataset()
}
