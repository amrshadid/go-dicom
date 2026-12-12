package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/tag"
)

var tagStudyDateCLI = tag.New(0x0008, 0x0020)

// writeDatedInstance writes the test instance with a Study Date and a
// Patient ID of its own.
func writeDatedInstance(t *testing.T, path, instanceUID, patientID, studyDate string) {
	t.Helper()
	writePatientInstance(t, path, instanceUID)
	_, ds := readAnonymized(t, path)
	if err := ds.SetValue(tag.New(0x0010, 0x0020), []byte(patientID)); err != nil {
		t.Fatal(err)
	}
	if err := ds.Add(dataelem.NewDataElement(tagStudyDateCLI, dataelem.DA, []byte(studyDate))); err != nil {
		t.Fatal(err)
	}
	if err := writeDICOMFile(path, "1.2.840.10008.5.1.4.1.1.2", instanceUID, ds); err != nil {
		t.Fatal(err)
	}
}

// daysMoved is how many days the output's Study Date is from the input's.
func daysMoved(t *testing.T, before, after string) int {
	t.Helper()
	b, err1 := time.Parse("20060102", before)
	a, err2 := time.Parse("20060102", after)
	if err1 != nil || err2 != nil {
		t.Fatalf("Study Date %q became %q", before, after)
	}
	return int(a.Sub(b).Hours() / 24)
}

// TestAnonymizeDatesModified: retain-dates-modified moves the dates by a
// fixed number of days, or by a patient's keyed shift within -date-shift,
// the same for two files of one patient written in two runs; records
// MODIFIED; and with -preserve-weekday moves by whole weeks.
func TestAnonymizeDatesModified(t *testing.T) {
	dir := t.TempDir()
	key := filepath.Join(dir, "key")
	writeKey(t, key, uidKey, true)
	a, b := filepath.Join(dir, "a.dcm"), filepath.Join(dir, "b.dcm")
	writeDatedInstance(t, a, "1.2.826.0.1.3680043.10.511.9.1", "MRN1", "20200110")
	writeDatedInstance(t, b, "1.2.826.0.1.3680043.10.511.9.2", "MRN1", "20210315")

	out := filepath.Join(dir, "fixed.dcm")
	if err := runAnonymize("-profile", "retain-dates-modified", "-date-shift-fixed", "-400", a, out); err != nil {
		t.Fatal(err)
	}
	_, ds := readAnonymized(t, out)
	if got := text(ds, tagStudyDateCLI); daysMoved(t, "20200110", got) != -400 {
		t.Errorf("-date-shift-fixed -400: Study Date %q", got)
	}
	if got := text(ds, tag.New(0x0028, 0x0303)); got != "MODIFIED" {
		t.Errorf("Longitudinal Temporal Information Modified %q, want MODIFIED", got)
	}

	var shifts []int
	for i, in := range []string{a, b} {
		out := filepath.Join(dir, "keyed"+string(rune('a'+i))+".dcm")
		if err := runAnonymize("-profile", "retain-device-identity,retain-dates-modified", "-key-file", key, "-date-shift", "-100:-10", in, out); err != nil {
			t.Fatal(err)
		}
		_, ds := readAnonymized(t, out)
		before := []string{"20200110", "20210315"}[i]
		shifts = append(shifts, daysMoved(t, before, text(ds, tagStudyDateCLI)))
	}
	if shifts[0] != shifts[1] || shifts[0] < -100 || shifts[0] > -10 {
		t.Errorf("one patient's two files moved %v days, want one shift within -100..-10", shifts)
	}

	// The default range, whole weeks.
	week := filepath.Join(dir, "week.dcm")
	if err := runAnonymize("-profile", "retain-dates-modified", "-key-file", key, "-preserve-weekday", a, week); err != nil {
		t.Fatal(err)
	}
	_, ds = readAnonymized(t, week)
	if n := daysMoved(t, "20200110", text(ds, tagStudyDateCLI)); n%7 != 0 || n < -3650 || n > -365 {
		t.Errorf("-preserve-weekday in the default range moved %d days", n)
	}
}

// TestAnonymizeDatesModifiedRefuses: what would leave the dates real, or a
// flag that would do nothing, is refused before anything is written. Two
// date options in one -profile list are refused, rather than the last one
// winning.
func TestAnonymizeDatesModifiedRefuses(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in.dcm")
	writeDatedInstance(t, in, "1.2.826.0.1.3680043.10.511.9.1", "MRN1", "20200110")
	key := filepath.Join(dir, "key")
	writeKey(t, key, uidKey, true)

	for _, c := range []struct {
		name string
		args []string
		want string
	}{
		{"full and modified", []string{"-profile", "retain-dates,retain-dates-modified", "-date-shift-fixed", "-7"}, "retain-dates"},
		{"modified and full", []string{"-profile", "retain-dates-modified,retain-dates-full", "-date-shift-fixed", "-7"}, "retain-dates-full"},
		{"no shift", []string{"-profile", "retain-dates-modified"}, "-key-file"},
		{"shift without the option", []string{"-date-shift-fixed", "-7"}, "retain-dates-modified"},
		{"range without the option", []string{"-key-file", key, "-uids", "keyed", "-date-shift", "-10:-1"}, "retain-dates-modified"},
		{"weekday without the option", []string{"-preserve-weekday"}, "retain-dates-modified"},
		{"zero", []string{"-profile", "retain-dates-modified", "-date-shift-fixed", "0"}, "0"},
		{"not a number", []string{"-profile", "retain-dates-modified", "-date-shift-fixed", "soon"}, "soon"},
		{"fixed and a range", []string{"-profile", "retain-dates-modified", "-key-file", key, "-date-shift-fixed", "-7", "-date-shift", "-10:-1"}, "-date-shift"},
		{"fixed and weekday", []string{"-profile", "retain-dates-modified", "-date-shift-fixed", "-7", "-preserve-weekday"}, "-preserve-weekday"},
		{"fixed and an unused key", []string{"-profile", "retain-dates-modified", "-date-shift-fixed", "-7", "-key-file", key}, "-key-file"},
		{"range without a key", []string{"-profile", "retain-dates-modified", "-date-shift", "-10:-1"}, "-key-file"},
		{"bad range", []string{"-profile", "retain-dates-modified", "-key-file", key, "-date-shift", "-10"}, "min:max"},
		{"reversed range", []string{"-profile", "retain-dates-modified", "-key-file", key, "-date-shift", "-1:-10"}, "greater"},
		{"only zero", []string{"-profile", "retain-dates-modified", "-key-file", key, "-date-shift", "0:0"}, "other than 0"},
	} {
		out := filepath.Join(dir, "refused.dcm")
		err := runAnonymize(append(c.args, in, out)...)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want an error naming %q", c.name, err, c.want)
		}
		if _, statErr := os.Stat(out); statErr == nil {
			t.Errorf("%s: the output was written", c.name)
			os.Remove(out)
		}
	}

	// One date option named twice is one option.
	out := filepath.Join(dir, "twice.dcm")
	if err := runAnonymize("-profile", "retain-dates,retain-dates-full", in, out); err != nil {
		t.Errorf("retain-dates and its alias: %v", err)
	}
}
