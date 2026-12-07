package validate_test

import (
	"sort"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/validate"
)

// findingsOf are the findings of one rule for a data set, as "path
// reference", sorted.
func findingsOf(t *testing.T, ds *dataset.Dataset, rule string, opts validate.Options) []string {
	t.Helper()
	r, err := validate.DatasetWithOptions(ds, "", opts)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, f := range r.Findings {
		if f.Rule == rule {
			if f.Severity != validate.Error {
				t.Errorf("%s %s is %s", f.Path, f.Rule, f.Severity)
			}
			out = append(out, f.Path+" "+f.Reference)
		}
	}
	sort.Strings(out)
	return out
}

// The private data elements of a data set and its items are checked
// against PS3.5 7.8.1, each item with its own reservations; with
// SkipPrivate they are not.
func TestPrivateDataElementsAreChecked(t *testing.T) {
	creator := tag.New(0x0029, 0x0010)
	element := tag.New(0x0029, 0x1001)
	cases := []struct {
		name   string
		change func(ds *dataset.Dataset)
		want   []string
	}{
		{"a block and its creator", func(ds *dataset.Dataset) {
			put(t, ds, creator, dataelem.LO, []byte("ACME 1.0"))
			put(t, ds, element, dataelem.LO, []byte("x "))
		}, nil},
		{"a creator with no elements", func(ds *dataset.Dataset) {
			put(t, ds, creator, dataelem.LO, []byte("ACME 1.0"))
		}, nil},
		{"an element without its creator", func(ds *dataset.Dataset) {
			put(t, ds, element, dataelem.LO, []byte("x "))
		}, []string{"(0029,1001) PS3.5 7.8.1"}},
		{"an empty creator", func(ds *dataset.Dataset) {
			put(t, ds, creator, dataelem.LO, []byte("  "))
		}, []string{"(0029,0010) PS3.5 7.8.1"}},
		{"a creator of VR SH", func(ds *dataset.Dataset) {
			put(t, ds, creator, dataelem.SH, []byte("ACME"))
		}, []string{"(0029,0010) PS3.5 7.8.1"}},
		{"a creator of two values", func(ds *dataset.Dataset) {
			put(t, ds, creator, dataelem.LO, []byte(`ACME\ACME2 `))
		}, []string{"(0029,0010) PS3.5 7.8.1"}},
		{"a creator outside the default repertoire", func(ds *dataset.Dataset) {
			put(t, ds, creator, dataelem.LO, []byte("ACM\xc9"))
		}, []string{"(0029,0010) PS3.5 7.8.1"}},
		{"one creator for two blocks", func(ds *dataset.Dataset) {
			put(t, ds, creator, dataelem.LO, []byte("ACME"))
			put(t, ds, tag.New(0x0029, 0x0011), dataelem.LO, []byte("ACME"))
		}, []string{"(0029,0011) PS3.5 7.8.1"}},
		{"an element in (gggg,0001-000F)", func(ds *dataset.Dataset) {
			put(t, ds, tag.New(0x0029, 0x000D), dataelem.LO, []byte("x "))
		}, []string{"(0029,000D) PS3.5 7.8.1"}},
		{"an element in (gggg,0100-0FFF)", func(ds *dataset.Dataset) {
			put(t, ds, tag.New(0x0029, 0x0200), dataelem.LO, []byte("x "))
		}, []string{"(0029,0200) PS3.5 7.8.1"}},
		{"an element of group 0007", func(ds *dataset.Dataset) {
			put(t, ds, tag.New(0x0007, 0x0010), dataelem.LO, []byte("ACME"))
		}, []string{"(0007,0010) PS3.5 7.8.1"}},
		{"an item that leans on the creator of the data set it is in", func(ds *dataset.Dataset) {
			put(t, ds, creator, dataelem.LO, []byte("ACME"))
			item := dataset.NewDataset()
			put(t, item, element, dataelem.LO, []byte("x "))
			putSequence(t, ds, tag.New(0x0029, 0x1002), items(t, item))
		}, []string{"(0029,1002)[1] (0029,1001) PS3.5 7.8.1"}},
		{"an item with its own creator", func(ds *dataset.Dataset) {
			put(t, ds, creator, dataelem.LO, []byte("ACME"))
			item := dataset.NewDataset()
			put(t, item, tag.New(0x0029, 0x0012), dataelem.LO, []byte("ACME"))
			put(t, item, tag.New(0x0029, 0x1201), dataelem.LO, []byte("x "))
			putSequence(t, ds, tag.New(0x0029, 0x1002), items(t, item))
		}, nil},
	}
	for _, c := range cases {
		ds := image(t)
		c.change(ds)
		got := findingsOf(t, ds, validate.RulePrivate, validate.Options{})
		if strings.Join(got, "; ") != strings.Join(c.want, "; ") {
			t.Errorf("%s: %v; want %v", c.name, got, c.want)
		}
		if got := findingsOf(t, ds, validate.RulePrivate, validate.Options{SkipPrivate: true}); len(got) != 0 {
			t.Errorf("%s, with SkipPrivate: %v", c.name, got)
		}
	}
}
