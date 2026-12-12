package fileset_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/amrshadid/go-dicom/fileset"
)

// goldenCorpusFiles are pydicom fixtures copied in beside the dicomdirtests
// tree, chosen for their record types: an RT plan and dose, two
// SR documents, a waveform and images of several kinds.
var goldenCorpusFiles = []string{
	"CT_small.dcm", "MR_small.dcm", "rtplan.dcm", "rtdose.dcm",
	"test-SR.dcm", "reportsi.dcm", "waveform_ecg.dcm", "SC_rgb_jpeg.dcm",
	"examples_palette.dcm", "liver_1frame.dcm", "JPEG2000.dcm",
}

// goldenCorpus lays out a file-set from pydicom's test files: the three
// patients of dicomdirtests with their own directory structure, and the
// fixtures above in a directory of their own. It returns the root and a
// SHA-256 over every input path and its bytes, so a test can tell a changed
// corpus from a changed writer.
func goldenCorpus(t *testing.T) (string, string) {
	t.Helper()
	corpus := os.Getenv("GODICOM_PYDICOM_DATA")
	if corpus == "" {
		t.Skip("set GODICOM_PYDICOM_DATA to pydicom's test_files directory to run this")
	}
	dir := t.TempDir()
	copyFile := func(src, rel string) {
		data, err := os.ReadFile(src)
		if err != nil {
			t.Skipf("corpus file %s is missing: %v", src, err)
		}
		dst := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, patient := range []string{"77654033", "98892001", "98892003"} {
		root := filepath.Join(corpus, "dicomdirtests", patient)
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			rel, _ := filepath.Rel(filepath.Join(corpus, "dicomdirtests"), path)
			copyFile(path, filepath.ToSlash(rel))
			return nil
		})
		if err != nil {
			t.Skipf("dicomdirtests is not readable: %v", err)
		}
	}
	for _, name := range goldenCorpusFiles {
		copyFile(filepath.Join(corpus, name), "MISC/"+fileID(name))
	}

	var paths []string
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			paths = append(paths, path)
		}
		return nil
	})
	sort.Strings(paths)
	h := sha256.New()
	for _, p := range paths {
		rel, _ := filepath.Rel(dir, p)
		data, _ := os.ReadFile(p)
		h.Write([]byte(filepath.ToSlash(rel)))
		h.Write([]byte{0})
		h.Write(data)
	}
	return dir, hex.EncodeToString(h.Sum(nil))
}

// goldenOptions pins everything WriteDICOMDIR would otherwise generate.
var goldenOptions = fileset.DICOMDIROptions{
	FileSetID:      "GOLDEN",
	SOPInstanceUID: "1.2.826.0.1.3680043.10.511.5.4242",
}

// The corpus and the DICOMDIR WriteDICOMDIR wrote for it before the Builder
// shared its code path. The output must not change: a file-set written by
// one release and rewritten by the next should not differ for no reason.
//
// The digest is of the DICOMDIR's data set, the bytes after the File Meta
// Information. The meta group carries Implementation Version Name
// (0002,0013), which names the release, so a digest of the whole file
// changed with every version and the test failed after each release
// without anything in the DICOMDIR having changed. The meta group is
// written by the code every Part 10 file shares, and tested with it.
//
// The digest changed once on purpose, when the keys came to be taken from
// the tables of PS3.3 F.5 (2026d): every STUDY record gained Study
// Description (0008,1030), Type 2, and the SR DOCUMENT record of a VERIFIED
// document Verification DateTime (0040,A030), Type 1C. Nothing was removed:
// the Type 3 keys written before are kept (keptType3Keys), and the corpus
// has none of them. The digest before was
// afe91a929e4c0ec8212b9cfa75a1c5266a8996547dcd0a3d2eb69a5b233fba02.
const (
	goldenCorpusSHA256   = "fe9dce0e1695958903d15cd2f3a996ab8a0b7c5535742ea2a90ce9e12e3438c9"
	goldenDICOMDIRSHA256 = "a35bf43dc3b7e356f6ce7603e781cf93a3aa6c75c64e8c54b11e8e71edf8878d"
)

// datasetDigest is the SHA-256 of a Part 10 file's data set: what follows
// the preamble, the DICM prefix and the File Meta Information group, whose
// length (0002,0000) says where it ends (PS3.10 7.1).
func datasetDigest(t *testing.T, data []byte) string {
	t.Helper()
	const lengthValue = 128 + 4 + 8 // preamble, "DICM", (0002,0000) UL header
	if len(data) < lengthValue+4 || string(data[128:132]) != "DICM" ||
		!bytes.Equal(data[132:136], []byte{0x02, 0x00, 0x00, 0x00}) {
		t.Fatalf("not a Part 10 file with File Meta Information Group Length first")
	}
	end := lengthValue + 4 + int(binary.LittleEndian.Uint32(data[lengthValue:]))
	if end > len(data) {
		t.Fatalf("the File Meta Information runs past the end of the file")
	}
	sum := sha256.Sum256(data[end:])
	return hex.EncodeToString(sum[:])
}

// TestWriteDICOMDIRIsByteIdenticalToBefore holds WriteDICOMDIR to the bytes
// it produced before the Builder was introduced, on a corpus of real files.
func TestWriteDICOMDIRIsByteIdenticalToBefore(t *testing.T) {
	dir, corpusSum := goldenCorpus(t)
	if corpusSum != goldenCorpusSHA256 {
		t.Skipf("the pydicom corpus differs from the one the golden digest was taken on (%s)", corpusSum)
	}
	set, err := fileset.NewFileSet(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, skipped, err := set.Scan(true); err != nil || len(skipped) != 0 {
		t.Fatalf("Scan: %v, skipped %v", err, skipped)
	}
	data, err := set.WriteDICOMDIR(goldenOptions)
	if err != nil {
		t.Fatalf("WriteDICOMDIR: %v", err)
	}
	if got := datasetDigest(t, data); got != goldenDICOMDIRSHA256 {
		t.Errorf("WriteDICOMDIR wrote %d bytes whose data set has SHA-256 %s, want %s", len(data), got, goldenDICOMDIRSHA256)
	}
}
