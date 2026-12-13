package network_test

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/sequence"
)

// explicitLE encodes one element in Explicit VR Little Endian; length -1
// is undefined, and content is then followed by a Sequence Delimitation Item.
func explicitLE(group, elem uint16, vr string, content []byte, undefined bool) []byte {
	var b bytes.Buffer
	_ = binary.Write(&b, binary.LittleEndian, []uint16{group, elem})
	long := strings.Contains("OB OD OF OL OV OW SQ SV UC UN UR UT UV", vr)
	b.WriteString(vr)
	switch {
	case undefined:
		b.Write([]byte{0, 0})
		_ = binary.Write(&b, binary.LittleEndian, uint32(0xFFFFFFFF))
	case long:
		b.Write([]byte{0, 0})
		_ = binary.Write(&b, binary.LittleEndian, uint32(len(content)))
	default:
		_ = binary.Write(&b, binary.LittleEndian, uint16(len(content)))
	}
	b.Write(content)
	if undefined {
		_ = binary.Write(&b, binary.LittleEndian, []uint32{0xE0DDFFFE, 0})
	}
	return b.Bytes()
}

// delimitedItem is an item of undefined length holding body.
func delimitedItem(body []byte) []byte {
	var b bytes.Buffer
	_ = binary.Write(&b, binary.LittleEndian, []uint32{0xE000FFFE, 0xFFFFFFFF})
	b.Write(body)
	_ = binary.Write(&b, binary.LittleEndian, []uint32{0xE00DFFFE, 0})
	return b.Bytes()
}

// implicitLE encodes one element in Implicit VR Little Endian.
func implicitLE(group, elem uint16, value []byte) []byte {
	var b bytes.Buffer
	_ = binary.Write(&b, binary.LittleEndian, []uint16{group, elem})
	_ = binary.Write(&b, binary.LittleEndian, uint32(len(value)))
	b.Write(value)
	return b.Bytes()
}

// describe lists a data set as "tag VR value-bytes", items indented, with
// the length form each was read with where the data set knows it.
func describe(ds *dataset.Dataset, indent string, out *[]string) {
	for _, e := range ds.ElementsInTagOrder() {
		t, _ := e.Tag()
		form := ""
		if _, vr, undefined, ok := e.Original(); ok {
			form = fmt.Sprintf(" written %s undefined=%v", vr, undefined)
		}
		if seq, ok := e.GetValue().(*sequence.Sequence); ok {
			*out = append(*out, fmt.Sprintf("%s%s %s%s", indent, t, e.GetVR(), form))
			for _, it := range seq.Items() {
				item := it.(*dataset.Dataset)
				itemForm := ""
				if src, ok := item.SourceEncoding(); ok {
					itemForm = fmt.Sprintf(" undefined=%v", src.UndefinedLength)
				}
				*out = append(*out, indent+"  item"+itemForm)
				describe(item, indent+"    ", out)
			}
			continue
		}
		b, _ := e.GetValue().([]byte)
		*out = append(*out, fmt.Sprintf("%s%s %s %q%s", indent, t, e.GetVR(), b, form))
	}
}

// TestNetworkDecoderAgainstTheFileReader decodes one Explicit VR Little
// Endian data set with network.DecodeDataset and with the file reader, and
// holds them to the same result. The network decoder had a parser of its
// own, which kept text as sent, a sequence's length form and UN nowhere, and
// recorded no source encoding, so a storage SCP keeping an instance as
// received (WriteOptions.Preserve) wrote a normalized one. It is the file
// reader's parser now: the same elements, VRs, decoded text and length
// forms, and a source encoding a preserve write keeps.
func TestNetworkDecoderAgainstTheFileReader(t *testing.T) {
	body := bytes.Join([][]byte{
		explicitLE(0x0008, 0x0005, "CS", []byte("ISO_IR 100"), false),
		explicitLE(0x0008, 0x1030, "UN", []byte("CHEST "), false),
		explicitLE(0x0008, 0x2218, "SQ", delimitedItem(explicitLE(0x0008, 0x0100, "SH", []byte("T-D1100 "), false)), true),
		explicitLE(0x0009, 0x0010, "LO", []byte("ACME 1.0"), false),
		explicitLE(0x0009, 0x1010, "UN", delimitedItem(implicitLE(0x0009, 0x1001, []byte("inner text"))), true),
		explicitLE(0x0010, 0x0010, "PN", []byte("M\xfcller^J\xf6rg "), false),
	}, nil)
	const syntax = "1.2.840.10008.1.2.1"

	fromNetwork, err := network.DecodeDataset(body, syntax)
	if err != nil {
		t.Fatal(err)
	}
	header, err := filewriter.EncodeFileHeader(&filewriter.FileMetaInfo{
		MediaStorageSOPClassUID: "1.2.3", MediaStorageSOPInstanceUID: "1.2.3.4", TransferSyntaxUID: syntax,
	})
	if err != nil {
		t.Fatal(err)
	}
	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(append(header, body...))))
	if err != nil {
		t.Fatal(err)
	}
	fromFile := df.GetDataset()

	var received, file []string
	describe(fromNetwork, "", &received)
	describe(fromFile, "", &file)
	t.Logf("network decoder:\n%s", strings.Join(received, "\n"))
	t.Logf("file reader:\n%s", strings.Join(file, "\n"))

	if _, ok := fromNetwork.SourceEncoding(); !ok {
		t.Error("the network decoder records no source encoding; preserve mode cannot keep what it read")
	}
	if _, ok := fromFile.SourceEncoding(); !ok {
		t.Error("the file reader records no source encoding")
	}
	if a, b := strings.Join(received, "\n"), strings.Join(file, "\n"); a != b {
		t.Errorf("the two read the data set differently:\nnetwork decoder:\n%s\nfile reader:\n%s", a, b)
	}
	// What the old network parser lost, each read as the file reader reads it.
	for _, want := range []string{
		`(0008,0005) CS "ISO_IR 192" written CS undefined=false`,
		`(0008,1030) LO "CHEST " written UN undefined=false`,
		`(0010,0010) PN "Müller^Jörg " written PN undefined=false`,
		`(0008,2218) SQ written SQ undefined=true`,
		`(0009,1010) SQ written UN undefined=true`,
	} {
		if !slices.Contains(received, want) {
			t.Errorf("the network decoder did not read %s", want)
		}
	}
}
