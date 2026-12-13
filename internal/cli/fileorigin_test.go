package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/tag"
)

// withOrigin gives meta what a file's meta says about where it came from:
// the three AE titles and Private Information (0002,0100/0102).
func withOrigin(meta *filewriter.FileMetaInfo) {
	meta.SourceApplicationEntityTitle = "MODALITY"
	meta.SendingApplicationEntityTitle = "SENDER"
	meta.ReceivingApplicationEntityTitle = "RECEIVER"
	meta.OtherElements = []*filewriter.DataElement{
		{Tag: tag.New(0x0002, 0x0100), VR: "UI", Value: []byte("1.2.3.4.5.6\x00"), Length: 12},
		{Tag: tag.New(0x0002, 0x0102), VR: "OB", Value: []byte{1, 2, 3, 4}, Length: 4},
	}
}

// originOf is what a written file's meta says of where it came from: the
// three AE titles, and whether it holds Private Information.
func originOf(t *testing.T, path string) (titles [3]string, private bool) {
	t.Helper()
	df, err := readInstance(path)
	if err != nil {
		t.Fatal(err)
	}
	if m := df.FileMetaInfo; m != nil {
		titles = [3]string{m.SourceApplicationEntityTitle, m.SendingApplicationEntityTitle, m.ReceivingApplicationEntityTitle}
	}
	return titles, hasMetaElement(df, 0x0100) && hasMetaElement(df, 0x0102)
}

func hasMetaElement(df *filereader.DICOMFile, element uint16) bool {
	for _, e := range df.MetaElements {
		if e != nil && e.Tag == tag.New(0x0002, element) {
			return true
		}
	}
	return false
}

var wantOrigin = [3]string{"MODALITY", "SENDER", "RECEIVER"}

// TestRewritesCarryTheFilesOrigin is C10c: the commands that write a data
// set they read and changed, or made from what they read, keep what the
// file meta said about where it came from (filewriter.MetaForDataset).
func TestRewritesCarryTheFilesOrigin(t *testing.T) {
	root := t.TempDir()
	in := filepath.Join(root, "in")
	if err := os.MkdirAll(in, 0o755); err != nil {
		t.Fatal(err)
	}
	writeClassicCT(t, in, 1)
	writeClassicCT(t, in, 2)

	t.Run("convert-multiframe", func(t *testing.T) {
		out := filepath.Join(root, "enhanced")
		if err := runConvertMultiframe("-to", "enhanced", in, out); err != nil {
			t.Fatal(err)
		}
		files, _ := filepath.Glob(filepath.Join(out, "*.dcm"))
		if len(files) != 1 {
			t.Fatalf("%d files, want 1", len(files))
		}
		if titles, private := originOf(t, files[0]); titles != wantOrigin || !private {
			t.Errorf("the converted instance's meta says %v, Private Information %v; want %v and true", titles, private, wantOrigin)
		}
	})

	t.Run("modify", func(t *testing.T) {
		out := filepath.Join(root, "modified.dcm")
		if err := runModify("-set", "PatientID=P2", filepath.Join(in, "1.dcm"), out); err != nil {
			t.Fatal(err)
		}
		if titles, private := originOf(t, out); titles != wantOrigin || !private {
			t.Errorf("the modified file's meta says %v, Private Information %v; want %v and true", titles, private, wantOrigin)
		}
	})
}

// TestAnonymizeLeavesTheFilesOriginBehind: a de-identified file does not
// say where its input came from. The AE titles name the nodes it passed
// through and Private Information is anyone's to fill, so anonymize clears
// them (filewriter.FileMetaInfo.StripOrigin), as the Basic Profile removes
// device identifiers and private attributes.
func TestAnonymizeLeavesTheFilesOriginBehind(t *testing.T) {
	root := t.TempDir()
	writeClassicCT(t, root, 1)
	out := filepath.Join(root, "anonymized.dcm")
	if err := runAnonymize(filepath.Join(root, "1.dcm"), out); err != nil {
		t.Fatal(err)
	}
	if titles, private := originOf(t, out); titles != ([3]string{}) || private {
		t.Errorf("the anonymized file's meta says %v, Private Information %v; want neither", titles, private)
	}
}
