package cli

import (
	"bytes"
	"image"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
)

// TestConvertAnnotate: --annotate burns in the text Dataset.AnnotatePicture
// draws on the frame, and refuses a keyword it does not know.
func TestConvertAnnotate(t *testing.T) {
	in := filepath.Join(outsidetools.PydicomData(t), "CT_small.dcm")
	dir := t.TempDir()
	out := filepath.Join(dir, "ct.png")
	if err := runConvert(in, out, "--annotate", "patient,technique"); err != nil {
		t.Fatal(err)
	}
	ds, err := readImageDataset(in)
	if err != nil {
		t.Fatal(err)
	}
	want, err := ds.RenderFrame(0, &dataset.RenderOptions{Annotate: dataset.AnnotatePatient | dataset.AnnotateTechnique})
	if err != nil {
		t.Fatal(err)
	}
	gray, ok := want.(*image.Gray)
	if !ok {
		t.Fatalf("CT_small renders as %T", want)
	}
	if got := decodeGray(t, out); !bytes.Equal(got, gray.Pix) {
		t.Error("the picture is not RenderFrame's with the annotation")
	}
	plain := filepath.Join(dir, "plain.png")
	if err := runConvert(in, plain); err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(decodeGray(t, plain), decodeGray(t, out)) {
		t.Error("--annotate drew nothing")
	}
	if err := runConvert(in, filepath.Join(dir, "bad.png"), "--annotate", "doctor"); err == nil {
		t.Error("--annotate doctor was taken")
	}
}
