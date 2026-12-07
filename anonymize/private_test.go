package anonymize_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/anonymize"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/tag"
)

// twoBlocks builds a data set where one vendor, which Table E.3.10-1 does not
// list, keeps the same two attributes in two blocks of group 0029, the block
// numbers being the file's own choice (PS3.5 7.8.1): element 01 is the one a
// caller keeps, element 02 is not.
func twoBlocks(t *testing.T) *dataset.Dataset {
	t.Helper()
	ds := dataset.NewDataset()
	withValue(t, ds, tag.New(0x0029, 0x0010), dataelem.LO, "ACME VENDOR")
	withValue(t, ds, tag.New(0x0029, 0x1001), dataelem.LO, "SCANNER MODE A")
	withValue(t, ds, tag.New(0x0029, 0x1002), dataelem.LO, "DOE^JANE PID12345")
	withValue(t, ds, tag.New(0x0029, 0x0042), dataelem.LO, "ACME VENDOR")
	withValue(t, ds, tag.New(0x0029, 0x4201), dataelem.LO, "SCANNER MODE B")
	withValue(t, ds, tag.New(0x0029, 0x4202), dataelem.LO, "DOE^JANE PID12345")
	// Another vendor's element 01, which nobody asked to keep.
	withValue(t, ds, tag.New(0x0029, 0x0011), dataelem.LO, "OTHER VENDOR")
	withValue(t, ds, tag.New(0x0029, 0x1101), dataelem.LO, "OTHER")
	return ds
}

func present(ds *dataset.Dataset, tags ...tag.Tag) (got []tag.Tag) {
	for _, tg := range tags {
		if _, ok := ds.Get(tg); ok {
			got = append(got, tg)
		}
	}
	return got
}

// TestSetPrivateActionKeepsTheElementInAnyBlock proves a kept private element
// survives with its creator whichever block the creator sits in, under the
// Basic Profile and under Retain Safe Private, and that everything else
// private goes.
func TestSetPrivateActionKeepsTheElementInAnyBlock(t *testing.T) {
	for name, opts := range map[string]anonymize.Options{
		"basic":       {},
		"safeprivate": {RetainSafePrivate: true},
	} {
		t.Run(name, func(t *testing.T) {
			ds := twoBlocks(t)
			a := mustNew(t, opts)
			a.SetPrivateAction(0x0029, "ACME VENDOR", 0x01, anonymize.ActionKeep)
			if err := a.Anonymize(ds); err != nil {
				t.Fatal(err)
			}
			want := []tag.Tag{tag.New(0x0029, 0x0010), tag.New(0x0029, 0x1001), tag.New(0x0029, 0x0042), tag.New(0x0029, 0x4201)}
			if got := present(ds, want...); len(got) != len(want) {
				t.Errorf("kept %v of %v", got, want)
			}
			gone := []tag.Tag{tag.New(0x0029, 0x1002), tag.New(0x0029, 0x4202), tag.New(0x0029, 0x0011), tag.New(0x0029, 0x1101)}
			if got := present(ds, gone...); len(got) != 0 {
				t.Errorf("%v survived", got)
			}
		})
	}
}

// TestSetPrivateActionRemoveBeatsTheTable proves a caller can remove a private
// attribute Table E.3.10-1 lists, under Retain Safe Private.
func TestSetPrivateActionRemoveBeatsTheTable(t *testing.T) {
	ds := dataset.NewDataset()
	withValue(t, ds, tag.New(0x00E1, 0x0010), dataelem.LO, "ELSCINT1")
	withValue(t, ds, tag.New(0x00E1, 0x1021), dataelem.DS, "1.5")
	withValue(t, ds, tag.New(0x00E1, 0x1050), dataelem.DS, "2.5")
	a := mustNew(t, anonymize.Options{RetainSafePrivate: true})
	a.SetPrivateAction(0x00E1, "ELSCINT1", 0x21, anonymize.ActionRemove)
	if err := a.Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	if len(present(ds, tag.New(0x00E1, 0x1021))) != 0 {
		t.Error("a removed safe attribute survived")
	}
	if len(present(ds, tag.New(0x00E1, 0x0010), tag.New(0x00E1, 0x1050))) != 2 {
		t.Error("the other safe attribute or the creator was removed")
	}
}

// TestSetPrivateActionEmpties proves an action other than keep is applied.
func TestSetPrivateActionEmpties(t *testing.T) {
	ds := twoBlocks(t)
	a := mustNew(t, anonymize.Options{})
	a.SetPrivateAction(0x0029, "ACME VENDOR", 0x02, anonymize.ActionEmpty)
	if err := a.Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	for _, tg := range []tag.Tag{tag.New(0x0029, 0x1002), tag.New(0x0029, 0x4202)} {
		if v, ok := valueOf(ds, tg); !ok || v != "" {
			t.Errorf("%s = %q, %v; want present and empty", tg, v, ok)
		}
	}
	if len(present(ds, tag.New(0x0029, 0x1001))) != 0 {
		t.Error("an unlisted private element survived")
	}
}

// TestCustomActionOnARawPrivateTagIsHonored proves SetCustomAction on a
// private tag keeps that element, and its creator, with and without Retain
// Safe Private; it names one block and no other.
func TestCustomActionOnARawPrivateTagIsHonored(t *testing.T) {
	for _, safe := range []bool{false, true} {
		ds := twoBlocks(t)
		a := mustNew(t, anonymize.Options{RetainSafePrivate: safe})
		a.SetCustomAction(tag.New(0x0029, 0x1001), anonymize.ActionKeep)
		if err := a.Anonymize(ds); err != nil {
			t.Fatal(err)
		}
		if got := present(ds, tag.New(0x0029, 0x0010), tag.New(0x0029, 0x1001)); len(got) != 2 {
			t.Errorf("safe=%v: kept %v", safe, got)
		}
		if got := present(ds, tag.New(0x0029, 0x0042), tag.New(0x0029, 0x4201), tag.New(0x0029, 0x1002)); len(got) != 0 {
			t.Errorf("safe=%v: %v survived", safe, got)
		}
		if d := a.Explain(tag.New(0x0029, 0x1001)); d.Action != anonymize.ActionKeep || !d.Custom {
			t.Errorf("safe=%v: Explain = %+v", safe, d)
		}
	}
}

// allOptions selects every option that can be combined with Retain Safe
// Private and still run (Modified Dates needs a shifter).
func allOptions() anonymize.Options {
	return anonymize.Options{
		RetainSafePrivate: true, RetainUIDs: true, RetainDeviceIdentity: true,
		RetainInstitutionIdentity: true, RetainPatientCharacteristics: true,
		Dates: anonymize.DatesFull, CleanDescriptors: true, CleanStructuredContent: true,
		CleanGraphics: true,
	}
}

// TestEveryTableRowSurvivesRetainSafePrivate builds a data set from
// Table E.3.10-1 itself, each creator in a block of its own, and proves the
// option keeps every row and its creator, alone and with every other option.
// The table has five columns (data element, creator, VR, VM, meaning) and no
// condition on a row: no meaning reads as one, so a row is kept whatever the
// SOP class.
func TestEveryTableRowSurvivesRetainSafePrivate(t *testing.T) {
	build := func() (*dataset.Dataset, []tag.Tag, int) {
		ds := dataset.NewDataset()
		var want []tag.Tag
		next := map[uint16]uint16{}
		blockOf := map[string]uint16{}
		for e := range anonymize.SafePrivateEntries() {
			key := fmt.Sprintf("%04X/%s", e.Group, e.Creator)
			b, ok := blockOf[key]
			if !ok {
				if next[e.Group] == 0 {
					next[e.Group] = 0x10
				}
				b = next[e.Group]
				next[e.Group]++
				blockOf[key] = b
				withValue(t, ds, tag.New(e.Group, b), dataelem.LO, e.Creator)
				want = append(want, tag.New(e.Group, b))
			}
			vr := e.VR
			if vr == "" {
				vr = dataelem.LO
			}
			tg := tag.New(e.Group, b<<8|uint16(e.Element))
			if err := ds.Add(dataelem.NewDataElement(tg, vr, []byte("12345678"))); err != nil {
				t.Fatalf("%+v: %v", e, err)
			}
			want = append(want, tg)
		}
		return ds, want, len(blockOf)
	}
	for name, opts := range map[string]anonymize.Options{
		"alone":      {RetainSafePrivate: true},
		"everything": allOptions(),
	} {
		t.Run(name, func(t *testing.T) {
			ds, want, creators := build()
			if len(want) != 479+creators {
				t.Fatalf("built %d elements for 479 rows and %d creators", len(want), creators)
			}
			if err := mustNew(t, opts).Anonymize(ds); err != nil {
				t.Fatal(err)
			}
			if got := present(ds, want...); len(got) != len(want) {
				t.Errorf("%d of %d elements survived", len(got), len(want))
			}
		})
	}
}

// TestRetainSafePrivateWithEachOption proves unsafe private elements go and
// safe ones stay under the option alone and with each other option on.
func TestRetainSafePrivateWithEachOption(t *testing.T) {
	for name, mod := range map[string]func(*anonymize.Options){
		"uids":        func(o *anonymize.Options) { o.RetainUIDs = true },
		"device":      func(o *anonymize.Options) { o.RetainDeviceIdentity = true },
		"institution": func(o *anonymize.Options) { o.RetainInstitutionIdentity = true },
		"patient":     func(o *anonymize.Options) { o.RetainPatientCharacteristics = true },
		"fulldates":   func(o *anonymize.Options) { o.Dates = anonymize.DatesFull },
		"descriptors": func(o *anonymize.Options) { o.CleanDescriptors = true },
		"structured":  func(o *anonymize.Options) { o.CleanStructuredContent = true },
		"graphics":    func(o *anonymize.Options) { o.CleanGraphics = true },
		"all":         func(o *anonymize.Options) { *o = allOptions() },
	} {
		t.Run(name, func(t *testing.T) {
			o := anonymize.Options{RetainSafePrivate: true}
			mod(&o)
			ds := dataset.NewDataset()
			withValue(t, ds, tag.New(0x00E1, 0x0010), dataelem.LO, "ELSCINT1")
			withValue(t, ds, tag.New(0x00E1, 0x1021), dataelem.DS, "1.5")
			withValue(t, ds, tag.New(0x00E1, 0x1099), dataelem.LO, "DOE^JANE PID12345")
			withValue(t, ds, tag.New(0x0029, 0x0010), dataelem.LO, "ACME VENDOR")
			withValue(t, ds, tag.New(0x0029, 0x1001), dataelem.LO, "DOE^JANE PID12345")
			if err := mustNew(t, o).Anonymize(ds); err != nil {
				t.Fatal(err)
			}
			if len(present(ds, tag.New(0x00E1, 0x0010), tag.New(0x00E1, 0x1021))) != 2 {
				t.Error("the safe attribute or its creator was removed")
			}
			if got := present(ds, tag.New(0x00E1, 0x1099), tag.New(0x0029, 0x0010), tag.New(0x0029, 0x1001)); len(got) != 0 {
				t.Errorf("%v survived", got)
			}
		})
	}
}

// TestPydicomFindsAKeptPrivateBlock writes an output with a kept private
// block and asks pydicom to find the creator and read the element.
func TestPydicomFindsAKeptPrivateBlock(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not on PATH")
	}
	if err := exec.Command(python, "-I", "-c", "import pydicom").Run(); err != nil {
		t.Skip("pydicom is not installed")
	}
	ds := twoBlocks(t)
	withValue(t, ds, tag.New(0x0008, 0x0016), dataelem.UI, "1.2.840.10008.5.1.4.1.1.7")
	withValue(t, ds, tag.New(0x0008, 0x0018), dataelem.UI, "1.2.3.4")
	a := mustNew(t, anonymize.Options{RetainSafePrivate: true})
	a.SetPrivateAction(0x0029, "ACME VENDOR", 0x01, anonymize.ActionKeep)
	if err := a.Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "kept.dcm")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	w := filewriter.NewDICOMFileWriter(filebase.NewFileWriter(f))
	w.SetFileMetaInfo(&filewriter.FileMetaInfo{
		MediaStorageSOPClassUID: "1.2.840.10008.5.1.4.1.1.7", MediaStorageSOPInstanceUID: "1.2.3.4",
		TransferSyntaxUID: "1.2.840.10008.1.2.1",
	})
	if err := w.AddDataElements(filewriter.ElementsFromDataset(ds)); err != nil {
		t.Fatal(err)
	}
	if err := w.Write(); err != nil {
		t.Fatal(err)
	}
	script := `
import sys, pydicom
ds = pydicom.dcmread(sys.argv[1])
b = ds.private_block(0x0029, "ACME VENDOR")
print(b.block_start, str(b[0x01].value).strip())
`
	out, err := exec.Command(python, "-I", "-c", script, path).CombinedOutput()
	if err != nil {
		t.Fatalf("pydicom: %v\n%s", err, out)
	}
	// pydicom finds the first block of the creator, 0x10.
	if got := string(out); got != "4096 SCANNER MODE A\n" {
		t.Errorf("pydicom printed %q", got)
	}
}

// TestSafePrivateTextUnderCleanDescriptors: a private attribute Retain Safe
// Private keeps (PS3.15 E.3.10) is cleaned as a descriptor under Clean
// Descriptors (E.3.5) when its value is text, and kept as it is otherwise.
// Explain said C and ActionClean for it, yet the value was kept untouched:
// "SMITH JOHN" in GEMS_ACQU_01 (0019,xx9E) survived ScrubKnownIdentifiers
// with the patient named SMITH^JOHN. Without Clean Descriptors it is kept,
// and Explain says so; ExplainIn, which sees the creator and the value,
// says exactly what is done to each element.
func TestSafePrivateTextUnderCleanDescriptors(t *testing.T) {
	build := func() *dataset.Dataset {
		ds := dataset.NewDataset()
		withValue(t, ds, tag.New(0x0010, 0x0010), dataelem.PN, "SMITH^JOHN")
		withValue(t, ds, tag.New(0x0019, 0x0010), dataelem.LO, "GEMS_ACQU_01")
		withValue(t, ds, tag.New(0x0019, 0x1023), dataelem.DS, "1.5")
		withValue(t, ds, tag.New(0x0019, 0x109E), dataelem.LO, "SMITH JOHN")
		withValue(t, ds, tag.New(0x0029, 0x0010), dataelem.LO, "ACME VENDOR")
		withValue(t, ds, tag.New(0x0029, 0x1001), dataelem.LO, "SMITH JOHN")
		return ds
	}
	text, number, unsafe := tag.New(0x0019, 0x109E), tag.New(0x0019, 0x1023), tag.New(0x0029, 0x1001)
	for _, c := range []struct {
		name     string
		opts     anonymize.Options
		wantText string
		action   anonymize.Action // of the text element, by ExplainIn and by Explain
	}{
		{"retain safe private", anonymize.Options{RetainSafePrivate: true}, "SMITH JOHN", anonymize.ActionKeep},
		{"with clean descriptors", anonymize.Options{RetainSafePrivate: true, CleanDescriptors: true}, "", anonymize.ActionClean},
	} {
		a := mustNewConfig(t, anonymize.Config{Options: c.opts, TextCleaner: anonymize.ScrubKnownIdentifiers})
		ds := build()
		for _, e := range []struct {
			tg     tag.Tag
			code   string
			action anonymize.Action
		}{{text, "C", c.action}, {number, "C", anonymize.ActionKeep}, {unsafe, "X", anonymize.ActionRemove}} {
			if d := a.ExplainIn(ds, e.tg); d.Code != e.code || d.Action != e.action {
				t.Errorf("%s: ExplainIn %v = %+v, want code %s action %v", c.name, e.tg, d, e.code, e.action)
			}
		}
		if d := a.Explain(text); d.Code != "C" || d.Column != anonymize.ColumnRetainSafePrivate || d.Action != c.action {
			t.Errorf("%s: Explain %v = %+v, want C from Retain Safe Private, action %v", c.name, text, d, c.action)
		}
		if err := a.Anonymize(ds); err != nil {
			t.Fatal(err)
		}
		got, ok := ds.Text(text)
		if !ok {
			t.Fatalf("%s: the safe private text was removed", c.name)
		}
		switch {
		case c.wantText != "" && got != c.wantText:
			t.Errorf("%s: safe private text %q, want it kept as %q", c.name, got, c.wantText)
		case c.wantText == "" && (strings.Contains(got, "SMITH") || strings.Contains(got, "JOHN")):
			t.Errorf("%s: safe private text %q still names the patient", c.name, got)
		}
		if v, _ := ds.Text(number); strings.TrimSpace(v) != "1.5" {
			t.Errorf("%s: the safe private number is %q, want it kept", c.name, v)
		}
		if ds.Contains(unsafe) {
			t.Errorf("%s: an unsafe private attribute survived", c.name)
		}
	}
}
