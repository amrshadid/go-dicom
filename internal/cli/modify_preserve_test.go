package cli

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/tag"
)

// flatten lists the elements of a file as read, at every depth, with their
// value bytes, the VR written and the length form: what an edit must leave
// as it was.
func flatten(elements []*filereader.DataElementValue, prefix string, out map[string]string) {
	for _, e := range elements {
		key := prefix + e.Tag.String()
		out[key] = fmt.Sprintf("%s %v %q", e.WrittenVR, e.UndefinedLength, e.Value)
		for i, item := range e.Items {
			out[fmt.Sprintf("%s[%d]", key, i)] = fmt.Sprint(item.DeclaredLength == filereader.UndefinedLength)
			flatten(item.Elements, fmt.Sprintf("%s[%d].", key, i), out)
		}
	}
}

// TestModifyChangesOnlyWhatItEdits is the archive operator's expectation,
// and what dcmodify does: inserting one attribute into a corpus file leaves
// every other element as it was, its text in the character set the file
// declared, its sequences and items in their length forms, a UN still UN.
// modify re-declared ISO_IR 192 and rewrote every sequence's length.
func TestModifyChangesOnlyWhatItEdits(t *testing.T) {
	dir := outsidetools.PydicomDataDir()
	if dir == "" {
		t.Skip("set GODICOM_PYDICOM_DATA to pydicom's test_files directory to run this")
	}
	for _, name := range []string{"CT_small.dcm", "reportsi.dcm", "UN_sequence.dcm", "waveform_ecg.dcm", "liver_1frame.dcm"} {
		t.Run(name, func(t *testing.T) {
			in := filepath.Join(dir, name)
			out := filepath.Join(t.TempDir(), name)
			if err := runModify("-insert", "(0008,1030)=X", in, out); err != nil {
				t.Fatal(err)
			}
			before, err := readInstance(in)
			if err != nil {
				t.Fatal(err)
			}
			after, err := readInstance(out)
			if err != nil {
				t.Fatal(err)
			}
			a, b := map[string]string{}, map[string]string{}
			flatten(before.DataElements, "", a)
			flatten(after.DataElements, "", b)
			edited := tag.New(0x0008, 0x1030).String()
			for key, was := range a {
				if key == edited {
					continue
				}
				if now, ok := b[key]; !ok {
					t.Errorf("%s was lost", key)
				} else if now != was {
					t.Errorf("%s was %s and is %s", key, was, now)
				}
			}
			if v := b[edited]; !strings.HasSuffix(v, `"X "`) {
				t.Errorf("%s is %s, want X", edited, v)
			}
			if len(b) != len(a) && len(b) != len(a)+1 {
				t.Errorf("%d elements before, %d after", len(a), len(b))
			}
			if !bytes.Equal(before.Preamble, after.Preamble) {
				t.Error("the preamble was not kept")
			}
		})
	}
}

// TestAnonymizeKeepsTheDeclaredCharacterSet: anonymize writes what it does
// not replace as it was read, so a Latin-1 file stays Latin-1 and its
// untouched sequences keep their length forms.
func TestAnonymizeKeepsTheDeclaredCharacterSet(t *testing.T) {
	dir := outsidetools.PydicomDataDir()
	if dir == "" {
		t.Skip("set GODICOM_PYDICOM_DATA to pydicom's test_files directory to run this")
	}
	out := filepath.Join(t.TempDir(), "anon.dcm")
	if err := runAnonymize(filepath.Join(dir, "CT_small.dcm"), out); err != nil {
		t.Fatal(err)
	}
	df, err := readInstance(out)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range df.DataElements {
		if e.Tag == tag.New(0x0008, 0x0005) && strings.TrimSpace(string(e.Value)) != "ISO_IR 100" {
			t.Errorf("Specific Character Set is %q, want the file's ISO_IR 100", e.Value)
		}
	}
}
