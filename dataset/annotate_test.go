package dataset_test

import (
	"encoding/json"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/draw"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/tag"
)

// annotatedImage is a 300 x 200 CT image of two frames with every
// attribute an annotation shows.
func annotatedImage(t *testing.T) *dataset.Dataset {
	t.Helper()
	const rows, columns = 200, 300
	ds := dataset.NewDataset()
	ds.SetTransferSyntaxUID("1.2.840.10008.1.2.1")
	px := make([]byte, 2*rows*columns)
	for i := range px {
		px[i] = byte(i / columns)
	}
	for _, e := range []*dataelem.DataElement{
		dataelem.NewDataElement(tag.New(0x0008, 0x0020), dataelem.DA, "20240131"),
		dataelem.NewDataElement(tag.New(0x0008, 0x0060), dataelem.CS, "CT"),
		dataelem.NewDataElement(tag.New(0x0010, 0x0010), dataelem.PN, "Doe^Jane^Q^Dr^III"),
		dataelem.NewDataElement(tag.New(0x0010, 0x0020), dataelem.LO, "12345"),
		dataelem.NewDataElement(tag.New(0x0010, 0x0030), dataelem.DA, "19700102"),
		dataelem.NewDataElement(tag.New(0x0010, 0x0040), dataelem.CS, "F"),
		dataelem.NewDataElement(tag.New(0x0018, 0x0050), dataelem.DS, "1.25"),
		dataelem.NewDataElement(tag.New(0x0018, 0x0060), dataelem.DS, "120"),
		dataelem.NewDataElement(tag.New(0x0018, 0x1152), dataelem.IS, "250"),
		dataelem.NewDataElement(tag.New(0x0020, 0x0011), dataelem.IS, "3"),
		dataelem.NewDataElement(tag.New(0x0020, 0x0013), dataelem.IS, "17"),
		dataelem.NewDataElement(tag.New(0x0020, 0x1041), dataelem.DS, "-102.5"),
		dataelem.NewDataElement(tag.New(0x0028, 0x0002), dataelem.US, uint16(1)),
		dataelem.NewDataElement(tag.New(0x0028, 0x0004), dataelem.CS, "MONOCHROME2"),
		dataelem.NewDataElement(tag.New(0x0028, 0x0008), dataelem.IS, "2"),
		dataelem.NewDataElement(tag.New(0x0028, 0x0010), dataelem.US, uint16(rows)),
		dataelem.NewDataElement(tag.New(0x0028, 0x0011), dataelem.US, uint16(columns)),
		dataelem.NewDataElement(tag.New(0x0028, 0x0100), dataelem.US, uint16(8)),
		dataelem.NewDataElement(tag.New(0x0028, 0x0101), dataelem.US, uint16(8)),
		dataelem.NewDataElement(tag.New(0x0028, 0x0102), dataelem.US, uint16(7)),
		dataelem.NewDataElement(tag.New(0x0028, 0x0103), dataelem.US, uint16(0)),
		dataelem.NewDataElement(tag.New(0x0028, 0x1050), dataelem.DS, `40\300`),
		dataelem.NewDataElement(tag.New(0x0028, 0x1051), dataelem.DS, `400\1500`),
		dataelem.NewDataElement(tag.New(0x7FE0, 0x0010), dataelem.OB, px),
	} {
		if err := ds.Add(e); err != nil {
			t.Fatal(err)
		}
	}
	return ds
}

// TestAnnotationText: each corner holds what its keyword names, the window
// is the one the picture is drawn through, and nothing is drawn without a
// keyword.
func TestAnnotationText(t *testing.T) {
	ds := annotatedImage(t)
	got := ds.AnnotationText(1, dataset.AnnotatePatient|dataset.AnnotateTechnique, &dataset.RenderOptions{})
	want := [4][]string{
		{"Dr Doe, Jane Q III", "ID 12345", "1970-01-02 F"},
		{"CT", "2024-01-31", "Se 3 Im 17"},
		{"Frame 2/2", "W 400 L 40"},
		{"Thk 1.25 mm", "Loc -102.5", "120 kV 250 mAs"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q\nwant %q", got, want)
	}
	if got := ds.AnnotationText(0, dataset.AnnotatePatient, nil); len(got[1])+len(got[2])+len(got[3]) != 0 {
		t.Errorf("patient alone draws technique: %q", got)
	}
	if got := ds.AnnotationText(0, dataset.AnnotateTechnique, nil)[2]; !reflect.DeepEqual(got, []string{"Frame 1/2"}) {
		t.Errorf("drawn some other way, the window is still named: %q", got)
	}
	choice := &dataset.RenderOptions{Window: &dataset.Window{Center: 10.5, Width: 99, Function: "SIGMOID"}}
	if got := ds.AnnotationText(0, dataset.AnnotateTechnique, choice)[2]; !reflect.DeepEqual(got, []string{"Frame 1/2", "W 99 L 10.5 SIGMOID"}) {
		t.Errorf("with a window of its own: %q", got)
	}
	voi := &dataset.RenderOptions{VOI: &dataset.VOIChoice{Kind: dataset.VOIWindow, Index: 1}}
	if got := ds.AnnotationText(0, dataset.AnnotateTechnique, voi)[2]; got[1] != "W 1500 L 300" {
		t.Errorf("with the second window chosen: %q", got)
	}
}

// TestAnnotatePicture: the text is drawn in the corners only, is what
// draw.Text draws of the expected lines, follows the picture's size, and a
// picture under 64 pixels on a side is left as it is.
func TestAnnotatePicture(t *testing.T) {
	ds := annotatedImage(t)
	plain, err := ds.RenderFrame(0, nil)
	if err != nil {
		t.Fatal(err)
	}
	opts := &dataset.RenderOptions{Annotate: dataset.AnnotatePatient | dataset.AnnotateTechnique}
	img, err := ds.RenderFrame(0, opts)
	if err != nil {
		t.Fatal(err)
	}
	a, b := plain.(*image.Gray), img.(*image.Gray)
	changed := 0
	for y := 0; y < 200; y++ {
		for x := 0; x < 300; x++ {
			if a.GrayAt(x, y) != b.GrayAt(x, y) {
				changed++
				if y > 2+3*draw.GlyphHeight+1 && y < 200-2-3*draw.GlyphHeight-1 {
					t.Fatalf("pixel %d,%d changed outside the corners", x, y)
				}
			}
		}
	}
	if changed == 0 {
		t.Fatal("nothing drawn")
	}
	// The top left corner is draw.Text of its lines, white with a shadow.
	want := image.NewGray(image.Rect(0, 0, 300, 200))
	copy(want.Pix, a.Pix)
	lines := ds.AnnotationText(0, dataset.AnnotatePatient, nil)[0]
	draw.Text(want, image.Rect(2, 2, 2+148, 2+3*draw.GlyphHeight), strings.Join(lines, "\n"),
		draw.TextStyle{Color: color.White, Scale: 1, Shadow: &draw.Shadow{DX: 1, DY: 1, Color: color.Black}})
	for y := 0; y < 2+3*draw.GlyphHeight; y++ {
		for x := 0; x < 150; x++ {
			if want.GrayAt(x, y) != b.GrayAt(x, y) {
				t.Fatalf("top left pixel %d,%d is %v, draw.Text of %q gives %v", x, y, b.GrayAt(x, y), lines, want.GrayAt(x, y))
			}
		}
	}
	// Bigger pictures get bigger text; tiny and short ones less or none.
	big := image.NewGray(image.Rect(0, 0, 1024, 1024))
	if r := ds.AnnotatePicture(big, 0, dataset.AnnotatePatient, nil); r.Dropped != 0 || r.TooSmall || r.Missing != 0 {
		t.Errorf("1024: %+v", r)
	}
	if w, _ := textExtent(big); w < 4*len("Dr Doe, Jane Q III")*draw.GlyphWidth-8 {
		t.Errorf("at 1024 pixels the text is %d wide, not scaled by 4", w)
	}
	if r := ds.AnnotatePicture(image.NewGray(image.Rect(0, 0, 63, 300)), 0, dataset.AnnotatePatient, nil); !r.TooSmall {
		t.Errorf("63 wide: %+v", r)
	}
	short := image.NewGray(image.Rect(0, 0, 200, 64))
	if r := ds.AnnotatePicture(short, 0, dataset.AnnotatePatient|dataset.AnnotateTechnique, nil); r.Dropped == 0 {
		t.Errorf("64 high drops no line: %+v", r)
	}
}

// textExtent is the width and height of the box around the pixels drawn.
func textExtent(img *image.Gray) (int, int) {
	r := image.Rectangle{}
	for y := 0; y < img.Rect.Dy(); y++ {
		for x := 0; x < img.Rect.Dx(); x++ {
			if img.GrayAt(x, y).Y != 0 {
				r = r.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	return r.Dx(), r.Dy()
}

// annotationScript prints, for each file, the lines an annotation shows,
// from pydicom's reading of the values, written as AnnotatePicture writes
// them.
const annotationScript = `
import sys, json, pydicom
def date(v):
    v = str(v or "").strip()
    return v[:4] + "-" + v[4:6] + "-" + v[6:] if len(v) == 8 and v.isdigit() else v
def first(ds, k):
    v = ds.get(k)
    if v is None or v == "":
        return ""
    if isinstance(v, pydicom.multival.MultiValue):
        v = v[0]
    return str(v).strip()
def num(ds, k):
    v = ds.get(k)
    if v is None or v == "":
        return ""
    if isinstance(v, pydicom.multival.MultiValue):
        v = v[0]
    return v.original_string.decode().strip() if hasattr(v, "original_string") and isinstance(v.original_string, bytes) else (v.original_string.strip() if hasattr(v, "original_string") else str(v).strip())
out = {}
for path in sys.argv[1:]:
    ds = pydicom.dcmread(path, stop_before_pixels=True)
    c = [[], [], [], []]
    def add(i, s):
        s = s.strip()
        if s:
            c[i].append(s)
    pn = ds.get("PatientName")
    if pn is not None and str(pn) != "":
        if pn.alphabetic:
            name = " ".join((pn.name_prefix + " " + pn.family_name).split())
            rest = " ".join((pn.given_name + " " + pn.middle_name).split())
            if rest:
                name += ", " + rest
            if pn.name_suffix.strip():
                name += " " + pn.name_suffix.strip()
            add(0, name)
        else:
            for g in (pn.ideographic, pn.phonetic):
                if g:
                    add(0, " ".join(g.replace("^", " ").split()))
                    break
    if first(ds, "PatientID"):
        add(0, "ID " + first(ds, "PatientID"))
    add(0, (date(first(ds, "PatientBirthDate")) + " " + first(ds, "PatientSex")).strip())
    mod = first(ds, "Modality").upper()
    add(1, mod)
    add(1, date(first(ds, "StudyDate")))
    parts = []
    if num(ds, "SeriesNumber"): parts.append("Se " + num(ds, "SeriesNumber"))
    if num(ds, "InstanceNumber"): parts.append("Im " + num(ds, "InstanceNumber"))
    add(1, " ".join(parts))
    n = ds.get("NumberOfFrames")
    if n is not None and int(n) > 1:
        add(2, "Frame 1/%d" % int(n))
    wc, ww = ds.get("WindowCenter"), ds.get("WindowWidth")
    if wc is not None and ww is not None and "VOILUTSequence" not in ds:
        if isinstance(wc, pydicom.multival.MultiValue): wc = wc[0]
        if isinstance(ww, pydicom.multival.MultiValue): ww = ww[0]
        add(2, "W %s L %s" % (format(float(ww), ".6g"), format(float(wc), ".6g")))
    if num(ds, "SliceThickness"): add(3, "Thk " + num(ds, "SliceThickness") + " mm")
    if num(ds, "SliceLocation"): add(3, "Loc " + num(ds, "SliceLocation"))
    if mod in ("CR", "DX", "CT"):
        e = []
        if num(ds, "KVP"): e.append(num(ds, "KVP") + " kV")
        if num(ds, "Exposure"): e.append(num(ds, "Exposure") + " mAs")
        add(3, " ".join(e))
    out[path] = c
print(json.dumps(out, ensure_ascii=False))
`

// TestAnnotationTextMatchesPydicom: the lines drawn hold the values
// pydicom reads, names and IDs decoded from their character sets (Greek,
// Russian, Arabic, Hebrew, Japanese, French and German among pydicom's
// charset files).
func TestAnnotationTextMatchesPydicom(t *testing.T) {
	python := outsidetools.PythonWith(t, "pydicom")
	data := outsidetools.PydicomData(t)
	files := []string{filepath.Join(data, "CT_small.dcm"), filepath.Join(data, "MR_small.dcm"), filepath.Join(data, "JPEG2000.dcm")}
	charsets, _ := filepath.Glob(filepath.Join(filepath.Dir(data), "charset_files", "chr*.dcm"))
	files = append(files, charsets...)
	var want map[string][4][]string
	out := outsidetools.RunPython(t, python, annotationScript, files...)
	if err := json.Unmarshal([]byte(out), &want); err != nil {
		t.Fatalf("%v: %.300s", err, out)
	}
	for _, path := range files {
		if _, err := os.Stat(path); err != nil {
			continue
		}
		ds := readFile(t, path)
		got := ds.AnnotationText(0, dataset.AnnotatePatient|dataset.AnnotateTechnique, &dataset.RenderOptions{})
		w := want[path]
		for i := range got {
			if len(got[i]) == 0 && len(w[i]) == 0 {
				continue
			}
			if !reflect.DeepEqual(got[i], w[i]) {
				t.Errorf("%s corner %d: %q, pydicom's values give %q", filepath.Base(path), i, got[i], w[i])
			}
		}
	}
}
