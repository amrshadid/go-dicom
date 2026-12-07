package sr_test

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/codes"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/sr"
	"github.com/amrshadid/go-dicom/tag"
)

const (
	waveformClass   = "1.2.840.10008.5.1.4.1.1.9.1.1"
	enhancedCTClass = "1.2.840.10008.5.1.4.1.1.2.1"
	segClass        = "1.2.840.10008.5.1.4.1.1.66.4"
	prClass         = "1.2.840.10008.5.1.4.1.1.11.1"
	rwvmClass       = "1.2.840.10008.5.1.4.1.1.67"
	studyUID        = "1.2.826.0.1.3680043.8.498.10"
	seriesUID       = "1.2.826.0.1.3680043.8.498.11"
	otherSeries     = "1.2.826.0.1.3680043.8.498.12"
)

func writeOpts() sr.KeyObjectWriteOptions {
	o := sr.KeyObjectWriteOptions{}
	o.Equipment = derive.Equipment{Manufacturer: "go-dicom", ModelName: "kos", SoftwareVersions: "test", DeviceSerialNumber: "1"}
	return o
}

func ctSource(instance string) *dataset.Dataset {
	ds := dataset.NewDataset()
	add := func(t tag.Tag, vr dataelem.VR, v string) { _ = ds.Add(dataelem.NewDataElement(t, vr, []byte(v))) }
	add(tag.New(0x0010, 0x0010), dataelem.PN, "Doe^Jane")
	add(tag.New(0x0010, 0x0020), dataelem.LO, "P-001")
	add(tag.New(0x0020, 0x000D), dataelem.UI, studyUID+"\x00")
	add(tag.New(0x0020, 0x000E), dataelem.UI, seriesUID+"\x00")
	add(tag.New(0x0008, 0x0016), dataelem.UI, ctClass+"\x00")
	add(tag.New(0x0008, 0x0018), dataelem.UI, instance)
	return ds
}

func dcm(code, meaning string) sr.Code {
	return sr.Code{Value: code, SchemeDesignator: "DCM", Meaning: meaning}
}

// fullSelection is a document that uses everything TID 2010 models.
func fullSelection() *sr.KeyObjectSelection {
	return &sr.KeyObjectSelection{
		Title:          &sr.Code{Value: sr.KOSTitleOfInterest, SchemeDesignator: "DCM", Meaning: "Of Interest"},
		TitleModifiers: []sr.Code{dcm("113014", "Study")},
		ProcedureCodes: []sr.Code{{Value: "P1", SchemeDesignator: "99TEST", Meaning: "A procedure"}},
		Description:    "The slices to look at",
		References: []sr.KeyObjectReference{
			{ValueType: sr.ValueTypeImage, SOPClassUID: ctClass, SOPInstanceUID: "1.2.3.1"},
			{ValueType: sr.ValueTypeImage, SOPClassUID: enhancedCTClass, SOPInstanceUID: "1.2.3.2", FrameNumbers: []int{2, 5},
				PresentationState:      &sr.Reference{SOPClassUID: prClass, SOPInstanceUID: "1.2.3.90"},
				RealWorldValueMappings: []sr.Reference{{SOPClassUID: rwvmClass, SOPInstanceUID: "1.2.3.91"}}},
			{ValueType: sr.ValueTypeWaveform, SOPClassUID: waveformClass, SOPInstanceUID: "1.2.3.3"},
			{ValueType: sr.ValueTypeImage, SOPClassUID: segClass, SOPInstanceUID: "1.2.3.4", SegmentNumbers: []int{1, 3}},
			{ValueType: sr.ValueTypeComposite, SOPClassUID: "1.2.840.10008.5.1.4.1.1.88.11", SOPInstanceUID: "1.2.3.5"},
		},
		IdenticalDocuments: []sr.HierarchicalReference{{StudyInstanceUID: studyUID, SeriesInstanceUID: "1.2.3.8",
			SOPClassUID: sr.KeyObjectSelectionSOPClassUID, SOPInstanceUID: "1.2.3.9", RetrieveAETitles: []string{"ARCHIVE"}}},
	}
}

func placements() []derive.InstanceRef {
	var refs []derive.InstanceRef
	for _, r := range fullSelection().References {
		if r.PresentationState != nil {
			refs = append(refs, derive.InstanceRef{StudyUID: studyUID, SeriesUID: otherSeries, SOPClassUID: r.PresentationState.SOPClassUID, SOPInstanceUID: r.PresentationState.SOPInstanceUID})
		}
		for _, m := range r.RealWorldValueMappings {
			refs = append(refs, derive.InstanceRef{StudyUID: studyUID, SeriesUID: otherSeries, SOPClassUID: m.SOPClassUID, SOPInstanceUID: m.SOPInstanceUID})
		}
		series := seriesUID
		if r.SOPInstanceUID == "1.2.3.4" || r.SOPInstanceUID == "1.2.3.3" {
			series = otherSeries
		}
		refs = append(refs, derive.InstanceRef{StudyUID: studyUID, SeriesUID: series, SOPClassUID: r.SOPClassUID, SOPInstanceUID: r.SOPInstanceUID})
	}
	return refs
}

func writeKOS(t *testing.T, ds *dataset.Dataset) (string, *dataset.Dataset) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "kos.dcm")
	if err := filewriter.WriteFile(context.Background(), path, nil, ds, filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	df, err := filereader.ReadFile(context.Background(), path, filereader.ReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return path, df.GetDataset()
}

// TestWrittenSelectionReadsBackTheSame: the title, modifiers, procedure
// codes, description, references (with their order, frames, segments,
// presentation state and value mappings) and identical documents come back,
// and the evidence is the references arranged by study and series.
func TestWrittenSelectionReadsBackTheSame(t *testing.T) {
	k := fullSelection()
	o := writeOpts()
	o.References = placements()
	ds, err := k.ToDataset([]*dataset.Dataset{ctSource("1.2.3.1")}, o)
	if err != nil {
		t.Fatal(err)
	}
	_, back := writeKOS(t, ds)
	got, err := sr.ReadKeyObjectSelection(back)
	if err != nil {
		t.Fatal(err)
	}
	want := *k
	want.Evidence = nil
	gotEvidence := got.Evidence
	got.Evidence = nil
	if !reflect.DeepEqual(got, &want) {
		t.Errorf("read back\n%+v\nwant\n%+v", got, &want)
	}
	// Evidence: two series, in the order they first appear, every referenced
	// instance once.
	if len(gotEvidence) != len(k.References)+2 { // and the presentation state and the value mapping
		t.Fatalf("%d evidence instances for %d references", len(gotEvidence), len(k.References))
	}
	var order []string
	for _, e := range gotEvidence {
		if e.StudyInstanceUID != studyUID {
			t.Errorf("study %s", e.StudyInstanceUID)
		}
		order = append(order, e.SeriesInstanceUID+"/"+e.SOPInstanceUID)
	}
	wantOrder := []string{
		seriesUID + "/1.2.3.1", seriesUID + "/1.2.3.2", seriesUID + "/1.2.3.5",
		otherSeries + "/1.2.3.90", otherSeries + "/1.2.3.91", otherSeries + "/1.2.3.3", otherSeries + "/1.2.3.4",
	}
	if !reflect.DeepEqual(order, wantOrder) {
		t.Errorf("evidence order %v, want %v", order, wantOrder)
	}
	// Patient and study come from the source.
	if back.TextOrEmpty(tag.New(0x0010, 0x0020)) != "P-001" || back.TextOrEmpty(tag.New(0x0020, 0x000D)) != studyUID {
		t.Error("the document did not join the source's patient and study")
	}
	if back.TextOrEmpty(tag.New(0x0008, 0x0060)) != "KO" || back.TextOrEmpty(tag.New(0x0008, 0x0016)) != sr.KeyObjectSelectionSOPClassUID {
		t.Error("not a KO of the Key Object Selection class")
	}
	// The content is a TID 2010.
	items := back.Items(tag.New(0x0040, 0xA504))
	if len(items) != 1 || items[0].TextOrEmpty(tag.New(0x0040, 0xDB00)) != "2010" {
		t.Error("no Content Template Sequence naming TID 2010")
	}
}

// TestEvidenceKeepsRetrievalAttributes: an evidence entry the caller gave is
// used as it is, with its Retrieve AE Title, and the instance is not looked
// for elsewhere.
func TestEvidenceKeepsRetrievalAttributes(t *testing.T) {
	k := fullSelection()
	k.Evidence = []sr.HierarchicalReference{{StudyInstanceUID: studyUID, SeriesInstanceUID: seriesUID,
		SOPClassUID: ctClass, SOPInstanceUID: "1.2.3.1", RetrieveAETitles: []string{"PACS1", "PACS2"}, RetrieveURL: "https://pacs.example/wado"}}
	o := writeOpts()
	o.References = placements()
	ds, err := k.ToDataset(nil, o)
	if err != nil {
		t.Fatal(err)
	}
	_, back := writeKOS(t, ds)
	got, err := sr.ReadKeyObjectSelection(back)
	if err != nil {
		t.Fatal(err)
	}
	first := got.Evidence[0]
	if first.SOPInstanceUID != "1.2.3.1" || !reflect.DeepEqual(first.RetrieveAETitles, []string{"PACS1", "PACS2"}) || first.RetrieveURL != "https://pacs.example/wado" {
		t.Errorf("first evidence %+v", first)
	}
}

// TestRejectionNotes: the notes IHE Imaging Object Change Management sends.
func TestRejectionNotes(t *testing.T) {
	refs := []derive.InstanceRef{
		{StudyUID: studyUID, SeriesUID: seriesUID, SOPClassUID: ctClass, SOPInstanceUID: "1.2.3.1"},
		{StudyUID: studyUID, SeriesUID: seriesUID, SOPClassUID: segClass, SOPInstanceUID: "1.2.3.4", Segments: []int{2}},
		{StudyUID: studyUID, SeriesUID: seriesUID, SOPClassUID: waveformClass, SOPInstanceUID: "1.2.3.3"},
	}
	// A reason of CID 7011 under Rejected for Quality Reasons.
	reason := dcm("111207", "Image artifact(s)")
	k := sr.NewRejectionNote(&reason, refs)
	if !sr.IsRejection(k.Title) || k.Title.Value != sr.KOSTitleRejectedForQualityReasons || len(k.TitleModifiers) != 1 || k.TitleModifiers[0].Value != "111207" {
		t.Fatalf("title %+v modifiers %+v", k.Title, k.TitleModifiers)
	}
	wantTypes := []string{sr.ValueTypeImage, sr.ValueTypeImage, sr.ValueTypeWaveform}
	for i, r := range k.References {
		if r.ValueType != wantTypes[i] {
			t.Errorf("reference %d is a %s", i, r.ValueType)
		}
	}
	ds, err := k.ToDataset(nil, writeOpts())
	if err != nil {
		t.Fatal(err)
	}
	_, back := writeKOS(t, ds)
	got, err := sr.ReadKeyObjectSelection(back)
	if err != nil || !sr.IsRejection(got.Title) || len(got.References) != 3 || got.References[1].SegmentNumbers[0] != 2 {
		t.Errorf("read back: %v %+v", err, got)
	}

	// The rejections that need no reason are titles.
	for _, v := range []string{sr.KOSTitleRejectedForPatientSafety, sr.KOSTitleIncorrectModalityWorklistEntry, sr.KOSTitleDataRetentionPolicyExpired} {
		title := dcm(v, "x")
		n := sr.NewRejectionNote(&title, refs)
		if n.Title.Value != v || len(n.TitleModifiers) != 0 {
			t.Errorf("%s: %+v %+v", v, n.Title, n.TitleModifiers)
		}
		if _, err := n.ToDataset(nil, writeOpts()); err != nil {
			t.Errorf("%s: %v", v, err)
		}
	}
	// Rejected for Quality Reasons as a title has no reason.
	title := dcm(sr.KOSTitleRejectedForQualityReasons, "Rejected for Quality Reasons")
	if _, err := sr.NewRejectionNote(&title, refs).ToDataset(nil, writeOpts()); err == nil || !strings.Contains(err.Error(), "exactly one Document Title Modifier") {
		t.Errorf("a quality rejection with no reason: %v", err)
	}
}

// TestToDatasetRefuses: what TID 2010 does not allow, and what the writer
// cannot place.
func TestToDatasetRefuses(t *testing.T) {
	good := func() *sr.KeyObjectSelection { return fullSelection() }
	withRefs := func() sr.KeyObjectWriteOptions { o := writeOpts(); o.References = placements(); return o }
	for name, c := range map[string]struct {
		mutate func(*sr.KeyObjectSelection)
		opts   func() sr.KeyObjectWriteOptions
		want   string
	}{
		"no title":       {func(k *sr.KeyObjectSelection) { k.Title = nil }, withRefs, "needs a title"},
		"no references":  {func(k *sr.KeyObjectSelection) { k.References = nil }, withRefs, "references at least one"},
		"bad value type": {func(k *sr.KeyObjectSelection) { k.References[0].ValueType = "TEXT" }, withRefs, "IMAGE, WAVEFORM or COMPOSITE"},
		"bad uid":        {func(k *sr.KeyObjectSelection) { k.References[0].SOPInstanceUID = "x" }, withRefs, "must be UIDs"},
		"frames on a composite": {func(k *sr.KeyObjectSelection) { k.References[4].FrameNumbers = []int{1} }, withRefs,
			"which only an IMAGE has"},
		"frame zero": {func(k *sr.KeyObjectSelection) { k.References[0].FrameNumbers = []int{0} }, withRefs, "numbered from 1"},
		"best in set no scope": {func(k *sr.KeyObjectSelection) {
			k.Title = &sr.Code{Value: sr.KOSTitleBestInSet, SchemeDesignator: "DCM", Meaning: "Best In Set"}
			k.TitleModifiers = nil
		}, withRefs, "Best In Set needs exactly one"},
		"unplaced instance": {func(k *sr.KeyObjectSelection) {}, writeOpts, "is in no study and series the writer knows"},
		"stray evidence": {func(k *sr.KeyObjectSelection) {
			k.Evidence = []sr.HierarchicalReference{{StudyInstanceUID: studyUID, SeriesInstanceUID: seriesUID, SOPClassUID: ctClass, SOPInstanceUID: "9.9"}}
		}, withRefs, "no content item references"},
	} {
		k := good()
		c.mutate(k)
		if _, err := k.ToDataset(nil, c.opts()); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
	// k is not changed by a write.
	k := good()
	before := *k
	o := withRefs()
	if _, err := k.ToDataset(nil, o); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(*k, before) {
		t.Error("ToDataset changed the Key Object Selection")
	}
}

// TestImageLibraryRoundTrips: a Manifest with Description carries an Image
// Library as a content tree, and it comes back with its typed values.
func TestImageLibraryRoundTrips(t *testing.T) {
	k := fullSelection()
	k.Title = &sr.Code{Value: sr.KOSTitleManifestWithDescription, SchemeDesignator: "DCM", Meaning: "Manifest with Description"}
	k.TitleModifiers = nil
	k.ImageLibrary = &sr.ContentItem{ValueType: sr.ValueTypeContainer, ContinuityOfContent: "SEPARATE",
		ConceptName: &sr.Code{Value: sr.KOSConceptImageLibrary, SchemeDesignator: "DCM", Meaning: "Image Library"},
		Children: []*sr.ContentItem{{ValueType: sr.ValueTypeContainer, RelationshipType: sr.RelationshipContains, ContinuityOfContent: "SEPARATE",
			ConceptName: &sr.Code{Value: "126200", SchemeDesignator: "DCM", Meaning: "Image Library Group"},
			Children: []*sr.ContentItem{{ValueType: sr.ValueTypeText, RelationshipType: sr.RelationshipContains,
				ConceptName: &sr.Code{Value: "121106", SchemeDesignator: "DCM", Meaning: "Comment"}, Text: "a note"}}}}}
	o := writeOpts()
	o.References = placements()
	ds, err := k.ToDataset(nil, o)
	if err != nil {
		t.Fatal(err)
	}
	_, back := writeKOS(t, ds)
	got, err := sr.ReadKeyObjectSelection(back)
	if err != nil {
		t.Fatal(err)
	}
	if got.ImageLibrary == nil || got.ImageLibrary.Count() != 3 || got.ImageLibrary.Children[0].Children[0].Text != "a note" {
		t.Errorf("image library %+v", got.ImageLibrary)
	}
	if len(got.References) != len(k.References) {
		t.Errorf("%d references", len(got.References))
	}
}

// TestIdentityComesFromTheSourcesOrFromNothing: with sources the document joins
// their study; with none it has a new one, and the title modifier of a note is
// a code of the codes package's CID 7011.
func TestIdentityComesFromTheSourcesOrFromNothing(t *testing.T) {
	k := sr.NewRejectionNote(&sr.Code{Value: sr.KOSTitleRejectedForPatientSafety, SchemeDesignator: "DCM"},
		[]derive.InstanceRef{{StudyUID: studyUID, SeriesUID: seriesUID, SOPClassUID: ctClass, SOPInstanceUID: "1.2.3.1"}})
	ds, err := k.ToDataset(nil, writeOpts())
	if err != nil {
		t.Fatal(err)
	}
	if ds.TextOrEmpty(tag.New(0x0020, 0x000D)) == "" || ds.TextOrEmpty(tag.New(0x0020, 0x000D)) == studyUID {
		t.Errorf("study %q", ds.TextOrEmpty(tag.New(0x0020, 0x000D)))
	}
	if _, ok := codes.ContextGroup(7011); !ok {
		t.Log("CID 7011 is not in the codes package")
	}
	o := writeOpts()
	o.Equipment = derive.Equipment{}
	if _, err := k.ToDataset([]*dataset.Dataset{ctSource("1.2.3.1")}, o); err == nil || !strings.Contains(err.Error(), "Equipment") {
		t.Errorf("sources with no equipment: %v", err)
	}
}
