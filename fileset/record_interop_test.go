package fileset_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/fileset"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
)

// makeNonImages writes, beside copies of pydicom's SR, waveform and RT dose,
// the instances its corpus lacks, made by pydicom from CT_small.dcm's
// patient and study: a presentation state, an encapsulated PDF and an
// instance of a private class. A Color Palette from pydicom's palettes goes
// in too, a record of the root directory entity.
const makeNonImages = `
import os, shutil, sys
from pydicom import dcmread
from pydicom.dataset import Dataset, FileMetaDataset
from pydicom.uid import ExplicitVRLittleEndian, generate_uid
import pydicom.data

corpus, out = sys.argv[1], sys.argv[2]
for name, fid in [("test-SR.dcm", "SR"), ("waveform_ecg.dcm", "ECG"), ("rtdose.dcm", "RTDOSE"),
                  ("CT_small.dcm", "CT")]:
    shutil.copy(os.path.join(corpus, name), os.path.join(out, fid))
palettes = os.path.join(os.path.dirname(pydicom.data.__file__), "palettes")
shutil.copy(os.path.join(palettes, "hotiron.dcm"), os.path.join(out, "PALETTE"))

ct = dcmread(os.path.join(corpus, "CT_small.dcm"), stop_before_pixels=True)

def made(sop_class, modality, fid, fill):
    ds = Dataset()
    for kw in ("PatientName", "PatientID", "StudyInstanceUID", "StudyDate", "StudyTime", "StudyID",
               "AccessionNumber"):
        setattr(ds, kw, getattr(ct, kw, ""))
    ds.SOPClassUID = sop_class
    ds.SOPInstanceUID = generate_uid()
    ds.SeriesInstanceUID = generate_uid()
    ds.Modality = modality
    ds.SeriesNumber = 90
    ds.InstanceNumber = 1
    ds.ContentDate = "20261211"
    ds.ContentTime = "120000"
    fill(ds)
    ds.file_meta = FileMetaDataset()
    ds.file_meta.MediaStorageSOPClassUID = ds.SOPClassUID
    ds.file_meta.MediaStorageSOPInstanceUID = ds.SOPInstanceUID
    ds.file_meta.TransferSyntaxUID = ExplicitVRLittleEndian
    ds.save_as(os.path.join(out, fid), enforce_file_format=True)

def ps(ds):
    ds.PresentationCreationDate = "20261211"
    ds.PresentationCreationTime = "120000"
    ds.ContentLabel = "GSPS"
    ds.ContentDescription = "A grayscale presentation"
    ds.ContentCreatorName = "Doe^Reader"
    ref = Dataset()
    ref.SeriesInstanceUID = ct.SeriesInstanceUID
    img = Dataset()
    img.ReferencedSOPClassUID = ct.SOPClassUID
    img.ReferencedSOPInstanceUID = ct.SOPInstanceUID
    ref.ReferencedImageSequence = [img]
    ds.ReferencedSeriesSequence = [ref]

def pdf(ds):
    ds.DocumentTitle = "Report"
    ds.MIMETypeOfEncapsulatedDocument = "application/pdf"
    ds.ConceptNameCodeSequence = []
    ds.EncapsulatedDocument = b"%PDF-1.4\n%%EOF\n"

def private(ds):
    pass

made("1.2.840.10008.5.1.4.1.1.11.1", "PR", "PS", ps)
made("1.2.840.10008.5.1.4.1.1.104.1", "DOC", "PDF", pdf)
made("1.2.826.0.1.3680043.10.511.77.1", "OT", "PRIVATE", private)
`

// readWithPydicom prints each record pydicom's FileSet finds, its type and
// whether the instance it references loads.
const readWithPydicom = `
import sys
from pydicom.fileset import FileSet
fs = FileSet(sys.argv[1])
for instance in fs:
    ds = instance.load()
    print(instance.node.record_type, ds.SOPClassUID)
`

// TestOutsideToolsReadTheRecordTypes is the archive's acceptance check of
// record types by SOP class (PS3.3 F.5): a file-set of pydicom's SR,
// waveform and RT dose, with a presentation state, an encapsulated PDF and
// a private class made from its CT, and a palette. DCMTK's dcmdump shows
// each record type, dcmmkdir +A appends to the DICOMDIR without error, and
// pydicom's FileSet reads every record and loads what it references.
func TestOutsideToolsReadTheRecordTypes(t *testing.T) {
	corpus := outsidetools.PydicomData(t)
	python := outsidetools.PythonWith(t, "pydicom")
	dcmdump := outsidetools.Dcmtk(t, "dcmdump")
	dcmmkdir := outsidetools.Dcmtk(t, "dcmmkdir")

	dir := t.TempDir()
	scripts := t.TempDir()
	run := func(name string, args ...string) string {
		t.Helper()
		cmd := exec.Command(name, args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %s: %v\n%s", filepath.Base(name), strings.Join(args, " "), err, out)
		}
		return string(out)
	}
	script := func(name, source string) string {
		path := filepath.Join(scripts, name)
		if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	run(python, "-I", script("make.py", makeNonImages), corpus, dir)

	set, err := fileset.NewFileSet(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, skipped, err := set.Scan(false); err != nil || len(skipped) != 0 {
		t.Fatalf("Scan: %v, skipped %v", err, skipped)
	}
	data, err := set.WriteDICOMDIR(fileset.DICOMDIROptions{FileSetID: "TYPES"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "DICOMDIR"), data, 0o600); err != nil {
		t.Fatal(err)
	}

	dump := run(dcmdump, "DICOMDIR")
	for _, want := range []string{"[SR DOCUMENT]", "[WAVEFORM]", "[RT DOSE]", "[PRESENTATION]",
		"[ENCAP DOC]", "[PRIVATE]", "[PALETTE]", "[IMAGE]", "[1.2.826.0.1.3680043.10.511.77.1]"} {
		if !strings.Contains(dump, want) {
			t.Errorf("dcmdump does not show %s", want)
		}
	}
	if t.Failed() {
		t.Logf("dcmdump:\n%s", dump)
	}

	// dcmmkdir +A appends a file to the DICOMDIR it reads.
	ct, err := os.ReadFile(filepath.Join(dir, "CT"))
	if err != nil {
		t.Fatal(err)
	}
	ct2 := strings.ReplaceAll(string(ct), "1.3.6.1.4.1.5962.1.1.1.1.1.20040119072730.12322",
		"1.3.6.1.4.1.5962.1.1.1.1.1.20040119072730.99999")
	if ct2 == string(ct) {
		t.Fatal("CT_small.dcm's SOP Instance UID is not where the test expects it")
	}
	if err := os.WriteFile(filepath.Join(dir, "CT2"), []byte(ct2), 0o600); err != nil {
		t.Fatal(err)
	}
	// It warns that the PATIENT, STUDY and SERIES records say ISO_IR 192
	// where the new file says ISO_IR 100: the records hold their keys as
	// UTF-8 (#215), the same values in another character set. An error is
	// what would stop it.
	if out := run(dcmmkdir, "+A", "CT2"); strings.Contains(out, "E:") || strings.Contains(out, "F:") {
		t.Errorf("dcmmkdir +A fails:\n%s", out)
	}

	read := run(python, "-I", script("read.py", readWithPydicom), filepath.Join(dir, "DICOMDIR"))
	for _, want := range []string{"SR DOCUMENT 1.2.840.10008.5.1.4.1.1.88.33",
		"WAVEFORM 1.2.840.10008.5.1.4.1.1.9.1.1", "RT DOSE 1.2.840.10008.5.1.4.1.1.481.2",
		"PRESENTATION 1.2.840.10008.5.1.4.1.1.11.1", "ENCAP DOC 1.2.840.10008.5.1.4.1.1.104.1",
		"PRIVATE 1.2.826.0.1.3680043.10.511.77.1", "PALETTE 1.2.840.10008.5.1.4.39.1",
		"IMAGE 1.2.840.10008.5.1.4.1.1.2"} {
		if !strings.Contains(read, want) {
			t.Errorf("pydicom's FileSet does not read %q", want)
		}
	}
	if strings.Count(read, "IMAGE 1.2.840.10008.5.1.4.1.1.2") != 2 {
		t.Errorf("pydicom does not see the CT dcmmkdir appended")
	}
	if t.Failed() {
		t.Logf("pydicom:\n%s", read)
	}
}
