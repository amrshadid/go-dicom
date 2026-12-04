package filereader_test

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
)

// longExplicit is an explicit VR element in the long form OB, OW and SQ take:
// two reserved bytes and a four-byte length.
func longExplicit(group, element uint16, vr string, value []byte) []byte {
	var b bytes.Buffer
	le16(&b, group)
	le16(&b, element)
	b.WriteString(vr)
	b.Write([]byte{0, 0})
	le32(&b, uint32(len(value)))
	b.Write(value)
	return b.Bytes()
}

// lutItemBody is the body of a Modality or VOI LUT Sequence item: a LUT
// Descriptor of entries entries, 16 bits each, and the LUT Data.
func lutItemBody(implicit bool, entries int) []byte {
	descriptor := make([]byte, 6)
	binary.LittleEndian.PutUint16(descriptor[0:], uint16(entries))
	binary.LittleEndian.PutUint16(descriptor[4:], 16)
	data := make([]byte, 2*entries)
	for i := range entries {
		binary.LittleEndian.PutUint16(data[2*i:], uint16(i*3))
	}
	if implicit {
		return append(implicitElement(0x0028, 0x3002, descriptor), implicitElement(0x0028, 0x3006, data)...)
	}
	return append(explicitElement(0x0028, 0x3002, "US", descriptor), longExplicit(0x0028, 0x3006, "OW", data)...)
}

// lutSequence is a defined-length LUT sequence of one item.
func lutSequence(implicit bool, element uint16, entries int) []byte {
	var item bytes.Buffer
	le16(&item, 0xFFFE)
	le16(&item, 0xE000)
	body := lutItemBody(implicit, entries)
	le32(&item, uint32(len(body)))
	item.Write(body)
	if implicit {
		return implicitElement(0x0028, element, item.Bytes())
	}
	return longExplicit(0x0028, element, "SQ", item.Bytes())
}

// iccProfileBytes is the smallest value ICCProfile accepts: a 132-byte
// header saying so, with "acsp" at 36.
func iccProfileBytes() []byte {
	p := make([]byte, 132)
	binary.BigEndian.PutUint32(p, 132)
	copy(p[36:], "acsp")
	return p
}

// TestSkipBulkDataKeepsWhatARendererNeeds: with SkipBulkData set, the ICC
// Profile (0028,2000) and the LUT Data (0028,3006) of the Modality and VOI
// LUT Sequences are read whenever BulkDataThreshold is at least their length,
// and left in the file when it is less. LUT Data the file gives as US, and
// LUT Data of an implicit VR file (whose dictionary VR is "US or OW"), are
// never bulk and are read at any threshold.
func TestSkipBulkDataKeepsWhatARendererNeeds(t *testing.T) {
	const entries = 256 // LUT Data of 512 bytes
	const lutBytes, iccBytes = 2 * entries, 132

	build := func(implicit bool) []byte {
		var ds bytes.Buffer
		if implicit {
			ds.Write(implicitElement(0x0028, 0x2000, iccProfileBytes()))
		} else {
			ds.Write(longExplicit(0x0028, 0x2000, "OB", iccProfileBytes()))
		}
		ds.Write(lutSequence(implicit, 0x3000, entries))
		ds.Write(lutSequence(implicit, 0x3010, entries))
		syntax := "1.2.840.10008.1.2.1"
		if implicit {
			syntax = "1.2.840.10008.1.2"
		}
		return buildFile(syntax, ds.Bytes(), false)
	}

	for _, c := range []struct {
		name              string
		implicit          bool
		threshold         uint32
		wantICC, wantLUTs bool
	}{
		{"explicit, threshold above both", false, 1 << 20, true, true},
		{"explicit, threshold exactly the LUT Data", false, lutBytes, true, true},
		{"explicit, threshold below the LUT Data", false, lutBytes - 1, true, false},
		{"explicit, threshold below both", false, iccBytes - 1, false, false},
		{"explicit, default threshold 0", false, 0, false, false},
		// Implicit VR: ICC Profile is OB in the dictionary, so it follows the
		// threshold; LUT Data is "US or OW", so it is always read.
		{"implicit, threshold above both", true, 1 << 20, true, true},
		{"implicit, default threshold 0", true, 0, false, true},
	} {
		df, err := filereader.ReadDICOMFileWithOptions(
			filebase.NewFileReader(bytes.NewReader(build(c.implicit))),
			filereader.ReadOptions{SkipBulkData: true, BulkDataThreshold: c.threshold})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		ds := df.GetDataset()

		profile, err := ds.ICCProfile()
		if gotICC := err == nil && len(profile) == iccBytes; gotICC != c.wantICC {
			t.Errorf("%s: ICC Profile read %v, want %v (%d bytes, %v)", c.name, gotICC, c.wantICC, len(profile), err)
		}
		modality, errM := ds.GetModalityLUT()
		voi, errV := ds.GetVOILUTSequence()
		gotModality := errM == nil && len(modality.LUTData) == entries
		gotVOI := errV == nil && len(voi.LUTData) == entries
		if gotModality != c.wantLUTs || gotVOI != c.wantLUTs {
			t.Errorf("%s: Modality LUT Data read %v (%v), VOI LUT Data read %v (%v), want %v",
				c.name, gotModality, errM, gotVOI, errV, c.wantLUTs)
		}
	}
}
