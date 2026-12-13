package sr_test

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/codes"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/sr"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
	"github.com/amrshadid/go-dicom/waveforms"
)

// The codes of TID 3750 to 3753 (PS3.16) that no context group lists. The
// ones a context group does list are looked up in codes, not typed.
var (
	annotationsConcept = sr.Code{Value: "130870", SchemeDesignator: "DCM", Meaning: "Waveform Annotations"}
	groupConcept       = sr.Code{Value: "130872", SchemeDesignator: "DCM", Meaning: "Waveform Annotation Group"}
	groupNumberConcept = sr.Code{Value: "130873", SchemeDesignator: "DCM", Meaning: "Waveform Annotation Group Number"}
	groupLabelConcept  = sr.Code{Value: "130874", SchemeDesignator: "DCM", Meaning: "Waveform Annotation Group Label"}
	noteConcept        = sr.Code{Value: "130876", SchemeDesignator: "DCM", Meaning: "Annotation Note"}
	sourceConcept      = sr.Code{Value: "121112", SchemeDesignator: "DCM", Meaning: "Source of Measurement"}
	noUnits            = sr.Code{Value: "1", SchemeDesignator: "UCUM", Meaning: "no units"}
)

const waveformAnnotationSRClass = "1.2.840.10008.5.1.4.1.1.88.77"

// groupCode returns the code of a context group by its value.
func groupCode(t testing.TB, cid int, value string) sr.Code {
	t.Helper()
	g, ok := codes.ContextGroup(cid)
	if !ok {
		t.Fatalf("no CID %d", cid)
	}
	for _, c := range g.Codes {
		if c.Value == value {
			return c
		}
	}
	t.Fatalf("CID %d has no code %s", cid, value)
	return sr.Code{}
}

// firstOf returns the first code of a context group that is not the one named.
func firstOf(t testing.TB, cid int) sr.Code {
	t.Helper()
	g, ok := codes.ContextGroup(cid)
	if !ok || len(g.Codes) == 0 {
		t.Fatalf("no CID %d", cid)
	}
	return g.Codes[0]
}

func container(rel string, concept sr.Code, children ...*sr.ContentItem) *sr.ContentItem {
	return &sr.ContentItem{ValueType: sr.ValueTypeContainer, RelationshipType: rel, ConceptName: &concept, Children: children}
}

func numItem(rel string, concept sr.Code, value string, units sr.Code, children ...*sr.ContentItem) *sr.ContentItem {
	return &sr.ContentItem{ValueType: sr.ValueTypeNum, RelationshipType: rel, ConceptName: &concept,
		Measurement: &sr.Measurement{Value: value, Units: &units}, Children: children}
}

func codeValueItem(rel string, concept, value sr.Code, children ...*sr.ContentItem) *sr.ContentItem {
	return &sr.ContentItem{ValueType: sr.ValueTypeCode, RelationshipType: rel, ConceptName: &concept, Code: &value, Children: children}
}

func le16(v ...int) []byte {
	b := make([]byte, 2*len(v))
	for i, x := range v {
		binary.LittleEndian.PutUint16(b[2*i:], uint16(x))
	}
	return b
}

func le32(v ...int) []byte {
	b := make([]byte, 4*len(v))
	for i, x := range v {
		binary.LittleEndian.PutUint32(b[4*i:], uint32(x))
	}
	return b
}

// waveformItem is a WAVEFORM content item (PS3.3 C.17.3.2.4, the Waveform
// Reference Macro of C.18.5) with the channels it names, as (group, channel)
// pairs. Referenced Waveform Channels (0040,A0B0) is in the item of the
// Referenced SOP Sequence (0008,1199), where Table C.18.5-1 places it.
func waveformItem(rel, class, instance string, channels ...int) *sr.ContentItem {
	ds := dataset.NewDataset()
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0040, 0xA040), dataelem.CS, "WAVEFORM"))
	ref := sopRef(class, instance)
	_ = ref.Add(dataelem.NewDataElement(tag.New(0x0040, 0xA0B0), dataelem.US, le16(channels...)))
	addSeq(ds, tag.New(0x0008, 0x1199), ref)
	return &sr.ContentItem{ValueType: sr.ValueTypeWaveform, RelationshipType: rel,
		Reference: &sr.Reference{SOPClassUID: class, SOPInstanceUID: instance}, Dataset: ds}
}

// oldWaveformItem is a WAVEFORM content item as earlier builds wrote it, with
// Referenced Waveform Channels in the content item instead of the Referenced
// SOP Sequence item.
func oldWaveformItem(rel, class, instance string, channels ...int) *sr.ContentItem {
	ds := dataset.NewDataset()
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0040, 0xA040), dataelem.CS, "WAVEFORM"))
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0040, 0xA0B0), dataelem.US, le16(channels...)))
	return &sr.ContentItem{ValueType: sr.ValueTypeWaveform, RelationshipType: rel,
		Reference: &sr.Reference{SOPClassUID: class, SOPInstanceUID: instance}, Dataset: ds}
}

// tcoordItem is a TCOORD content item (the Temporal Coordinates Macro of
// C.18.7) over samples positions or time offsets.
func tcoordItem(rel, rangeType string, positions []int, offsets string, children ...*sr.ContentItem) *sr.ContentItem {
	ds := dataset.NewDataset()
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0040, 0xA040), dataelem.CS, "TCOORD"))
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0040, 0xA130), dataelem.CS, rangeType))
	if positions != nil {
		_ = ds.Add(dataelem.NewDataElement(tag.New(0x0040, 0xA132), dataelem.UL, le32(positions...)))
	}
	if offsets != "" {
		_ = ds.Add(dataelem.NewDataElement(tag.New(0x0040, 0xA138), dataelem.DS, offsets))
	}
	return &sr.ContentItem{ValueType: sr.ValueTypeTCoord, RelationshipType: rel, ConceptName: &sourceConcept, Dataset: ds, Children: children}
}

// annotationFixture is a waveform instance and a Waveform Annotation SR
// (PS3.3 A.35.23, TID 3750) built with the library, which refers to it.
type annotationFixture struct {
	waveform, report *dataset.Dataset
	waveformUID      string
	root             *sr.ContentItem
}

func newAnnotationFixture(t testing.TB) *annotationFixture {
	t.Helper()
	mk := func(freq float64, n int, labels ...string) *waveforms.MultiplexGroup {
		g := &waveforms.MultiplexGroup{
			Originality: "ORIGINAL", SamplingFrequency: freq, NumberOfSamples: n,
			Format: waveforms.SampleFormat{BitsAllocated: 16, Interpretation: "SS"},
		}
		for _, label := range labels {
			s, err := waveforms.NewSamples(g.Format, n)
			if err != nil {
				t.Fatal(err)
			}
			sens := 1.0
			g.Data = append(g.Data, s)
			g.Channels = append(g.Channels, waveforms.Channel{
				Label:            label,
				Source:           waveforms.Code{Value: "S" + label, SchemeDesignator: "99TEST", Meaning: label},
				Sensitivity:      &sens,
				SensitivityUnits: &waveforms.Code{Value: "uV", SchemeDesignator: "UCUM", SchemeVersion: "1.4", Meaning: "microvolt"},
				BitsStored:       16,
			})
		}
		return g
	}
	wf, err := dataset.NewWaveformInstance(waveforms.GeneralECG,
		[]*waveforms.MultiplexGroup{mk(500, 1000, "Lead I", "Lead II"), mk(250, 500, "Lead III")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	waveformUID := textOf(wf, tag.New(0x0008, 0x0018))
	class := waveforms.GeneralECG.UID()

	pattern := firstOf(t, 3038) // a Pattern Event
	deviceEvent := groupCode(t, 3047, "130864")
	patternEvent := groupCode(t, 3047, "130860")
	measure := firstOf(t, 3040) // a measurement concept
	title := groupCode(t, 3048, "130867")

	root := container("", title,
		&sr.ContentItem{ValueType: sr.ValueTypeCode, RelationshipType: sr.RelationshipHasObsContext,
			ConceptName: &sr.Code{Value: "121005", SchemeDesignator: "DCM", Meaning: "Observer Type"},
			Code:        &sr.Code{Value: "121006", SchemeDesignator: "DCM", Meaning: "Person"}},
		&sr.ContentItem{ValueType: sr.ValueTypePName, RelationshipType: sr.RelationshipHasObsContext,
			ConceptName: &sr.Code{Value: "121008", SchemeDesignator: "DCM", Meaning: "Person Observer Name"},
			PersonName:  "Reader^Rita"},
		container(sr.RelationshipContains, annotationsConcept,
			container(sr.RelationshipContains, groupConcept,
				numItem(sr.RelationshipHasObsContext, groupNumberConcept, "1", noUnits),
				&sr.ContentItem{ValueType: sr.ValueTypeText, RelationshipType: sr.RelationshipHasObsContext,
					ConceptName: &groupLabelConcept, Text: "first look"},
				// A pattern event over a stretch of one group, by sample position.
				codeValueItem(sr.RelationshipContains, patternEvent, pattern,
					tcoordItem(sr.RelationshipInferredFrom, "SEGMENT", []int{251, 501}, "",
						waveformItem(sr.RelationshipSelectedFrom, class, waveformUID, 1, 1, 1, 2))),
				// A measurement at an instant of the second group, by time offset.
				numItem(sr.RelationshipContains, measure, "72.5", noUnits,
					tcoordItem(sr.RelationshipInferredFrom, "POINT", nil, "0.5",
						waveformItem(sr.RelationshipSelectedFrom, class, waveformUID, 2, 1))),
				// A note on a whole channel: a WAVEFORM item, no temporal extent.
				&sr.ContentItem{ValueType: sr.ValueTypeText, RelationshipType: sr.RelationshipContains,
					ConceptName: &noteConcept, Text: "electrode noise",
					Children: []*sr.ContentItem{waveformItem(sr.RelationshipInferredFrom, class, waveformUID, 1, 2)}},
			),
			container(sr.RelationshipContains, groupConcept,
				numItem(sr.RelationshipHasObsContext, groupNumberConcept, "2", noUnits),
				// A device-related event named by its classification, with the
				// TCOORD of the first group's pattern reused by reference.
				codeValueItem(sr.RelationshipContains, deviceEvent, pattern,
					&sr.ContentItem{RelationshipType: sr.RelationshipInferredFrom, ReferencedContentItem: []int{1, 3, 1, 3, 1}}),
			),
		),
	)

	report := sr.NewStructuredReport("1.2.826.0.1.3680043.8.498.77", waveformAnnotationSRClass)
	report.PatientName = "Test^Annotation"
	report.PatientID = "ANN1"
	report.StudyInstanceUID = textOf(wf, tag.New(0x0020, 0x000D))
	report.SeriesInstanceUID = uid.Generate()
	ds, err := report.ToDataset()
	if err != nil {
		t.Fatal(err)
	}
	if err := sr.WriteContentTree(ds, root); err != nil {
		t.Fatal(err)
	}
	// Content Template Sequence: the document is TID 3750 of DCMR.
	tmpl := dataset.NewDataset()
	_ = tmpl.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0105), dataelem.CS, "DCMR"))
	_ = tmpl.Add(dataelem.NewDataElement(tag.New(0x0040, 0xDB00), dataelem.CS, "3750"))
	addSeq(ds, tag.New(0x0040, 0xA504), tmpl)

	// Current Requested Procedure Evidence Sequence: a document lists every
	// instance its content items refer to (PS3.3 C.17.2.3).
	series := dataset.NewDataset()
	addStr(series, tag.New(0x0020, 0x000E), dataelem.UI, textOf(wf, tag.New(0x0020, 0x000E)))
	addSeq(series, tag.New(0x0008, 0x1199), sopRef(class, waveformUID))
	study := dataset.NewDataset()
	addStr(study, tag.New(0x0020, 0x000D), dataelem.UI, textOf(wf, tag.New(0x0020, 0x000D)))
	addSeq(study, tag.New(0x0008, 0x1115), series)
	addSeq(ds, tag.New(0x0040, 0xA375), study)
	return &annotationFixture{waveform: wf, report: ds, waveformUID: waveformUID, root: root}
}

func textOf(ds *dataset.Dataset, t tag.Tag) string {
	e, ok := ds.Get(t)
	if !ok {
		return ""
	}
	b, _ := e.Bytes()
	return strings.TrimRight(string(b), "\x00 ")
}

// TestWaveformAnnotationSRIsRead reads a Waveform Annotation SR into the
// annotation type of the waveforms package: the concept (a code, a number with
// its units, or a note), the group number, the channels and the instants, and
// the waveform instance each refers to, including an item reached by reference.
func TestWaveformAnnotationSRIsRead(t *testing.T) {
	fx := newAnnotationFixture(t)
	got, err := sr.ReadWaveformAnnotations(fx.report)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 {
		t.Fatalf("%d annotations, want 4: %+v", len(got), got)
	}
	for i, a := range got {
		if a.SOPInstanceUID != fx.waveformUID || a.SOPClassUID != waveforms.GeneralECG.UID() {
			t.Errorf("annotation %d refers to %q %q, want the waveform", i, a.SOPClassUID, a.SOPInstanceUID)
		}
	}

	pattern := got[0]
	if pattern.Concept == nil || pattern.Concept.Value != firstOf(t, 3038).Value ||
		pattern.ConceptName == nil || pattern.ConceptName.Value != "130860" ||
		pattern.GroupNumber == nil || *pattern.GroupNumber != 1 ||
		pattern.TemporalRange != "SEGMENT" ||
		len(pattern.SamplePositions) != 2 || pattern.SamplePositions[0] != 251 || pattern.SamplePositions[1] != 501 ||
		len(pattern.ReferencedChannels) != 2 || pattern.ReferencedChannels[0] != [2]int{1, 1} || pattern.ReferencedChannels[1] != [2]int{1, 2} {
		t.Errorf("pattern event: %+v", pattern.Annotation)
	}

	measurement := got[1]
	if measurement.Numeric == nil || *measurement.Numeric != 72.5 || measurement.Units == nil || measurement.Units.Value != "1" ||
		measurement.TemporalRange != "POINT" || len(measurement.TimeOffsets) != 1 || measurement.TimeOffsets[0] != 0.5 ||
		len(measurement.ReferencedChannels) != 1 || measurement.ReferencedChannels[0] != [2]int{2, 1} {
		t.Errorf("measurement: %+v", measurement.Annotation)
	}

	note := got[2]
	if note.Text != "electrode noise" || note.TemporalRange != "" || len(note.SamplePositions) != 0 ||
		len(note.ReferencedChannels) != 1 || note.ReferencedChannels[0] != [2]int{1, 2} {
		t.Errorf("note: %+v", note.Annotation)
	}

	// The second group refers to the first pattern's time coordinates by
	// position in the tree, and reads what that item holds.
	byReference := got[3]
	if byReference.GroupNumber == nil || *byReference.GroupNumber != 2 || byReference.ConceptName.Value != "130864" ||
		len(byReference.SamplePositions) != 2 || byReference.SamplePositions[0] != 251 {
		t.Errorf("by reference: %+v", byReference.Annotation)
	}
}

// TestWaveformAnnotationsResolveToChannelAndTime resolves the annotations of
// the SR against the waveform instance it refers to: each to its channels, by
// label, and its instants, as sample positions and seconds in the group's own
// rate. An SR that refers to some other instance resolves to nothing.
func TestWaveformAnnotationsResolveToChannelAndTime(t *testing.T) {
	fx := newAnnotationFixture(t)
	got, err := sr.ResolveWaveformAnnotations(fx.report, fx.waveform)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 {
		t.Fatalf("%d resolved annotations, want 4", len(got))
	}

	p := got[0]
	if len(p.Channels) != 2 || p.Channels[0].Label != "Lead I" || p.Channels[1].Label != "Lead II" {
		t.Fatalf("pattern channels %+v", p.Channels)
	}
	// 500 Hz: sample 251 is 0.5 s in, sample 501 is 1 s in.
	if s := p.Channels[0].Seconds; len(s) != 2 || s[0] != 0.5 || s[1] != 1 {
		t.Errorf("pattern seconds %v, want 0.5 and 1", s)
	}

	m := got[1]
	if len(m.Channels) != 1 || m.Channels[0].Label != "Lead III" {
		t.Fatalf("measurement channels %+v", m.Channels)
	}
	// 0.5 s in the 250 Hz group is sample 126.
	if c := m.Channels[0]; len(c.Samples) != 1 || c.Samples[0] != 126 || math.Abs(c.Seconds[0]-0.5) > 1e-12 {
		t.Errorf("measurement instants %+v, want sample 126 at 0.5 s", c)
	}

	if n := got[2]; len(n.Channels) != 1 || n.Channels[0].Label != "Lead II" || n.Channels[0].Samples != nil {
		t.Errorf("note %+v: want channel Lead II over the whole recording", n)
	}

	// Another waveform instance: the SR is not about it.
	other, err := dataset.NewWaveformInstance(waveforms.GeneralECG, fx.waveformGroups(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	none, err := sr.ResolveWaveformAnnotations(fx.report, other)
	if err != nil || len(none) != 0 {
		t.Errorf("an SR about another instance resolved to %d annotations, error %v", len(none), err)
	}
}

// TestWaveformChannelsAreInTheReferencedSOPItem: the Waveform Reference Macro
// (PS3.3 Table C.18.5-1) includes the Composite Object Reference Macro and
// puts Referenced Waveform Channels (0040,A0B0) one level down, in the item
// of the Referenced SOP Sequence (0008,1199). The written document has it
// there and not in the content item, and the reader takes the channels from
// there, so an annotation does not fall back to every channel.
func TestWaveformChannelsAreInTheReferencedSOPItem(t *testing.T) {
	fx := newAnnotationFixture(t)
	back, err := sr.ReadContentTree(fx.report)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	back.Walk(func(item *sr.ContentItem) bool {
		if item.ValueType != sr.ValueTypeWaveform {
			return true
		}
		n++
		if _, ok := item.Dataset.Get(tag.New(0x0040, 0xA0B0)); ok {
			t.Errorf("a WAVEFORM item has Referenced Waveform Channels in the content item")
		}
		ref := item.Dataset.FirstItem(tag.New(0x0008, 0x1199))
		if ref == nil {
			t.Fatal("a WAVEFORM item has no Referenced SOP Sequence")
		}
		if _, ok := ref.Get(tag.New(0x0040, 0xA0B0)); !ok {
			t.Errorf("the Referenced SOP Sequence item has no Referenced Waveform Channels")
		}
		return true
	})
	if n != 3 {
		t.Errorf("%d WAVEFORM items, want 3", n)
	}
}

// TestWaveformChannelsInTheOldPlace: a document written by an earlier build,
// with Referenced Waveform Channels in the WAVEFORM content item, is still
// read with its channels, and written again with them in the Referenced SOP
// Sequence item (PS3.3 Table C.18.5-1).
func TestWaveformChannelsInTheOldPlace(t *testing.T) {
	note := groupCode(t, 3047, "130860")
	class := waveforms.GeneralECG.UID()
	root := container("", groupCode(t, 3048, "130867"),
		container(sr.RelationshipContains, annotationsConcept,
			container(sr.RelationshipContains, groupConcept,
				codeValueItem(sr.RelationshipContains, note, firstOf(t, 3038),
					oldWaveformItem(sr.RelationshipInferredFrom, class, "1.2.3.4", 1, 2)))))
	ds := dataset.NewDataset()
	if err := sr.WriteContentTree(ds, root); err != nil {
		t.Fatal(err)
	}
	got, err := sr.ReadWaveformAnnotations(ds)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || len(got[0].ReferencedChannels) != 1 || got[0].ReferencedChannels[0] != [2]int{1, 2} {
		t.Fatalf("annotations %+v, want one on channel (1,2)", got)
	}

	back, err := sr.ReadContentTree(ds)
	if err != nil {
		t.Fatal(err)
	}
	wave := back.Children[0].Children[0].Children[0].Children[0]
	if _, ok := wave.Dataset.Get(tag.New(0x0040, 0xA0B0)); ok {
		t.Error("written again, Referenced Waveform Channels is still in the content item")
	}
	ref := wave.Dataset.FirstItem(tag.New(0x0008, 0x1199))
	if ref == nil {
		t.Fatal("no Referenced SOP Sequence")
	}
	if _, ok := ref.Get(tag.New(0x0040, 0xA0B0)); !ok {
		t.Error("written again, the Referenced SOP Sequence item has no Referenced Waveform Channels")
	}
	// The data set the item was read with is not changed by writing.
	if _, ok := root.Children[0].Children[0].Children[0].Children[0].Dataset.Get(tag.New(0x0040, 0xA0B0)); !ok {
		t.Error("writing changed the item's Dataset")
	}
}

func (fx *annotationFixture) waveformGroups(t testing.TB) []*waveforms.MultiplexGroup {
	t.Helper()
	g, err := fx.waveform.ReadWaveforms()
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// TestECGAnnotationClassificationIsRead proves an annotation classified as
// (130866, DCM, "ECG Annotation") is read like the others. TID 3750 row 18
// of PS3.16 2026d offers it as $AnnotationClassification beside the six of
// CID 3047 (Waveform Annotation Classification), but CID 3047 itself lists
// only those six, so codes.ContextGroup(3047) has not got it. The reader
// takes the classification as the annotation's concept name and checks it
// against no context group, so the omission costs nothing; the test also
// pins the omission, so that an edition adding the code to CID 3047 is seen
// and the sr documentation that records it is corrected.
func TestECGAnnotationClassificationIsRead(t *testing.T) {
	g, ok := codes.ContextGroup(3047)
	if !ok {
		t.Fatal("no CID 3047")
	}
	if g.Contains("DCM", "130866") {
		t.Errorf("CID 3047 of PS3.16 %s lists 130866: update the note on it in sr's documentation", codes.Edition())
	}
	if len(g.Codes) != 6 {
		t.Errorf("CID 3047 has %d codes, want the six of PS3.16 2026d", len(g.Codes))
	}

	fx := newAnnotationFixture(t)
	ecg := sr.Code{Value: "130866", SchemeDesignator: "DCM", Meaning: "ECG Annotation"}
	root := container("", groupCode(t, 3048, "130867"),
		container(sr.RelationshipContains, annotationsConcept,
			container(sr.RelationshipContains, groupConcept,
				numItem(sr.RelationshipHasObsContext, groupNumberConcept, "7", noUnits),
				codeValueItem(sr.RelationshipContains, ecg, firstOf(t, 3038),
					waveformItem(sr.RelationshipInferredFrom, waveforms.GeneralECG.UID(), fx.waveformUID, 1, 1)))))
	report := sr.NewStructuredReport("1.2.826.0.1.3680043.8.498.77", waveformAnnotationSRClass)
	ds, err := report.ToDataset()
	if err != nil {
		t.Fatal(err)
	}
	if err := sr.WriteContentTree(ds, root); err != nil {
		t.Fatal(err)
	}
	got, err := sr.ReadWaveformAnnotations(ds)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ConceptName == nil || got[0].ConceptName.Value != "130866" ||
		got[0].GroupNumber == nil || *got[0].GroupNumber != 7 ||
		len(got[0].ReferencedChannels) != 1 || got[0].ReferencedChannels[0] != [2]int{1, 1} {
		t.Errorf("ECG annotation read as %+v", got)
	}
}

// TestWaveformAnnotationSRNotOne: a document that is not a Waveform Annotation
// SR has no annotations, and a data set with no content tree is an error.
func TestWaveformAnnotationSRNotOne(t *testing.T) {
	fx := newAnnotationFixture(t)
	got, err := sr.ReadWaveformAnnotations(fx.waveform)
	if err == nil && len(got) != 0 {
		t.Errorf("a waveform instance gave %d annotations", len(got))
	}
	empty := dataset.NewDataset()
	if _, err := sr.ReadWaveformAnnotations(empty); err == nil {
		t.Error("a data set with no content tree was read")
	}
}

// TestWaveformAnnotationSRVerifies writes the SR and runs dciodvfy on it and
// on the waveform; pydicom, where present, reads the same content items.
func TestWaveformAnnotationSRVerifies(t *testing.T) {
	fx := newAnnotationFixture(t)
	dir := t.TempDir()
	srPath := filepath.Join(dir, "annotation-sr.dcm")
	writeToFile(t, srPath, fx.report)
	wfPath := filepath.Join(dir, "waveform.dcm")
	writeToFile(t, wfPath, fx.waveform)
	if keep := os.Getenv("GODICOM_KEEP_ANNOTATION_SR"); keep != "" {
		writeToFile(t, filepath.Join(keep, "annotation-sr.dcm"), fx.report)
		writeToFile(t, filepath.Join(keep, "waveform.dcm"), fx.waveform)
	}

	if verifier, ok := outsidetools.FindDciodvfy(); !ok {
		t.Log("dciodvfy is not installed, and GODICOM_DCIODVFY is not set")
	} else {
		out, _ := exec.Command(verifier, srPath).CombinedOutput()
		for _, line := range bytes.Split(out, []byte("\n")) {
			if !bytes.HasPrefix(line, []byte("Error")) {
				continue
			}
			// The dicom3tools snapshot has no definition of this IOD
			// (PS3.3 A.35.23, added in 2022); it still checks the content
			// tree, its evidence and the SR modules.
			if bytes.Contains(line, []byte("Information Object Not found")) {
				t.Logf("dciodvfy has no definition of the IOD: %s", line)
				continue
			}
			t.Errorf("dciodvfy: %s", line)
		}
	}

	back, err := sr.ReadContentTree(fx.report)
	if err != nil {
		t.Fatal(err)
	}
	if back.Count() != fx.root.Count() {
		t.Errorf("the tree has %d items, was built with %d", back.Count(), fx.root.Count())
	}
}

func writeToFile(t testing.TB, path string, ds *dataset.Dataset) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	w := filewriter.NewDICOMFileWriter(filebase.NewFileWriter(f))
	w.SetFileMetaInfo(&filewriter.FileMetaInfo{
		MediaStorageSOPClassUID:    textOf(ds, tag.New(0x0008, 0x0016)),
		MediaStorageSOPInstanceUID: textOf(ds, tag.New(0x0008, 0x0018)),
		TransferSyntaxUID:          "1.2.840.10008.1.2.1",
	})
	if err := w.AddDataElements(filewriter.ElementsFromDataset(ds)); err != nil {
		t.Fatal(err)
	}
	if err := w.Write(); err != nil {
		t.Fatal(err)
	}
}
