package cli

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/codes"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/sr"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/waveforms"
)

// annotationFiles writes a waveform instance of one group (two channels at 500
// Hz) and a Waveform Annotation SR that refers to it, with a pattern over a
// range of samples of the first channel (a TCOORD item selected from a
// WAVEFORM item) and a measurement of the second channel over the whole
// recording (a WAVEFORM item). The SR is made with the sr package's content
// tree writer.
func annotationFiles(t testing.TB, dir string) (waveformPath, srPath string) {
	t.Helper()
	g := &waveforms.MultiplexGroup{
		Originality: "ORIGINAL", SamplingFrequency: 500, NumberOfSamples: 1000,
		Format: waveforms.SampleFormat{BitsAllocated: 16, Interpretation: "SS"},
	}
	for _, label := range []string{"Lead I", "Lead II"} {
		s, err := waveforms.NewSamples(g.Format, 1000)
		if err != nil {
			t.Fatal(err)
		}
		sens := 1.0
		g.Data = append(g.Data, s)
		g.Channels = append(g.Channels, waveforms.Channel{
			Label: label, Source: waveforms.Code{Value: label, SchemeDesignator: "99TEST", Meaning: label},
			Sensitivity:      &sens,
			SensitivityUnits: &waveforms.Code{Value: "uV", SchemeDesignator: "UCUM", SchemeVersion: "1.4", Meaning: "microvolt"},
			BitsStored:       16,
		})
	}
	wf, err := dataset.NewWaveformInstance(waveforms.GeneralECG, []*waveforms.MultiplexGroup{g}, nil)
	if err != nil {
		t.Fatal(err)
	}
	instance := wf.TextOrEmpty(tag.New(0x0008, 0x0018))
	class := waveforms.GeneralECG.UID()

	u16 := func(v ...int) []byte {
		b := make([]byte, 2*len(v))
		for i, x := range v {
			binary.LittleEndian.PutUint16(b[2*i:], uint16(x))
		}
		return b
	}
	u32 := func(v ...int) []byte {
		b := make([]byte, 4*len(v))
		for i, x := range v {
			binary.LittleEndian.PutUint32(b[4*i:], uint32(x))
		}
		return b
	}
	waveformItem := func(rel string, channels ...int) *sr.ContentItem {
		ds := dataset.NewDataset()
		_ = ds.Add(dataelem.NewDataElement(tag.New(0x0040, 0xA040), dataelem.CS, "WAVEFORM"))
		// Referenced Waveform Channels is in the Referenced SOP Sequence
		// item (PS3.3 Table C.18.5-1).
		ref := dataset.NewDataset()
		_ = ref.Add(dataelem.NewDataElement(tag.New(0x0008, 0x1150), dataelem.UI, class))
		_ = ref.Add(dataelem.NewDataElement(tag.New(0x0008, 0x1155), dataelem.UI, instance))
		_ = ref.Add(dataelem.NewDataElement(tag.New(0x0040, 0xA0B0), dataelem.US, u16(channels...)))
		refs := sequence.New()
		_ = refs.Append(ref)
		_ = ds.Add(dataelem.NewDataElement(tag.New(0x0008, 0x1199), dataelem.SQ, refs))
		return &sr.ContentItem{ValueType: sr.ValueTypeWaveform, RelationshipType: rel,
			Reference: &sr.Reference{SOPClassUID: class, SOPInstanceUID: instance}, Dataset: ds}
	}
	tds := dataset.NewDataset()
	_ = tds.Add(dataelem.NewDataElement(tag.New(0x0040, 0xA040), dataelem.CS, "TCOORD"))
	_ = tds.Add(dataelem.NewDataElement(tag.New(0x0040, 0xA130), dataelem.CS, "SEGMENT"))
	_ = tds.Add(dataelem.NewDataElement(tag.New(0x0040, 0xA132), dataelem.UL, u32(251, 501)))
	tcoord := &sr.ContentItem{ValueType: sr.ValueTypeTCoord, RelationshipType: sr.RelationshipInferredFrom,
		ConceptName: &sr.Code{Value: "121112", SchemeDesignator: "DCM", Meaning: "Source of Measurement"}, Dataset: tds,
		Children: []*sr.ContentItem{waveformItem(sr.RelationshipSelectedFrom, 1, 1)}}

	pattern, _ := codes.ContextGroup(3038)
	measure, _ := codes.ContextGroup(3040)
	patternEvent := sr.Code{Value: "130860", SchemeDesignator: "DCM", Meaning: "Pattern Event"}
	noUnits := sr.Code{Value: "1", SchemeDesignator: "UCUM", Meaning: "no units"}
	group := &sr.ContentItem{ValueType: sr.ValueTypeContainer, RelationshipType: sr.RelationshipContains,
		ConceptName: &sr.Code{Value: "130872", SchemeDesignator: "DCM", Meaning: "Waveform Annotation Group"},
		Children: []*sr.ContentItem{
			{ValueType: sr.ValueTypeNum, RelationshipType: sr.RelationshipHasObsContext,
				ConceptName: &sr.Code{Value: "130873", SchemeDesignator: "DCM", Meaning: "Waveform Annotation Group Number"},
				Measurement: &sr.Measurement{Value: "3", Units: &noUnits}},
			{ValueType: sr.ValueTypeCode, RelationshipType: sr.RelationshipContains,
				ConceptName: &patternEvent, Code: &pattern.Codes[0], Children: []*sr.ContentItem{tcoord}},
			{ValueType: sr.ValueTypeNum, RelationshipType: sr.RelationshipContains,
				ConceptName: &measure.Codes[0], Measurement: &sr.Measurement{Value: "72.5", Units: &noUnits},
				Children: []*sr.ContentItem{waveformItem(sr.RelationshipInferredFrom, 1, 2)}},
		}}
	title, _ := codes.ContextGroup(3048)
	root := &sr.ContentItem{ValueType: sr.ValueTypeContainer, ConceptName: &title.Codes[0],
		Children: []*sr.ContentItem{{ValueType: sr.ValueTypeContainer, RelationshipType: sr.RelationshipContains,
			ConceptName: &sr.Code{Value: "130870", SchemeDesignator: "DCM", Meaning: "Waveform Annotations"},
			Children:    []*sr.ContentItem{group}}}}

	report := sr.NewStructuredReport("1.2.826.0.1.3680043.8.498.78", "1.2.840.10008.5.1.4.1.1.88.77")
	report.StudyInstanceUID = wf.TextOrEmpty(tag.New(0x0020, 0x000D))
	report.SeriesInstanceUID = "1.2.826.0.1.3680043.8.498.79"
	sds, err := report.ToDataset()
	if err != nil {
		t.Fatal(err)
	}
	if err := sr.WriteContentTree(sds, root); err != nil {
		t.Fatal(err)
	}

	waveformPath = filepath.Join(dir, "wf.dcm")
	srPath = filepath.Join(dir, "annotations.dcm")
	for path, ds := range map[string]*dataset.Dataset{waveformPath: wf, srPath: sds} {
		meta := &filewriter.FileMetaInfo{
			MediaStorageSOPClassUID:    ds.TextOrEmpty(tag.New(0x0008, 0x0016)),
			MediaStorageSOPInstanceUID: ds.TextOrEmpty(tag.New(0x0008, 0x0018)),
			TransferSyntaxUID:          "1.2.840.10008.1.2.1",
		}
		if err := writeDICOMInstance(path, meta, ds, filewriter.WriteOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	return waveformPath, srPath
}

// TestWaveformListsAnnotationsOfAnSR: -annotations reads a Waveform Annotation
// SR and lists each annotation against the file's channels and times, in the
// text and in the JSON, whose schemaVersion stays 1: the fields are added.
func TestWaveformListsAnnotationsOfAnSR(t *testing.T) {
	wf, report := annotationFiles(t, t.TempDir())

	var doc waveformDocument
	if err := json.Unmarshal([]byte(runWaveform(t, "-json", "-annotations", report, wf)), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.SchemaVersion != 1 || len(doc.Groups) != 1 || len(doc.Annotations) != 2 {
		t.Fatalf("document: version %d, %d groups, %d annotations", doc.SchemaVersion, len(doc.Groups), len(doc.Annotations))
	}
	p, m := doc.Annotations[0], doc.Annotations[1]
	if p.Group == nil || *p.Group != 3 || p.Concept == nil || p.Concept.Value != "130860" || p.Value == nil ||
		p.TemporalRange != "SEGMENT" || len(p.Channels) != 1 {
		t.Fatalf("pattern: %+v", p)
	}
	c := p.Channels[0]
	if c.Group != 1 || c.Channel != 1 || c.Label != "Lead I" || len(c.Samples) != 2 || c.Samples[0] != 251 ||
		len(c.Seconds) != 2 || c.Seconds[0] != 0.5 || c.Seconds[1] != 1 {
		t.Errorf("pattern channel: %+v", c)
	}
	if m.Numeric == nil || *m.Numeric != 72.5 || len(m.Channels) != 1 || m.Channels[0].Label != "Lead II" || m.Channels[0].Samples != nil {
		t.Errorf("measurement: %+v", m)
	}

	text := runWaveform(t, "-annotations", report, wf)
	for _, want := range []string{"2 annotation(s)", "Pattern Event", "group 3", "Lead I (group 1 channel 1): samples 251 to 501, 0.5 s to 1 s",
		"value 72.5", "Lead II (group 1 channel 2): whole recording"} {
		if !strings.Contains(text, want) {
			t.Errorf("the listing lacks %q:\n%s", want, text)
		}
	}

	// Without the flag the JSON has no annotations field at all.
	if strings.Contains(runWaveform(t, "-json", wf), "annotations") {
		t.Error("annotations appear without -annotations")
	}
}

// TestWaveformAnnotationsRefusals: the file given to -annotations must be a
// Waveform Annotation SR, and the flag is for the listing, not the CSV.
func TestWaveformAnnotationsRefusals(t *testing.T) {
	wf, report := annotationFiles(t, t.TempDir())
	for _, args := range [][]string{
		{"-annotations", wf, wf}, {"-annotations", filepath.Join(t.TempDir(), "none.dcm"), wf}, {"-csv", "0", "-annotations", report, wf},
	} {
		var out bytes.Buffer
		if err := (&WaveformCommand{out: &out}).Execute(args); err == nil {
			t.Errorf("waveform %v succeeded: %s", args, out.String())
		}
	}
}
