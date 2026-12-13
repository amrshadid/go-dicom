package matching

import (
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

var (
	tagTimezone           = tag.New(0x0008, 0x0201)
	tagAcquisitionDT      = tag.New(0x0008, 0x002A)
	tagModalitiesInStudy  = tag.New(0x0008, 0x0061)
	tagOtherPatientIDsSeq = tag.New(0x0010, 0x1002)
)

func compiled(t *testing.T, opts Options, query *dataset.Dataset) *Identifier {
	t.Helper()
	id, err := Compile(query, opts)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// TestMultipleValueMatching: under Extended Negotiation every value of the
// key must be held (PS3.4 C.2.2.2.8), so CT\PT finds the studies with both;
// without it, any one does, as before.
func TestMultipleValueMatching(t *testing.T) {
	query := build(t, attr{tagModalitiesInStudy, dataelem.CS, `CT\PT`})
	for _, c := range []struct {
		stored   string
		and, any bool
	}{
		{`CT\PT`, true, true},
		{`PT\SR\CT`, true, true},
		{`CT`, false, true},
		{`MR\PT`, false, true},
		{`MR`, false, false},
	} {
		candidate := build(t, attr{tagModalitiesInStudy, dataelem.CS, c.stored})
		if got := compiled(t, Options{MultipleValueMatching: true}, query).MatchDataset(candidate); got != c.and {
			t.Errorf("%s under MultipleValueMatching: matched %v, want %v", c.stored, got, c.and)
		}
		if got := compiled(t, Options{}, query).MatchDataset(candidate); got != c.any {
			t.Errorf("%s without it: matched %v, want %v", c.stored, got, c.any)
		}
	}

	// Modality (0008,0060) has a VM of 1: a key of two values is not multiple
	// value matching, and keeps matching either.
	modality := build(t, attr{tagModality, dataelem.CS, `CT\MR`})
	if !compiled(t, Options{MultipleValueMatching: true}, modality).MatchDataset(build(t, attr{tagModality, dataelem.CS, "MR"})) {
		t.Error("a key of VM 1 took AND semantics")
	}
	// Image Type (VM 2-n) does take it.
	imageType := build(t, attr{tagImageType, dataelem.CS, `ORIGINAL\AXIAL`})
	if compiled(t, Options{MultipleValueMatching: true}, imageType).MatchDataset(build(t, attr{tagImageType, dataelem.CS, `ORIGINAL\PRIMARY`})) {
		t.Error("Image Type ORIGINAL\\AXIAL matched ORIGINAL\\PRIMARY under MultipleValueMatching")
	}
}

// TestTimezoneAdjustmentOfDateTimes runs the example of PS3.4 C.2.2.2.1.3:
// the DT 19980128103000 with no offset matches 19980128073000-0300... read
// the other way round, a query in UTC+0000 at 10:30 finds a value written
// 07:30 at -0300. Each value is placed by its own offset, or by the zone of
// its data set.
func TestTimezoneAdjustmentOfDateTimes(t *testing.T) {
	opts := Options{TimezoneAdjustment: true}
	for _, c := range []struct {
		name                    string
		queryDT, queryZone      string
		storedDT, storedZone    string
		adjusted, withoutOption bool
	}{
		{"own offset of the stored value", "19980128103000", "+0000", "19980128073000-0300", "", true, false},
		{"zone of the candidate", "19980128103000", "+0000", "19980128073000", "-0300", true, false},
		{"own offset beats the candidate's zone", "19980128103000", "+0000", "19980128073000-0300", "+0500", true, false},
		{"same zone", "19980128103000", "+0100", "19980128103000", "+0100", true, true},
		{"no candidate zone: the query's", "19980128103000", "+0100", "19980128103000", "", true, true},
		{"range across midnight", "19980128220000-19980128235959", "-0500", "19980129040000", "+0100", true, false},
		{"outside the range once moved", "19980128220000-19980128235959", "+0000", "19980128230000", "+0200", false, true},
		{"by meaning, not as text", "199801281030", "+0000", "19980128073000.0000-0300", "", true, false},
	} {
		query := build(t, attr{tagAcquisitionDT, dataelem.DT, c.queryDT}, attr{tagTimezone, dataelem.SH, c.queryZone})
		stored := []attr{{tagAcquisitionDT, dataelem.DT, c.storedDT}}
		if c.storedZone != "" {
			stored = append(stored, attr{tagTimezone, dataelem.SH, c.storedZone})
		}
		candidate := build(t, stored...)
		if got := compiled(t, opts, query).MatchDataset(candidate); got != c.adjusted {
			t.Errorf("%s: matched %v under TimezoneAdjustment, want %v", c.name, got, c.adjusted)
		}
		// Without the option, (0008,0201) is a key like any other, and must
		// be equal; compare the DT alone.
		dtOnly := build(t, attr{tagAcquisitionDT, dataelem.DT, c.queryDT})
		if got := compiled(t, Options{}, dtOnly).MatchDataset(candidate); got != c.withoutOption {
			t.Errorf("%s: matched %v without it, want %v", c.name, got, c.withoutOption)
		}
	}
}

// TestTimezoneOffsetIsNotMatchedUnderAdjustment: the query's (0008,0201) says
// how the query is written (PS3.4 C.2.2.2), so a candidate in another zone
// is not refused for it, and it is still answered.
func TestTimezoneOffsetIsNotMatchedUnderAdjustment(t *testing.T) {
	query := build(t, attr{tagTimezone, dataelem.SH, "+0100"}, attr{tagPatientID, dataelem.LO, "P1"})
	candidate := build(t, attr{tagTimezone, dataelem.SH, "-0500"}, attr{tagPatientID, dataelem.LO, "P1"})
	if !compiled(t, Options{TimezoneAdjustment: true}, query).MatchDataset(candidate) {
		t.Error("a candidate in another zone was refused under TimezoneAdjustment")
	}
	if compiled(t, Options{}, query).MatchDataset(candidate) {
		t.Error("(0008,0201) was not matched without TimezoneAdjustment")
	}
	answer, err := Response(query, candidate, Options{TimezoneAdjustment: true})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := text(t, answer, tagTimezone); got != "-0500" {
		t.Errorf("answered (0008,0201) %q, want the candidate's -0500", got)
	}
}

// TestTimezoneAdjustmentOfCombinedDateTime: a pair of date and time ranges
// matched as one period moves to UTC whole, and can change date
// (C.2.2.2.5.4). A study at 01:00 on July 8 in +0200 is 23:00 on July 7 in
// UTC, within a period ending July 7 at 23:59 in UTC.
func TestTimezoneAdjustmentOfCombinedDateTime(t *testing.T) {
	query := build(t,
		attr{tagStudyDate, dataelem.DA, "20060705-20060707"}, attr{tagStudyTime, dataelem.TM, "1000-2359"},
		attr{tagTimezone, dataelem.SH, "+0000"})
	candidate := build(t,
		attr{tagStudyDate, dataelem.DA, "20060708"}, attr{tagStudyTime, dataelem.TM, "0100"},
		attr{tagTimezone, dataelem.SH, "+0200"})
	if !compiled(t, Options{CombinedDateTime: true, TimezoneAdjustment: true}, query).MatchDataset(candidate) {
		t.Error("the study did not move into the period")
	}
	if compiled(t, Options{CombinedDateTime: true}, query).MatchDataset(candidate) {
		t.Error("the study matched without TimezoneAdjustment")
	}
	// A lone date is matched as written: moving it without a time cannot
	// cross midnight.
	dateOnly := build(t, attr{tagStudyDate, dataelem.DA, "20060708"}, attr{tagTimezone, dataelem.SH, "+0000"})
	if !compiled(t, Options{TimezoneAdjustment: true}, dateOnly).MatchDataset(candidate) {
		t.Error("a lone date was moved")
	}
}

// TestTimezoneAdjustmentReachesItems: a key in a sequence item is placed in
// the zone of the top-level data set, which is where (0008,0201) is.
func TestTimezoneAdjustmentReachesItems(t *testing.T) {
	item := build(t, attr{tagAcquisitionDT, dataelem.DT, "20200101090000"})
	query := withSequence(t, build(t, attr{tagTimezone, dataelem.SH, "+0000"}), tagOtherPatientIDsSeq, item)
	stored := withSequence(t, build(t, attr{tagTimezone, dataelem.SH, "+0100"}), tagOtherPatientIDsSeq,
		build(t, attr{tagAcquisitionDT, dataelem.DT, "20200101100000"}))
	if !compiled(t, Options{TimezoneAdjustment: true}, query).MatchDataset(stored) {
		t.Error("the item's DT was not moved by the data set's zone")
	}
	answer, err := Response(query, stored, Options{TimezoneAdjustment: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := items(t, answer, tagOtherPatientIDsSeq); len(got) != 1 {
		t.Errorf("Response answered %d items, want the one that matched", len(got))
	}
}
