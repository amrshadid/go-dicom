package anonymize_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/anonymize"
	"github.com/amrshadid/go-dicom/tag"
)

// deidJitterScript applies pydicom deid's JITTER action, by a recipe of one
// JITTER line per keyword, to each file and prints, as JSON, the value each
// of those attributes holds at the top level of the result: {file: {"GGGGEEEE": value}}.
// Its arguments are the days, a JSON file of {file: [keyword...]}, and a
// directory for the recipes.
const deidJitterScript = `
import json, sys
from deid.dicom import replace_identifiers
from pydicom.datadict import tag_for_keyword

days, fields_path, work = sys.argv[1], sys.argv[2], sys.argv[3]
fields = json.load(open(fields_path))
out = {}
for i, (path, keywords) in enumerate(sorted(fields.items())):
    recipe = "%s/deid.recipe%d" % (work, i)
    with open(recipe, "w") as f:
        f.write("FORMAT dicom\n\n%header\n\n")
        for kw in keywords:
            f.write("JITTER %s %s\n" % (kw, days))
    ds = replace_identifiers(dicom_files=[path], deid=recipe, save=False, remove_private=False)[0]
    values = {}
    for kw in keywords:
        elem = ds.get(kw)
        if elem is None:
            values["%08X" % tag_for_keyword(kw)] = None
            continue
        value = ds.data_element(kw).value
        if isinstance(value, (list, tuple)) or type(value).__name__ == "MultiValue":
            value = "\\".join(str(v) for v in value)
        values["%08X" % tag_for_keyword(kw)] = str(value).rstrip(" \x00")
    out[path] = values
print(json.dumps(out))
`

// TestModifiedDatesAgainstPydicomDeid: pydicom deid's JITTER, given the same
// number of days on the same pydicom corpus files, moves every DA and DT
// both tools change to the same value. It runs when GODICOM_DEID_PYTHON
// names a Python with deid installed and GODICOM_PYDICOM_DATA the corpus.
//
// Where deid writes a DT at another precision than the original (it
// formats every DT as YYYYMMDDHHMMSS.FFFFFF), the date part is compared, and
// the difference is logged: PS3.5 6.2 gives a DT's precision by the
// components present, and widening it claims a precision the value never
// had.
func TestModifiedDatesAgainstPydicomDeid(t *testing.T) {
	python, corpus := os.Getenv("GODICOM_DEID_PYTHON"), os.Getenv("GODICOM_PYDICOM_DATA")
	if python == "" || corpus == "" {
		t.Skip("set GODICOM_DEID_PYTHON to a Python with deid installed and GODICOM_PYDICOM_DATA to pydicom's test_files to run this")
	}
	const days = -400
	rows := modifiedDatesRows(t)
	paths, _ := filepath.Glob(filepath.Join(corpus, "*.dcm"))
	sort.Strings(paths)

	// Our output, and the date attributes each file holds at its top level.
	ours := map[string]map[tag.Tag]string{}
	originals := map[string]map[tag.Tag]string{}
	fields := map[string][]string{}
	for _, path := range paths {
		if info, err := os.Stat(path); err != nil || info.Size() > 1<<22 {
			continue
		}
		ds, err := readDataset(t, path)
		if err != nil {
			continue
		}
		before := map[tag.Tag]string{}
		for tg, vr := range rows {
			if vr != "DA" && vr != "DT" {
				continue
			}
			if v, ok := valueOf(ds, tg); ok && v != "" {
				elem, _ := ds.Get(tg)
				if string(elem.GetVR()) != vr {
					continue // read as UN, or with another VR: deid would not jitter it as a date
				}
				before[tg] = v
				fields[path] = append(fields[path], tg.GetKeyword())
			}
		}
		if len(before) == 0 {
			continue
		}
		if err := modifiedDates(t, anonymize.FixedDateShift(days), anonymize.Options{}).Anonymize(ds); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		after := map[tag.Tag]string{}
		for tg := range before {
			after[tg], _ = valueOf(ds, tg)
		}
		ours[path], originals[path] = after, before
	}
	if len(fields) == 0 {
		t.Fatal("no corpus file holds a date of the Modified Dates column")
	}

	work := t.TempDir()
	fieldsPath := filepath.Join(work, "fields.json")
	data, _ := json.Marshal(fields)
	if err := os.WriteFile(fieldsPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(work, "jitter.py")
	if err := os.WriteFile(script, []byte(deidJitterScript), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(python, "-I", script, strconv.Itoa(days), fieldsPath, work)
	cmd.Dir = work
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("deid: %v", err)
	}
	var theirs map[string]map[string]*string
	if err := json.Unmarshal(out[strings.IndexByte(string(out), '{'):], &theirs); err != nil {
		t.Fatalf("deid's output: %v\n%s", err, out)
	}

	compared, files, widened := 0, 0, 0
	for path, after := range ours {
		files++
		for tg, mine := range after {
			theirsValue := theirs[path][fmt.Sprintf("%08X", uint32(tg))]
			name := filepath.Base(path) + " " + tg.String()
			original := originals[path][tg]
			switch {
			case theirsValue == nil:
				t.Errorf("%s %q: deid removed it, this package gave %q", name, original, mine)
				continue
			case *theirsValue == original:
				t.Logf("%s %q: deid kept it (it could not parse it); this package gave %q", name, original, mine)
				continue
			}
			compared++
			got := *theirsValue
			if rows[tg] == "DT" && got != mine && len(got) > len(mine) && strings.HasPrefix(got, mine[:min(8, len(mine))]) {
				widened++
				t.Logf("%s %q: deid wrote %q, this package %q: the same date, at a precision the original does not have", name, original, got, mine)
				continue
			}
			if got != mine {
				t.Errorf("%s %q moved %d days: deid %q, this package %q", name, original, days, got, mine)
			}
		}
	}
	t.Logf("SUMMARY %d values in %d corpus files compared with deid JITTER %d; %d DT values deid widened", compared, files, days, widened)
	if compared == 0 {
		t.Error("deid changed none of the values")
	}
}
