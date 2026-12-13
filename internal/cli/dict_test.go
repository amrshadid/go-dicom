package cli

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// privateImplicitFile is an Implicit VR Little Endian file with one private
// block, (0029,0043), whose creator no dictionary knows: Scan Factor at
// (0029,4301), "4.5 ", and Coil Count at (0029,4302), the US 8.
func privateImplicitFile(t *testing.T) string {
	t.Helper()
	element := func(group, elem uint16, value []byte) []byte {
		out := binary.LittleEndian.AppendUint16(nil, group)
		out = binary.LittleEndian.AppendUint16(out, elem)
		out = binary.LittleEndian.AppendUint32(out, uint32(len(value)))
		return append(out, value...)
	}
	const syntax = "1.2.840.10008.1.2\x00"
	var meta bytes.Buffer
	meta.Write([]byte{0x02, 0x00, 0x10, 0x00, 'U', 'I', byte(len(syntax)), 0})
	meta.WriteString(syntax)

	var f bytes.Buffer
	f.Write(make([]byte, 128))
	f.WriteString("DICM")
	f.Write([]byte{0x02, 0x00, 0x00, 0x00, 'U', 'L', 4, 0})
	f.Write(binary.LittleEndian.AppendUint32(nil, uint32(meta.Len())))
	f.Write(meta.Bytes())
	f.Write(element(0x0029, 0x0043, []byte("GO-DICOM TEST CLI ")))
	f.Write(element(0x0029, 0x4301, []byte("4.5 ")))
	f.Write(element(0x0029, 0x4302, []byte{8, 0}))

	path := filepath.Join(t.TempDir(), "private.dcm")
	if err := os.WriteFile(path, f.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestDictionaryOptionNamesPrivateElements runs the command as a user does:
// -dict before the command, and GO_DICOM_DICT. Without a dictionary show
// gives the private elements of an Implicit VR file no VR and no name; with
// one that knows the creator, the VR and name it gives.
func TestDictionaryOptionNamesPrivateElements(t *testing.T) {
	binary := buildCLI(t)
	file := privateImplicitFile(t)
	dir := t.TempDir()
	dic := filepath.Join(dir, "site.dic")
	if err := os.WriteFile(dic, []byte("# a site's dictionary\n"+
		"(0029,\"GO-DICOM TEST CLI\",01)\tDS\tScanFactor\t1\tPrivateTag\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	js := filepath.Join(dir, "site.json")
	if err := os.WriteFile(js, []byte(`{"private": [{"creator": "GO-DICOM TEST CLI", "group": "0029",
		"element": "02", "vr": "US", "vm": "1", "name": "Coil Count", "keyword": "CoilCount"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}

	type element struct {
		Tag, Keyword, Name, VR string
		Value                  *string
	}
	run := func(env []string, args ...string) map[string]element {
		t.Helper()
		cmd := exec.Command(binary, args...)
		cmd.Env = append(os.Environ(), env...)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		var doc struct{ DataSet []element }
		if err := json.Unmarshal(out, &doc); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		byTag := map[string]element{}
		for _, e := range doc.DataSet {
			byTag[e.Tag] = e
		}
		return byTag
	}

	plain := run([]string{"GO_DICOM_DICT="}, "show", "--json", file)
	if e := plain["(0029,4301)"]; e.VR != "" || e.Name != "" {
		t.Errorf("without a dictionary (0029,4301) is %s %q", e.VR, e.Name)
	}

	got := run([]string{"GO_DICOM_DICT=" + js}, "-dict", dic, "show", "--json", file)
	if e := got["(0029,4301)"]; e.VR != "DS" || e.Keyword != "ScanFactor" || e.Value == nil || *e.Value != "4.5" {
		t.Errorf("with -dict (0029,4301) is %s %q %v, want DS ScanFactor 4.5", e.VR, e.Keyword, e.Value)
	}
	if e := got["(0029,4302)"]; e.VR != "US" || e.Name != "Coil Count" || e.Value == nil || *e.Value != "8" {
		t.Errorf("with GO_DICOM_DICT (0029,4302) is %s %q %v, want US Coil Count 8", e.VR, e.Name, e.Value)
	}

	// A dictionary that does not parse stops the command, and says where.
	bad := filepath.Join(dir, "bad.dic")
	if err := os.WriteFile(bad, []byte("(0029,\"X\",01)\tQQ\tX\t1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(binary, "-dict="+bad, "show", file)
	cmd.Env = append(os.Environ(), "GO_DICOM_DICT=")
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "line 1") {
		t.Errorf("a bad dictionary: err %v, output %s", err, out)
	}

	help, _ := exec.Command(binary, "--help").CombinedOutput()
	for _, want := range []string{"-dict <file>", "GO_DICOM_DICT"} {
		if !strings.Contains(string(help), want) {
			t.Errorf("help does not mention %s", want)
		}
	}
}
