package sr_test

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/sr"
	"github.com/amrshadid/go-dicom/tag"
)

const (
	kosRoot = "1.2.826.0.1.3680043.10.511.77"
	ctClass = "1.2.840.10008.5.1.4.1.1.2"
)

func parseDICOM(t testing.TB, data []byte) *dataset.Dataset {
	t.Helper()
	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(data)))
	if err != nil {
		t.Fatalf("ReadDICOMFile: %v", err)
	}
	return df.GetDataset()
}

func readFixture(t *testing.T, name string) *dataset.Dataset {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return parseDICOM(t, data)
}

// TestReadKeyObjectSelectionFromPydicom reads a document another producer
// wrote: pydicom, by testdata/make_kos.py.
func TestReadKeyObjectSelectionFromPydicom(t *testing.T) {
	kos, err := sr.ReadKeyObjectSelection(readFixture(t, "kos_pydicom.dcm"))
	if err != nil {
		t.Fatalf("ReadKeyObjectSelection: %v", err)
	}

	if kos.Title == nil || kos.Title.Value != sr.KOSTitleRejectedForQualityReasons ||
		kos.Title.SchemeDesignator != "DCM" || kos.Title.Meaning != "Rejected for Quality Reasons" {
		t.Errorf("Title = %v", kos.Title)
	}
	if !sr.IsRejection(kos.Title) || sr.IsRejectionWithdrawal(kos.Title) {
		t.Error("a rejection for quality reasons is not reported as a rejection")
	}
	if want := []sr.Code{{Value: "111210", SchemeDesignator: "DCM", Meaning: "Motion blur"}}; !reflect.DeepEqual(kos.TitleModifiers, want) {
		t.Errorf("TitleModifiers = %+v", kos.TitleModifiers)
	}
	if kos.Description != "Patient moved during the acquisition" {
		t.Errorf("Description = %q", kos.Description)
	}

	wantRefs := []sr.KeyObjectReference{
		{ValueType: "IMAGE", SOPClassUID: ctClass, SOPInstanceUID: kosRoot + ".10.1"},
		{ValueType: "IMAGE", SOPClassUID: ctClass, SOPInstanceUID: kosRoot + ".10.2", FrameNumbers: []int{2, 5}},
		{ValueType: "IMAGE", SOPClassUID: "1.2.840.10008.5.1.4.1.1.66.4", SOPInstanceUID: kosRoot + ".20.1", SegmentNumbers: []int{1, 3}},
		{ValueType: "COMPOSITE", SOPClassUID: "1.2.840.10008.5.1.4.1.1.11.1", SOPInstanceUID: kosRoot + ".30.1"},
	}
	if !reflect.DeepEqual(kos.References, wantRefs) {
		t.Errorf("References =\n%+v\nwant\n%+v", kos.References, wantRefs)
	}

	if len(kos.Evidence) != 4 {
		t.Fatalf("Evidence has %d instances, want 4: %+v", len(kos.Evidence), kos.Evidence)
	}
	first := kos.Evidence[0]
	if first.StudyInstanceUID != kosRoot+".100" || first.SeriesInstanceUID != kosRoot+".110" ||
		first.SOPInstanceUID != kosRoot+".10.1" || first.SOPClassUID != ctClass ||
		!reflect.DeepEqual(first.RetrieveAETitles, []string{"ARCHIVE", "BACKUP"}) ||
		first.RetrieveLocationUID != kosRoot+".999" {
		t.Errorf("Evidence[0] = %+v", first)
	}
	if e := kos.Evidence[2]; e.SeriesInstanceUID != kosRoot+".120" || e.RetrieveAETitles != nil {
		t.Errorf("Evidence[2] = %+v", e)
	}
	if e := kos.Evidence[3]; e.StudyInstanceUID != kosRoot+".200" || !reflect.DeepEqual(e.RetrieveAETitles, []string{"ARCHIVE"}) {
		t.Errorf("Evidence[3] = %+v", e)
	}

	// Every content reference is in the evidence, as TID 2010 requires.
	inEvidence := map[string]bool{}
	for _, e := range kos.Evidence {
		inEvidence[e.SOPInstanceUID] = true
	}
	for _, r := range kos.References {
		if !inEvidence[r.SOPInstanceUID] {
			t.Errorf("%s is referenced but not in the evidence", r.SOPInstanceUID)
		}
	}

	if len(kos.IdenticalDocuments) != 1 || kos.IdenticalDocuments[0].SOPInstanceUID != kosRoot+".5" ||
		kos.IdenticalDocuments[0].SOPClassUID != sr.KeyObjectSelectionSOPClassUID {
		t.Errorf("IdenticalDocuments = %+v", kos.IdenticalDocuments)
	}
}

// codeItem builds a code sequence item.
func codeItem(value, scheme, meaning string) *dataset.Dataset {
	d := dataset.NewDataset()
	_ = d.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0100), dataelem.SH, value))
	_ = d.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0102), dataelem.SH, scheme))
	_ = d.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0104), dataelem.LO, meaning))
	return d
}

func seqOf(items ...*dataset.Dataset) *sequence.Sequence {
	s := sequence.New()
	for _, it := range items {
		_ = s.Append(it)
	}
	return s
}

func addSeq(ds *dataset.Dataset, t tag.Tag, items ...*dataset.Dataset) {
	_ = ds.Add(dataelem.NewDataElement(t, dataelem.SQ, seqOf(items...)))
}

func addStr(ds *dataset.Dataset, t tag.Tag, vr dataelem.VR, v string) {
	_ = ds.Add(dataelem.NewDataElement(t, vr, v))
}

func sopRef(class, instance string) *dataset.Dataset {
	r := dataset.NewDataset()
	addStr(r, tag.New(0x0008, 0x1150), dataelem.UI, class)
	addStr(r, tag.New(0x0008, 0x1155), dataelem.UI, instance)
	return r
}

// buildManifest builds a KOS in Go: title, n IMAGE items and the evidence
// for them, all in one series.
func buildManifest(title *dataset.Dataset, n int) *dataset.Dataset {
	ds := dataset.NewDataset()
	addStr(ds, tag.New(0x0008, 0x0016), dataelem.UI, sr.KeyObjectSelectionSOPClassUID)
	addStr(ds, tag.New(0x0008, 0x0018), dataelem.UI, kosRoot+".1")
	addStr(ds, tag.New(0x0020, 0x000D), dataelem.UI, kosRoot+".2")
	addStr(ds, tag.New(0x0020, 0x000E), dataelem.UI, kosRoot+".3")
	addStr(ds, tag.New(0x0008, 0x0060), dataelem.CS, "KO")
	addStr(ds, tag.New(0x0040, 0xA040), dataelem.CS, "CONTAINER")
	addStr(ds, tag.New(0x0040, 0xA050), dataelem.CS, "SEPARATE")
	addSeq(ds, tag.New(0x0040, 0xA043), title)

	var content, instances []*dataset.Dataset
	for i := 1; i <= n; i++ {
		uid := fmt.Sprintf("%s.10.%d", kosRoot, i)
		item := dataset.NewDataset()
		addStr(item, tag.New(0x0040, 0xA010), dataelem.CS, "CONTAINS")
		addStr(item, tag.New(0x0040, 0xA040), dataelem.CS, "IMAGE")
		addSeq(item, tag.New(0x0008, 0x1199), sopRef(ctClass, uid))
		content = append(content, item)
		instances = append(instances, sopRef(ctClass, uid))
	}
	addSeq(ds, tag.New(0x0040, 0xA730), content...)

	series := dataset.NewDataset()
	addStr(series, tag.New(0x0020, 0x000E), dataelem.UI, kosRoot+".110")
	addSeq(series, tag.New(0x0008, 0x1199), instances...)
	study := dataset.NewDataset()
	addStr(study, tag.New(0x0020, 0x000D), dataelem.UI, kosRoot+".100")
	addSeq(study, tag.New(0x0008, 0x1115), series)
	addSeq(ds, tag.New(0x0040, 0xA375), study)
	return ds
}

// encode writes a data set as a Part 10 file.
func encode(t testing.TB, ds *dataset.Dataset) []byte {
	t.Helper()
	out := &memFile{}
	w := filewriter.NewDICOMFileWriter(filebase.NewFileWriter(out))
	w.SetFileMetaInfo(&filewriter.FileMetaInfo{
		MediaStorageSOPClassUID:    sr.KeyObjectSelectionSOPClassUID,
		MediaStorageSOPInstanceUID: kosRoot + ".1",
		TransferSyntaxUID:          "1.2.840.10008.1.2.1",
	})
	if err := w.AddDataElements(filewriter.ElementsFromDataset(ds)); err != nil {
		t.Fatal(err)
	}
	if err := w.Write(); err != nil {
		t.Fatal(err)
	}
	return out.data
}

// memFile is an in-memory io.WriteSeeker.
type memFile struct {
	data []byte
	pos  int64
}

func (m *memFile) Write(p []byte) (int, error) {
	end := m.pos + int64(len(p))
	if end > int64(len(m.data)) {
		m.data = append(m.data, make([]byte, end-int64(len(m.data)))...)
	}
	copy(m.data[m.pos:], p)
	m.pos = end
	return len(p), nil
}

func (m *memFile) Seek(off int64, whence int) (int64, error) {
	switch whence {
	case 0:
		m.pos = off
	case 1:
		m.pos += off
	case 2:
		m.pos = int64(len(m.data)) + off
	}
	return m.pos, nil
}

// TestReadKeyObjectSelectionLargeManifest covers a manifest the size of one
// in public data, 3,584 references, under the default limit, and a caller's
// lower limit refusing it with a typed error.
func TestReadKeyObjectSelectionLargeManifest(t *testing.T) {
	const n = 3584
	ds := parseDICOM(t, encode(t, buildManifest(codeItem(sr.KOSTitleManifest, "DCM", "Manifest"), n)))

	kos, err := sr.ReadKeyObjectSelection(ds)
	if err != nil {
		t.Fatalf("ReadKeyObjectSelection: %v", err)
	}
	if len(kos.References) != n || len(kos.Evidence) != n {
		t.Errorf("%d references and %d evidence instances, want %d of each", len(kos.References), len(kos.Evidence), n)
	}
	if kos.Title.Value != sr.KOSTitleManifest || sr.IsRejection(kos.Title) {
		t.Errorf("Title = %v", kos.Title)
	}

	if _, err := sr.ReadKeyObjectSelection(ds, sr.KeyObjectSelectionOptions{MaxReferences: n - 1}); !errors.Is(err, sr.ErrTooManyReferences) {
		t.Errorf("a limit of %d over %d references: %v, want ErrTooManyReferences", n-1, n, err)
	}
	if _, err := sr.ReadKeyObjectSelection(ds, sr.KeyObjectSelectionOptions{MaxReferences: n}); err != nil {
		t.Errorf("a limit of %d over %d references: %v", n, n, err)
	}
}

// TestReadKeyObjectSelectionRefusesOtherClasses covers the SOP class check.
func TestReadKeyObjectSelectionRefusesOtherClasses(t *testing.T) {
	ds := buildManifest(codeItem(sr.KOSTitleOfInterest, "DCM", "Of Interest"), 1)
	addStr(ds, tag.New(0x0008, 0x0016), dataelem.UI, "1.2.840.10008.5.1.4.1.1.88.11")
	if _, err := sr.ReadKeyObjectSelection(ds); !errors.Is(err, sr.ErrNotKeyObjectSelection) {
		t.Errorf("a Basic Text SR: %v, want ErrNotKeyObjectSelection", err)
	}
	_ = ds.Remove(tag.New(0x0008, 0x0016))
	if _, err := sr.ReadKeyObjectSelection(ds); !errors.Is(err, sr.ErrNotKeyObjectSelection) {
		t.Errorf("no SOP Class UID: %v, want ErrNotKeyObjectSelection", err)
	}
	if _, err := sr.ReadKeyObjectSelection(nil); !errors.Is(err, sr.ErrMalformedKeyObjectSelection) {
		t.Errorf("nil: %v", err)
	}
}

// TestReadKeyObjectSelectionMalformed covers documents with the wrong shape.
func TestReadKeyObjectSelectionMalformed(t *testing.T) {
	title := func() *dataset.Dataset { return codeItem(sr.KOSTitleOfInterest, "DCM", "Of Interest") }
	cases := map[string]func(ds *dataset.Dataset){
		"no title": func(ds *dataset.Dataset) { _ = ds.Remove(tag.New(0x0040, 0xA043)) },
		"root not a container": func(ds *dataset.Dataset) {
			addStr(ds, tag.New(0x0040, 0xA040), dataelem.CS, "TEXT")
		},
		"content sequence is text": func(ds *dataset.Dataset) {
			addStr(ds, tag.New(0x0040, 0xA730), dataelem.LO, "not items")
		},
		"evidence without study UID": func(ds *dataset.Dataset) {
			addSeq(ds, tag.New(0x0040, 0xA375), dataset.NewDataset())
		},
		"image without its reference": func(ds *dataset.Dataset) {
			item := dataset.NewDataset()
			addStr(item, tag.New(0x0040, 0xA040), dataelem.CS, "IMAGE")
			addSeq(ds, tag.New(0x0040, 0xA730), item)
		},
		"image with two references": func(ds *dataset.Dataset) {
			item := dataset.NewDataset()
			addStr(item, tag.New(0x0040, 0xA040), dataelem.CS, "IMAGE")
			addSeq(item, tag.New(0x0008, 0x1199), sopRef(ctClass, "1.2"), sopRef(ctClass, "1.3"))
			addSeq(ds, tag.New(0x0040, 0xA730), item)
		},
		"frame number not a number": func(ds *dataset.Dataset) {
			ref := sopRef(ctClass, "1.2")
			addStr(ref, tag.New(0x0008, 0x1160), dataelem.IS, "1\\x")
			item := dataset.NewDataset()
			addStr(item, tag.New(0x0040, 0xA040), dataelem.CS, "IMAGE")
			addSeq(item, tag.New(0x0008, 0x1199), ref)
			addSeq(ds, tag.New(0x0040, 0xA730), item)
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			ds := buildManifest(title(), 2)
			mutate(ds)
			_, err := sr.ReadKeyObjectSelection(ds)
			if !errors.Is(err, sr.ErrMalformedKeyObjectSelection) {
				t.Errorf("%v, want ErrMalformedKeyObjectSelection", err)
			}
		})
	}
}

// TestReadKeyObjectSelectionSurvivesMutation damages a real document at
// random — elements removed, values replaced with the wrong kind, sequences
// swapped for text — and requires either a result or a typed error, never a
// panic. A recovered panic shows as "recovered", which fails the test: the
// recover is a backstop, not the way a malformed value is handled.
func TestReadKeyObjectSelectionSurvivesMutation(t *testing.T) {
	data, err := os.ReadFile("testdata/kos_pydicom.dcm")
	if err != nil {
		t.Fatal(err)
	}
	rng := rand.New(rand.NewSource(7010))
	junk := []any{"", "x", "1\\2\\x", []byte{1}, []byte{0xFF, 0xFF, 0xFF}, uint16(3), []int{1, -2}, nil,
		seqOf(), seqOf(dataset.NewDataset()), 3.5}

	for round := 0; round < 3000; round++ {
		ds := parseDICOM(t, data)
		var all []*dataset.Dataset
		var collect func(d *dataset.Dataset, depth int)
		collect = func(d *dataset.Dataset, depth int) {
			all = append(all, d)
			for _, e := range d.GetAll() {
				if s, ok := e.GetValue().(*sequence.Sequence); ok && depth < 6 {
					for _, it := range s.Items() {
						if inner, ok := it.(*dataset.Dataset); ok {
							collect(inner, depth+1)
						}
					}
				}
			}
		}
		collect(ds, 0)
		for m := 0; m < 1+rng.Intn(4); m++ {
			target := all[rng.Intn(len(all))]
			elems := target.GetAll()
			if len(elems) == 0 {
				continue
			}
			e := elems[rng.Intn(len(elems))]
			et, _ := e.Tag()
			switch rng.Intn(3) {
			case 0:
				_ = target.Remove(et)
			case 1:
				e.SetValue(junk[rng.Intn(len(junk))])
			case 2:
				vrs := []dataelem.VR{dataelem.SQ, dataelem.US, dataelem.UL, dataelem.IS, dataelem.UI, dataelem.FD}
				_ = target.Add(dataelem.NewDataElement(et, vrs[rng.Intn(len(vrs))], junk[rng.Intn(len(junk))]))
			}
		}
		kos, err := sr.ReadKeyObjectSelection(ds, sr.KeyObjectSelectionOptions{MaxReferences: 3})
		if err == nil {
			if kos == nil || kos.Title == nil {
				t.Fatalf("round %d: no error and no title", round)
			}
			continue
		}
		if !errors.Is(err, sr.ErrMalformedKeyObjectSelection) && !errors.Is(err, sr.ErrNotKeyObjectSelection) &&
			!errors.Is(err, sr.ErrTooManyReferences) {
			t.Fatalf("round %d: untyped error %v", round, err)
		}
		if strings.Contains(err.Error(), "recovered") {
			t.Fatalf("round %d: a panic was recovered: %v", round, err)
		}
	}
}

// FuzzReadKeyObjectSelection parses arbitrary bytes and reads them as a KOS.
func FuzzReadKeyObjectSelection(f *testing.F) {
	if data, err := os.ReadFile("testdata/kos_pydicom.dcm"); err == nil {
		f.Add(data)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		df, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(data)))
		if err != nil || df == nil {
			return
		}
		ds := df.GetDataset()
		if ds == nil {
			return
		}
		_, err = sr.ReadKeyObjectSelection(ds, sr.KeyObjectSelectionOptions{MaxReferences: 64})
		if err != nil && strings.Contains(err.Error(), "recovered") {
			t.Fatalf("a panic was recovered: %v", err)
		}
	})
}

// TestRejectionCodes holds the CID 7010 rejection titles to PS3.16, and
// Rejection Withdrawn apart from them.
func TestRejectionCodes(t *testing.T) {
	for _, v := range []string{"113001", "113037", "113038", "113039"} {
		if !sr.IsRejection(&sr.Code{Value: v, SchemeDesignator: "DCM"}) {
			t.Errorf("%s is a rejection title", v)
		}
		if sr.IsRejection(&sr.Code{Value: v, SchemeDesignator: "SCT"}) {
			t.Errorf("%s in another scheme is not the DCM code", v)
		}
	}
	for _, v := range []string{"131360", "113000", "113010", "113030", ""} {
		if sr.IsRejection(&sr.Code{Value: v, SchemeDesignator: "DCM"}) {
			t.Errorf("%q is not a rejection title", v)
		}
	}
	if sr.IsRejection(nil) || sr.IsRejectionWithdrawal(nil) {
		t.Error("nil is neither")
	}
	if !sr.IsRejectionWithdrawal(&sr.Code{Value: sr.KOSTitleRejectionWithdrawn, SchemeDesignator: "DCM"}) {
		t.Error("131360 is Rejection Withdrawn")
	}
}
