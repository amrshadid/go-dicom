package cli

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/anonymize"
	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/tag"
)

// textInPixelData is what a transfer syntax carries in its comment and
// application segments, which the profiles do not look at.
func textInPixelData(t *testing.T, path string) []anonymize.JPEGSegment {
	t.Helper()
	_, ds := readAnonymized(t, path)
	found, err := anonymize.JPEGSegmentText(ds)
	if err != nil {
		t.Fatalf("%s: %v", filepath.Base(path), err)
	}
	return found
}

// searchedSyntax says whether a transfer syntax is a JPEG, JPEG 2000, HTJ2K
// or JPEG XL one.
func searchedSyntax(uid string) bool {
	switch uid {
	case compress.JPEGBaseline, compress.JPEGExtended, compress.JPEGLosslessNonHierarch,
		compress.JPEGLossless, compress.JPEGLSLossless, compress.JPEGLSNearLossless,
		compress.JPEG2000Lossless, compress.JPEG2000Lossy, compress.JPEG2000Part2MCLossless,
		compress.JPEG2000Part2MC, compress.HTJ2KLossless, compress.HTJ2KLosslessRPCL,
		compress.HTJ2K, compress.JPEGXLLossless, compress.JPEGXLJPEGRecompression, compress.JPEGXL:
		return true
	}
	return false
}

// TestAnonymizeRemovesJPEGTextByDefault proves the command takes the comment
// and application segments out of every JPEG, JPEG 2000 and HTJ2K file of the
// corpus, and that -keep-jpeg-text leaves them as they were. The files are
// pydicom's: the JPEG 2000 ones carry the comment their encoder wrote.
func TestAnonymizeRemovesJPEGTextByDefault(t *testing.T) {
	corpus := outsidetools.PydicomDataDir()
	if corpus == "" {
		t.Skip("set GODICOM_PYDICOM_DATA to pydicom's test_files directory to run this")
	}
	files, err := filepath.Glob(filepath.Join(corpus, "*.dcm"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	withText := 0
	for _, in := range files {
		meta, ds := tryRead(in)
		if ds == nil || !searchedSyntax(meta) {
			continue
		}
		before, err := anonymize.JPEGSegmentText(ds)
		if err != nil {
			continue // a file that is not well formed is not this test's
		}
		name := filepath.Base(in)

		out := filepath.Join(dir, "default-"+name)
		if err := runAnonymize("-allow-burned-in", in, out); err != nil {
			if strings.Contains(err.Error(), "not a DICOM file") {
				continue
			}
			t.Errorf("%s: %v", name, err)
			continue
		}
		for _, s := range textInPixelData(t, out) {
			if !neededByADecoder(s) {
				t.Errorf("%s: a %s is left after the default run: %q", name, s.Name(), s.Text)
			}
		}

		kept := filepath.Join(dir, "kept-"+name)
		if err := runAnonymize("-allow-burned-in", "-keep-jpeg-text", in, kept); err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if left := textInPixelData(t, kept); len(left) != len(before) {
			t.Errorf("%s: -keep-jpeg-text left %d segments, the file had %d", name, len(left), len(before))
		}
		for _, s := range before {
			if !neededByADecoder(s) {
				withText++
				break
			}
		}
	}
	if withText == 0 {
		t.Error("no file of the corpus had a segment, so nothing was proved")
	}
}

// neededByADecoder says whether a segment is one RemoveJPEGText leaves in
// because a decoder reads it: the JFIF and Adobe headers, which say whether
// the components are YCbCr, and the HP color transform extension of JPEG-LS.
// None holds text.
func neededByADecoder(s anonymize.JPEGSegment) bool {
	for _, prefix := range []string{"JFIF\x00", "Adobe", "mrfx"} {
		if strings.HasPrefix(string(s.Data), prefix) {
			return true
		}
	}
	return false
}

// tryRead reads a file's transfer syntax and data set, or returns nil.
func tryRead(path string) (string, *dataset.Dataset) {
	f, err := os.Open(path)
	if err != nil {
		return "", nil
	}
	defer func() { _ = f.Close() }()
	df, ds, _, err := readForAnonymizing(f, anonymizeRead{whole: true})
	if err != nil || df.FileMetaInfo == nil {
		return "", nil
	}
	return df.FileMetaInfo.TransferSyntaxUID, ds
}

// writeVideoInstance writes a CT instance whose pixel data is in a video
// transfer syntax, whose segments are not searched.
func writeVideoInstance(t *testing.T, path string) {
	t.Helper()
	ds := dataset.NewDataset()
	ds.SetTransferSyntaxUID("1.2.840.10008.1.2.4.100")
	add := func(tg tag.Tag, vr dataelem.VR, value interface{}) {
		if err := ds.Add(dataelem.NewDataElement(tg, vr, value)); err != nil {
			t.Fatal(err)
		}
	}
	sopClass := "1.2.840.10008.5.1.4.1.1.2"
	add(tagSOPClassUID, dataelem.UI, sopClass)
	add(tagSOPInstanceUID, dataelem.UI, "1.2.826.0.1.3680043.10.511.9.8")
	add(tag.New(0x0008, 0x0060), dataelem.CS, "CT")
	add(tagPatientName, dataelem.PN, "Doe^John")
	add(tagStudyUID, dataelem.UI, testStudyUID)
	us := func(v byte) []byte { return []byte{v, 0} }
	add(tag.New(0x0028, 0x0002), dataelem.US, us(1))
	add(tag.New(0x0028, 0x0004), dataelem.CS, "MONOCHROME2")
	add(tag.New(0x0028, 0x0010), dataelem.US, us(4))
	add(tag.New(0x0028, 0x0011), dataelem.US, us(4))
	add(tag.New(0x0028, 0x0100), dataelem.US, us(8))
	add(tag.New(0x0028, 0x0101), dataelem.US, us(8))
	add(tag.New(0x0028, 0x0102), dataelem.US, us(7))
	add(tag.New(0x0028, 0x0103), dataelem.US, us(0))
	value, err := compress.EncapsulateFrames([][]byte{{0, 0, 1, 0xB3, 0, 0, 0, 0}}, 1, true)
	if err != nil {
		t.Fatal(err)
	}
	add(tag.New(0x7FE0, 0x0010), dataelem.OB, value)
	if err := writeDICOMFile(path, sopClass, "1.2.826.0.1.3680043.10.511.9.8", ds); err != nil {
		t.Fatal(err)
	}
}

// stderrOf runs f and returns what it wrote to the standard error.
func stderrOf(t *testing.T, f func()) string {
	t.Helper()
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	saved := os.Stderr
	os.Stderr = write
	done := make(chan string)
	go func() {
		b, _ := io.ReadAll(read)
		done <- string(b)
	}()
	f()
	os.Stderr = saved
	_ = write.Close()
	return <-done
}

// TestAnonymizeSaysWhatItDoesNotSearch proves a file whose pixel data is in a
// syntax not searched for text, video here, is reported on the standard error
// and written, and that -require-text-clean skips it instead; and that the two
// flags that contradict each other are refused.
func TestAnonymizeSaysWhatItDoesNotSearch(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in")
	if err := os.MkdirAll(in, 0o700); err != nil {
		t.Fatal(err)
	}
	writeVideoInstance(t, filepath.Join(in, "video.dcm"))

	out := filepath.Join(dir, "out")
	var err error
	msg := stderrOf(t, func() { err = runAnonymize(in, out) })
	if err != nil {
		t.Fatalf("%v: %s", err, msg)
	}
	if !strings.Contains(msg, "video.dcm") || !strings.Contains(msg, "1.2.840.10008.1.2.4.100") {
		t.Errorf("the standard error does not name the file and the syntax: %q", msg)
	}
	if _, err := os.Stat(filepath.Join(out, "video.dcm")); err != nil {
		t.Errorf("the file was not written: %v", err)
	}

	strict := filepath.Join(dir, "strict")
	msg = stderrOf(t, func() { err = runAnonymize("-require-text-clean", in, strict) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(msg, "skipped video.dcm") {
		t.Errorf("the standard error does not say the file was skipped: %q", msg)
	}
	if _, err := os.Stat(filepath.Join(strict, "video.dcm")); err == nil {
		t.Error("-require-text-clean wrote a file whose segments are not searched")
	}

	if err := runAnonymize("-keep-jpeg-text", "-require-text-clean", in, filepath.Join(dir, "both")); err == nil {
		t.Error("-keep-jpeg-text with -require-text-clean was accepted")
	}
}
