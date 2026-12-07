package validate_test

import (
	"encoding/binary"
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

// lutItem is an item of a sequence of lookup tables: a LUT Descriptor of
// entries, 0 as the first value mapped and bits, and the LUT Data given.
func lutItem(t *testing.T, entries, bits uint16, data []byte) *dataset.Dataset {
	t.Helper()
	item := dataset.NewDataset()
	d := binary.LittleEndian.AppendUint16(nil, entries)
	d = binary.LittleEndian.AppendUint16(d, 0)
	d = binary.LittleEndian.AppendUint16(d, bits)
	put(t, item, tag.New(0x0028, 0x3002), dataelem.US, d)
	put(t, item, tag.New(0x0028, 0x3006), dataelem.OW, data)
	return item
}

// words are 16-bit LUT entries.
func words(values ...uint16) []byte {
	var b []byte
	for _, v := range values {
		b = binary.LittleEndian.AppendUint16(b, v)
	}
	return b
}

// The LUT Data of a Modality or VOI LUT is checked against its LUT
// Descriptor (PS3.3 C.11.1.1.1, C.11.2.1.1): its length for the number of
// entries and their bits, and its entries within the bits.
func TestLUTDataIsCheckedAgainstItsDescriptor(t *testing.T) {
	modality := tag.New(0x0028, 0x3000)
	voi := tag.New(0x0028, 0x3010)
	cases := []struct {
		name string
		seq  tag.Tag
		item func() *dataset.Dataset
		want []string // Consistency, then Enumerated Values
	}{
		{"four 16-bit entries", modality, func() *dataset.Dataset {
			return lutItem(t, 4, 16, words(0, 100, 4096, 65535))
		}, nil},
		{"three 8-bit entries and a byte of padding", voi, func() *dataset.Dataset {
			return lutItem(t, 3, 8, []byte{0, 128, 255, 0})
		}, nil},
		{"four 8-bit entries each in a 16-bit word", voi, func() *dataset.Dataset {
			return lutItem(t, 4, 8, words(0, 1, 2, 255))
		}, []string{"(0028,3010)[1] (0028,3006) PS3.3 C.11.2.1.1"}},
		{"four 16-bit entries in six bytes", modality, func() *dataset.Dataset {
			return lutItem(t, 4, 16, words(0, 1, 2))
		}, []string{"(0028,3000)[1] (0028,3006) PS3.3 C.11.1.1.1"}},
		{"a Modality LUT of 12-bit entries", modality, func() *dataset.Dataset {
			return lutItem(t, 2, 12, words(0, 4095))
		}, []string{"enumerated (0028,3000)[1] (0028,3002) PS3.3 C.11.1.1.1"}},
	}
	for _, c := range cases {
		ds := image(t)
		putSequence(t, ds, c.seq, items(t, c.item()))
		got := findingsOf(t, ds, validate.RuleConsistency, validate.Options{})
		r, err := validate.DatasetWithOptions(ds, "", validate.Options{})
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range r.Findings {
			if f.Rule == "Enumerated Values" && strings.HasSuffix(f.Path, "(0028,3002)") {
				got = append(got, "enumerated "+f.Path+" "+f.Reference)
			}
		}
		if strings.Join(got, "; ") != strings.Join(c.want, "; ") {
			t.Errorf("%s: %v; want %v", c.name, got, c.want)
		}
	}
}

// A VOI LUT of 12-bit entries is allowed in a presentation state (PS3.3
// C.11.2.1.1), where an entry larger than 12 bits hold is reported.
func TestAPresentationStateVOILUTMayHaveTwelveBits(t *testing.T) {
	ds := dataset.NewDataset()
	put(t, ds, tag.New(0x0008, 0x0016), dataelem.UI, []byte("1.2.840.10008.5.1.4.1.1.11.1\x00"))
	softcopy := dataset.NewDataset()
	putSequence(t, softcopy, tag.New(0x0028, 0x3010), items(t, lutItem(t, 2, 12, words(0, 4096))))
	putSequence(t, ds, tag.New(0x0028, 0x3110), items(t, softcopy))
	got := findingsOf(t, ds, validate.RuleConsistency, validate.Options{})
	want := "(0028,3110)[1] (0028,3010)[1] (0028,3006) PS3.3 C.11.2.1.1"
	if strings.Join(got, "; ") != want {
		t.Errorf("%v; want %s", got, want)
	}
	r, err := validate.DatasetWithOptions(ds, "", validate.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range r.Findings {
		if strings.HasSuffix(f.Path, "(0028,3002)") && f.Rule == "Enumerated Values" {
			t.Errorf("12 bits in a presentation state: %s", f.Message)
		}
	}
}

// Referenced Frame Number is reported in a reference to an instance whose
// IOD has no frames (PS3.3 Table 10-3, Type 1C), not in one to a
// multi-frame class or a class validate does not know.
func TestReferencedFrameNumberNeedsAMultiFrameClass(t *testing.T) {
	cases := []struct {
		class string
		want  bool
	}{
		{"1.2.840.10008.5.1.4.1.1.2", true},     // CT Image
		{"1.2.840.10008.5.1.4.1.1.2.1", false},  // Enhanced CT Image
		{"1.2.840.10008.5.1.4.1.1.20", false},   // NM Image, with the Multi-frame module
		{"1.2.840.10008.5.1.4.1.1.12.1", false}, // X-Ray Angiographic, Multi-frame Conditional
		{"1.2.3.4", false},
	}
	for _, c := range cases {
		ds := image(t)
		ref := dataset.NewDataset()
		put(t, ref, tag.New(0x0008, 0x1150), dataelem.UI, []byte(c.class))
		put(t, ref, tag.New(0x0008, 0x1155), dataelem.UI, []byte("1.2.3.9\x00"))
		put(t, ref, tag.New(0x0008, 0x1160), dataelem.IS, []byte("2 "))
		putSequence(t, ds, tag.New(0x0008, 0x1140), items(t, ref))
		var got []string
		for _, f := range findingsOf(t, ds, validate.RuleConsistency, validate.Options{}) {
			if strings.Contains(f, "(0008,1160)") {
				got = append(got, f)
			}
		}
		if want := "(0008,1140)[1] (0008,1160) PS3.3 Table 10-3, PS3.5 7.4.2"; c.want && strings.Join(got, "") != want || !c.want && len(got) != 0 {
			t.Errorf("%s: %v; want it reported: %v", c.class, got, c.want)
		}
	}
}

// Referenced Series Sequence (0008,1115) is Type 1C, "Required if this
// Instance references Instances in this Study" (PS3.3 C.12.2), so one that
// references no instance, none of its items holding a Referenced Instance
// Sequence of an item with a Referenced SOP Instance UID, is reported. A
// class whose IOD has no Common Instance Reference module is not judged.
func TestReferencedSeriesSequenceReferencesAnInstance(t *testing.T) {
	series := func(instances ...*dataset.Dataset) *dataset.Dataset {
		s := dataset.NewDataset()
		put(t, s, tag.New(0x0020, 0x000E), dataelem.UI, []byte("1.2.5\x00"))
		if len(instances) > 0 {
			putSequence(t, s, tag.New(0x0008, 0x114A), items(t, instances...))
		}
		return s
	}
	instance := func(uid string) *dataset.Dataset {
		i := dataset.NewDataset()
		put(t, i, tag.New(0x0008, 0x1150), dataelem.UI, []byte(ctImage))
		if uid != "" {
			put(t, i, tag.New(0x0008, 0x1155), dataelem.UI, []byte(uid))
		}
		return i
	}
	cases := []struct {
		name   string
		class  string
		series []*dataset.Dataset
		want   bool
	}{
		{"an item with only a series", ctImage, []*dataset.Dataset{series()}, true},
		{"two items with only a series", ctImage, []*dataset.Dataset{series(), series()}, true},
		{"an instance without its UID", ctImage, []*dataset.Dataset{series(instance(""))}, true},
		{"no item", ctImage, nil, true},
		{"an instance", ctImage, []*dataset.Dataset{series(instance("1.2.3.9\x00"))}, false},
		{"an instance in the second series", ctImage, []*dataset.Dataset{series(), series(instance("1.2.3.9\x00"))}, false},
		{"a class without the module", "1.2.840.10008.5.1.4.1.1.11.1", []*dataset.Dataset{series()}, false},
	}
	for _, c := range cases {
		ds := image(t)
		put(t, ds, tag.New(0x0008, 0x0016), dataelem.UI, []byte(c.class+"\x00"))
		putSequence(t, ds, tag.New(0x0008, 0x1115), items(t, c.series...))
		var said []string
		for _, f := range findingsOf(t, ds, validate.RuleConsistency, validate.Options{}) {
			if strings.HasPrefix(f, "(0008,1115) ") {
				said = append(said, f)
			}
		}
		if c.want && strings.Join(said, "") != "(0008,1115) PS3.3 C.12.2, PS3.5 7.4.2" || !c.want && len(said) != 0 {
			t.Errorf("%s: %v; want it reported: %v", c.name, said, c.want)
		}
	}
}
