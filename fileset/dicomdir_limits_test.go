package fileset_test

import (
	"bytes"
	"errors"
	"testing"

	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/fileset"
)

// builtDICOMDIR writes a DICOMDIR of n instances in one series and parses it.
func builtDICOMDIR(t *testing.T, opts fileset.DICOMDIROptions, ids ...[]string) *filereader.DICOMFile {
	t.Helper()
	b := fileset.NewBuilder(opts)
	for i, id := range ids {
		if err := b.Add(id, syntheticHeader(1, 1, 1, i+1)); err != nil {
			t.Fatalf("Add(%q): %v", id, err)
		}
	}
	data, err := b.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(data)))
	if err != nil {
		t.Fatal(err)
	}
	return df
}

// TestReadDICOMDIRMaxRecords covers the bound on records: a file over it is
// refused with a typed error, and one at it reads.
func TestReadDICOMDIRMaxRecords(t *testing.T) {
	// One patient, study and series and four images: seven records.
	df := builtDICOMDIR(t, fileset.DICOMDIROptions{},
		[]string{"I1"}, []string{"I2"}, []string{"I3"}, []string{"I4"})

	if _, err := fileset.ReadDICOMDIRWithOptions(df, fileset.ReadOptions{MaxRecords: 6}); !errors.Is(err, fileset.ErrTooManyRecords) {
		t.Errorf("seven records with a limit of six: %v, want ErrTooManyRecords", err)
	}
	dd, err := fileset.ReadDICOMDIRWithOptions(df, fileset.ReadOptions{MaxRecords: 7})
	if err != nil {
		t.Fatalf("seven records with a limit of seven: %v", err)
	}
	if len(dd.Records) != 7 {
		t.Errorf("%d records, want 7", len(dd.Records))
	}
	if _, err := fileset.ReadDICOMDIR(df); err != nil {
		t.Errorf("ReadDICOMDIR, which has no limit: %v", err)
	}
}

// TestRecordHasValidFileID covers the check a caller makes before opening a
// record's Path under the file-set root.
func TestRecordHasValidFileID(t *testing.T) {
	df := builtDICOMDIR(t, fileset.DICOMDIROptions{AllowNonConformantFileIDs: true},
		[]string{"DICOM", "I1"}, []string{"dicom", "ct.dcm"})
	dd, err := fileset.ReadDICOMDIR(df)
	if err != nil {
		t.Fatal(err)
	}
	valid := map[string]bool{}
	for _, r := range dd.RecordsOfType(fileset.RecordImage) {
		valid[r.Path("/")] = r.HasValidFileID()
	}
	if !valid["DICOM/I1"] || valid["dicom/ct.dcm"] {
		t.Errorf("HasValidFileID by path: %v", valid)
	}
	if dd.Roots[0].HasValidFileID() {
		t.Error("a PATIENT record references no file and reported a valid File ID")
	}

	for _, id := range [][]string{
		{"..", "ETC"}, {"DICOM", "..", "X"}, {"."}, {"A/B"}, {"A\\B"}, {"/ETC"},
		{"ABCDEFGHI"}, {"A", "B", "C", "D", "E", "F", "G", "H", "I"}, {""}, nil,
	} {
		if (&fileset.Record{ReferencedFileID: id}).HasValidFileID() {
			t.Errorf("%q reported as a valid File ID", id)
		}
	}
	if !(&fileset.Record{ReferencedFileID: []string{"A", "B", "C", "D", "E", "F", "G", "H"}}).HasValidFileID() {
		t.Error("eight components reported invalid")
	}

	// Allowing non-conformant File IDs still never lets one climb out.
	b := fileset.NewBuilder(fileset.DICOMDIROptions{AllowNonConformantFileIDs: true})
	for _, id := range [][]string{{"..", "X"}, {"."}, {"a/b"}, {"a\\b"}, {""}} {
		if err := b.Add(id, syntheticHeader(1, 1, 1, 1)); !errors.Is(err, fileset.ErrInvalidFileID) {
			t.Errorf("Add(%q) with non-conformant IDs allowed: %v", id, err)
		}
	}
}
