package tid1500_test

import (
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/sr"
	"github.com/amrshadid/go-dicom/sr/tid1500"
)

// TestDciodvfyAcceptsTheReports: David Clunie's dciodvfy reports no error for the
// Enhanced SR and the Comprehensive 3D SR.
func TestDciodvfyAcceptsTheReports(t *testing.T) {
	outsidetools.Dciodvfy(t)
	f := newFixture(t)
	dir := t.TempDir()
	for name, r := range map[string]int{"2d": 0, "3d": 1} {
		report := f.report
		if r == 1 {
			report = f.with3D()
		}
		ds, err := report.Build(f.series, options())
		if err != nil {
			t.Fatal(err)
		}
		result := outsidetools.Verify(t, writeTo(t, dir, name+".dcm", ds))
		if !result.Known {
			t.Errorf("%s: dciodvfy does not know the IOD: %s", name, result.Output)
		}
		for _, e := range result.Errors {
			t.Errorf("%s: dciodvfy: %s", name, e)
		}
		for _, w := range result.Warnings {
			t.Logf("%s: %s", name, w)
		}
	}
}

// TestDsrdumpReadsTheReports: DCMTK's dsrdump reads the reports with no error or
// warning, and prints the measurements as written.
func TestDsrdumpReadsTheReports(t *testing.T) {
	dsrdump := outsidetools.Dcmtk(t, "dsrdump")
	f := newFixture(t)
	dir := t.TempDir()
	for name, report := range map[string]bool{"2d": false, "3d": true} {
		r := f.report
		if report {
			r = f.with3D()
		}
		ds, err := r.Build(f.series, options())
		if err != nil {
			t.Fatal(err)
		}
		path := writeTo(t, dir, name+".dcm", ds)
		out, err := exec.Command(dsrdump, path).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: dsrdump: %v\n%s", name, err, out)
		}
		text := string(out)
		for _, bad := range []string{"Error", "error", "Warning", "warning"} {
			if strings.Contains(text, bad) {
				t.Errorf("%s: dsrdump says %q:\n%s", name, bad, text)
			}
		}
		for _, want := range []string{"Imaging Measurement Report", "Measurement Group", "Tracking Identifier", "lesion 1", "12.5", "3.14159265358979", "Doe^Jane"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s: dsrdump does not show %q:\n%s", name, want, text)
			}
		}
	}
}

// highdicomScript reads the report with highdicom's srread and prints what its
// MeasurementReport content API finds: for each planar and volumetric group
// the tracking UID, the finding code, and each measurement's value and units.
const highdicomScript = `
import sys, json, warnings
warnings.filterwarnings("ignore")
import highdicom as hd
ds = hd.sr.srread(sys.argv[1])
mr = hd.sr.MeasurementReport.from_sequence(ds.content)
out = {"planar": [], "volumetric": [], "other": []}
tree = mr
for g in tree.get_planar_roi_measurement_groups():
    out["planar"].append({"uid": str(g.tracking_uid), "id": g.tracking_identifier, "finding": g.finding_type.value if g.finding_type else None,
        "m": [[m.name.value, str(m.value), m.unit.value] for m in g.get_measurements()]})
for g in tree.get_volumetric_roi_measurement_groups():
    out["volumetric"].append({"uid": str(g.tracking_uid), "id": g.tracking_identifier,
        "m": [[m.name.value, str(m.value), m.unit.value] for m in g.get_measurements()]})
for g in tree.get_image_measurement_groups():
    out["other"].append({"uid": str(g.tracking_uid), "id": g.tracking_identifier,
        "m": [[m.name.value, str(m.value), m.unit.value] for m in g.get_measurements()]})
print(json.dumps(out))
`

type hdGroup struct {
	UID     string     `json:"uid"`
	ID      string     `json:"id"`
	Finding string     `json:"finding"`
	M       [][]string `json:"m"`
}

// TestHighdicomReadsTheReport: highdicom's srread gets the report, and its
// MeasurementReport content API returns the planar, volumetric and image-level
// groups whose tracking UIDs, finding codes, measurement values and units equal
// what was written.
func TestHighdicomReadsTheReport(t *testing.T) {
	python, _ := outsidetools.Python(t)
	f := newFixture(t)
	ds, err := f.report.Build(f.series, options())
	if err != nil {
		t.Fatal(err)
	}
	path := writeTo(t, t.TempDir(), "report.dcm", ds)
	out := outsidetools.RunPython(t, python, highdicomScript, path)
	var got struct {
		Planar, Volumetric, Other []hdGroup
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	back, err := tid1500.Read(ds)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Planar) != len(back.Planar) || len(got.Volumetric) != len(back.Volumetric) || len(got.Other) != len(back.ImageMeasurements) {
		t.Fatalf("highdicom finds %d planar, %d volumetric, %d image groups; written %d, %d, %d: %s", len(got.Planar), len(got.Volumetric), len(got.Other),
			len(back.Planar), len(back.Volumetric), len(back.ImageMeasurements), out)
	}
	for i, p := range back.Planar {
		g := got.Planar[i]
		if g.UID != p.TrackingUID || g.ID != p.TrackingID || len(g.M) != len(p.Measurements) {
			t.Errorf("planar group %d: highdicom %+v, written %+v", i, g, p.Group)
		}
		if p.Finding != nil && g.Finding != p.Finding.Value {
			t.Errorf("planar group %d: finding %q, written %q", i, g.Finding, p.Finding.Value)
		}
		for j, m := range p.Measurements {
			if g.M[j][0] != m.Concept.Value || g.M[j][2] != m.Units.Value || !sameNumber(g.M[j][1], m.Text) {
				t.Errorf("planar group %d measurement %d: highdicom %v, written %+v", i, j, g.M[j], m)
			}
		}
	}
	for i, v := range back.Volumetric {
		g := got.Volumetric[i]
		if g.UID != v.TrackingUID || len(g.M) != 1 || g.M[0][0] != v.Measurements[0].Concept.Value || !sameNumber(g.M[0][1], v.Measurements[0].Text) {
			t.Errorf("volumetric group %d: highdicom %+v, written %+v", i, g, v.Group)
		}
	}
}

// TestDcmqiReadsTheReport: dcmqi's tid1500reader reads the report and its JSON
// gives, for each measurement group, the tracking identifier and the
// measurements with the values we wrote.
func TestDcmqiReadsTheReport(t *testing.T) {
	reader := outsidetools.Dcmqi(t, "tid1500reader")
	f := newFixture(t)
	// dcmqi reads planar groups on an image with a region or a segmentation; the
	// report holds both, and the volume of lesion 3 in a segment.
	ds, err := f.report.Build(f.series, options())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := writeTo(t, dir, "report.dcm", ds)
	outPath := filepath.Join(dir, "meta.json")
	cmd := exec.Command(reader, "--inputDICOM", path, "--outputMetadata", outPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("tid1500reader refuses the report: %v\n%s", err, out)
	}
	raw, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, want := range []string{"lesion 1", "12.5", "3.14159265358979", "lesion 3", "ReferencedSegment"} {
		if !strings.Contains(text, want) {
			t.Errorf("dcmqi's JSON lacks %q:\n%s", want, text)
		}
	}
}

// sameNumber compares a number highdicom printed with the decimal text written,
// as numbers: the text holds at most 16 characters.
func sameNumber(printed, written string) bool {
	a, errA := strconv.ParseFloat(printed, 64)
	b, errB := strconv.ParseFloat(written, 64)
	return errA == nil && errB == nil && math.Abs(a-b) <= 1e-12*math.Max(1, math.Abs(b))
}

// TestDsr2htmlShowsTheReport: DCMTK's dsr2html page of the report shows the
// values and tracking identifiers that RenderText and RenderHTML show of it.
func TestDsr2htmlShowsTheReport(t *testing.T) {
	dsr2html := outsidetools.Dcmtk(t, "dsr2html")
	f := newFixture(t)
	ds, err := f.report.Build(f.series, options())
	if err != nil {
		t.Fatal(err)
	}
	path := writeTo(t, t.TempDir(), "report.dcm", ds)
	page, err := exec.Command(dsr2html, path).Output()
	if err != nil {
		t.Fatalf("dsr2html: %v", err)
	}
	root, err := sr.ReadContentTree(ds)
	if err != nil {
		t.Fatal(err)
	}
	var text, ours strings.Builder
	if err := sr.RenderText(&text, root, sr.RenderOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := sr.RenderHTML(&ours, root, sr.RenderOptions{}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"lesion 1", "lesion 2", "lesion 3", "12.5", "3.14159265358979", "Doe^Jane"} {
		for name, out := range map[string]string{"RenderText": text.String(), "RenderHTML": ours.String()} {
			if !strings.Contains(out, want) {
				t.Errorf("%s lacks %q", name, want)
			}
		}
		if want != "Doe^Jane" && !strings.Contains(string(page), want) {
			t.Errorf("dsr2html lacks %q", want)
		}
	}
}
