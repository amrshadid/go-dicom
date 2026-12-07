package anonymize_test

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/anonymize"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

var (
	tagStudyDate        = tag.New(0x0008, 0x0020)
	tagStudyTime        = tag.New(0x0008, 0x0030)
	tagAcquisitionDT    = tag.New(0x0008, 0x002A)
	tagTimezoneOffset   = tag.New(0x0008, 0x0201)
	tagFrameOriginStamp = tag.New(0x0034, 0x0007)
	tagCertifiedStamp   = tag.New(0x0400, 0x0310)
	tagPatientIDTest    = tag.New(0x0010, 0x0020)
	tagIssuerTest       = tag.New(0x0010, 0x0021)
	tagStudyUIDTest     = tag.New(0x0020, 0x000D)
	tagLTIModified      = tag.New(0x0028, 0x0303)
)

var dateKey = []byte("a date key for the tests, 32 b!!")

// modifiedDates builds an Anonymizer with the Modified Dates Option and a
// shifter, and other options as given.
func modifiedDates(t *testing.T, shifter anonymize.DateShifter, o anonymize.Options) *anonymize.Anonymizer {
	t.Helper()
	o.Dates = anonymize.DatesModified
	return mustNewConfig(t, anonymize.Config{Options: o, Dates: shifter})
}

// moved is a date (YYYYMMDD) moved by days with the calendar, computed here
// apart from the package.
func moved(t *testing.T, date string, days int) string {
	t.Helper()
	d, err := time.Parse("20060102", date)
	if err != nil {
		t.Fatal(err)
	}
	return d.AddDate(0, 0, days).Format("20060102")
}

// ptpTimestamp is ten bytes of IEEE 1588 time: six of seconds and four of
// nanoseconds, big-endian.
func ptpTimestamp(seconds uint64, nanos uint32) []byte {
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], seconds)
	return binary.BigEndian.AppendUint32(append([]byte(nil), b[2:]...), nanos)
}

// modifiedDatesRows are the rows of Table E.1-1 the Modified Dates Option
// names, with their dictionary VR.
func modifiedDatesRows(t *testing.T) map[tag.Tag]string {
	t.Helper()
	rows := map[tag.Tag]string{}
	for e := range anonymize.ProfileEntries() {
		if e.Pattern != "" || e.Code(anonymize.ColumnRetainLongitudinalModifiedDates) == "" {
			continue
		}
		vr, err := sentinelVR(e.Tag)
		if err != nil {
			t.Fatal(err)
		}
		rows[e.Tag] = vr
	}
	return rows
}

// TestModifiedDatesShiftEveryRowOfTheSentinel: PS3.15 E.3.6 asks for the
// dates of the option's column to be modified so that their intervals hold.
// Every DA and DT of the 169 rows in the oracle's sentinel data set is moved
// by exactly the shift, the time and offset of a DT are kept, and every TM
// is unchanged. With Retain Device Identity too, the eleven dates it would
// keep (K) are moved as well: C over K. Timezone Offset From UTC and Frame
// Origin Timestamp are given values of their own form here, which the
// sentinel's are not: the offset is kept, and the timestamp is moved by the
// shift's seconds.
func TestModifiedDatesShiftEveryRowOfTheSentinel(t *testing.T) {
	const days = -400
	rows := modifiedDatesRows(t)
	byVR := map[string]int{}
	for _, vr := range rows {
		byVR[vr]++
	}
	if len(rows) != 169 || byVR["DA"] != 54 || byVR["DT"] != 60 || byVR["TM"] != 52 || byVR["SH"] != 1 || byVR["OB"] != 2 {
		t.Fatalf("the Modified Dates column names %d rows %v, want 169: DA 54, DT 60, TM 52, SH 1, OB 2", len(rows), byVR)
	}
	stamp := ptpTimestamp(1_700_000_000, 123_456_789)
	for _, o := range []anonymize.Options{{}, {RetainDeviceIdentity: true}, {RetainDeviceIdentity: true, CleanDescriptors: true, RetainUIDs: true}} {
		ds, err := sentinelDataset()
		if err != nil {
			t.Fatal(err)
		}
		if err := ds.SetValue(tagTimezoneOffset, []byte("+0100 ")); err != nil {
			t.Fatal(err)
		}
		if err := ds.SetValue(tagFrameOriginStamp, stamp); err != nil {
			t.Fatal(err)
		}
		if err := modifiedDates(t, anonymize.FixedDateShift(days), o).Anonymize(ds); err != nil {
			t.Fatal(err)
		}
		for tg, vr := range rows {
			got, present := valueOf(ds, tg)
			var want string
			switch vr {
			case "DA":
				want = moved(t, "20200102", days)
			case "DT":
				want = moved(t, "20200102", days) + "030405"
			case "TM":
				want = "123456"
			case "SH":
				want = "+0100"
			case "OB":
				if tg == tagCertifiedStamp {
					// Signed: it cannot be changed and signed again.
					if present {
						t.Errorf("%v: Certified Timestamp kept", o)
					}
					continue
				}
				elem, _ := ds.Get(tg)
				raw, _ := elem.Bytes()
				if wantStamp := ptpTimestamp(1_700_000_000+days*86400, 123_456_789); !bytes.Equal(raw, wantStamp) {
					t.Errorf("%v: Frame Origin Timestamp % X, want % X", o, raw, wantStamp)
				}
				continue
			}
			if !present || got != want {
				t.Errorf("%v: %s (%s) is %q (present %v), want %q", o, tg, vr, got, present, want)
			}
		}
		if got := stringValue(t, ds, tagLTIModified); got != "MODIFIED" {
			t.Errorf("%v: Longitudinal Temporal Information Modified %q, want MODIFIED", o, got)
		}
	}
}

// TestModifiedDatesKeepIntervalsAcrossRunsAndFiles: one patient's files,
// de-identified in two runs by two Anonymizers given the same key, are moved
// by one shift, so every difference between two of their dates is the
// input's. Another patient is moved by a shift of their own.
func TestModifiedDatesKeepIntervalsAcrossRunsAndFiles(t *testing.T) {
	instance := func(issuer, id, studyDate, acquisition string) *dataset.Dataset {
		ds := dataset.NewDataset()
		withValue(t, ds, tagPatientIDTest, dataelem.LO, id)
		withValue(t, ds, tagIssuerTest, dataelem.LO, issuer)
		withValue(t, ds, tagStudyDate, dataelem.DA, studyDate)
		withValue(t, ds, tagAcquisitionDT, dataelem.DT, acquisition)
		return ds
	}
	day := func(s string) time.Time {
		if len(s) < 8 {
			t.Fatalf("%q is not a date", s)
		}
		d, err := time.Parse("20060102", s[:8])
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	inputs := []*dataset.Dataset{
		instance("HOSP", "MRN1", "20190110", "20190110101500"),
		instance("HOSP", "MRN1", "20200229", "20200301000100"),
		instance("HOSP", "MRN1", "20231231", "20240101235959.5+0100"),
	}
	var shifts []int
	for i, in := range inputs {
		shifter, err := anonymize.KeyedDateShift(dateKey, -3650, -365)
		if err != nil {
			t.Fatal(err)
		}
		out := in.Clone()
		if err := modifiedDates(t, shifter, anonymize.Options{}).Anonymize(out); err != nil {
			t.Fatal(err)
		}
		for _, tg := range []tag.Tag{tagStudyDate, tagAcquisitionDT} {
			before, _ := valueOf(in, tg)
			after, _ := valueOf(out, tg)
			shift := int(day(after).Sub(day(before)).Hours() / 24)
			shifts = append(shifts, shift)
			if after[8:] != before[8:] {
				t.Errorf("file %d %s: %q became %q, the time changed", i, tg, before, after)
			}
		}
	}
	for _, s := range shifts {
		if s != shifts[0] || s < -3650 || s > -365 {
			t.Fatalf("shifts %v: want one shift within -3650..-365 for every date of the patient", shifts)
		}
	}

	other := instance("HOSP", "MRN2", "20190110", "20190110101500")
	shifter, _ := anonymize.KeyedDateShift(dateKey, -3650, -365)
	n1, _ := shifter.ShiftDays(inputs[0])
	n2, _ := shifter.ShiftDays(other)
	otherIssuer, _ := shifter.ShiftDays(instance("CLINIC", "MRN1", "20190110", "2019"))
	if n1 == n2 && n1 == otherIssuer {
		t.Errorf("three patients were all given the shift %d", n1)
	}
}

// TestModifiedDatesValueForms: the forms of PS3.5 6.2 for DA and DT. A DA
// range has each end moved, each value of several is moved, a date of a
// year or a month is moved from its first day and kept at its precision, a
// DT keeps its time and offset, leap days are counted, and a date at the
// ends of the years 0000 to 9999 moves within them. A shift that would leave
// them takes the Basic Profile's action (Study Date: Z). A date in ACR-NEMA's
// YYYY.MM.DD is moved and written as a DA, and a time with colons is kept.
func TestModifiedDatesValueForms(t *testing.T) {
	for _, c := range []struct {
		vr    dataelem.VR
		tg    tag.Tag
		value string
		days  int
		want  string // "" with removed false: emptied (Study Date's Z)
	}{
		{dataelem.DA, tagStudyDate, "20200101-20200301", -10, "20191222-20200220"},
		{dataelem.DA, tagStudyDate, "-20200301", -10, "-20200220"},
		{dataelem.DA, tagStudyDate, "20200101-", 10, "20200111-"},
		{dataelem.DA, tagStudyDate, `20200101\20200229\20201231`, 1, `20200102\20200301\20210101`},
		{dataelem.DA, tagStudyDate, "2020", -400, "2018"},
		{dataelem.DA, tagStudyDate, "202002", -400, "201812"},
		{dataelem.DA, tagStudyDate, "20200229", 365, "20210228"},
		{dataelem.DA, tagStudyDate, "20200229", -366, "20190228"},
		{dataelem.DA, tagStudyDate, "20240229", 1, "20240301"},
		{dataelem.DA, tagStudyDate, "19000101", -400, "18981127"},
		{dataelem.DA, tagStudyDate, "19000301", -1, "19000228"}, // 1900 is not a leap year
		{dataelem.DA, tagStudyDate, "99991130", 31, "99991231"},
		{dataelem.DA, tagStudyDate, "99991231", 1, ""},
		{dataelem.DA, tagStudyDate, "00000101", -1, ""},
		{dataelem.DT, tagAcquisitionDT, "20200102030405+0100", -400, "20181128030405+0100"},
		{dataelem.DT, tagAcquisitionDT, "20200102235959.123456-0500", 1, "20200103235959.123456-0500"},
		{dataelem.DT, tagAcquisitionDT, "2020", -400, "2018"},
		{dataelem.DT, tagAcquisitionDT, "202002", -400, "201812"},
		{dataelem.DT, tagAcquisitionDT, "20200229", 1, "20200301"},
		{dataelem.DT, tagAcquisitionDT, `2020022912\20200101`, 1, `2020030112\20200102`},
		{dataelem.TM, tagStudyTime, "235959.999", -400, "235959.999"},
		{dataelem.TM, tagStudyTime, `10\1130`, 7, `10\1130`},
		// ACR-NEMA 300's forms, which PS3.5 Table 6.2-1 notes.
		{dataelem.DA, tagStudyDate, "1997.04.24", -400, "19960320"},
		{dataelem.DA, tagStudyDate, "1997.04.24-1997.05.01", -1, "19970423-19970430"},
		{dataelem.TM, tagStudyTime, "09:30:00", -400, "09:30:00"},
		{dataelem.DT, tagAcquisitionDT, "19970424093000", -400, "19960320093000"},
	} {
		ds := dataset.NewDataset()
		withValue(t, ds, c.tg, c.vr, c.value)
		if err := modifiedDates(t, anonymize.FixedDateShift(c.days), anonymize.Options{}).Anonymize(ds); err != nil {
			t.Fatal(err)
		}
		got, present := valueOf(ds, c.tg)
		if got != c.want {
			t.Errorf("%s %q moved %d days: %q (present %v), want %q", c.vr, c.value, c.days, got, present, c.want)
		}
	}
}

// TestModifiedDatesNeverKeepWhatIsNotADate: a value that is not a date of
// its VR may be free text, a name typed where a date belongs. It takes the
// Basic Profile's action and is not kept, shifted or partly.
func TestModifiedDatesNeverKeepWhatIsNotADate(t *testing.T) {
	cases := []struct {
		tg    tag.Tag
		vr    dataelem.VR
		value string
	}{
		{tagStudyDate, dataelem.DA, "DOE JOHN"},
		{tagStudyDate, dataelem.DA, "20200230"},
		{tagStudyDate, dataelem.DA, "2020-01-02"},
		{tagStudyDate, dataelem.DA, `20200101\SMITH`},
		{tagStudyDate, dataelem.DA, "20200101-SMITH"},
		{tagStudyDate, dataelem.DA, "-"},
		{tagStudyDate, dataelem.DA, "2020013"},
		{tagAcquisitionDT, dataelem.DT, "20200102 SMITH"},
		{tagAcquisitionDT, dataelem.DT, "20200102030405+2500"},
		{tagStudyTime, dataelem.TM, "NOON SMITH"},
		{tagTimezoneOffset, dataelem.SH, "SMITH"},
		{tagTimezoneOffset, dataelem.SH, "+1500"},
		{tagFrameOriginStamp, dataelem.OB, "SMITH JOHN"[:8]},
	}
	for _, c := range cases {
		ds := dataset.NewDataset()
		withValue(t, ds, c.tg, c.vr, c.value)
		if err := modifiedDates(t, anonymize.FixedDateShift(-400), anonymize.Options{}).Anonymize(ds); err != nil {
			t.Fatal(err)
		}
		got, present := valueOf(ds, c.tg)
		if present && (strings.Contains(got, "SMITH") || strings.Contains(got, "DOE") || strings.Contains(got, c.value)) {
			t.Errorf("%s %q: output %q keeps the original", c.tg, c.value, got)
		}
	}
}

// TestModifiedDatesInsideSequences: a date in a sequence item is moved by
// the data set's shift, so it keeps its interval to the dates outside.
func TestModifiedDatesInsideSequences(t *testing.T) {
	ds := dataset.NewDataset()
	withValue(t, ds, tagStudyDate, dataelem.DA, "20200110")
	item := dataset.NewDataset()
	withValue(t, item, tag.New(0x0040, 0x0244), dataelem.DA, "20200105") // Performed Procedure Step Start Date
	seq := sequence.New()
	if err := seq.Append(item); err != nil {
		t.Fatal(err)
	}
	// Referenced Study Sequence, which Retain UIDs keeps and walks.
	refStudy := tag.New(0x0008, 0x1110)
	if err := ds.Add(dataelem.NewDataElement(refStudy, dataelem.SQ, seq)); err != nil {
		t.Fatal(err)
	}
	if err := modifiedDates(t, anonymize.FixedDateShift(-30), anonymize.Options{RetainUIDs: true}).Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	elem, ok := ds.Get(refStudy)
	if !ok {
		t.Fatal("Referenced Study Sequence removed under Retain UIDs")
	}
	inner := elem.GetValue().(*sequence.Sequence).Items()[0].(*dataset.Dataset)
	if got, _ := valueOf(inner, tag.New(0x0040, 0x0244)); got != "20191206" {
		t.Errorf("the item's date is %q, want 20191206", got)
	}
	if got, _ := valueOf(ds, tagStudyDate); got != "20191211" {
		t.Errorf("Study Date is %q, want 20191211", got)
	}
}

// TestKeyedDateShiftIsTheDocumentedDerivation: the shift is minDays plus the
// first eight bytes of HMAC-SHA256(key, "go-dicom/date\x00" + issuer + "\x00"
// + patient ID) modulo the shifts the range holds, zero skipped; it is
// computed here from that text, apart from the package. The range is kept
// and zero is never given.
func TestKeyedDateShiftIsTheDocumentedDerivation(t *testing.T) {
	expected := func(min, max int, issuer, id string) int {
		mac := hmac.New(sha256.New, dateKey)
		mac.Write([]byte("go-dicom/date\x00" + issuer + "\x00" + id))
		var candidates []int
		for d := min; d <= max; d++ {
			if d != 0 {
				candidates = append(candidates, d)
			}
		}
		return candidates[binary.BigEndian.Uint64(mac.Sum(nil))%uint64(len(candidates))]
	}
	for _, r := range [][2]int{{-3650, -365}, {-10, 10}, {-1, 1}, {0, 3}, {365, 730}} {
		shifter, err := anonymize.KeyedDateShift(dateKey, r[0], r[1])
		if err != nil {
			t.Fatal(err)
		}
		seen := map[int]bool{}
		for i := 0; i < 200; i++ {
			id := fmt.Sprintf("MRN%d", i)
			ds := dataset.NewDataset()
			withValue(t, ds, tagPatientIDTest, dataelem.LO, id)
			withValue(t, ds, tagIssuerTest, dataelem.LO, "HOSP")
			got, err := shifter.ShiftDays(ds)
			if err != nil {
				t.Fatal(err)
			}
			if want := expected(r[0], r[1], "HOSP", id); got != want {
				t.Fatalf("%v %s: shift %d, want %d", r, id, got, want)
			}
			if got == 0 || got < r[0] || got > r[1] {
				t.Fatalf("%v %s: shift %d", r, id, got)
			}
			seen[got] = true
		}
		if r == [2]int{-1, 1} && (!seen[-1] || !seen[1]) {
			t.Errorf("-1..1 gave only %v", seen)
		}
	}
}

// TestKeyedDateShiftAcrossProcesses: one key gives a patient the same shift
// in another process, with nothing passed between them but the key.
func TestKeyedDateShiftAcrossProcesses(t *testing.T) {
	if os.Getenv("GODICOM_DATE_SHIFT_CHILD") != "" {
		shifter, err := anonymize.KeyedDateShift(dateKey, -3650, -365)
		if err != nil {
			t.Fatal(err)
		}
		ds := dataset.NewDataset()
		withValue(t, ds, tagPatientIDTest, dataelem.LO, "MRN12345")
		n, err := shifter.ShiftDays(ds)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Printf("SHIFT=%d\n", n)
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestKeyedDateShiftAcrossProcesses$", "-test.count=1")
	cmd.Env = append(os.Environ(), "GODICOM_DATE_SHIFT_CHILD=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("child: %v\n%s", err, out)
	}
	_, after, found := strings.Cut(string(out), "SHIFT=")
	if !found {
		t.Fatalf("child printed no shift:\n%s", out)
	}
	child, err := strconv.Atoi(strings.Fields(after)[0])
	if err != nil {
		t.Fatal(err)
	}
	shifter, _ := anonymize.KeyedDateShift(dateKey, -3650, -365)
	ds := dataset.NewDataset()
	withValue(t, ds, tagPatientIDTest, dataelem.LO, "MRN12345")
	here, _ := shifter.ShiftDays(ds)
	if child != here {
		t.Errorf("the child process gave %d and this one %d", child, here)
	}
}

// TestKeyedDateShiftKeysOnThePatientThenTheStudy: Patient ID and its issuer
// decide the shift, padding aside; without a Patient ID the Study Instance
// UID does, and without either there is nothing to key on, which is an
// error that leaves the data set as it was.
func TestKeyedDateShiftKeysOnThePatientThenTheStudy(t *testing.T) {
	shifter, _ := anonymize.KeyedDateShift(dateKey, -3650, -365)
	shift := func(ds *dataset.Dataset) int {
		n, err := shifter.ShiftDays(ds)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	a := dataset.NewDataset()
	withValue(t, a, tagPatientIDTest, dataelem.LO, "MRN1")
	withValue(t, a, tagStudyUIDTest, dataelem.UI, "1.2.3.4")
	b := dataset.NewDataset()
	withValue(t, b, tagPatientIDTest, dataelem.LO, "MRN1 ")
	withValue(t, b, tagStudyUIDTest, dataelem.UI, "1.2.3.5")
	if shift(a) != shift(b) {
		t.Error("one patient in two studies got two shifts")
	}

	s1, s2 := dataset.NewDataset(), dataset.NewDataset()
	withValue(t, s1, tagStudyUIDTest, dataelem.UI, "1.2.3.4")
	withValue(t, s2, tagStudyUIDTest, dataelem.UI, "1.2.3.4")
	withValue(t, s2, tagStudyDate, dataelem.DA, "20200101")
	if shift(s1) != shift(s2) {
		t.Error("one study without a Patient ID got two shifts")
	}

	none := dataset.NewDataset()
	withValue(t, none, tagStudyDate, dataelem.DA, "20200101")
	if _, err := shifter.ShiftDays(none); err == nil {
		t.Error("a data set with no Patient ID or Study Instance UID was given a shift")
	}
	if err := modifiedDates(t, shifter, anonymize.Options{}).Anonymize(none); err == nil {
		t.Error("Anonymize went on without a shift")
	}
	if got, _ := valueOf(none, tagStudyDate); got != "20200101" {
		t.Errorf("the refused data set was changed: Study Date %q", got)
	}
}

// TestModifiedDatesShiftFromTheOriginal: the Patient ID the shift is keyed on
// is emptied by the profile, so the shift has to be taken before: the dates
// move by the shift of the original data set.
func TestModifiedDatesShiftFromTheOriginal(t *testing.T) {
	shifter, _ := anonymize.KeyedDateShift(dateKey, -3650, -365)
	ds := dataset.NewDataset()
	withValue(t, ds, tagPatientIDTest, dataelem.LO, "MRN1")
	withValue(t, ds, tagStudyDate, dataelem.DA, "20200101")
	want, _ := shifter.ShiftDays(ds)
	if err := modifiedDates(t, shifter, anonymize.Options{}).Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	if got, _ := valueOf(ds, tagStudyDate); got != moved(t, "20200101", want) {
		t.Errorf("Study Date %q, want %q (a shift of %d)", got, moved(t, "20200101", want), want)
	}
	if id, _ := valueOf(ds, tagPatientIDTest); id == "MRN1" {
		t.Error("Patient ID kept")
	}
}

// TestPreserveWeekday: with PreserveWeekday every shift is a multiple of
// seven, so every date keeps its day of the week, and the range is kept.
func TestPreserveWeekday(t *testing.T) {
	shifter, err := anonymize.KeyedDateShift(dateKey, -3650, -365, anonymize.PreserveWeekday())
	if err != nil {
		t.Fatal(err)
	}
	day := time.Date(2020, 1, 2, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 100; i++ {
		ds := dataset.NewDataset()
		withValue(t, ds, tagPatientIDTest, dataelem.LO, fmt.Sprintf("P%d", i))
		withValue(t, ds, tagStudyDate, dataelem.DA, day.Format("20060102"))
		n, err := shifter.ShiftDays(ds)
		if err != nil {
			t.Fatal(err)
		}
		if n%7 != 0 || n < -3650 || n > -365 {
			t.Fatalf("shift %d", n)
		}
		if err := modifiedDates(t, shifter, anonymize.Options{}).Anonymize(ds); err != nil {
			t.Fatal(err)
		}
		got, _ := valueOf(ds, tagStudyDate)
		d, _ := time.Parse("20060102", got)
		if d.Weekday() != day.Weekday() {
			t.Fatalf("%s is a %v, the original a %v", got, d.Weekday(), day.Weekday())
		}
	}
	if _, err := anonymize.KeyedDateShift(dateKey, 1, 6, anonymize.PreserveWeekday()); err == nil {
		t.Error("1..6 days with PreserveWeekday was accepted: it holds no multiple of seven")
	}
	if _, err := anonymize.KeyedDateShift(dateKey, -6, 6, anonymize.PreserveWeekday()); err == nil {
		t.Error("-6..6 days with PreserveWeekday was accepted: its only multiple of seven is 0")
	}
}

// TestDateShiftersRefuse: what cannot give a shift is refused where it is
// given, and Anonymize changes nothing when the shift is refused.
func TestDateShiftersRefuse(t *testing.T) {
	for _, c := range []struct {
		name     string
		key      []byte
		min, max int
	}{
		{"short key", []byte("fifteen bytes!!"), -10, -1},
		{"reversed range", dateKey, -1, -10},
		{"only zero", dateKey, 0, 0},
		{"past ten thousand years", dateKey, -4_000_000, -1},
	} {
		if _, err := anonymize.KeyedDateShift(c.key, c.min, c.max); err == nil {
			t.Errorf("%s: accepted", c.name)
		}
	}

	for _, days := range []int{0, 4_000_000} {
		ds := dataset.NewDataset()
		withValue(t, ds, tagStudyDate, dataelem.DA, "20200101")
		withValue(t, ds, tag.New(0x0010, 0x0010), dataelem.PN, "DOE^JOHN")
		if err := modifiedDates(t, anonymize.FixedDateShift(days), anonymize.Options{}).Anonymize(ds); err == nil {
			t.Errorf("FixedDateShift(%d) was used", days)
		}
		if got, _ := valueOf(ds, tag.New(0x0010, 0x0010)); got != "DOE^JOHN" {
			t.Errorf("FixedDateShift(%d): the refused data set was changed", days)
		}
	}

	// A shifter without the option would do nothing; the option without
	// one keeps refusing.
	if _, err := anonymize.New(anonymize.Config{Dates: anonymize.FixedDateShift(-1)}); err == nil {
		t.Error("New took a date shifter without the Modified Dates Option")
	}
	if _, err := anonymize.New(anonymize.Config{Options: anonymize.Options{Dates: anonymize.DatesFull}, Dates: anonymize.FixedDateShift(-1)}); err == nil {
		t.Error("New took a date shifter with Full Dates")
	}
	ds := dataset.NewDataset()
	withValue(t, ds, tagStudyDate, dataelem.DA, "20200101")
	noShifter := mustNewConfig(t, anonymize.Config{Options: anonymize.Options{Dates: anonymize.DatesModified}})
	if err := noShifter.Anonymize(ds); !errors.Is(err, anonymize.ErrNoDateShifter) {
		t.Errorf("Modified Dates without a shifter: %v, want ErrNoDateShifter", err)
	}
	if err := noShifter.AnonymizeElement(ds, tagStudyDate); !errors.Is(err, anonymize.ErrNoDateShifter) {
		t.Errorf("AnonymizeElement without a shifter: %v, want ErrNoDateShifter", err)
	}
}

// TestAnonymizeElementShiftsADate: the one-element entry point shifts a date
// of the option's column as the walk does, and explains it as C of the
// option.
func TestAnonymizeElementShiftsADate(t *testing.T) {
	a := modifiedDates(t, anonymize.FixedDateShift(7), anonymize.Options{})
	ds := dataset.NewDataset()
	withValue(t, ds, tagStudyDate, dataelem.DA, "20200101")
	withValue(t, ds, tag.New(0x0010, 0x0010), dataelem.PN, "DOE^JOHN")
	if err := a.AnonymizeElement(ds, tagStudyDate); err != nil {
		t.Fatal(err)
	}
	if got, _ := valueOf(ds, tagStudyDate); got != "20200108" {
		t.Errorf("Study Date %q, want 20200108", got)
	}
	if err := a.AnonymizeElement(ds, tag.New(0x0010, 0x0010)); err != nil {
		t.Fatal(err)
	}
	if got, _ := valueOf(ds, tag.New(0x0010, 0x0010)); got != "" {
		t.Errorf("Patient's Name %q", got)
	}
	d := a.Explain(tagStudyDate)
	if d.Code != "C" || d.Column != anonymize.ColumnRetainLongitudinalModifiedDates || d.Action != anonymize.ActionClean {
		t.Errorf("Explain(Study Date) = %+v", d)
	}
}
