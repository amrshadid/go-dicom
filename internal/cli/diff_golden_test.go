package cli

import (
	"flag"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

var updateDiffGoldens = flag.Bool("update-diff-goldens", false, "rewrite internal/cli/testdata/diff from the current output")

// The text and the JSON that `diff` prints are read by people and by
// programs, so they are pinned byte for byte on pairs that cover what a
// comparison meets: pairs of the pydicom corpus, a copy changed by
// `modify`, nested sequences, private elements and equal files. A change to
// how the comparison is made must leave every golden as it is.

// checkDiffGolden runs diff on args, as text and as JSON, and compares each
// with its golden. Directories that differ per run are replaced by the names
// in dirs.
func checkDiffGolden(t *testing.T, name string, dirs map[string]string, args ...string) {
	t.Helper()
	for _, form := range []struct{ ext, flag string }{{"txt", ""}, {"json", "--json"}} {
		full := append([]string{}, args...)
		if form.flag != "" {
			full = append(full, form.flag)
		}
		out, code := runDiff(t, full...)
		for dir, label := range dirs {
			// JSON writes a Windows path with each backslash escaped, so its
			// escaped form is replaced first; then the separator after the
			// label is written as the goldens have it.
			out = strings.ReplaceAll(out, strings.ReplaceAll(dir, `\`, `\\`), label)
			out = strings.ReplaceAll(out, dir, label)
			out = strings.ReplaceAll(out, label+`\\`, label+"/")
			out = strings.ReplaceAll(out, label+`\`, label+"/")
		}
		got := out + "exit " + strconv.Itoa(code) + "\n"
		path := filepath.Join("testdata", "diff", name+"."+form.ext)
		if *updateDiffGoldens {
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("%v (run with -update-diff-goldens to record it)", err)
		}
		// A Windows checkout may turn the golden's line ends into CRLF.
		if got != strings.ReplaceAll(string(want), "\r\n", "\n") {
			t.Errorf("%s differs from the golden %s:\n--- got\n%s\n--- want\n%s", name, path, got, want)
		}
	}
}

// goldenNested writes a file with sequences three deep, private elements in
// a private block, and values that depend on variant (0 or 1).
func goldenNested(t *testing.T, path string, variant int) {
	t.Helper()
	leaf := func(uid string) *dataset.Dataset {
		item := dataset.NewDataset()
		for _, e := range []*dataelem.DataElement{
			dataelem.NewDataElement(tagReferencedSOP, dataelem.UI, uid),
			dataelem.NewDataElement(tag.New(0x0008, 0x1155), dataelem.UI, "1.2.3.9"),
		} {
			if err := item.Add(e); err != nil {
				t.Fatal(err)
			}
		}
		return item
	}
	seqOf := func(items ...*dataset.Dataset) *sequence.Sequence {
		s := sequence.New()
		for _, it := range items {
			if err := s.Append(it); err != nil {
				t.Fatal(err)
			}
		}
		return s
	}
	middle := func(uid string, extra bool) *dataset.Dataset {
		item := dataset.NewDataset()
		if err := item.Add(dataelem.NewDataElement(tag.New(0x0020, 0x000E), dataelem.UI, "1.5.7")); err != nil {
			t.Fatal(err)
		}
		inner := []*dataset.Dataset{leaf(uid)}
		if extra {
			inner = append(inner, leaf("1.2.3.4.5"))
		}
		if err := item.AddSequence(tagReferencedImages, seqOf(inner...)); err != nil {
			t.Fatal(err)
		}
		return item
	}
	ds := dataset.NewDataset()
	for _, e := range []*dataelem.DataElement{
		dataelem.NewDataElement(tagSOPClassUID, dataelem.UI, "1.2.840.10008.5.1.4.1.1.7"),
		dataelem.NewDataElement(tagSOPInstanceUID, dataelem.UI, "1.2.3.4"),
		dataelem.NewDataElement(tag.New(0x0009, 0x0010), dataelem.LO, "ACME 1.0"),
		dataelem.NewDataElement(tag.New(0x0009, 0x1001), dataelem.LO, []string{"alpha", "beta"}[variant]),
		dataelem.NewDataElement(tag.New(0x0009, 0x1002), dataelem.US, uint16(7+variant)),
	} {
		if err := ds.Add(e); err != nil {
			t.Fatal(err)
		}
	}
	uid := []string{"1.1.1", "1.1.2"}[variant]
	if err := ds.AddSequence(tag.New(0x0008, 0x1115), seqOf(middle(uid, variant == 1), middle("1.1.3", false))); err != nil {
		t.Fatal(err)
	}
	if variant == 0 {
		if err := ds.Add(dataelem.NewDataElement(tag.New(0x0009, 0x1003), dataelem.LO, "only here")); err != nil {
			t.Fatal(err)
		}
	}
	if err := writeDICOMFile(path, "1.2.840.10008.5.1.4.1.1.7", "1.2.3.4", ds); err != nil {
		t.Fatal(err)
	}
}

func TestDiffGoldensOnBuiltPairs(t *testing.T) {
	dir := t.TempDir()
	dirs := map[string]string{dir: "<dir>"}
	a, b, same := filepath.Join(dir, "a.dcm"), filepath.Join(dir, "b.dcm"), filepath.Join(dir, "same.dcm")
	goldenNested(t, a, 0)
	goldenNested(t, b, 1)
	goldenNested(t, same, 0)

	checkDiffGolden(t, "nested", dirs, a, b)
	checkDiffGolden(t, "nested-ignore-private", dirs, a, b, "--ignore-private")
	checkDiffGolden(t, "nested-ignore-tags", dirs, a, b, "--ignore", "ReferencedSOPClassUID,(0009,1002)", "--ignore-meta")
	checkDiffGolden(t, "identical", dirs, a, same)

	// A copy changed by the modify command.
	changed := filepath.Join(dir, "changed.dcm")
	if err := runModify("-insert", "PatientName=Roe^Jane", "-insert", "(0008,1115)[0].(0020,000E)=9.9.9", a, changed); err != nil {
		t.Fatal(err)
	}
	checkDiffGolden(t, "modified", dirs, a, changed)
}

func TestDiffGoldensOnCorpusPairs(t *testing.T) {
	dir := outsidetools.PydicomDataDir()
	if dir == "" {
		t.Skip("set GODICOM_PYDICOM_DATA to pydicom's test_files directory to run this")
	}
	scratch := t.TempDir()
	dirs := map[string]string{dir: "<corpus>", scratch: "<dir>"}
	ct := filepath.Join(dir, "CT_small.dcm")
	changed := filepath.Join(scratch, "ct-changed.dcm")
	if err := runModify("-set", "PatientName=Roe^Jane", "-set", "StudyDescription=Changed", "-delete", "(0008,0060)", ct, changed); err != nil {
		t.Fatal(err)
	}
	checkDiffGolden(t, "corpus-ct-identical", dirs, ct, ct)
	checkDiffGolden(t, "corpus-ct-modified", dirs, ct, changed)
	checkDiffGolden(t, "corpus-private-sequences", dirs, filepath.Join(dir, "priv_SQ.dcm"), filepath.Join(dir, "nested_priv_SQ.dcm"))
	checkDiffGolden(t, "corpus-implicit-big-endian", dirs, filepath.Join(dir, "MR_small_bigendian.dcm"), filepath.Join(dir, "MR_small_implicit.dcm"))
	checkDiffGolden(t, "corpus-encapsulated", dirs, filepath.Join(dir, "MR_small_RLE.dcm"), filepath.Join(dir, "MR_small.dcm"))
	checkDiffGolden(t, "corpus-nested-sequences", dirs, filepath.Join(dir, "rtplan.dcm"), filepath.Join(dir, "rtstruct.dcm"))
	checkDiffGolden(t, "corpus-ignore", dirs, ct, filepath.Join(dir, "MR_small.dcm"), "--ignore-meta", "--ignore-private", "--ignore", "PatientName")
}

// A file that repeats a tag (the reader keeps each) is compared occurrence
// by occurrence, as it was before diff ran on data sets, which hold one
// element per tag. The files are hand built: a Patient's Name once, twice,
// twice with another second, and three times; and repeats inside items.
func TestDiffGoldensOnRepeatedElements(t *testing.T) {
	dirs := map[string]string{filepath.Join("testdata", "diff", "repeats"): "<repeats>"}
	file := func(name string) string { return filepath.Join("testdata", "diff", "repeats", name+".dcm") }
	checkDiffGolden(t, "repeat-removed", dirs, file("twice"), file("once"))
	checkDiffGolden(t, "repeat-added", dirs, file("once"), file("twice"))
	checkDiffGolden(t, "repeat-changed", dirs, file("twice"), file("twice-other"))
	checkDiffGolden(t, "repeat-extra", dirs, file("thrice"), file("twice"))
	checkDiffGolden(t, "repeat-same", dirs, file("twice"), file("twice"))
	// Inside items, at any depth, in one file only, and in text that is
	// decoded by the Specific Character Set of its data set.
	for _, name := range []string{"item", "deep", "itemonly", "charset"} {
		checkDiffGolden(t, "repeat-"+name, dirs, file(name+"-a"), file(name+"-b"))
	}
}
