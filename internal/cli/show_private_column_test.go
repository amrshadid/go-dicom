package cli

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/tag"
)

// privateFile writes a data set with two private blocks: the GEMS_IDEN_01
// block of group 0009, whose element 1001 the built-in private dictionary
// names, and a block of a creator it does not know. The second also has an
// element in a group with no creator element, which has no creator to name.
func privateFile(t testing.TB) string {
	t.Helper()
	ds := dataset.NewDataset()
	add := func(g, e uint16, vr dataelem.VR, v string) {
		if len(v)%2 == 1 {
			v += " "
		}
		if err := ds.Add(dataelem.NewDataElement(tag.New(g, e), vr, []byte(v))); err != nil {
			t.Fatal(err)
		}
	}
	add(0x0008, 0x0016, dataelem.UI, "1.2.840.10008.5.1.4.1.1.7\x00")
	add(0x0008, 0x0018, dataelem.UI, "1.2.826.0.1.3680043.8.498.91\x00")
	add(0x0010, 0x0010, dataelem.PN, "Private^Column")
	add(0x0009, 0x0010, dataelem.LO, "GEMS_IDEN_01")
	add(0x0009, 0x1001, dataelem.LO, "FULL-ID")
	add(0x0011, 0x0010, dataelem.LO, "NOT A KNOWN CREATOR")
	add(0x0011, 0x1005, dataelem.LO, "unknown block")
	add(0x0013, 0x1005, dataelem.LO, "no creator here")

	path := filepath.Join(t.TempDir(), "private.dcm")
	meta := &filewriter.FileMetaInfo{
		MediaStorageSOPClassUID:    "1.2.840.10008.5.1.4.1.1.7",
		MediaStorageSOPInstanceUID: "1.2.826.0.1.3680043.8.498.91",
		TransferSyntaxUID:          "1.2.840.10008.1.2.1",
	}
	if err := writeDICOMInstance(path, meta, ds, filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	return path
}

func runShow(t testing.TB, args ...string) string {
	t.Helper()
	var out bytes.Buffer
	if err := (&ShowCommand{out: &out}).Execute(args); err != nil {
		t.Fatalf("show %v: %v", args, err)
	}
	return out.String()
}

// lineWith is the line of a listing that starts with a tag.
func lineWith(listing, tagText string) string {
	for _, line := range strings.Split(listing, "\n") {
		if strings.HasPrefix(line, tagText) {
			return line
		}
	}
	return ""
}

// TestShowPrivateNamesCreatorAndName: with -private each private data element
// is followed by its block's creator (PS3.5 7.8.1) and the private
// dictionary's name for it, the same two values show --json gives as
// privateCreator and privateName; an element with no creator, and every
// public element, has no such column. Without the flag the output is exactly
// what it was.
func TestShowPrivateNamesCreatorAndName(t *testing.T) {
	path := privateFile(t)
	plain := runShow(t, path)
	if strings.Contains(lineWith(plain, "0009,1001"), "GEMS_IDEN_01") {
		t.Errorf("the creator is named without -private:\n%s", plain)
	}

	got := runShow(t, path, "-private")
	known := lineWith(got, "0009,1001")
	if !strings.Contains(known, "FULL-ID") || !strings.Contains(known, "GEMS_IDEN_01") || !strings.Contains(known, "Full fidelity") {
		t.Errorf("(0009,1001): %q, want its value, creator GEMS_IDEN_01 and the dictionary's name", known)
	}
	unknown := lineWith(got, "0011,1005")
	if !strings.Contains(unknown, "NOT A KNOWN CREATOR") {
		t.Errorf("(0011,1005): %q, want its creator named", unknown)
	}
	for _, tagText := range []string{"0013,1005", "0009,0010", "0010,0010"} {
		if line := lineWith(got, tagText); strings.Contains(line, "#") {
			t.Errorf("%s: %q has a private column; it is not a private data element with a creator", tagText, line)
		}
	}

	// The creator and the name are those of show --json.
	keys := showKeys(t, path)
	e, ok := find(keys, "(0009,1001)")
	if !ok || e.PrivateCreator == "" || !strings.Contains(known, e.PrivateCreator) || !strings.Contains(known, e.PrivateName) {
		t.Errorf("--json says creator %q name %q, the column %q", e.PrivateCreator, e.PrivateName, known)
	}

	// Everything else is as without the flag: dropping the column gives the
	// plain output back.
	var stripped []string
	for _, line := range strings.Split(got, "\n") {
		if i := strings.Index(line, privateColumnMark); i >= 0 {
			line = line[:i]
		}
		stripped = append(stripped, strings.TrimRight(line, " "))
	}
	var wantLines []string
	for _, line := range strings.Split(plain, "\n") {
		wantLines = append(wantLines, strings.TrimRight(line, " "))
	}
	if strings.Join(stripped, "\n") != strings.Join(wantLines, "\n") {
		t.Errorf("-private changed more than the column:\n%s\nagainst\n%s", got, plain)
	}
}

// TestShowPrivateWithOtherForms: the column goes with --quiet and with one
// element asked for by tag, and -format dcmdump and --json, which have their
// own way of saying it, refuse it.
func TestShowPrivateWithOtherForms(t *testing.T) {
	path := privateFile(t)
	if q := runShow(t, path, "-quiet", "-private"); !strings.Contains(lineWith(q, "0009,1001"), "GEMS_IDEN_01") {
		t.Errorf("quiet: %q", q)
	}
	if one := runShow(t, path+"::0009,1001", "-private"); !strings.Contains(one, "GEMS_IDEN_01") {
		t.Errorf("one element: %q", one)
	}
	for _, args := range [][]string{{path, "-json", "-private"}, {path, "-format", "dcmdump", "-private"}} {
		if err := (&ShowCommand{out: &bytes.Buffer{}}).Execute(args); err == nil {
			t.Errorf("show %v was taken", args[1:])
		}
	}
}
