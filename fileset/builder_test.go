package fileset_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/fileset"
	"github.com/amrshadid/go-dicom/tag"
)

// syntheticHeader builds the header of a CT instance: patient p, study s of
// that patient, series r of that study, instance i.
func syntheticHeader(p, s, r, i int) *dataset.Dataset {
	ds := dataset.NewDataset()
	add := func(group, element uint16, vr dataelem.VR, value string) {
		_ = ds.Add(dataelem.NewDataElement(tag.New(group, element), vr, value))
	}
	studyUID := fmt.Sprintf("1.2.826.0.1.3680043.10.511.9.%d.%d", p, s)
	seriesUID := fmt.Sprintf("%s.%d", studyUID, r)
	add(0x0008, 0x0016, dataelem.UI, "1.2.840.10008.5.1.4.1.1.2")
	add(0x0008, 0x0018, dataelem.UI, fmt.Sprintf("%s.%d", seriesUID, i))
	add(0x0008, 0x0020, dataelem.DA, "20261203")
	add(0x0008, 0x0030, dataelem.TM, "101500")
	add(0x0008, 0x0050, dataelem.SH, fmt.Sprintf("ACC%05d", s))
	add(0x0008, 0x0060, dataelem.CS, "CT")
	add(0x0008, 0x103E, dataelem.LO, "a description no record carries")
	add(0x0010, 0x0010, dataelem.PN, fmt.Sprintf("Doe^Patient%d", p))
	add(0x0010, 0x0020, dataelem.LO, fmt.Sprintf("PID%06d", p))
	add(0x0020, 0x000D, dataelem.UI, studyUID)
	add(0x0020, 0x000E, dataelem.UI, seriesUID)
	add(0x0020, 0x0010, dataelem.SH, fmt.Sprintf("%d", s))
	add(0x0020, 0x0011, dataelem.IS, fmt.Sprintf("%d", r))
	add(0x0020, 0x0013, dataelem.IS, fmt.Sprintf("%d", i))
	add(0x0028, 0x0010, dataelem.US, "512")
	add(0x0028, 0x0011, dataelem.US, "512")
	ds.SetTransferSyntaxUID("1.2.840.10008.1.2.1")
	return ds
}

// syntheticFileID is the File ID of instance n.
func syntheticFileID(p, s, r, i int) []string {
	return []string{"DICOM", fmt.Sprintf("P%07d", p), fmt.Sprintf("S%07d", s),
		fmt.Sprintf("R%07d", r), fmt.Sprintf("I%07d", i)}
}

func parseDICOMDIRBytes(t *testing.T, data []byte) *fileset.DICOMDIR {
	t.Helper()
	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(data)))
	if err != nil {
		t.Fatalf("the DICOMDIR does not read back: %v", err)
	}
	dd, err := fileset.ReadDICOMDIR(df)
	if err != nil {
		t.Fatalf("ReadDICOMDIR: %v", err)
	}
	return dd
}

// TestBuilderMatchesWriteDICOMDIROnCorpus is the reason the two share one
// code path: the same instances give the same bytes, whether a FileSet that
// holds them whole writes the index or a Builder that kept only their keys.
func TestBuilderMatchesWriteDICOMDIROnCorpus(t *testing.T) {
	dir, corpusSum := goldenCorpus(t)
	set, err := fileset.NewFileSet(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, skipped, err := set.Scan(true); err != nil || len(skipped) != 0 {
		t.Fatalf("Scan: %v, skipped %v", err, skipped)
	}
	want, err := set.WriteDICOMDIR(goldenOptions)
	if err != nil {
		t.Fatalf("WriteDICOMDIR: %v", err)
	}

	b := fileset.NewBuilder(goldenOptions)
	for _, rec := range set.ListFiles() {
		rel, err := filepath.Rel(dir, rec.FilePath)
		if err != nil {
			t.Fatal(err)
		}
		if err := b.Add(strings.Split(filepath.ToSlash(rel), "/"), rec.Dataset); err != nil {
			t.Fatalf("Add(%s): %v", rel, err)
		}
	}
	var got bytes.Buffer
	n, err := b.WriteTo(&got)
	if err != nil {
		t.Fatalf("WriteTo: %v", err)
	}
	if n != int64(got.Len()) {
		t.Errorf("WriteTo reported %d bytes and wrote %d", n, got.Len())
	}
	if !bytes.Equal(got.Bytes(), want) {
		t.Fatalf("the Builder wrote %d bytes and WriteDICOMDIR %d; they differ", got.Len(), len(want))
	}
	if corpusSum == goldenCorpusSHA256 {
		sum := sha256.Sum256(got.Bytes())
		if hex.EncodeToString(sum[:]) != goldenDICOMDIRSHA256 {
			t.Error("the Builder's DICOMDIR differs from the golden one")
		}
	}

	dd := parseDICOMDIRBytes(t, got.Bytes())
	types := map[string]int{}
	for _, r := range dd.Records {
		types[r.Type]++
	}
	for _, want := range []string{fileset.RecordRTPlan, fileset.RecordRTDose,
		fileset.RecordSRDocument, fileset.RecordWaveform, fileset.RecordImage} {
		if types[want] == 0 {
			t.Errorf("no %s record; the corpus has one (records: %v)", want, types)
		}
	}

	if path := os.Getenv("GODICOM_BUILDER_OUT"); path != "" {
		// For checking by hand with dcmdump and pydicom: the file-set
		// directory and the DICOMDIR written into it.
		if err := os.WriteFile(filepath.Join(dir, "DICOMDIR"), got.Bytes(), 0o600); err == nil {
			_ = os.RemoveAll(path)
			_ = os.Rename(dir, path)
		}
	}
}

// TestBuilderRefusesAtAdd covers each reason an instance is refused, each
// typed so a caller can sort them, and none leaving a trace in the output.
func TestBuilderRefusesAtAdd(t *testing.T) {
	good := syntheticHeader(1, 1, 1, 1)
	cases := []struct {
		name   string
		fileID []string
		header func() *dataset.Dataset
		want   error
		tag    tag.Tag
	}{
		{"lowercase", []string{"dicom", "I1"}, nil, fileset.ErrInvalidFileID, 0},
		{"dot dot", []string{"DICOM", "..", "I1"}, nil, fileset.ErrInvalidFileID, 0},
		{"long component", []string{"ABCDEFGHI"}, nil, fileset.ErrInvalidFileID, 0},
		{"nine components", strings.Split("A/B/C/D/E/F/G/H/I", "/"), nil, fileset.ErrInvalidFileID, 0},
		{"empty", nil, nil, fileset.ErrInvalidFileID, 0},
		{"empty component", []string{"DICOM", ""}, nil, fileset.ErrInvalidFileID, 0},
		{"extension", []string{"CT.DCM"}, nil, fileset.ErrInvalidFileID, 0},
	}
	for _, missing := range []tag.Tag{
		tag.New(0x0020, 0x000D), tag.New(0x0020, 0x000E),
		tag.New(0x0008, 0x0016), tag.New(0x0008, 0x0018),
	} {
		m := missing
		cases = append(cases, struct {
			name   string
			fileID []string
			header func() *dataset.Dataset
			want   error
			tag    tag.Tag
		}{"missing " + m.String(), []string{"I2"}, func() *dataset.Dataset {
			h := syntheticHeader(1, 1, 1, 2)
			_ = h.Remove(m)
			return h
		}, fileset.ErrMissingUID, m})
	}
	cases = append(cases, struct {
		name   string
		fileID []string
		header func() *dataset.Dataset
		want   error
		tag    tag.Tag
	}{"no transfer syntax", []string{"I3"}, func() *dataset.Dataset {
		h := syntheticHeader(1, 1, 1, 3)
		h.SetTransferSyntaxUID("")
		return h
	}, fileset.ErrMissingUID, tag.New(0x0002, 0x0010)})

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := fileset.NewBuilder(fileset.DICOMDIROptions{})
			h := good
			if tc.header != nil {
				h = tc.header()
			}
			err := b.Add(tc.fileID, h)
			if !errors.Is(err, tc.want) {
				t.Fatalf("Add = %v, want %v", err, tc.want)
			}
			if tc.want == fileset.ErrMissingUID {
				var missing *fileset.MissingUIDError
				if !errors.As(err, &missing) || missing.Tag != tc.tag {
					t.Errorf("Add = %#v, want a MissingUIDError for %s", err, tc.tag)
				}
			}
			if b.Len() != 0 {
				t.Errorf("a refused instance was kept")
			}
		})
	}

	t.Run("duplicates", func(t *testing.T) {
		b := fileset.NewBuilder(fileset.DICOMDIROptions{})
		if err := b.Add([]string{"I1"}, good); err != nil {
			t.Fatal(err)
		}
		if err := b.Add([]string{"I1"}, syntheticHeader(1, 1, 1, 9)); !errors.Is(err, fileset.ErrDuplicateFileID) {
			t.Errorf("same File ID twice: %v", err)
		}
		if err := b.Add([]string{"I2"}, good); !errors.Is(err, fileset.ErrDuplicateSOPInstance) {
			t.Errorf("same SOP Instance twice: %v", err)
		}
		if b.Len() != 1 {
			t.Errorf("Len = %d, want 1", b.Len())
		}
	})

	t.Run("transfer syntax element", func(t *testing.T) {
		h := syntheticHeader(1, 1, 1, 4)
		h.SetTransferSyntaxUID("")
		_ = h.Add(dataelem.NewDataElement(tag.New(0x0002, 0x0010), dataelem.UI, "1.2.840.10008.1.2.4.50"))
		b := fileset.NewBuilder(fileset.DICOMDIROptions{})
		if err := b.Add([]string{"I4"}, h); err != nil {
			t.Fatal(err)
		}
		data, err := b.Bytes()
		if err != nil {
			t.Fatal(err)
		}
		leaf := parseDICOMDIRBytes(t, data).RecordsOfType(fileset.RecordImage)[0]
		if got := leaf.StringValue(tag.New(0x0004, 0x1512)); got != "1.2.840.10008.1.2.4.50" {
			t.Errorf("Referenced Transfer Syntax UID in File = %q", got)
		}
	})
}

// TestBuilderKeepsOnlyTheKeys checks a header changed after Add does not
// change the index, and that what no record carries is not written.
func TestBuilderKeepsOnlyTheKeys(t *testing.T) {
	h := syntheticHeader(1, 1, 1, 1)
	b := fileset.NewBuilder(fileset.DICOMDIROptions{FileSetID: "STUDY1"})
	if err := b.Add(syntheticFileID(1, 1, 1, 1), h); err != nil {
		t.Fatal(err)
	}
	_ = h.Add(dataelem.NewDataElement(tag.New(0x0010, 0x0010), dataelem.PN, "Changed^After"))
	data, err := b.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	dd := parseDICOMDIRBytes(t, data)
	if dd.FileSetID != "STUDY1" || !dd.OffsetsWereUsed {
		t.Errorf("FileSetID %q, offsets used %v", dd.FileSetID, dd.OffsetsWereUsed)
	}
	patient := dd.RecordsOfType(fileset.RecordPatient)[0]
	if got := patient.StringValue(tag.New(0x0010, 0x0010)); got != "Doe^Patient1" {
		t.Errorf("Patient's Name = %q; the header was read again at write time", got)
	}
	if bytes.Contains(data, []byte("a description no record carries")) {
		t.Error("Series Description, which no record carries, was written")
	}
	leaf := dd.RecordsOfType(fileset.RecordImage)[0]
	if got := leaf.Path("/"); got != "DICOM/P0000001/S0000001/R0000001/I0000001" {
		t.Errorf("Referenced File ID = %q", got)
	}
}

// TestBuilderAtScale adds 50,000 headers and measures what the Builder keeps
// of each: the point of it is that this is a few hundred bytes, not the data
// set.
func TestBuilderAtScale(t *testing.T) {
	if testing.Short() {
		t.Skip("50,000 instances; not in -short")
	}
	const (
		patients  = 50
		studies   = 2   // per patient
		series    = 5   // per study
		instances = 100 // per series
		total     = patients * studies * series * instances
	)

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)

	b := fileset.NewBuilder(fileset.DICOMDIROptions{FileSetID: "SCALE"})
	for p := 1; p <= patients; p++ {
		for s := 1; s <= studies; s++ {
			study := (p-1)*studies + s
			for r := 1; r <= series; r++ {
				for i := 1; i <= instances; i++ {
					if err := b.Add(syntheticFileID(p, study, r, i), syntheticHeader(p, study, r, i)); err != nil {
						t.Fatal(err)
					}
				}
			}
		}
	}

	runtime.GC()
	runtime.ReadMemStats(&after)
	perRecord := float64(int64(after.HeapAlloc)-int64(before.HeapAlloc)) / total
	t.Logf("retained %.0f bytes per instance over %d instances", perRecord, total)
	if perRecord > 1024 {
		t.Errorf("the Builder keeps %.0f bytes per instance; it should keep the record keys, not the data set", perRecord)
	}
	runtime.KeepAlive(b)

	data, err := b.Bytes()
	if err != nil {
		t.Fatalf("Bytes: %v", err)
	}
	t.Logf("DICOMDIR of %d instances: %d bytes", total, len(data))
	dd := parseDICOMDIRBytes(t, data)
	if !dd.OffsetsWereUsed {
		t.Error("the offsets do not resolve")
	}
	if got := len(dd.RecordsOfType(fileset.RecordImage)); got != total {
		t.Errorf("%d IMAGE records reachable, want %d", got, total)
	}
	if got := len(dd.Roots); got != patients {
		t.Errorf("%d patients, want %d", got, patients)
	}
	if got := len(dd.RecordsOfType(fileset.RecordSeries)); got != patients*studies*series {
		t.Errorf("%d series, want %d", got, patients*studies*series)
	}
}
