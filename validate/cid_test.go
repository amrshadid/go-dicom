package validate_test

import (
	"sort"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/codes"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/validate"
)

// codeItem is a Code Sequence item of a code.
func codeItem(t *testing.T, scheme, value, meaning string) *dataset.Dataset {
	t.Helper()
	item := dataset.NewDataset()
	put(t, item, tag.New(0x0008, 0x0100), dataelem.SH, []byte(value))
	put(t, item, tag.New(0x0008, 0x0102), dataelem.SH, []byte(scheme))
	put(t, item, tag.New(0x0008, 0x0104), dataelem.LO, []byte(meaning))
	return item
}

// contextGroupFindings lists the Context Group findings of a report as
// "severity path".
func contextGroupFindings(r *validate.Report) []string {
	var out []string
	for _, f := range r.Findings {
		if f.Rule == validate.RuleContextGroup {
			out = append(out, f.Severity.String()+" "+f.Path)
		}
	}
	return out
}

// View Code Sequence (0054,0220) of the Mammography Image module takes its
// code from DCID 4014, which is non-extensible (PS3.3 C.8-74, PS3.16 CID
// 4014): a code of the group passes, and any other is an Error for the item.
// De-identification Method Code Sequence (0012,0064) takes DCID 7050, which
// is extensible: a code outside it is a Warning. Coding Scheme Designator SRT
// is deprecated (PS3.16 Table 8-1), though its R-10242 is cranio-caudal of
// CID 4014 by the SNOMED-RT ID, and a private designator holds letters
// and digits only (PS3.16 8): each is a Warning for the designator.
func TestCodesAreCheckedAgainstTheirContextGroups(t *testing.T) {
	views, _ := codes.ContextGroup(4014)
	good := views.Codes[0]
	viewCode := tag.New(0x0054, 0x0220)
	method := tag.New(0x0012, 0x0064)
	cases := []struct {
		name string
		view *dataset.Dataset
		meth *dataset.Dataset
		want []string
	}{
		{"codes of their groups", codeItem(t, good.SchemeDesignator, good.Value, good.Meaning),
			codeItem(t, "DCM", "113100", "Basic Application Confidentiality Profile"), nil},
		{"a view not in CID 4014", codeItem(t, "SCT", "399067008", "Lateral"),
			codeItem(t, "DCM", "113100", "Basic Application Confidentiality Profile"),
			[]string{"error (0054,0220)[1]"}},
		{"a method not in CID 7050", codeItem(t, good.SchemeDesignator, good.Value, good.Meaning),
			codeItem(t, "99LOCAL", "M1", "Our own method"), []string{"warning (0012,0064)[1]"}},
		{"a deprecated scheme and a private one with an underscore", codeItem(t, "SRT", "R-10242", "cranio-caudal"),
			codeItem(t, "99_LOCAL", "M1", "Our own method"),
			[]string{"warning (0012,0064)[1]", "warning (0012,0064)[1] (0008,0102)",
				"warning (0054,0220)[1] (0008,0102)"}},
	}
	for _, c := range cases {
		ds := dataset.NewDataset()
		put(t, ds, tag.New(0x0008, 0x0016), dataelem.UI, []byte("1.2.840.10008.5.1.4.1.1.1.2"))
		putSequence(t, ds, viewCode, items(t, c.view))
		putSequence(t, ds, method, items(t, c.meth))
		got := contextGroupFindings(check(t, ds))
		sort.Strings(got)
		if strings.Join(got, "; ") != strings.Join(c.want, "; ") {
			t.Errorf("%s: %v; want %v", c.name, got, c.want)
		}
		r, err := validate.DatasetWithOptions(ds, "", validate.Options{SkipContextGroups: true})
		if err != nil {
			t.Fatal(err)
		}
		if got := contextGroupFindings(r); len(got) != 0 {
			t.Errorf("%s, with SkipContextGroups: %v", c.name, got)
		}
	}
}
