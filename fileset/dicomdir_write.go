package fileset

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// Writing a DICOMDIR is harder than writing any other DICOM file, for one
// reason: the records point at each other with byte offsets into the finished
// file. Nothing can be filled in until the layout is known, and the layout
// depends on what is filled in.
//
// It resolves because the offsets are UL — four bytes, whatever the value. So
// the file is written once with the offsets zeroed, read back to learn where
// each record item landed, and written again with the real values. The second
// pass cannot move anything, because nothing changed size.
//
// This is why GenerateDICOMDIR previously returned an empty data set: producing
// something that looks like a DICOMDIR is easy, and producing one whose offsets
// are right is the whole job. A file with wrong offsets is worse than no file —
// it is accepted by a reader and describes a tree that is not there.

// Attributes each record type must carry, PS3.3 F.5.1 to F.5.4. A record
// missing one of these is not a valid directory record, and a reader is
// entitled to refuse the file — pydicom does.
var requiredRecordKeys = map[string][]tag.Tag{
	RecordPatient: {
		tag.New(0x0010, 0x0010), // Patient's Name
		tag.New(0x0010, 0x0020), // Patient ID
	},
	RecordStudy: {
		tag.New(0x0008, 0x0020), // Study Date
		tag.New(0x0008, 0x0030), // Study Time
		tag.New(0x0020, 0x000D), // Study Instance UID
		tag.New(0x0020, 0x0010), // Study ID
		tag.New(0x0008, 0x0050), // Accession Number
	},
	RecordSeries: {
		tag.New(0x0008, 0x0060), // Modality
		tag.New(0x0020, 0x000E), // Series Instance UID
		tag.New(0x0020, 0x0011), // Series Number
	},
	RecordImage: {
		tag.New(0x0020, 0x0013), // Instance Number
	},
}

// DICOMDIROptions controls generation.
type DICOMDIROptions struct {
	// FileSetID is the label on the media, at most 16 characters.
	FileSetID string

	// SOPInstanceUID identifies the DICOMDIR itself. Generated when empty.
	SOPInstanceUID string

	// AllowNonConformantFileIDs indexes files whose paths are not valid File
	// IDs. PS3.10 8.5 allows at most 8 components of at most 8 characters
	// from A-Z, 0-9 and underscore, so a name like ct.dcm is refused unless
	// this is set. Such a DICOMDIR indexes a local directory but is not valid
	// on media.
	AllowNonConformantFileIDs bool
}

// GenerateDICOMDIR builds the file-set's index as a data set.
//
// The records come from the scanned files, grouped into the Patient, Study,
// Series and Instance hierarchy of PS3.3 F.5. Files that cannot be placed —
// no Study Instance UID, no Series Instance UID — are reported rather than
// dropped, since a file-set index that silently omits files is one nobody can
// trust to be complete.
func (fs *FileSet) GenerateDICOMDIR() (*dataset.Dataset, error) {
	return fs.GenerateDICOMDIRWithOptions(DICOMDIROptions{})
}

// GenerateDICOMDIRWithOptions builds the index with a File-set ID.
func (fs *FileSet) GenerateDICOMDIRWithOptions(opts DICOMDIROptions) (*dataset.Dataset, error) {
	data, err := fs.WriteDICOMDIR(opts)
	if err != nil {
		return nil, err
	}
	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(data)))
	if err != nil {
		return nil, fmt.Errorf("fileset: the generated DICOMDIR does not read back: %w", err)
	}
	built := df.GetDataset()

	fs.mu.Lock()
	fs.DicomDirFile = built
	fs.mu.Unlock()
	return built, nil
}

// WriteDICOMDIR builds the file-set's index as a complete DICOM file.
//
// The bytes are what belongs at DICOMDIR in the file-set's root directory.
func (fs *FileSet) WriteDICOMDIR(opts DICOMDIROptions) ([]byte, error) {
	fs.mu.RLock()
	entries := make([]treeEntry, len(fs.FileRecords))
	for i, file := range fs.FileRecords {
		entries[i].path = file.FilePath
		if file.Dataset != nil {
			entries[i].keys = datasetKeys{file.Dataset}
		}
	}
	root := fs.RootDir
	fs.mu.RUnlock()

	return writeDICOMDIR(entries, root, opts)
}

// treeEntry is one instance as the record tree sees it: where it is, and
// where its record keys come from. FileSet.WriteDICOMDIR reads the keys from
// the whole data set it holds and Builder from the few it kept, and both go
// through writeDICOMDIR, so the two cannot group, type or fill records
// differently.
type treeEntry struct {
	// path orders the records and names the instance in messages.
	path string

	// keys is nil when there is no data set to read.
	keys recordKeySource

	// fileID is the Referenced File ID when it is already known. When nil it
	// is derived from path, relative to the root directory.
	fileID []string
}

// writeDICOMDIR builds the tree of entries and encodes it as a DICOMDIR.
func writeDICOMDIR(entries []treeEntry, rootDir string, opts DICOMDIROptions) ([]byte, error) {
	tree, err := buildRecordTree(entries, rootDir, opts.AllowNonConformantFileIDs)
	if err != nil {
		return nil, err
	}

	// The instance UID has to be settled before the first pass. Generating it
	// inside the encoder gave the two passes different UIDs, and a UID two
	// characters longer moves every record two bytes — so the offsets computed
	// from the first layout described the second one incorrectly, by exactly
	// the difference in length.
	if opts.SOPInstanceUID == "" {
		opts.SOPInstanceUID = generateDICOMDIRInstanceUID()
	}

	// First pass: offsets zeroed, to learn the layout.
	flat := flattenRecords(tree)
	first, err := encodeDICOMDIR(flat, tree, opts)
	if err != nil {
		return nil, err
	}

	// Learn where each record item landed, and what the root offset must be.
	positions, err := recordItemPositions(first)
	if err != nil {
		return nil, err
	}
	if len(positions) != len(flat) {
		return nil, fmt.Errorf("fileset: wrote %d records and read back %d; "+
			"the offsets cannot be computed from a layout that does not match",
			len(flat), len(positions))
	}
	for i, rec := range flat {
		rec.Offset = positions[i]
	}
	applyOffsets(tree, flat)

	// Second pass. Nothing changed size, so nothing moved.
	final, err := encodeDICOMDIR(flat, tree, opts)
	if err != nil {
		return nil, err
	}

	// And confirm it, rather than trusting the reasoning. The whole method
	// rests on the second pass laying out identically to the first, and a file
	// whose offsets are wrong is worse than no file: a reader accepts it and
	// follows it into a tree that is not there. Checking costs one parse.
	confirmed, err := recordItemPositions(final)
	if err != nil {
		return nil, err
	}
	for i, rec := range flat {
		if i >= len(confirmed) || confirmed[i] != rec.Offset {
			return nil, fmt.Errorf("fileset: record %d was written at a different offset than "+
				"the one recorded for it (%d against %d); the file would describe a tree "+
				"that is not there", i, confirmed[i], rec.Offset)
		}
	}
	return final, nil
}

// buildRecordTree groups the instances into the PS3.3 F.5 hierarchy.
func buildRecordTree(files []treeEntry, rootDir string, allowNonConformantIDs bool) ([]*Record, error) {
	type seriesKey struct{ study, series string }

	var roots []*Record
	patients := map[string]*Record{}
	studies := map[string]*Record{}
	seriesByKey := map[seriesKey]*Record{}

	// Sorted so the same file-set always produces the same file, which matters
	// for anything that compares or caches media.
	sorted := make([]treeEntry, len(files))
	copy(sorted, files)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].path < sorted[j].path })

	var unplaceable []string
	for i := range sorted {
		file := &sorted[i]
		if file.keys == nil {
			unplaceable = append(unplaceable, file.path+" (no data set)")
			continue
		}
		leafType := leafRecordType(keyString(file.keys, tag.New(0x0008, 0x0016)))
		studyUID := keyString(file.keys, tag.New(0x0020, 0x000D))
		seriesUID := keyString(file.keys, tag.New(0x0020, 0x000E))
		inHierarchy := studyUID != "" && seriesUID != ""
		// A hanging protocol, a palette, an implant template or an inventory
		// sits in the root directory entity (PS3.3 Table F.4-1), as does a
		// PRIVATE record of an instance with no series to go under.
		if rootRecordTypes[leafType] || (leafType == RecordPrivate && !inHierarchy) {
			leaf := newRecord(leafType, file.keys)
			if err := setReferencedFile(leaf, file, rootDir, allowNonConformantIDs); err != nil {
				return nil, err
			}
			roots = append(roots, leaf)
			continue
		}
		if !inHierarchy {
			unplaceable = append(unplaceable, file.path+" (no study or series UID)")
			continue
		}
		patientID := keyString(file.keys, tag.New(0x0010, 0x0020))

		patient, ok := patients[patientID]
		if !ok {
			patient = newRecord(RecordPatient, file.keys)
			patients[patientID] = patient
			roots = append(roots, patient)
		}
		study, ok := studies[studyUID]
		if !ok {
			study = newRecord(RecordStudy, file.keys)
			studies[studyUID] = study
			patient.Children = append(patient.Children, study)
		}
		key := seriesKey{studyUID, seriesUID}
		series, ok := seriesByKey[key]
		if !ok {
			series = newRecord(RecordSeries, file.keys)
			seriesByKey[key] = series
			study.Children = append(study.Children, series)
		}

		image := newRecord(leafType, file.keys)
		if err := setReferencedFile(image, file, rootDir, allowNonConformantIDs); err != nil {
			return nil, err
		}
		series.Children = append(series.Children, image)
	}

	if len(unplaceable) > 0 {
		return nil, fmt.Errorf("fileset: %d file(s) cannot be placed in the hierarchy, "+
			"and an index that omits them silently would not be trustworthy: %s",
			len(unplaceable), strings.Join(unplaceable, ", "))
	}
	return roots, nil
}

// newRecord builds one directory record, copying the keys its type requires.
func newRecord(recordType string, source recordKeySource) *Record {
	ds := dataset.NewDataset()

	// The four attributes every record carries. The offsets are written as
	// four zero bytes so the second pass can fill them in without moving
	// anything.
	_ = ds.Add(dataelem.NewDataElement(tagNextRecordOffset, dataelem.UL, ulValue(0)))
	_ = ds.Add(dataelem.NewDataElement(tagRecordInUseFlag, dataelem.US, usValue(0xFFFF)))
	_ = ds.Add(dataelem.NewDataElement(tagLowerLevelEntityOffset, dataelem.UL, ulValue(0)))
	_ = ds.Add(dataelem.NewDataElement(tagDirectoryRecordType, dataelem.CS,
		textValue(dataelem.CS, recordType)))

	// PS3.3 F.3 makes Specific Character Set Type 1C in a record whose keys
	// use an extended set. GetDataset gives text as UTF-8 and the set to
	// match, so the source's is the one the copied keys are in (#215).
	if raw, ok := source.raw(tagSpecificCharacterSet); ok && len(raw) > 0 {
		_ = ds.Add(dataelem.NewDataElement(tagSpecificCharacterSet, dataelem.CS, raw))
	}

	if recordType == RecordPrivate {
		// The record follows its class's own definition, which the class's
		// UID names (PS3.3 F.6.1, Table F.3-3).
		class := keyString(source, tag.New(0x0008, 0x0016))
		_ = ds.Add(dataelem.NewDataElement(tagPrivateRecordUID, dataelem.UI, textValue(dataelem.UI, class)))
	}

	keys, ok := leafRecordKeys[recordType]
	if !ok {
		keys = requiredRecordKeys[recordType]
	}
	for _, t := range conditionalRecordKeys[recordType] {
		if elem, ok := source.element(t); ok {
			_ = ds.Add(elem)
		}
	}
	for _, t := range keys {
		value := ""
		vr := dataelem.VR(t.GetVR())
		if vr == dataelem.SQ {
			if elem, ok := source.element(t); ok {
				_ = ds.Add(elem)
			} else {
				_ = ds.Add(dataelem.NewDataElement(t, dataelem.SQ, sequence.New()))
			}
			continue
		}
		if dataelem.OffersVRChoice(string(vr)) || vr == "" {
			vr = dataelem.LO
		}
		if raw, ok := source.raw(t); ok {
			if !dataelem.IsTextVR(vr) {
				// A number: its bytes are the value, and a trailing 00 or
				// 20 byte is part of it, not padding. A few keys are
				// numbers (Rows of a SPECTROSCOPY record, Number of Priors
				// Referenced of a HANGING PROTOCOL record).
				_ = ds.Add(dataelem.NewDataElement(t, vr, raw))
				continue
			}
			value = strings.TrimRight(string(raw), " \x00")
		}
		// A required key that the source lacks is written empty rather than
		// omitted: PS3.3 requires the attribute to be present, and a type 2
		// attribute with no value is exactly how DICOM says "not known".
		_ = ds.Add(dataelem.NewDataElement(t, vr, textValue(vr, value)))
	}

	return &Record{Type: recordType, InUse: true, Dataset: ds}
}

// setReferencedFile fills in the attributes that point a leaf record at a file.
func setReferencedFile(rec *Record, file *treeEntry, rootDir string, allowNonConformant bool) error {
	components := file.fileID
	if components == nil {
		relative := file.path
		if rootDir != "" {
			if rel, err := filepath.Rel(rootDir, file.path); err == nil {
				relative = rel
			}
		}
		components = strings.Split(filepath.ToSlash(relative), "/")
		if !allowNonConformant && !conformantFileID(components) {
			return fmt.Errorf("fileset: %s is not a valid File ID: PS3.10 8.5 allows at most 8 "+
				"components of at most 8 characters from A-Z, 0-9 and _ (set "+
				"AllowNonConformantFileIDs to index it anyway)", relative)
		}
	}
	rec.ReferencedFileID = components

	// PS3.10 keeps the File ID split into components because the separator
	// belongs to the media format, not to the file-set. Stored, they are one
	// multi-valued attribute.
	_ = rec.Dataset.Add(dataelem.NewDataElement(tagReferencedFileID, dataelem.CS,
		textValue(dataelem.CS, strings.Join(components, "\\"))))

	sopClass := keyString(file.keys, tag.New(0x0008, 0x0016))
	sopInstance := keyString(file.keys, tag.New(0x0008, 0x0018))
	if sopClass == "" || sopInstance == "" {
		return fmt.Errorf("fileset: %s has no SOP Class or SOP Instance UID, and a "+
			"directory record cannot reference a file without them", file.path)
	}
	transferSyntax := file.keys.transferSyntax()
	if transferSyntax == "" {
		transferSyntax = ExplicitVRLittleEndianUID
	}

	_ = rec.Dataset.Add(dataelem.NewDataElement(tagReferencedSOPClassUID, dataelem.UI,
		textValue(dataelem.UI, sopClass)))
	_ = rec.Dataset.Add(dataelem.NewDataElement(tagReferencedSOPInstanceUID, dataelem.UI,
		textValue(dataelem.UI, sopInstance)))
	_ = rec.Dataset.Add(dataelem.NewDataElement(tagReferencedTransferSyntax, dataelem.UI,
		textValue(dataelem.UI, transferSyntax)))
	return nil
}

// flattenRecords lists the tree depth first, which is the order the sequence
// stores them in. Any order would be legal, and this one keeps a file written
// here readable by a reader that ignores the offsets.
func flattenRecords(roots []*Record) []*Record {
	var out []*Record
	var walk func(r *Record)
	walk = func(r *Record) {
		out = append(out, r)
		for _, c := range r.Children {
			walk(c)
		}
	}
	for _, root := range roots {
		walk(root)
	}
	return out
}

// applyOffsets writes each record's links now that the positions are known.
func applyOffsets(roots []*Record, flat []*Record) {
	link := func(siblings []*Record) {
		for i, rec := range siblings {
			var next int64
			if i+1 < len(siblings) {
				next = siblings[i+1].Offset
			}
			setUint32(rec.Dataset, tagNextRecordOffset, uint32(next))

			var lower int64
			if len(rec.Children) > 0 {
				lower = rec.Children[0].Offset
			}
			setUint32(rec.Dataset, tagLowerLevelEntityOffset, uint32(lower))
		}
	}
	var walk func(siblings []*Record)
	walk = func(siblings []*Record) {
		link(siblings)
		for _, rec := range siblings {
			walk(rec.Children)
		}
	}
	walk(roots)
}

// recordItemPositions reads a written DICOMDIR back and reports where each
// record item begins.
//
// Reading the file that was just written is the only honest way to know: the
// positions depend on every encoding decision the writer made, and computing
// them separately would mean maintaining a second model of the encoding that
// can drift from the first.
func recordItemPositions(data []byte) ([]int64, error) {
	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(data)))
	if err != nil {
		return nil, fmt.Errorf("fileset: the first pass does not read back: %w", err)
	}
	for _, elem := range df.DataElements {
		if elem.Tag != tagDirectoryRecordSequence {
			continue
		}
		out := make([]int64, len(elem.Items))
		for i, item := range elem.Items {
			out[i] = item.Offset
		}
		return out, nil
	}
	return nil, fmt.Errorf("fileset: the first pass has no Directory Record Sequence")
}

// ExplicitVRLittleEndianUID is the transfer syntax PS3.10 requires of a
// DICOMDIR. Media has to be readable by anything, so there is no choice here.
// It is the uid registry's uid.ExplicitVRLittleEndian, as an untyped constant so
// that a caller may use it in a constant expression; a test holds the two
// together.
const ExplicitVRLittleEndianUID = "1.2.840.10008.1.2.1"

// encodeDICOMDIR writes the file through filewriter.Write, as any data set is
// written: the offsets are UL values already in the records, so the layout is
// the writer's and nothing here encodes an element of its own. The records
// are written as the items of the Directory Record Sequence, in tag order
// (PS3.5 7.1), and the DICOMDIR's own elements are those of the File-set
// (PS3.10 8.4, PS3.3 F.3.2.1).
func encodeDICOMDIR(flat, roots []*Record, opts DICOMDIROptions) ([]byte, error) {
	items := make([]sequence.Item, 0, len(flat))
	for _, rec := range flat {
		items = append(items, rec.Dataset)
	}

	var rootFirst, rootLast uint32
	if len(flat) > 0 {
		rootFirst = uint32(flat[0].Offset)
		// The last root, not the last record: the value names the end of the
		// top-level chain, and the last record in the sequence is a leaf far
		// below it.
		for _, rec := range roots {
			if rec.Offset > int64(rootLast) {
				rootLast = uint32(rec.Offset)
			}
		}
	}

	sopInstance := opts.SOPInstanceUID
	if sopInstance == "" {
		sopInstance = generateDICOMDIRInstanceUID()
	}
	fileSetID := opts.FileSetID
	if len(fileSetID) > 16 {
		fileSetID = fileSetID[:16] // CS, 16 characters at most
	}

	ds := dataset.NewDataset()
	for _, e := range []*dataelem.DataElement{
		dataelem.NewDataElement(tagFileSetID, dataelem.CS, textValue(dataelem.CS, fileSetID)),
		dataelem.NewDataElement(tagRootFirstRecordOffset, dataelem.UL, ulValue(rootFirst)),
		dataelem.NewDataElement(tagRootLastRecordOffset, dataelem.UL, ulValue(rootLast)),
		// File-set Consistency Flag: 0 means no known inconsistency.
		dataelem.NewDataElement(tag.New(0x0004, 0x1212), dataelem.US, usValue(0)),
		dataelem.NewDataElement(tagDirectoryRecordSequence, dataelem.SQ, sequence.NewFromItems(items...)),
	} {
		if err := ds.Add(e); err != nil {
			return nil, err
		}
	}

	var out bytes.Buffer
	meta := &filewriter.FileMetaInfo{
		MediaStorageSOPClassUID:    MediaStorageDirectoryStorageUID,
		MediaStorageSOPInstanceUID: sopInstance,
		TransferSyntaxUID:          ExplicitVRLittleEndianUID,
	}
	if err := filewriter.Write(context.Background(), &out, meta, ds, filewriter.WriteOptions{}); err != nil {
		return nil, fmt.Errorf("fileset: writing the DICOMDIR: %w", err)
	}
	return out.Bytes(), nil
}

// generateDICOMDIRInstanceUID makes a SOP Instance UID for the index itself.
//
// Rooted at this implementation's registered prefix, with a random suffix. A
// DICOMDIR is regenerated whenever the file-set changes, and each generation is
// a different instance.
func generateDICOMDIRInstanceUID() string {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		// Randomness is unavailable, which says nothing about the file-set. A
		// fixed suffix is worse than a random one and better than no UID.
		return dicomdirUIDRoot + ".1"
	}
	n := binary.BigEndian.Uint64(buf[:]) >> 1 // positive, and short enough for 64 characters
	return fmt.Sprintf("%s.%d", dicomdirUIDRoot, n)
}

// dicomdirUIDRoot is this implementation's registered UID root.
const dicomdirUIDRoot = "1.2.826.0.1.3680043.10.511.5"

// setUint32 replaces a four-byte unsigned value in place, so the element keeps
// its position and its size.
func setUint32(ds *dataset.Dataset, t tag.Tag, value uint32) {
	if elem, ok := ds.Get(t); ok {
		elem.SetValue(ulValue(value))
		return
	}
	_ = ds.Add(dataelem.NewDataElement(t, dataelem.UL, ulValue(value)))
}

// The values below are built by dataelem, as the file writer and the network
// encoder build theirs: nothing here encodes a value of its own.
//
// They are bytes rather than Go strings and numbers for two reasons. A
// record's Dataset is the caller's to read, and a record built here holds
// its values as one read from a file does. And a key copied from an
// instance is in that instance's character set: held as a string, the
// writer's text conversion would take it for UTF-8 and re-encode it.

// textValue is a text value padded to an even length (PS3.5 7.1.1) by
// dataelem.PadToEven: with a NUL for a UI and a space for any other text VR
// (PS3.5 6.2). A UID padded with a space has a character in it that is not
// part of the identifier, which dcmtk reports and strips, and which makes it
// compare unequal to the same UID written correctly.
func textValue(vr dataelem.VR, s string) []byte {
	return dataelem.PadToEven(vr, []byte(s))
}

// ulValue is a UL value's four bytes, from dataelem.ValueBytes. A uint32
// always fits a UL, so there is no error to report.
func ulValue(v uint32) []byte {
	b, _ := dataelem.ValueBytes(dataelem.UL, v)
	return b
}

// usValue is a US value's two bytes, from dataelem.ValueBytes. A uint16
// always fits a US.
func usValue(v uint16) []byte {
	b, _ := dataelem.ValueBytes(dataelem.US, v)
	return b
}
