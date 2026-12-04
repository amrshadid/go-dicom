package matching

import (
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// A date range and a time range in one query. Without Extended Negotiation of
// combined datetime matching they are two ranges, a date and a time within a
// day; with it, a pair of DA and TM keys that specify the same form of range
// is matched as one datetime range (PS3.4 C.2.2.2.5.4): "a Study Date of
// 20060705-20060707 and a Study Time of 1000-1800 will match the time period
// of July 5, 10am until July 7, 6pm, rather than the three time periods of
// 10am until 6pm on each of July 5, July 6 and July 7".

var (
	tagStudyTime = tag.New(0x0008, 0x0030)
	tagSPSTime   = tag.New(0x0040, 0x0003)
)

func studyAt(t *testing.T, date, clock string) *dataset.Dataset {
	return build(t, attr{tagStudyDate, dataelem.DA, date}, attr{tagStudyTime, dataelem.TM, clock})
}

func matchesWith(t *testing.T, opts Options, queryDate, queryTime string, candidate *dataset.Dataset) bool {
	t.Helper()
	query := build(t, attr{tagStudyDate, dataelem.DA, queryDate}, attr{tagStudyTime, dataelem.TM, queryTime})
	id, err := Compile(query, opts)
	if err != nil {
		t.Fatal(err)
	}
	return id.MatchDataset(candidate)
}

// TestDateAndTimeRangesAreIndependentByDefault: the date range and the time
// range are separate (PS3.4 C.2.2.2.5.1 and C.2.2.2.5.2), so a study on July 6
// at 09:00 is not in 1000-1800 and does not match, though it lies between the
// start and the end of the combined period.
func TestDateAndTimeRangesAreIndependentByDefault(t *testing.T) {
	for _, c := range []struct {
		date, clock string
		want        bool
	}{
		{"20060706", "0900", false}, // between the moments, outside the hours
		{"20060706", "1200", true},
		{"20060705", "1000", true},
		{"20060707", "1800", true},
		{"20060707", "1801", false},
		{"20060708", "1200", false},
	} {
		if got := matchesWith(t, Options{}, "20060705-20060707", "1000-1800", studyAt(t, c.date, c.clock)); got != c.want {
			t.Errorf("%s %s: matched %v, want %v", c.date, c.clock, got, c.want)
		}
	}
}

// TestCombinedDateTimeMatchesAsOneRange: with CombinedDateTime, the same query
// is one range from July 5 10:00 to July 7 18:00, so July 6 at 09:00, and 23:00
// on the 6th, which is across midnight of the hours, are inside it and July 5 at
// 09:00 and July 7 at 18:30 are not.
func TestCombinedDateTimeMatchesAsOneRange(t *testing.T) {
	opts := Options{CombinedDateTime: true}
	for _, c := range []struct {
		date, clock string
		want        bool
	}{
		{"20060706", "0900", true},
		{"20060706", "2300", true},
		{"20060705", "1000", true},
		{"20060705", "0959", false},
		{"20060707", "1800", true},
		{"20060707", "1830", false},
		{"20060704", "1200", false},
		{"20060708", "0000", false},
	} {
		if got := matchesWith(t, opts, "20060705-20060707", "1000-1800", studyAt(t, c.date, c.clock)); got != c.want {
			t.Errorf("%s %s: matched %v, want %v", c.date, c.clock, got, c.want)
		}
	}

	// The open forms: both ends open at the lower, or at the upper.
	for _, c := range []struct {
		date, clock string
		want        bool
	}{
		{"20060705", "1000", true}, {"20060705", "0959", false}, {"20060901", "0100", true},
	} {
		if got := matchesWith(t, opts, "20060705-", "1000-", studyAt(t, c.date, c.clock)); got != c.want {
			t.Errorf("from: %s %s: matched %v, want %v", c.date, c.clock, got, c.want)
		}
	}
	for _, c := range []struct {
		date, clock string
		want        bool
	}{
		{"20060707", "1800", true}, {"20060707", "1801", false}, {"20050101", "2359", true},
	} {
		if got := matchesWith(t, opts, "-20060707", "-1800", studyAt(t, c.date, c.clock)); got != c.want {
			t.Errorf("until: %s %s: matched %v, want %v", c.date, c.clock, got, c.want)
		}
	}
}

// TestCombinedDateTimeNeedsTheSameFormOfRange: a pair is combined only when both
// specify the same form of range. A closed date range with an open-ended time
// range, a single date with a range of times, and a pair that is not a pair
// are matched as they are without the option.
func TestCombinedDateTimeNeedsTheSameFormOfRange(t *testing.T) {
	opts := Options{CombinedDateTime: true}
	// Closed dates, time from 10:00: not the same form, so independent: July 6
	// at 09:00 is before 10:00 and fails.
	if matchesWith(t, opts, "20060705-20060707", "1000-", studyAt(t, "20060706", "0900")) {
		t.Error("a closed date range with an open time range was combined")
	}
	// A single date and a range of times is the usual query, and means that day.
	if !matchesWith(t, opts, "20060706", "1000-1800", studyAt(t, "20060706", "1200")) ||
		matchesWith(t, opts, "20060706", "1000-1800", studyAt(t, "20060706", "0900")) {
		t.Error("a single date with a time range was not matched as it is")
	}
	// A date range in one pair and a time in another are not paired: Study Date
	// with Scheduled Procedure Step Time.
	query := build(t, attr{tagStudyDate, dataelem.DA, "20060705-20060707"}, attr{tagSPSTime, dataelem.TM, "1000-1800"})
	id, err := Compile(query, opts)
	if err != nil {
		t.Fatal(err)
	}
	candidate := build(t, attr{tagStudyDate, dataelem.DA, "20060706"}, attr{tagSPSTime, dataelem.TM, "0900"})
	if id.MatchDataset(candidate) {
		t.Error("the Study Date and the Scheduled Procedure Step Start Time were combined")
	}
}

// TestCombinedDateTimeOnTheWorklistPairs: Scheduled Procedure Step Start Date
// and Time, inside the item of the Scheduled Procedure Step Sequence, are a
// pair too.
func TestCombinedDateTimeOnTheWorklistPairs(t *testing.T) {
	item := func(date, clock string) *dataset.Dataset {
		return build(t, attr{tagSPSDate, dataelem.DA, date}, attr{tagSPSTime, dataelem.TM, clock})
	}
	query := withSequence(t, build(t), tagSPS, item("20060705-20060707", "1000-1800"))
	id, err := Compile(query, Options{CombinedDateTime: true})
	if err != nil {
		t.Fatal(err)
	}
	candidate := withSequence(t, build(t), tagSPS, item("20060706", "0900"))
	if !id.MatchDataset(candidate) {
		t.Error("a step on July 6 at 09:00 is inside the combined range and did not match")
	}
	plain, _ := Compile(query, Options{})
	if plain.MatchDataset(candidate) {
		t.Error("without the option the same step matched")
	}
}
