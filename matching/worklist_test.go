package matching_test

import (
	"errors"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/matching"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// Tests of what a Modality Worklist SCP needs of matching: an empty item
// asking for the whole item, the Scheduled Procedure Step Start pair matched
// as one period without negotiation, keys matched literally, and answers
// written in a chosen character set.

var (
	spsSequence   = tag.New(0x0040, 0x0100)
	spsStartDate  = tag.New(0x0040, 0x0002)
	spsStartTime  = tag.New(0x0040, 0x0003)
	stationAE     = tag.New(0x0040, 0x0001)
	modality      = tag.New(0x0008, 0x0060)
	spsID         = tag.New(0x0040, 0x0009)
	spsDesc       = tag.New(0x0040, 0x0007)
	performing    = tag.New(0x0040, 0x0006)
	patientNameWL = tag.New(0x0010, 0x0010)
	studyDateWL   = tag.New(0x0008, 0x0020)
	studyTimeWL   = tag.New(0x0008, 0x0030)
)

func text(t *testing.T, ds *dataset.Dataset, tg tag.Tag, vr dataelem.VR, value string) {
	t.Helper()
	if err := ds.Add(dataelem.NewDataElement(tg, vr, value)); err != nil {
		t.Fatal(err)
	}
}

func withItem(t *testing.T, ds *dataset.Dataset, tg tag.Tag, item *dataset.Dataset) {
	t.Helper()
	seq := sequence.New()
	if item != nil {
		if err := seq.Append(item); err != nil {
			t.Fatal(err)
		}
	}
	if err := ds.Add(dataelem.NewDataElement(tg, dataelem.SQ, seq)); err != nil {
		t.Fatal(err)
	}
}

// step is a worklist entry scheduled at date and clock on station.
func step(t *testing.T, date, clock, station string) *dataset.Dataset {
	item := dataset.NewDataset()
	text(t, item, stationAE, dataelem.AE, station)
	text(t, item, spsStartDate, dataelem.DA, date)
	text(t, item, spsStartTime, dataelem.TM, clock)
	text(t, item, modality, dataelem.CS, "CT")
	text(t, item, spsID, dataelem.SH, "SPS1")
	text(t, item, spsDesc, dataelem.LO, "HEAD")
	text(t, item, performing, dataelem.PN, "DOC^A")
	text(t, item, tag.New(0x0040, 0x0010), dataelem.SH, "ROOM1")
	text(t, item, tag.New(0x0040, 0x0011), dataelem.SH, "WING")
	text(t, item, tag.New(0x0040, 0x0020), dataelem.CS, "SCHEDULED")
	ds := dataset.NewDataset()
	text(t, ds, patientNameWL, dataelem.PN, "DOE^JANE")
	text(t, ds, studyDateWL, dataelem.DA, "20261201")
	text(t, ds, studyTimeWL, dataelem.TM, "090000")
	withItem(t, ds, spsSequence, item)
	return ds
}

// TestAnEmptyItemAsksForTheWholeItem: a Scheduled Procedure Step Sequence key
// with one empty item is answered with every attribute of the step's item,
// as with no item; an item with keys still answers those keys alone.
func TestAnEmptyItemAsksForTheWholeItem(t *testing.T) {
	candidate := step(t, "20261201", "100000", "CT1")
	query := dataset.NewDataset()
	text(t, query, patientNameWL, dataelem.PN, "")
	withItem(t, query, spsSequence, dataset.NewDataset())

	answer, err := matching.Response(query, candidate, matching.Options{})
	if err != nil {
		t.Fatal(err)
	}
	seq, err := answer.GetSequence(spsSequence)
	if err != nil || seq.Length() != 1 {
		t.Fatalf("the answer's sequence: %v, %v", seq, err)
	}
	item, _ := seq.Get(0)
	if got := item.(*dataset.Dataset).Length(); got != 10 {
		t.Errorf("the empty item was answered with %d attributes, want the step's 10", got)
	}

	keyed := dataset.NewDataset()
	text(t, keyed, modality, dataelem.CS, "")
	query = dataset.NewDataset()
	withItem(t, query, spsSequence, keyed)
	answer, _ = matching.Response(query, candidate, matching.Options{})
	seq, _ = answer.GetSequence(spsSequence)
	item, _ = seq.Get(0)
	if got := item.(*dataset.Dataset).Length(); got != 1 {
		t.Errorf("an item with one key was answered with %d attributes, want 1", got)
	}
}

// TestWorklistStartDateAndTimeAreOnePeriod: with WorklistDateTime, a start
// date range and a start time range are one period, as Table K.6-1 says;
// Study Date and Time in the same query are matched apart.
func TestWorklistStartDateAndTimeAreOnePeriod(t *testing.T) {
	steps := []*dataset.Dataset{
		step(t, "20261201", "090000", "CT1"), // before the period
		step(t, "20261201", "120000", "CT1"),
		step(t, "20261201", "160000", "CT1"), // after 10:00 on the 1st: in
		step(t, "20261202", "080000", "CT1"), // before 15:00 on the 2nd: in
		step(t, "20261202", "140000", "CT1"),
		step(t, "20261202", "160000", "CT1"), // after the period
	}
	item := dataset.NewDataset()
	text(t, item, spsStartDate, dataelem.DA, "20261201-20261202")
	text(t, item, spsStartTime, dataelem.TM, "1000-1500")
	query := dataset.NewDataset()
	withItem(t, query, spsSequence, item)

	count := func(opts matching.Options, q *dataset.Dataset) int {
		id, err := matching.Compile(q, opts)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, s := range steps {
			if id.MatchDataset(s) {
				n++
			}
		}
		return n
	}
	if got := count(matching.Options{}, query); got != 2 {
		t.Errorf("matched apart: %d, want 2", got)
	}
	opts := matching.Options{CombineDateTime: matching.WorklistDateTime}
	if got := count(opts, query); got != 4 {
		t.Errorf("as one period: %d, want 4", got)
	}

	// Study Date and Time are not the worklist pair: still apart.
	study := dataset.NewDataset()
	text(t, study, studyDateWL, dataelem.DA, "20261130-20261201")
	text(t, study, studyTimeWL, dataelem.TM, "1000-1500")
	if got := count(opts, study); got != 0 {
		t.Errorf("Study Date and Time under WorklistDateTime: %d, want 0 (09:00 is outside 10:00-15:00)", got)
	}
}

// TestLiteralKeys: a key Options.Literal names is matched as one value, its
// "*" a character; others keep wildcard matching; the key is returned.
func TestLiteralKeys(t *testing.T) {
	candidate := step(t, "20261201", "100000", "CT1")
	literal := func(parent, tg tag.Tag) bool { return parent == spsSequence && tg == stationAE }
	match := func(value string, opts matching.Options) bool {
		item := dataset.NewDataset()
		text(t, item, stationAE, dataelem.AE, value)
		query := dataset.NewDataset()
		withItem(t, query, spsSequence, item)
		id, _ := matching.Compile(query, opts)
		return id.MatchDataset(candidate)
	}
	if !match("CT*", matching.Options{}) {
		t.Error("without Literal, CT* matches CT1 by wildcard")
	}
	if match("CT*", matching.Options{Literal: literal}) {
		t.Error("with Literal, CT* matched CT1")
	}
	if !match("CT1", matching.Options{Literal: literal}) {
		t.Error("with Literal, CT1 did not match CT1")
	}
	if match(`CT1\CT2`, matching.Options{Literal: literal}) {
		t.Error(`with Literal, CT1\CT2 matched as a list`)
	}
}

// TestAnswerCharacterSet: an answer is written in the set asked for, and
// declares it; a value the set cannot hold is a *CharacterSetError; an
// answer all in ASCII declares nothing.
func TestAnswerCharacterSet(t *testing.T) {
	answerFor := func(name string, set []string) (*dataset.Dataset, error) {
		candidate := dataset.NewDataset()
		text(t, candidate, patientNameWL, dataelem.PN, name)
		query := dataset.NewDataset()
		text(t, query, patientNameWL, dataelem.PN, "")
		return matching.Response(query, candidate, matching.Options{AnswerCharacterSet: set})
	}
	answer, err := answerFor("MÜLLER^JÖRG", []string{"ISO_IR 100"})
	if err != nil {
		t.Fatal(err)
	}
	elem, _ := answer.Get(patientNameWL)
	got, _ := elem.GetValue().([]byte)
	if want := []byte("M\xdcLLER^J\xd6RG"); string(got) != string(want) {
		t.Errorf("the name was written %q, want Latin-1 %q", got, want)
	}
	cs, _ := answer.Get(tag.New(0x0008, 0x0005))
	if cs == nil || matchingText(cs) != "ISO_IR 100" {
		t.Errorf("Specific Character Set %v, want ISO_IR 100", cs)
	}

	_, err = answerFor("山田^太郎", []string{"ISO_IR 100"})
	var csErr *matching.CharacterSetError
	if !errors.As(err, &csErr) || csErr.Tag != patientNameWL {
		t.Errorf("a name outside Latin-1: %v, want a *CharacterSetError naming (0010,0010)", err)
	}

	answer, err = answerFor("DOE^JANE", []string{"ISO_IR 100"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := answer.Get(tag.New(0x0008, 0x0005)); ok {
		t.Error("an answer all in ASCII declared a character set")
	}
}

func matchingText(elem *dataelem.DataElement) string {
	switch v := elem.GetValue().(type) {
	case string:
		return v
	case []byte:
		return string(v)
	}
	return ""
}
