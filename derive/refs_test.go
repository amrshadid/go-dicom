package derive_test

import (
	"testing"

	"github.com/amrshadid/go-dicom/codes"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/tag"
)

var (
	referencedSeriesSeq   = tag.New(0x0008, 0x1115)
	referencedInstanceSeq = tag.New(0x0008, 0x114A)
	otherStudiesSeq       = tag.New(0x0008, 0x1200)
	refSOPClass           = tag.New(0x0008, 0x1150)
	refSOPInstance        = tag.New(0x0008, 0x1155)
)

// TestRefsOfReadsTheIdentitiesOfTheSources: the study, series, SOP class and
// SOP instance of each source, in the order given.
func TestRefsOfReadsTheIdentitiesOfTheSources(t *testing.T) {
	refs, err := derive.RefsOf([]*dataset.Dataset{ctSlice(t, 1), ctSlice(t, 2)})
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 2 {
		t.Fatalf("%d refs", len(refs))
	}
	want := derive.InstanceRef{StudyUID: "1.2.3.1", SeriesUID: "1.2.3.2", SOPClassUID: ctClass, SOPInstanceUID: "1.2.3.100.1"}
	if refs[0].StudyUID != want.StudyUID || refs[0].SeriesUID != want.SeriesUID ||
		refs[0].SOPClassUID != want.SOPClassUID || refs[0].SOPInstanceUID != want.SOPInstanceUID {
		t.Errorf("first ref %+v, want %+v", refs[0], want)
	}
	if refs[1].SOPInstanceUID != "1.2.3.100.2" {
		t.Errorf("second ref %+v", refs[1])
	}
	noUID := ctSlice(t, 3)
	noUID.Remove(sopUIDTag)
	if _, err := derive.RefsOf([]*dataset.Dataset{noUID}); err == nil {
		t.Error("a source with no SOP Instance UID was accepted")
	}
	if _, err := derive.RefsOf([]*dataset.Dataset{nil}); err == nil {
		t.Error("a nil source was accepted")
	}
}

// TestCommonInstanceReference: instances of the object's own study are listed
// by series in the Referenced Series Sequence, in order and with no
// duplicates, and instances of other studies in the Studies Containing Other
// Referenced Instances Sequence (PS3.3 C.12.2, Table C.12-6).
func TestCommonInstanceReference(t *testing.T) {
	ds := dataset.NewDataset()
	set(t, ds, studyUID, dataelem.UI, "1.2.3.1")
	refs := []derive.InstanceRef{
		{StudyUID: "1.2.3.1", SeriesUID: "1.2.3.2", SOPClassUID: ctClass, SOPInstanceUID: "1.2.3.101"},
		{StudyUID: "1.2.3.1", SeriesUID: "1.2.3.2", SOPClassUID: ctClass, SOPInstanceUID: "1.2.3.102"},
		{StudyUID: "1.2.3.1", SeriesUID: "1.2.3.5", SOPClassUID: ctClass, SOPInstanceUID: "1.2.3.501"},
		{StudyUID: "1.2.3.1", SeriesUID: "1.2.3.2", SOPClassUID: ctClass, SOPInstanceUID: "1.2.3.101"}, // again
		{StudyUID: "1.2.9.1", SeriesUID: "1.2.9.2", SOPClassUID: ctClass, SOPInstanceUID: "1.2.9.201"},
	}
	if err := derive.AddCommonInstanceReference(ds, refs); err != nil {
		t.Fatal(err)
	}
	series := ds.Items(referencedSeriesSeq)
	if len(series) != 2 {
		t.Fatalf("%d series", len(series))
	}
	if series[0].TextOrEmpty(tag.New(0x0020, 0x000E)) != "1.2.3.2" || series[1].TextOrEmpty(tag.New(0x0020, 0x000E)) != "1.2.3.5" {
		t.Error("the series are not in the order they were first given")
	}
	instances := series[0].Items(referencedInstanceSeq)
	if len(instances) != 2 || instances[0].TextOrEmpty(refSOPInstance) != "1.2.3.101" ||
		instances[1].TextOrEmpty(refSOPInstance) != "1.2.3.102" || instances[0].TextOrEmpty(refSOPClass) != ctClass {
		t.Errorf("instances of the first series: %d", len(instances))
	}
	others := ds.Items(otherStudiesSeq)
	if len(others) != 1 || others[0].TextOrEmpty(studyUID) != "1.2.9.1" {
		t.Fatalf("other studies: %d", len(others))
	}
	if inner := others[0].Items(referencedSeriesSeq); len(inner) != 1 ||
		inner[0].Items(referencedInstanceSeq)[0].TextOrEmpty(refSOPInstance) != "1.2.9.201" {
		t.Error("the other study's series is not under it")
	}

	// A reference with no UID is refused, and nothing is half written.
	bad := dataset.NewDataset()
	set(t, bad, studyUID, dataelem.UI, "1.2.3.1")
	err := derive.AddCommonInstanceReference(bad, []derive.InstanceRef{{StudyUID: "1.2.3.1", SeriesUID: "1.2.3.2"}})
	if err == nil || bad.Contains(referencedSeriesSeq) {
		t.Errorf("an incomplete reference: %v", err)
	}
	// The object has no Study Instance UID to tell its own study from another.
	if err := derive.AddCommonInstanceReference(dataset.NewDataset(), refs[:1]); err == nil {
		t.Error("a data set with no Study Instance UID was accepted")
	}
}

// TestSourceImageItem: the item of Source Image Sequence or Derivation Image
// Sequence's Source Image Sequence (PS3.3 C.18.4 Image SOP Instance Reference
// macro, C.7.6.16.2.6): the class and instance, the frames and the segments
// when the reference has them, and the purpose as a Code Sequence.
func TestSourceImageItem(t *testing.T) {
	purpose := codes.Code{Value: "121322", SchemeDesignator: "DCM", Meaning: "Source image for image processing operation"}
	item := derive.SourceImageItem(derive.InstanceRef{SOPClassUID: ctClass, SOPInstanceUID: "1.2.3.101"}, purpose)
	if item.TextOrEmpty(refSOPClass) != ctClass || item.TextOrEmpty(refSOPInstance) != "1.2.3.101" {
		t.Error("the class and instance are not in the item")
	}
	if item.Contains(tag.New(0x0008, 0x1160)) || item.Contains(tag.New(0x0062, 0x000B)) {
		t.Error("frames or segments were written for a reference that has none")
	}
	code := item.FirstItem(tag.New(0x0040, 0xA170))
	if code == nil || code.TextOrEmpty(tag.New(0x0008, 0x0100)) != "121322" || code.TextOrEmpty(tag.New(0x0008, 0x0102)) != "DCM" {
		t.Error("the Purpose of Reference Code Sequence is wrong")
	}

	framed := derive.SourceImageItem(derive.InstanceRef{SOPClassUID: ctClass, SOPInstanceUID: "1.2.3.101", Frames: []int{3, 4}, Segments: []int{1, 2}}, purpose)
	if got := framed.TextOrEmpty(tag.New(0x0008, 0x1160)); got != `3\4` {
		t.Errorf("Referenced Frame Number %q", got)
	}
	// Referenced Segment Number is binary: two unsigned shorts, 1 and 2.
	elem, _ := framed.Get(tag.New(0x0062, 0x000B))
	if b, _ := elem.Bytes(); len(b) != 4 || b[0] != 1 || b[1] != 0 || b[2] != 2 || b[3] != 0 || elem.GetVR() != dataelem.US {
		t.Errorf("Referenced Segment Number %s bytes % x", elem.GetVR(), b)
	}

	// No purpose: no Purpose of Reference Code Sequence.
	if plain := derive.SourceImageItem(derive.InstanceRef{SOPClassUID: ctClass, SOPInstanceUID: "1"}, codes.Code{}); plain.Contains(tag.New(0x0040, 0xA170)) {
		t.Error("a purpose was written for an empty code")
	}
}
