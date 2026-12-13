package dscodec_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/internal/dscodec"
	"github.com/amrshadid/go-dicom/internal/fuzzseed"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
)

// The codec is what every DIMSE data set goes through, and it had no tests of
// its own: it was tested through network's wrappers, on data sets that
// package builds. These tests hold it to real files. The corpus is not
// vendored; set GODICOM_PYDICOM_DATA to pydicom's test_files directory.

// The four syntaxes whose data set encoding differs (PS3.5 A.1-A.5); every
// compressed syntax lays the data set out as Explicit VR Little Endian.
var nativeSyntaxes = []string{
	uid.ImplicitVRLittleEndian().String(),
	uid.ExplicitVRLittleEndian().String(),
	uid.BigEndianTransferSyntax().String(),
	uid.MustTransferSyntaxUID("DeflatedExplicitVRLittleEndian"),
}

// corpusFiles returns pydicom's corpus files, or skips.
func corpusFiles(t *testing.T) []string {
	t.Helper()
	dir := os.Getenv("GODICOM_PYDICOM_DATA")
	if dir == "" {
		t.Skip("set GODICOM_PYDICOM_DATA to pydicom's test_files directory to run this")
	}
	paths, _ := filepath.Glob(filepath.Join(dir, "*.dcm"))
	more, _ := filepath.Glob(filepath.Join(dir, "*", "*.dcm"))
	paths = append(paths, more...)
	if len(paths) == 0 {
		t.Fatalf("no .dcm files under %s", dir)
	}
	return paths
}

// readCorpusFile reads one corpus file to its data set, without File Meta
// Information, which never travels in a data set body. ok is false for a file
// the reader refuses: the corpus holds deliberately broken files, and their
// reading is filereader's to test, not the codec's.
func readCorpusFile(t *testing.T, path string) (*dataset.Dataset, string, bool) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(f))
	if err != nil {
		return nil, "", false
	}
	ds := df.GetDataset()
	ts := ds.TransferSyntaxUID()
	for _, t := range ds.Tags() {
		if t.Group() == 0x0002 {
			ds.Remove(t)
		}
	}
	return ds, ts, true
}

// Every corpus file the reader accepts is encoded in each syntax it can be
// sent in, decoded, and encoded again. The second encoding must be the first
// byte for byte, and the decoded data set must hold the elements of the
// original with the same values: a codec that dropped, reordered or altered
// an element, or read back a different layout from the one it wrote, fails
// here. A file with encapsulated Pixel Data is sent only in its own syntax,
// since fragments cannot be described as native pixels (PS3.5 A.4).
func TestCorpusRoundTrip(t *testing.T) {
	ctx := context.Background()
	files := corpusFiles(t)
	tested := 0
	for _, path := range files {
		name, _ := filepath.Rel(os.Getenv("GODICOM_PYDICOM_DATA"), path)
		ds, fileTS, ok := readCorpusFile(t, path)
		if !ok {
			continue
		}
		syntaxes := nativeSyntaxes
		if compress.IsEncapsulated(fileTS) {
			syntaxes = []string{fileTS}
		}
		for _, ts := range syntaxes {
			first, err := dscodec.Encode(ds, ts)
			if err != nil {
				// A value the syntax cannot carry (a private element of unknown
				// VR in Big Endian, an odd-length value) is refused, not
				// corrupted; refusing it is the codec's answer, not a defect.
				t.Logf("%s in %s: encode refused: %v", name, ts, err)
				continue
			}
			decoded, err := dscodec.Decode(ctx, first, ts)
			if err != nil {
				t.Errorf("%s in %s: decoding what Encode wrote: %v", name, ts, err)
				continue
			}
			second, err := dscodec.Encode(decoded, ts)
			if err != nil {
				t.Errorf("%s in %s: encoding the decoded data set: %v", name, ts, err)
				continue
			}
			if !bytes.Equal(first, second) {
				t.Errorf("%s in %s: the second encoding differs from the first (%d and %d bytes, first difference at %d)",
					name, ts, len(first), len(second), firstDifference(first, second))
			}
			sameElements(t, name+" in "+ts, ds, decoded)
			tested++
		}
	}
	if tested == 0 {
		t.Fatal("no corpus file was round-tripped")
	}
	t.Logf("%d file and syntax pairs round-tripped from %d files", tested, len(files))
}

// sameElements reports an element of want missing from got, or holding a
// value the wire carries differently. Values are compared as written, padded
// to even length (PS3.5 7.1.1): the reader holds a value without its padding
// and the codec keeps what it receives, so "A" and "A " are one value on the
// wire. Sequences hold no bytes of their own; they are compared through the
// byte check of the whole encoding, and only their presence is checked here.
func sameElements(t *testing.T, what string, want, got *dataset.Dataset) {
	t.Helper()
	for _, tg := range want.Tags() {
		w, _ := want.Get(tg)
		g, ok := got.Get(tg)
		if !ok {
			t.Errorf("%s: %s is missing after the round trip", what, tg)
			continue
		}
		wb, wok := w.Bytes()
		gb, gok := g.Bytes()
		if wok != gok || !bytes.Equal(dataelem.PadToEven(w.GetVR(), wb), dataelem.PadToEven(w.GetVR(), gb)) {
			t.Errorf("%s: %s changed in the round trip: %q became %q", what, tg, head(wb), head(gb))
		}
	}
	if want.Length() != got.Length() {
		t.Errorf("%s: %d elements became %d", what, want.Length(), got.Length())
	}
}

// head shortens a value for a failure message.
func head(b []byte) []byte {
	if len(b) > 32 {
		return b[:32]
	}
	return b
}

// firstDifference is the offset of the first byte a and b differ at.
func firstDifference(a, b []byte) int {
	for i := range min(len(a), len(b)) {
		if a[i] != b[i] {
			return i
		}
	}
	return min(len(a), len(b))
}

// An element in group FFFE that is not an item or a delimiter is read with
// the header of the group, a 4-byte length and no VR (PS3.5 7.5), since the
// reader cannot tell it from an item before it has read it. The writer gave
// it a VR, so a data set a peer sent with one was forwarded in a form that
// read back as a length of "UN\0\0" (FuzzDecode found it). filewriter had
// the same defect and writes the group so already.
func TestGroupFFFEElementIsWrittenAsItIsRead(t *testing.T) {
	ctx := context.Background()
	ts := uid.ExplicitVRLittleEndian().String()
	in := []byte{0xFE, 0xFF, 0x30, 0x30, 4, 0, 0, 0, 'a', 'b', 'c', 'd'} // (FFFE,3030), 4 bytes
	ds, err := dscodec.Decode(ctx, in, ts)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	out, err := dscodec.Encode(ds, ts)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !bytes.Equal(out, in) {
		t.Fatalf("Encode wrote % x, want % x", out, in)
	}
	again, err := dscodec.Decode(ctx, out, ts)
	if err != nil {
		t.Fatalf("decoding what Encode wrote: %v", err)
	}
	e, ok := again.Get(tag.New(0xFFFE, 0x3030))
	if b, _ := e.Bytes(); !ok || string(b) != "abcd" {
		t.Fatalf("(FFFE,3030) read back as %q", b)
	}
}

// Decode and DecodeUNSequence read what an unauthenticated peer sends, before
// any handler sees it. They may refuse anything; they must not panic, hang or
// allocate without bound, and what Decode accepts must encode again and read
// back the same. network's FuzzDecodeDataset reaches Decode through the
// network wrapper; this target is the codec's own, seeded from the
// repository's small files.
//
//	go test ./internal/dscodec/ -run=Fuzz -fuzz=FuzzDecode -fuzztime=60s
func FuzzDecode(f *testing.F) {
	// The small files the repository holds, as data set bodies in each
	// syntax: real structure (sequences, private elements, LUTs, a KOS
	// content tree) for the fuzzer to start from.
	for _, file := range fuzzseed.Files(64<<10, "../../dataset/testdata/lut/*.dcm", "../../sr/testdata/*.dcm") {
		df, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(file)))
		if err != nil {
			continue
		}
		ds := df.GetDataset()
		for _, tg := range ds.Tags() {
			if tg.Group() == 0x0002 {
				ds.Remove(tg)
			}
		}
		for i, ts := range nativeSyntaxes {
			if b, err := dscodec.Encode(ds, ts); err == nil {
				f.Add(b, i)
			}
		}
	}
	// A data set with a sequence and an item of undefined length, in
	// Explicit VR Little Endian: the nesting is where a reader goes wrong.
	f.Add([]byte{
		0x08, 0x00, 0x15, 0x11, 'S', 'Q', 0, 0, 0xFF, 0xFF, 0xFF, 0xFF, // (0008,1115) SQ, undefined
		0xFE, 0xFF, 0x00, 0xE0, 0xFF, 0xFF, 0xFF, 0xFF, // item, undefined
		0x08, 0x00, 0x50, 0x11, 'U', 'I', 4, 0, '1', '.', '2', 0, // (0008,1150) UI
		0xFE, 0xFF, 0x0D, 0xE0, 0, 0, 0, 0, // item delimitation
		0xFE, 0xFF, 0xDD, 0xE0, 0, 0, 0, 0, // sequence delimitation
	}, 1)
	f.Add([]byte{}, 0)
	f.Fuzz(func(t *testing.T, data []byte, syntaxIndex int) {
		ts := nativeSyntaxes[uint(syntaxIndex)%uint(len(nativeSyntaxes))]
		decoded, err := dscodec.Decode(context.Background(), data, ts)
		if err != nil {
			return
		}
		if decoded == nil {
			t.Fatal("Decode returned no data set and no error")
		}
		first, err := dscodec.Encode(decoded, ts)
		if err != nil {
			return
		}
		again, err := dscodec.Decode(context.Background(), first, ts)
		if err != nil {
			t.Fatalf("what Encode wrote does not decode: %v", err)
		}
		second, err := dscodec.Encode(again, ts)
		if err != nil {
			t.Fatalf("the decoded encoding does not encode: %v", err)
		}
		if !bytes.Equal(first, second) {
			t.Fatalf("encode, decode, encode is not stable: %d and %d bytes", len(first), len(second))
		}
	})
}

// FuzzDecodeUNSequence feeds the strict reader of a UN value held as items
// (PS3.5 6.2.2). It may refuse anything; it must not panic or hang.
//
//	go test ./internal/dscodec/ -run=Fuzz -fuzz=FuzzDecodeUNSequence -fuzztime=60s
func FuzzDecodeUNSequence(f *testing.F) {
	f.Add([]byte{
		0xFE, 0xFF, 0x00, 0xE0, 12, 0, 0, 0, // item, 12 bytes
		0x08, 0x00, 0x50, 0x11, 4, 0, 0, 0, '1', '.', '2', 0, // (0008,1150), implicit
	})
	f.Add([]byte{
		0xFE, 0xFF, 0x00, 0xE0, 0xFF, 0xFF, 0xFF, 0xFF, // item, undefined
		0xFE, 0xFF, 0x0D, 0xE0, 0, 0, 0, 0, // item delimitation
		0xFE, 0xFF, 0xDD, 0xE0, 0, 0, 0, 0, // sequence delimitation
	})
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		seq, err := dscodec.DecodeUNSequence(context.Background(), data)
		if err == nil && seq == nil {
			t.Fatal("DecodeUNSequence returned no sequence and no error")
		}
	})
}

// TestDecodeRefusesADataSetEndingInsideAnElement holds Decode to the old
// parser's refusal: a message's data set arrives whole, so one that ends
// inside an element is not in the syntax stated. A private syntax encoded
// big endian, read as Explicit VR Little Endian, is one; the file reader
// would keep what came before (here nothing) and warn.
func TestDecodeRefusesADataSetEndingInsideAnElement(t *testing.T) {
	// (0010,0020) LO "PRIV", Implicit VR Big Endian.
	body := []byte{0x00, 0x10, 0x00, 0x20, 0x00, 0x00, 0x00, 0x04, 'P', 'R', 'I', 'V'}
	if ds, err := dscodec.Decode(context.Background(), body, "1.2.840.113619.5.2"); err == nil {
		t.Errorf("decoded %d elements from a data set that is not in the syntax stated", ds.Length())
	}
}
