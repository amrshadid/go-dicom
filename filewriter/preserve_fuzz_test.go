package filewriter_test

import (
	"bytes"
	"context"
	"slices"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/internal/fuzzseed"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
)

// paddedToEven says d is the one difference Preserve must make to a value that
// a file wrote with an odd length: the byte that makes it even (PS3.5 7.1.1),
// which the reader of an element of unknown VR cannot know to ignore.
func paddedToEven(d dataset.Difference) bool {
	if d.A == nil || d.B == nil || d.VRChanged {
		return false
	}
	a, okA := d.A.Bytes()
	b, okB := d.B.Bytes()
	return okA && okB && len(a)%2 == 1 && len(b) == len(a)+1 &&
		bytes.Equal(a, b[:len(a)]) && (b[len(a)] == 0 || b[len(a)] == ' ')
}

// repaired says d is where the reader repaired what it read, which Preserve
// writes conformant, so that the second read is of a different structure: an
// element the first read could not give a VR (an implicit element in an
// explicit VR data set, or a tag the dictionary lacks), whose text the
// second read decodes as it was not; an implicit element in an explicit VR
// data set whose dictionary entry offers a choice ("US or SS"), which the
// first read holds as the entry and the writer states as the one VR the data
// set settles it to (dataset.ResolveVR, PS3.5 6.2), with the same bytes; and
// the ISO_IR 192 declaration the reader adds over text it decoded from a
// guess.
func repaired(d dataset.Difference) bool {
	if d.A != nil && d.A.GetVR() == "" {
		return true
	}
	if d.A != nil && d.B != nil && dataelem.OffersVRChoice(string(d.A.GetVR())) &&
		slices.Contains(dataelem.VRChoices(string(d.A.GetVR())), string(d.B.GetVR())) {
		a, okA := d.A.Bytes()
		b, okB := d.B.Bytes()
		return okA && okB && bytes.Equal(a, b)
	}
	return d.Kind == dataset.DiffAdded && d.Tag == tag.New(0x0008, 0x0005)
}

// FuzzPreserveWrite fuzzes the writer that keeps what a file said
// (WriteOptions.Preserve): a file is read, written back with Preserve, and
// read again.
//
// The file is hostile, and the reader repairs some of what it finds, so the
// two reads may differ where the reader repaired; what must hold is that
// nothing panics, and that every element the second read finds is the one
// the first read found: Preserve never changes a value, a VR or an item it
// was not asked to. A group length (gggg,0000) is the exception that the
// writer makes on purpose: it counts the group as written (PS3.5 7.2), so a
// file whose group length was wrong is written right.
//
//	go test ./filewriter/ -run='^$' -fuzz='^FuzzPreserveWrite$' -fuzztime=60s
func FuzzPreserveWrite(f *testing.F) {
	f.Add(anyIODFile(f))
	f.Add(part10(f, "1.2.840.10008.1.2.1", nil))
	f.Add(part10(f, "1.2.840.10008.1.2", element(0x0010, 0x0010, "", []byte("Doe^John"))))
	f.Add(part10(f, "1.2.840.10008.1.2.2", nil))
	for _, data := range fuzzseed.Files(64<<10, "../dataset/testdata/lut/*.dcm", "../dataset/testdata/pixellayout/*.dcm",
		"../sr/testdata/*.dcm", "../cli/testdata/diff/repeats/*.dcm") {
		f.Add(data)
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<20 {
			return
		}
		first, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(data)))
		if err != nil || first == nil {
			return
		}
		var out bytes.Buffer
		err = filewriter.Write(context.Background(), &out, filewriter.MetaFromFile(first), first.GetDataset(),
			filewriter.WriteOptions{Preserve: true})
		if err != nil {
			return
		}
		second, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(out.Bytes())))
		if err != nil {
			t.Fatalf("the file Preserve wrote cannot be read: %v", err)
		}
		// A data set with no File Meta Information, or one that names no
		// syntax of the standard, has none to be read in: the reader guesses
		// one, and what it guesses is not what it guesses of what is written,
		// so only a file that says its syntax is compared.
		if !uid.IsTransferSyntax(first.GetDataset().TransferSyntaxUID()) {
			return
		}
		diffs := dataset.Diff(first.GetDataset(), second.GetDataset(), dataset.DiffOptions{IgnoreGroups: []uint16{0x0002}})
		for _, d := range diffs {
			if d.Tag.Element() == 0 || paddedToEven(d) || repaired(d) {
				continue
			}
			t.Errorf("%s %s: written and read back differs (VR changed %v, value changed %v) %s",
				d.Kind, d.Path, d.VRChanged, d.ValueChanged, d.Detail)
		}
	})
}
