package derive_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/charset"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
)

const (
	ctClass  = "1.2.840.10008.5.1.4.1.1.2"
	segClass = "1.2.840.10008.5.1.4.1.1.66.4"
	srClass  = "1.2.840.10008.5.1.4.1.1.88.59" // Key Object Selection Document

	patientName  = tag.Tag(0x00100010)
	patientID    = tag.Tag(0x00100020)
	studyUID     = tag.Tag(0x0020000D)
	seriesUIDTag = tag.Tag(0x0020000E)
	sopUIDTag    = tag.Tag(0x00080018)
	sopClassTag  = tag.Tag(0x00080016)
	forUIDTag    = tag.Tag(0x00200052)
	charsetTag   = tag.Tag(0x00080005)
)

// set puts a value in a data set under the VR the test names.
func set(t testing.TB, ds *dataset.Dataset, tg tag.Tag, vr dataelem.VR, value any) {
	t.Helper()
	ds.Remove(tg)
	if err := ds.Add(dataelem.NewDataElement(tg, vr, value)); err != nil {
		t.Fatal(err)
	}
}

// ctSlice is one CT image of a series: the patient, the study, the series
// and the frame of reference the standard puts in it, and what a derived
// object must not carry over (the series description, an instance number,
// the equipment, a private element, Burned In Annotation).
func ctSlice(t testing.TB, n int) *dataset.Dataset {
	t.Helper()
	ds := dataset.NewDataset()
	set(t, ds, sopClassTag, dataelem.UI, ctClass)
	set(t, ds, sopUIDTag, dataelem.UI, "1.2.3.100."+string(rune('0'+n)))
	set(t, ds, patientName, dataelem.PN, "Doe^Jane")
	set(t, ds, patientID, dataelem.LO, "P-001")
	set(t, ds, tag.Tag(0x00100030), dataelem.DA, "19700101")
	set(t, ds, tag.Tag(0x00100040), dataelem.CS, "F")
	set(t, ds, studyUID, dataelem.UI, "1.2.3.1")
	set(t, ds, tag.Tag(0x00080020), dataelem.DA, "20260102")
	set(t, ds, tag.Tag(0x00080030), dataelem.TM, "101500")
	set(t, ds, tag.Tag(0x00080050), dataelem.SH, "ACC-9")
	set(t, ds, tag.Tag(0x00081030), dataelem.LO, "CT chest")
	set(t, ds, tag.Tag(0x00200010), dataelem.SH, "STUDY-1")
	set(t, ds, seriesUIDTag, dataelem.UI, "1.2.3.2")
	set(t, ds, tag.Tag(0x0008103E), dataelem.LO, "Axial 2.5")
	set(t, ds, tag.Tag(0x00080060), dataelem.CS, "CT")
	set(t, ds, forUIDTag, dataelem.UI, "1.2.3.3")
	set(t, ds, tag.Tag(0x00080070), dataelem.LO, "Scanner Maker")
	set(t, ds, tag.Tag(0x00200013), dataelem.IS, n)
	set(t, ds, tag.Tag(0x00280301), dataelem.CS, "NO") // Burned In Annotation
	set(t, ds, tag.Tag(0x00090010), dataelem.LO, "PRIVATE CREATOR")
	return ds
}

func equipment() derive.Equipment {
	return derive.Equipment{
		Manufacturer: "go-dicom", ModelName: "derive test", SoftwareVersions: "1.13",
		DeviceSerialNumber: "SN-1", InstitutionName: "Test Hospital",
	}
}

func fixedNow() time.Time { return time.Date(2026, 12, 7, 8, 9, 10, 0, time.UTC) }

func options() derive.Options {
	return derive.Options{SOPClassUID: segClass, Modality: "SEG", Equipment: equipment(), Now: fixedNow}
}

// TestNewCarriesPatientAndStudyAndNothingElse: Patient and General Study
// attributes come from the source (PS3.3 C.7.1.1, C.7.2.1); the series, the
// instance, the equipment, the private element and the image's own
// attributes do not, and the new instance has its own UIDs.
func TestNewCarriesPatientAndStudyAndNothingElse(t *testing.T) {
	src := ctSlice(t, 1)
	before := src.Clone()
	ds, err := derive.New([]*dataset.Dataset{src}, options())
	if err != nil {
		t.Fatal(err)
	}
	for tg, want := range map[tag.Tag]string{
		patientName:         "Doe^Jane",
		patientID:           "P-001",
		tag.Tag(0x00100030): "19700101",
		tag.Tag(0x00100040): "F",
		studyUID:            "1.2.3.1",
		tag.Tag(0x00080020): "20260102",
		tag.Tag(0x00080030): "101500",
		tag.Tag(0x00080050): "ACC-9",
		tag.Tag(0x00081030): "CT chest",
		tag.Tag(0x00200010): "STUDY-1",
		sopClassTag:         segClass,
		tag.Tag(0x00080060): "SEG",
		tag.Tag(0x00080070): "go-dicom",
		tag.Tag(0x00081090): "derive test",
		tag.Tag(0x00181020): "1.13",
		tag.Tag(0x00181000): "SN-1",
		tag.Tag(0x00080080): "Test Hospital",
		tag.Tag(0x00080012): "20261207",
		tag.Tag(0x00080013): "080910",
		tag.Tag(0x00080023): "20261207",
		tag.Tag(0x00080033): "080910",
	} {
		if got := ds.TextOrEmpty(tg); got != want {
			t.Errorf("%s: %q, want %q", tg, got, want)
		}
	}
	for _, tg := range []tag.Tag{
		tag.Tag(0x0008103E), // Series Description of the source
		tag.Tag(0x00200013), // Instance Number
		tag.Tag(0x00280301), // Burned In Annotation: not about the new object
		tag.Tag(0x00090010), // a private element
		forUIDTag,           // only when the caller asks
	} {
		if ds.Contains(tg) {
			t.Errorf("%s was carried over", tg)
		}
	}
	for _, tg := range []tag.Tag{seriesUIDTag, sopUIDTag} {
		got, want := ds.TextOrEmpty(tg), src.TextOrEmpty(tg)
		if got == "" || got == want || !uid.New(got).IsValid() || !strings.HasPrefix(got, "2.25.") {
			t.Errorf("%s: %q (the source's is %q)", tg, got, want)
		}
	}
	if ds.TextOrEmpty(seriesUIDTag) == ds.TextOrEmpty(sopUIDTag) {
		t.Error("the series and the instance share a UID")
	}
	// The source is as it was: nothing was moved out of it or edited in it.
	if len(src.Tags()) != len(before.Tags()) {
		t.Error("the source gained or lost elements")
	}
	for _, tg := range before.Tags() {
		a, _ := src.Get(tg)
		b, _ := before.Get(tg)
		ab, _ := a.Bytes()
		bb, _ := b.Bytes()
		if !bytes.Equal(ab, bb) {
			t.Errorf("the source's %s changed", tg)
		}
	}
}

// TestNewCopiesTheFrameOfReferenceOnRequest: a segmentation or a parametric
// map lies in the source's frame of reference (PS3.3 C.7.4.1); a report does
// not have the module, so it is copied only when asked for.
func TestNewCopiesTheFrameOfReferenceOnRequest(t *testing.T) {
	o := options()
	o.CopyFrameOfReference = true
	ds, err := derive.New([]*dataset.Dataset{ctSlice(t, 1), ctSlice(t, 2)}, o)
	if err != nil {
		t.Fatal(err)
	}
	if got := ds.TextOrEmpty(forUIDTag); got != "1.2.3.3" {
		t.Errorf("Frame of Reference UID %q", got)
	}
	// A source with no frame of reference at all cannot give one.
	bare := ctSlice(t, 1)
	bare.Remove(forUIDTag)
	if _, err := derive.New([]*dataset.Dataset{bare}, o); err == nil {
		t.Error("a Frame of Reference was asked for and none exists to copy")
	}
}

// TestNewRefusesSourcesThatDisagree: two series of different patients, studies
// or frames of reference are not merged (R1's strict side). The error names
// the attribute and both values.
func TestNewRefusesSourcesThatDisagree(t *testing.T) {
	o := options()
	o.CopyFrameOfReference = true
	for name, c := range map[string]struct {
		tag  tag.Tag
		vr   dataelem.VR
		a, b string
	}{
		"Patient ID":             {patientID, dataelem.LO, "P-001", "P-002"},
		"Patient's Name":         {patientName, dataelem.PN, "Doe^Jane", "Roe^Rita"},
		"Study Instance UID":     {studyUID, dataelem.UI, "1.2.3.1", "1.2.3.9"},
		"Frame of Reference UID": {forUIDTag, dataelem.UI, "1.2.3.3", "1.2.3.8"},
		"Patient's Birth Date":   {tag.Tag(0x00100030), dataelem.DA, "19700101", "19700102"},
	} {
		a, b := ctSlice(t, 1), ctSlice(t, 2)
		set(t, a, c.tag, c.vr, c.a)
		set(t, b, c.tag, c.vr, c.b)
		_, err := derive.New([]*dataset.Dataset{a, b}, o)
		var conflict *derive.ConflictError
		if !errors.As(err, &conflict) {
			t.Errorf("%s: error %v, want a ConflictError", name, err)
			continue
		}
		if conflict.Tag != c.tag || len(conflict.Values) != 2 || conflict.Values[0] != c.a || conflict.Values[1] != c.b {
			t.Errorf("%s: %+v", name, conflict)
		}
		if !strings.Contains(err.Error(), c.tag.String()) {
			t.Errorf("%s: the message does not name the tag: %v", name, err)
		}
	}
}

// TestNewTakesAValueOverAnEmptyOne: a source that has the attribute empty (a
// Type 2 attribute with no value) does not conflict with one that has it, and
// the value is the one carried.
func TestNewTakesAValueOverAnEmptyOne(t *testing.T) {
	a, b := ctSlice(t, 1), ctSlice(t, 2)
	set(t, a, tag.Tag(0x00080050), dataelem.SH, "")
	ds, err := derive.New([]*dataset.Dataset{a, b}, options())
	if err != nil {
		t.Fatal(err)
	}
	if got := ds.TextOrEmpty(tag.Tag(0x00080050)); got != "ACC-9" {
		t.Errorf("Accession Number %q", got)
	}
}

// TestNewWritesTheType2AttributesTheSourceLacked: an attribute that is Type 2
// in the new IOD, which the sources do not have, is present and empty (PS3.5
// 7.4.3: Type 2 is always present). The list comes from the module tables of
// PS3.3, not from a list here.
func TestNewWritesTheType2AttributesTheSourceLacked(t *testing.T) {
	src := ctSlice(t, 1)
	for _, tg := range []tag.Tag{patientName, patientID, tag.Tag(0x00100030), tag.Tag(0x00100040),
		tag.Tag(0x00080090), tag.Tag(0x00200010), tag.Tag(0x00080050)} {
		src.Remove(tg)
	}
	ds, err := derive.New([]*dataset.Dataset{src}, options())
	if err != nil {
		t.Fatal(err)
	}
	for _, tg := range []tag.Tag{patientName, patientID, tag.Tag(0x00100030), tag.Tag(0x00100040),
		tag.Tag(0x00080090), tag.Tag(0x00200010), tag.Tag(0x00080050)} {
		elem, ok := ds.Get(tg)
		if !ok {
			t.Errorf("%s is absent; it is Type 2", tg)
			continue
		}
		if b, _ := elem.Bytes(); len(b) != 0 {
			t.Errorf("%s holds %q", tg, b)
		}
	}
}

// TestNewSeries: a new Series Instance UID unless the caller names the series
// to append to, a Series Number and Description when given (PS3.3 C.7.3.1),
// and UIDs under the caller's root when one is given.
func TestNewSeries(t *testing.T) {
	o := options()
	o.Series = derive.SeriesInfo{Number: 901, Description: "Lesion mask"}
	o.UIDRoot = "1.2.826.0.1.3680043.10.511.5"
	ds, err := derive.New([]*dataset.Dataset{ctSlice(t, 1)}, o)
	if err != nil {
		t.Fatal(err)
	}
	for _, tg := range []tag.Tag{seriesUIDTag, sopUIDTag} {
		if got := ds.TextOrEmpty(tg); !strings.HasPrefix(got, o.UIDRoot+".") || !uid.New(got).IsValid() {
			t.Errorf("%s: %q is not under the root", tg, got)
		}
	}
	if got := ds.TextOrEmpty(tag.Tag(0x00200011)); got != "901" {
		t.Errorf("Series Number %q", got)
	}
	if got := ds.TextOrEmpty(tag.Tag(0x0008103E)); got != "Lesion mask" {
		t.Errorf("Series Description %q", got)
	}

	// Appending to a series: its UID is kept, the instance's is new.
	o.Series.SeriesInstanceUID = "1.2.3.77"
	again, err := derive.New([]*dataset.Dataset{ctSlice(t, 1)}, o)
	if err != nil {
		t.Fatal(err)
	}
	if got := again.TextOrEmpty(seriesUIDTag); got != "1.2.3.77" {
		t.Errorf("Series Instance UID %q", got)
	}
	if again.TextOrEmpty(sopUIDTag) == ds.TextOrEmpty(sopUIDTag) {
		t.Error("two instances share a SOP Instance UID")
	}

	o.UIDRoot = "not a root"
	if _, err := derive.New([]*dataset.Dataset{ctSlice(t, 1)}, o); err == nil {
		t.Error("a root that is not a UID was accepted")
	}
}

// TestNewRefusesWhatItCannotMake: no sources, a missing SOP class or modality,
// and equipment that does not say what made the object are errors (PS3.3
// C.7.5.2 makes the manufacturer, model, serial number and software versions
// Type 1, and a derived object that does not say what made it cannot be
// traced).
func TestNewRefusesWhatItCannotMake(t *testing.T) {
	src := []*dataset.Dataset{ctSlice(t, 1)}
	if _, err := derive.New(nil, options()); err == nil {
		t.Error("no source was accepted")
	}
	if _, err := derive.New([]*dataset.Dataset{nil}, options()); err == nil {
		t.Error("a nil source was accepted")
	}
	noClass := options()
	noClass.SOPClassUID = ""
	if _, err := derive.New(src, noClass); err == nil {
		t.Error("no SOP Class UID was accepted")
	}
	noModality := options()
	noModality.Modality = ""
	if _, err := derive.New(src, noModality); err == nil {
		t.Error("no Modality was accepted")
	}
	for name, mutate := range map[string]func(*derive.Equipment){
		"Manufacturer": func(e *derive.Equipment) { e.Manufacturer = "" },
		"Model":        func(e *derive.Equipment) { e.ModelName = "" },
		"Software":     func(e *derive.Equipment) { e.SoftwareVersions = "" },
		"Serial":       func(e *derive.Equipment) { e.DeviceSerialNumber = "" },
	} {
		o := options()
		mutate(&o.Equipment)
		if _, err := derive.New(src, o); err == nil {
			t.Errorf("empty %s was accepted", name)
		}
	}
	noStudy := ctSlice(t, 1)
	noStudy.Remove(studyUID)
	if _, err := derive.New([]*dataset.Dataset{noStudy}, options()); err == nil {
		t.Error("a source with no Study Instance UID was accepted")
	}
	// An institution is Type 3: its absence is fine.
	o := options()
	o.Equipment.InstitutionName = ""
	ds, err := derive.New(src, o)
	if err != nil {
		t.Fatal(err)
	}
	if ds.Contains(tag.Tag(0x00080080)) {
		t.Error("an empty Institution Name was written")
	}
}

// TestNewKeepsTheSourcesText: sources in one character set give a new instance
// in it, the bytes carried as they are; the declaration is copied.
func TestNewKeepsTheSourcesText(t *testing.T) {
	cs, err := charset.NewCharacterSet([]string{"ISO_IR 100"})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := charset.EncodeString("Müller^Jörg", cs.Encodings)
	if err != nil {
		t.Fatal(err)
	}
	src := ctSlice(t, 1)
	set(t, src, charsetTag, dataelem.CS, "ISO_IR 100")
	set(t, src, patientName, dataelem.PN, raw)
	ds, err := derive.New([]*dataset.Dataset{src}, options())
	if err != nil {
		t.Fatal(err)
	}
	if got := ds.TextOrEmpty(charsetTag); got != "ISO_IR 100" {
		t.Errorf("Specific Character Set %q", got)
	}
	elem, _ := ds.Get(patientName)
	if b, _ := elem.Bytes(); !bytes.Equal(b, raw) {
		t.Errorf("the name's bytes changed: % x", b)
	}
}

// TestNewPromotesDifferingCharacterSetsToUTF8: two sources of one patient, one
// in ISO 2022 IR 87 (Japanese) and one in UTF-8, give a new instance in
// ISO_IR 192 whose Patient's Name reads back, through the writer and the
// reader, as the same text (PS3.5 6.1.2.5.3). Neither source's bytes are
// valid in the other's character set, so copying them would corrupt one.
func TestNewPromotesDifferingCharacterSetsToUTF8(t *testing.T) {
	const name = "山田^太郎"
	cs, err := charset.NewCharacterSet([]string{"", "ISO 2022 IR 87"})
	if err != nil {
		t.Fatal(err)
	}
	japanese, err := charset.EncodeString(name, cs.Encodings)
	if err != nil {
		t.Fatal(err)
	}
	a, b := ctSlice(t, 1), ctSlice(t, 2)
	set(t, a, charsetTag, dataelem.CS, `\ISO 2022 IR 87`)
	set(t, a, patientName, dataelem.PN, japanese)
	set(t, b, charsetTag, dataelem.CS, "ISO_IR 192")
	set(t, b, patientName, dataelem.PN, []byte(name))

	ds, err := derive.New([]*dataset.Dataset{a, b}, options())
	if err != nil {
		t.Fatal(err)
	}
	if got := ds.TextOrEmpty(charsetTag); got != "ISO_IR 192" {
		t.Fatalf("Specific Character Set %q, want ISO_IR 192", got)
	}

	var out bytes.Buffer
	if err := filewriter.Write(context.Background(), &out, nil, ds, filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(out.Bytes())))
	if err != nil {
		t.Fatal(err)
	}
	pn, err := df.GetDataset().GetPersonName(patientName)
	if err != nil {
		t.Fatal(err)
	}
	// The value is padded to an even length with a space (PS3.5 6.2).
	if got := strings.TrimRight(pn.Alphabetic, " "); got != name {
		t.Errorf("Patient's Name reads back as %q, want %q", got, name)
	}
}

// TestNewPromotesWhenTheCallersTextDoesNotFit: a Series Description with
// characters the sources' set cannot hold moves the new instance to UTF-8
// rather than writing text the declaration cannot carry.
func TestNewPromotesWhenTheCallersTextDoesNotFit(t *testing.T) {
	o := options()
	o.Series.Description = "分割"
	ds, err := derive.New([]*dataset.Dataset{ctSlice(t, 1)}, o)
	if err != nil {
		t.Fatal(err)
	}
	if got := ds.TextOrEmpty(charsetTag); got != "ISO_IR 192" {
		t.Errorf("Specific Character Set %q", got)
	}
}

// TestNewUsesTheClock: Instance Creation and Content date and time are the
// caller's clock's, and the real time when none is given.
func TestNewUsesTheClock(t *testing.T) {
	o := options()
	o.Now = nil
	before := time.Now().Add(-time.Minute)
	ds, err := derive.New([]*dataset.Dataset{ctSlice(t, 1)}, o)
	if err != nil {
		t.Fatal(err)
	}
	got, err := time.ParseInLocation("20060102150405", ds.TextOrEmpty(tag.Tag(0x00080012))+ds.TextOrEmpty(tag.Tag(0x00080013)), time.Local)
	if err != nil || got.Before(before) || got.After(time.Now().Add(time.Minute)) {
		t.Errorf("Instance Creation %v (%v)", got, err)
	}
}
