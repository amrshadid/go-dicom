package validate_test

import (
	"bytes"
	"encoding/binary"
	"sort"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/validate"
)

const (
	explicitLittle = "1.2.840.10008.1.2.1"
	jpegBaseline   = "1.2.840.10008.1.2.4.50"
	ctImage        = "1.2.840.10008.5.1.4.1.1.2"
)

// image is a 2x2 CT of 16-bit cells, 12 bits stored, with its UIDs, as the
// consistency rules want it.
func image(t *testing.T) *dataset.Dataset {
	t.Helper()
	ds := dataset.NewDataset()
	put(t, ds, tag.New(0x0008, 0x0016), dataelem.UI, []byte(ctImage))
	put(t, ds, tag.New(0x0008, 0x0018), dataelem.UI, []byte("1.2.3.4"))
	put(t, ds, tag.New(0x0020, 0x000D), dataelem.UI, []byte("1.2.3.1"))
	put(t, ds, tag.New(0x0020, 0x000E), dataelem.UI, []byte("1.2.3.2"))
	put(t, ds, tag.New(0x0020, 0x0052), dataelem.UI, []byte("1.2.3.3"))
	put(t, ds, tag.New(0x0028, 0x0002), dataelem.US, us(1))
	put(t, ds, tag.New(0x0028, 0x0004), dataelem.CS, []byte("MONOCHROME2 "))
	put(t, ds, tag.New(0x0028, 0x0010), dataelem.US, us(2))
	put(t, ds, tag.New(0x0028, 0x0011), dataelem.US, us(2))
	put(t, ds, tag.New(0x0028, 0x0100), dataelem.US, us(16))
	put(t, ds, tag.New(0x0028, 0x0101), dataelem.US, us(12))
	put(t, ds, tag.New(0x0028, 0x0102), dataelem.US, us(11))
	put(t, ds, tag.New(0x7FE0, 0x0010), dataelem.OW, make([]byte, 8))
	return ds
}

// item is an item of encapsulated Pixel Data holding value.
func item(value []byte) []byte {
	b := binary.LittleEndian.AppendUint16(nil, 0xFFFE)
	b = binary.LittleEndian.AppendUint16(b, 0xE000)
	b = binary.LittleEndian.AppendUint32(b, uint32(len(value)))
	return append(b, value...)
}

func consistencyFindings(t *testing.T, ds *dataset.Dataset, opts validate.Options) []string {
	t.Helper()
	r, err := validate.DatasetWithOptions(ds, "", opts)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, f := range r.Findings {
		if f.Rule == validate.RuleConsistency {
			out = append(out, f.Severity.String()+" "+f.Path+" "+f.Reference)
		}
	}
	sort.Strings(out)
	return out
}

// Each rule between attributes is reported once, for the attribute and with
// the section that states it, and not when the attributes agree. With
// SkipConsistency, none is.
func TestTheRulesBetweenAttributesAreChecked(t *testing.T) {
	meta := &validate.FileMeta{MediaStorageSOPClassUID: ctImage, MediaStorageSOPInstanceUID: "1.2.3.4",
		TransferSyntaxUID: explicitLittle}
	cases := []struct {
		name   string
		change func(ds *dataset.Dataset, m *validate.FileMeta)
		want   []string
	}{
		{"an image whose attributes agree", func(*dataset.Dataset, *validate.FileMeta) {}, nil},
		{"Bits Allocated 12", func(ds *dataset.Dataset, _ *validate.FileMeta) {
			put(t, ds, tag.New(0x0028, 0x0100), dataelem.US, us(12))
			put(t, ds, tag.New(0x7FE0, 0x0010), dataelem.OW, make([]byte, 6))
		}, []string{"error (0028,0100) PS3.5 8.1.1"}},
		{"Bits Stored 17 and High Bit 11", func(ds *dataset.Dataset, _ *validate.FileMeta) {
			put(t, ds, tag.New(0x0028, 0x0101), dataelem.US, us(17))
		}, []string{"error (0028,0101) PS3.5 8.1.1", "error (0028,0102) PS3.5 8.1.1"}},
		{"three samples of MONOCHROME2", func(ds *dataset.Dataset, _ *validate.FileMeta) {
			put(t, ds, tag.New(0x0028, 0x0002), dataelem.US, us(3))
			put(t, ds, tag.New(0x7FE0, 0x0010), dataelem.OW, make([]byte, 24))
		}, []string{"error (0028,0002) PS3.3 C.7.6.3.1.2"}},
		{"Pixel Data two bytes short", func(ds *dataset.Dataset, _ *validate.FileMeta) {
			put(t, ds, tag.New(0x7FE0, 0x0010), dataelem.OW, make([]byte, 6))
		}, []string{"error (7FE0,0010) PS3.5 8.1.1, PS3.5 3.10"}},
		{"Pixel Data two bytes long", func(ds *dataset.Dataset, _ *validate.FileMeta) {
			put(t, ds, tag.New(0x7FE0, 0x0010), dataelem.OW, make([]byte, 10))
		}, []string{"error (7FE0,0010) PS3.5 8.1.1, PS3.5 3.10"}},
		{"encapsulated Pixel Data of VR OW, with one offset for two frames", func(ds *dataset.Dataset, m *validate.FileMeta) {
			m.TransferSyntaxUID = jpegBaseline
			put(t, ds, tag.New(0x0028, 0x0008), dataelem.IS, []byte("2 "))
			put(t, ds, tag.New(0x7FE0, 0x0010), dataelem.OW, append(item(make([]byte, 4)), item([]byte{0xFF, 0xD8})...))
		}, []string{"error (7FE0,0010) PS3.5 8.2", "error (7FE0,0010) PS3.5 A.4"}},
		{"encapsulated Pixel Data with an empty Basic Offset Table", func(ds *dataset.Dataset, m *validate.FileMeta) {
			m.TransferSyntaxUID = jpegBaseline
			put(t, ds, tag.New(0x7FE0, 0x0010), dataelem.OB, append(item(nil), item([]byte{0xFF, 0xD8})...))
		}, nil},
		{"a Media Storage SOP Instance UID of another instance", func(_ *dataset.Dataset, m *validate.FileMeta) {
			m.MediaStorageSOPInstanceUID = "1.2.3.5"
		}, []string{"error (0002,0003) PS3.10 7.1"}},
		{"a Media Storage SOP Class UID of another class", func(_ *dataset.Dataset, m *validate.FileMeta) {
			m.MediaStorageSOPClassUID = "1.2.840.10008.5.1.4.1.1.4"
		}, []string{"error (0002,0002) PS3.10 7.1"}},
		{"a series with the study's UID", func(ds *dataset.Dataset, _ *validate.FileMeta) {
			put(t, ds, tag.New(0x0020, 0x000E), dataelem.UI, []byte("1.2.3.1"))
		}, []string{"error (0020,000D) PS3.5 9"}},
		{"a frame of reference with the study's UID", func(ds *dataset.Dataset, _ *validate.FileMeta) {
			put(t, ds, tag.New(0x0020, 0x0052), dataelem.UI, []byte("1.2.3.1"))
		}, []string{"error (0020,000D) PS3.5 9"}},
	}
	for _, c := range cases {
		ds, m := image(t), *meta
		c.change(ds, &m)
		got := consistencyFindings(t, ds, validate.Options{FileMeta: &m})
		if strings.Join(got, "; ") != strings.Join(c.want, "; ") {
			t.Errorf("%s: %v; want %v", c.name, got, c.want)
		}
		if got := consistencyFindings(t, ds, validate.Options{FileMeta: &m, SkipConsistency: true}); len(got) != 0 {
			t.Errorf("%s, with SkipConsistency: %v", c.name, got)
		}
	}
}

// The Basic Offset Table of encapsulated Pixel Data left in the file is read
// from Options.Values; without them it is not checked.
func TestTheBasicOffsetTableIsReadFromTheFile(t *testing.T) {
	file := append([]byte("prefix.."), append(item(make([]byte, 12)), item([]byte{0xFF, 0xD8})...)...)
	ds := image(t)
	ds.Remove(tag.New(0x7FE0, 0x0010))
	if err := ds.Add(dataelem.NewDataElement(tag.New(0x7FE0, 0x0010), dataelem.OB,
		dataelem.ValueInFile{Offset: 8, Length: int64(len(file) - 8)})); err != nil {
		t.Fatal(err)
	}
	meta := &validate.FileMeta{MediaStorageSOPClassUID: ctImage, MediaStorageSOPInstanceUID: "1.2.3.4",
		TransferSyntaxUID: jpegBaseline}
	if got := consistencyFindings(t, ds, validate.Options{FileMeta: meta, Values: bytes.NewReader(file)}); strings.Join(got, "") != "error (7FE0,0010) PS3.5 A.4" {
		t.Errorf("with the file: %v", got)
	}
	if got := consistencyFindings(t, ds, validate.Options{FileMeta: meta}); len(got) != 0 {
		t.Errorf("without it: %v", got)
	}
}
