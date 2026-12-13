package cli

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

// oddGroupFile is a file in the given transfer syntax holding a private
// creator in each of the odd groups next to the repeating groups (50xx),
// (60xx) and (7Fxx), and an even overlay group that does repeat.
func oddGroupFile(t *testing.T, explicit bool) string {
	t.Helper()
	element := func(group, elem uint16, vr string, value []byte) []byte {
		out := binary.LittleEndian.AppendUint16(nil, group)
		out = binary.LittleEndian.AppendUint16(out, elem)
		if explicit {
			out = append(out, vr...)
			out = binary.LittleEndian.AppendUint16(out, uint16(len(value)))
		} else {
			out = binary.LittleEndian.AppendUint32(out, uint32(len(value)))
		}
		return append(out, value...)
	}
	syntax := "1.2.840.10008.1.2\x00"
	if explicit {
		syntax = "1.2.840.10008.1.2.1\x00"
	}

	var meta bytes.Buffer
	meta.Write([]byte{0x02, 0x00, 0x10, 0x00, 'U', 'I', byte(len(syntax)), 0})
	meta.WriteString(syntax)

	var f bytes.Buffer
	f.Write(make([]byte, 128))
	f.WriteString("DICM")
	f.Write([]byte{0x02, 0x00, 0x00, 0x00, 'U', 'L', 4, 0})
	f.Write(binary.LittleEndian.AppendUint32(nil, uint32(meta.Len())))
	f.Write(meta.Bytes())

	f.Write(element(0x5001, 0x0010, "LO", []byte("ACME CRV")))
	f.Write(element(0x6000, 0x0010, "US", []byte{4, 0}))
	f.Write(element(0x6001, 0x0010, "LO", []byte("ACME OVL")))
	f.Write(element(0x7FE1, 0x0010, "LO", []byte("ACME 1.0")))

	path := filepath.Join(t.TempDir(), "oddgroups.dcm")
	if err := os.WriteFile(path, f.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestShowOddGroupsNextToRepeatingGroupsArePrivate checks what dcmdump shows
// for such a file: (7FE1,0010), (6001,0010) and (5001,0010) are private
// creators, LO with the vendor's name, in both encodings (PS3.5 7.6, 7.8.1).
// The repeating-group patterns used to match odd groups too, so in Implicit
// VR (7FE1,0010) was Variable Pixel Data, OW, shown as eight bytes, and
// (6001,0010) was Overlay Rows, US, shown as four numbers.
func TestShowOddGroupsNextToRepeatingGroupsArePrivate(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		doc := showJSON(t, oddGroupFile(t, explicit))
		byTag := map[string]jsonElement{}
		for _, e := range doc.DataSet {
			byTag[e.Tag] = e
		}
		for tagName, want := range map[string]string{
			"(5001,0010)": "ACME CRV", "(6001,0010)": "ACME OVL", "(7FE1,0010)": "ACME 1.0",
		} {
			e := byTag[tagName]
			if e.VR != "LO" || e.Value == nil || *e.Value != want || e.Keyword != "" {
				t.Errorf("explicit=%v: %s is %s %v (keyword %q), want LO %q and no keyword",
					explicit, tagName, e.VR, e.Value, e.Keyword, want)
			}
		}
		if rows := byTag["(6000,0010)"]; rows.Keyword != "OverlayRows" || rows.VR != "US" {
			t.Errorf("explicit=%v: (6000,0010) is %s %q, want US OverlayRows", explicit, rows.VR, rows.Keyword)
		}
	}
}
