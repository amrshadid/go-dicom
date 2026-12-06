package waveforms_test

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

// buildPresentationState makes, with pydicom, a Waveform Presentation State
// carrying a content label, two referenced instances, two presentation groups
// of channel displays, and a note and a measurement as annotations; it
// prints what pydicom holds, for the test to compare with.
const buildPresentationState = `
import sys, json, pydicom
from pydicom.dataset import Dataset, FileMetaDataset
from pydicom.sequence import Sequence
from pydicom.uid import ExplicitVRLittleEndian

def code(v, d, m):
    c = Dataset(); c.CodeValue = v; c.CodingSchemeDesignator = d; c.CodeMeaning = m
    return c

ds = Dataset()
ds.SOPClassUID = "1.2.840.10008.5.1.4.1.1.11.10"
ds.SOPInstanceUID = "1.2.3.4.5"
ds.ContentLabel = "VIEW1"
ds.ContentDescription = "limb leads first"
ds.ContentCreatorName = "Doe^Jane"
ref = Dataset(); ref.SeriesInstanceUID = "1.2.3.9"
inst = Dataset(); inst.ReferencedSOPClassUID = "1.2.840.10008.5.1.4.1.1.9.1.1"; inst.ReferencedSOPInstanceUID = "1.2.3.10"
ref.ReferencedInstanceSequence = Sequence([inst])
ds.ReferencedSeriesSequence = Sequence([ref])

def display(chans, pos, lab, scale):
    d = Dataset()
    d.ReferencedWaveformChannels = chans
    d.ChannelSourceSequence = Sequence([code("LI", "SCPECG", "Lead I")])
    d.ChannelPosition = pos
    d.ChannelRecommendedDisplayCIELabValue = lab
    d.DisplayShadingFlag = "NONE"
    d.FractionalChannelDisplayScale = scale
    return d
groups = []
for n, chans in ((1, [1, 1, 1, 2]), (2, [2, 1])):
    g = Dataset(); g.PresentationGroupNumber = n
    g.ChannelDisplaySequence = Sequence([display(chans, 0.25 * n, [100 * n % 65535, 200, 300], 0.5)])
    groups.append(g)
ds.WaveformPresentationGroupSequence = Sequence(groups)

note = Dataset(); note.UnformattedTextValue = "artifact"; note.ReferencedWaveformChannels = [1, 3]
note.TemporalRangeType = "SEGMENT"; note.ReferencedSamplePositions = [10, 20]
meas = Dataset()
meas.ConceptNameCodeSequence = Sequence([code("2:16014", "MDC", "Heart rate")])
meas.NumericValue = [72.5]
meas.MeasurementUnitsCodeSequence = Sequence([code("/min", "UCUM", "per minute")])
meas.ReferencedWaveformChannels = [1, 0]; meas.AnnotationGroupNumber = 4
ds.WaveformAnnotationSequence = Sequence([note, meas])

ds.file_meta = FileMetaDataset()
ds.file_meta.TransferSyntaxUID = ExplicitVRLittleEndian
ds.file_meta.MediaStorageSOPClassUID = ds.SOPClassUID
ds.file_meta.MediaStorageSOPInstanceUID = ds.SOPInstanceUID
pydicom.dcmwrite(sys.argv[1], ds, enforce_file_format=True)
`

// TestPresentationStateAndAnnotationsReadLikePydicom builds a Waveform
// Presentation State with pydicom and expects ReadWaveformPresentationState
// to give what was put in: the label, the referenced instances, the
// presentation groups with their channel displays, and the annotations'
// referenced channels, sample positions and measurement.
func TestPresentationStateAndAnnotationsReadLikePydicom(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ps.dcm")
	python(t, buildPresentationState, path)
	ds := readInstance(t, path)
	ps, err := ds.ReadWaveformPresentationState()
	if err != nil {
		t.Fatal(err)
	}
	if ps.Label != "VIEW1" || ps.Description != "limb leads first" || ps.CreatorName != "Doe^Jane" {
		t.Errorf("label %q description %q creator %q", ps.Label, ps.Description, ps.CreatorName)
	}
	if len(ps.Referenced) != 1 || ps.Referenced[0].SeriesInstanceUID != "1.2.3.9" ||
		ps.Referenced[0].SOPClassUID != "1.2.840.10008.5.1.4.1.1.9.1.1" || ps.Referenced[0].SOPInstanceUID != "1.2.3.10" {
		t.Errorf("referenced %+v", ps.Referenced)
	}
	if len(ps.Groups) != 2 || ps.Groups[0].Number != 1 || ps.Groups[1].Number != 2 {
		t.Fatalf("groups %+v", ps.Groups)
	}
	cd := ps.Groups[0].Channels[0]
	if len(cd.ReferencedChannels) != 2 || cd.ReferencedChannels[0] != [2]int{1, 1} || cd.ReferencedChannels[1] != [2]int{1, 2} ||
		cd.Source == nil || cd.Source.Meaning != "Lead I" || cd.Position == nil || *cd.Position != 0.25 ||
		len(cd.RecommendedCIELab) != 3 || cd.RecommendedCIELab[0] != 100 || cd.ShadingFlag != "NONE" ||
		cd.FractionalScale == nil || *cd.FractionalScale != 0.5 {
		t.Errorf("channel display %+v", cd)
	}
	if len(ps.Annotations) != 2 {
		t.Fatalf("%d annotations", len(ps.Annotations))
	}
	note, meas := ps.Annotations[0], ps.Annotations[1]
	if note.Text != "artifact" || note.ReferencedChannels[0] != [2]int{1, 3} || note.TemporalRange != "SEGMENT" ||
		len(note.SamplePositions) != 2 || note.SamplePositions[1] != 20 {
		t.Errorf("note %+v", note)
	}
	if meas.ConceptName == nil || meas.ConceptName.Meaning != "Heart rate" || meas.Numeric == nil || *meas.Numeric != 72.5 ||
		meas.Units == nil || meas.Units.Value != "/min" || meas.GroupNumber == nil || *meas.GroupNumber != 4 {
		t.Errorf("measurement %+v", meas)
	}

	// pydicom agrees on the same file.
	var seen struct{ Groups, Annotations int }
	out := python(t, `import sys, json, pydicom
ds = pydicom.dcmread(sys.argv[1])
print(json.dumps({"Groups": len(ds.WaveformPresentationGroupSequence), "Annotations": len(ds.WaveformAnnotationSequence)}))`, path)
	if err := json.Unmarshal(out, &seen); err != nil || seen.Groups != 2 || seen.Annotations != 2 {
		t.Errorf("pydicom: %s %v", out, err)
	}
}
