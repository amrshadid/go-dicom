# FileSet

DICOM file-set management: directory scanning, the Patient/Study/Series hierarchy, search, statistics, and DICOMDIR reading and generation.

A DICOMDIR stores its records in one flat sequence and describes a tree. The links are byte offsets into the file, not sequence order, so `ReadDICOMDIR` builds the tree from the offsets and falls back to order only for a file that has none. `WriteDICOMDIR` computes those offsets by writing the file twice — once to learn the layout, once with the real values — and re-reads its own output before returning it, because a file with wrong offsets is worse than no file: a reader accepts it and follows it into a tree that is not there.

Each instance gets the record type of its SOP Class (IMAGE, SR DOCUMENT, RT PLAN, RT DOSE and so on, per PS3.3 F.5, current and retired classes alike; the table is generated from PS3.3 and PS3.4 by `scripts/gen/directory-records.py`) with that type's keys; HANGING PROTOCOL, PALETTE, the IMPLANT types and INVENTORY sit in the root directory entity (Table F.4-1), and an instance of a private class is a PRIVATE record whose Private Record UID is its class, and each record carries its instance's Specific Character Set. File paths must be valid File IDs (PS3.10 8.5: at most 8 components of at most 8 characters from A–Z, 0–9 and `_`). `DICOMDIROptions.AllowNonConformantFileIDs` indexes other names, for a local directory rather than media. `ValidFileID(components)` is that check, for a caller that wants to name every offending file and not only the first. `go-dicom dicomdir` is the command over all of this: it refuses such names, and `--copy-to` copies the files under names that pass.

A member of a file-set is a file in the DICOM File Format: preamble, `DICM` and File Meta Information (PS3.10 7.1, 8.1). A bare data set is not one, even with the UIDs of an instance; dcmtk's `dcmmkdir` refuses it and pydicom's `FileSet` cannot load it. `AddFile` returns an error wrapping `ErrNoFileMeta` for one. A directory scan leaves such a file out and keeps going, and so does a file that is not DICOM (`ErrNotDICOM`): `Scan` returns them as `SkippedFile`s with the reason, and `ScanDirectory` is the same scan returning only the count.

## Quick Start

```go
import "github.com/amrshadid/go-dicom/fileset"

fs, _ := fileset.NewFileSet("/data/dicom/studies")
count, _ := fs.ScanDirectory(true) // recursive scan

// Search
ctFiles := fs.FindByModality("CT")
patientFiles := fs.FindByPatient("P12345")
studyFiles := fs.FindByStudyInstanceUID("1.2.3.4.5")

// Sort and list
fs.SortByModifiedTime()
records := fs.ListFiles()

// Statistics and DICOMDIR
stats := fs.GetStatistics()
dicomdir, _ := fs.GenerateDICOMDIR()
```

## API Reference

```go
func NewFileSet(rootDir string) (*FileSet, error)
func (fs *FileSet) ScanDirectory(recursive bool) (int, error)
func (fs *FileSet) Scan(recursive bool) (added int, skipped []SkippedFile, err error)
func (fs *FileSet) AddFile(filePath string) error // errors.Is(err, ErrNoFileMeta) for a bare data set
func (fs *FileSet) RemoveFile(filePath string) error
func (fs *FileSet) ListFiles() []*FileRecord
func (fs *FileSet) FindByModality(modality string) []*FileRecord
func (fs *FileSet) FindByPatient(patientID string) []*FileRecord
func (fs *FileSet) FindByStudyInstanceUID(studyUID string) []*FileRecord
func (fs *FileSet) FindBySeriesInstanceUID(seriesUID string) []*FileRecord
func (fs *FileSet) SortByPatientName() / SortByModifiedTime() / SortByFileSize()
func (fs *FileSet) GetStatistics() FileSetStatistics
func (fs *FileSet) Validate() error
func (fs *FileSet) GenerateDICOMDIR() (*dataset.Dataset, error)

type FileRecord struct {
    FilePath string; Dataset *dataset.Dataset
    ModifiedTime time.Time; FileSize int64
}

type FileSetStatistics struct {
    TotalFiles, TotalSize int64
    Modalities map[string]int64
    PatientCount, StudyCount, SeriesCount int64
}
```

## References

- [DICOM PS3.11](https://dicom.nema.org/medical/dicom/current/output/html/part11.html) - Media Storage and File-Set Organization
