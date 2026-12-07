package cli

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/anonymize"
	"github.com/amrshadid/go-dicom/tag"
)

// TestAnonymizePseudonymizeAcrossProcesses: two files of one patient get one
// Patient ID in one run, and the same one in a second process with the same
// key file; another key gives another. It is the library's pseudonym of the
// ID, with no issuer.
func TestAnonymizePseudonymizeAcrossProcesses(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the command")
	}
	binary := buildCLI(t)
	dir := t.TempDir()
	in := filepath.Join(dir, "in")
	for i, sop := range []string{"1.2.826.0.1.3680043.10.511.8.1", "1.2.826.0.1.3680043.10.511.8.2"} {
		writePatientInstance(t, filepath.Join(in, string(rune('a'+i))+".dcm"), sop)
	}
	key, other := filepath.Join(dir, "key"), filepath.Join(dir, "other")
	writeKey(t, key, uidKey, true)
	writeKey(t, other, []byte("another key for the tests, also long"), false)

	run := func(keyFile, out string) {
		t.Helper()
		cmd := exec.Command(binary, "anonymize", "-pseudonymize", "id,name", "-key-file", keyFile, in, out)
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("anonymize: %v\n%s", err, b)
		}
	}
	run(key, filepath.Join(dir, "out1"))
	run(key, filepath.Join(dir, "out2"))
	run(other, filepath.Join(dir, "out3"))

	wantID := anonymize.Pseudonym(uidKey, "go-dicom/pseudonym/patient-id", "\x00MRN12345")
	wantName := "ANON^" + anonymize.Pseudonym(uidKey, "go-dicom/pseudonym/patient-name", "Doe^John")
	patientID := tag.New(0x0010, 0x0020)
	for _, name := range []string{"a.dcm", "b.dcm"} {
		for _, out := range []string{"out1", "out2"} {
			_, ds := readAnonymized(t, filepath.Join(dir, out, name))
			if got := text(ds, patientID); got != wantID {
				t.Errorf("%s/%s: Patient ID %q, want %q", out, name, got, wantID)
			}
			if got := text(ds, tagPatientName); got != wantName {
				t.Errorf("%s/%s: Patient's Name %q, want %q", out, name, got, wantName)
			}
		}
		_, ds := readAnonymized(t, filepath.Join(dir, "out3", name))
		if got := text(ds, patientID); got == wantID || got == "" {
			t.Errorf("out3/%s: another key gave %q", name, got)
		}
	}
}

func TestAnonymizePseudonymizeRefusals(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in.dcm")
	writePatientInstance(t, in, "1.2.826.0.1.3680043.10.511.8.3")
	hexKey, short := filepath.Join(dir, "hex"), filepath.Join(dir, "short")
	writeKey(t, hexKey, uidKey, true)
	writeKey(t, short, []byte("fifteen bytes!!"), false)
	for _, c := range []struct {
		name string
		args []string
		want string
	}{
		{"no key", []string{"-pseudonymize", "id"}, "-key-file"},
		{"short key", []string{"-pseudonymize", "id", "-key-file", short}, "at least 16 bytes"},
		{"unknown field", []string{"-pseudonymize", "id,phone", "-key-file", hexKey}, `"phone"`},
		{"empty list", []string{"-pseudonymize", ",", "-key-file", hexKey}, "-pseudonymize"},
	} {
		out := filepath.Join(dir, "refused.dcm")
		err := runAnonymize(append(c.args, in, out)...)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want an error naming %q", c.name, err, c.want)
		}
	}
}
