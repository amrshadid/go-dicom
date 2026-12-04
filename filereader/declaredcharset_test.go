package filereader_test

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader/attributes"
	"github.com/amrshadid/go-dicom/tag"
)

// TestDeclaredCharacterSetIsWhatTheFileSaid: GetDataset decodes text to UTF-8
// and its data set then declares ISO_IR 192, while the bytes of UN and
// private values stay in the file's set; the declaration as read is kept for
// a program that needs to know which.
func TestDeclaredCharacterSetIsWhatTheFileSaid(t *testing.T) {
	cases := []struct {
		name  string
		value string
		name1 string // PN bytes
		want  []string
	}{
		{"ISO 2022 with several sets", "\\ISO 2022 IR 87\\ISO 2022 IR 13", "Yamada^Tarou", []string{"", "ISO 2022 IR 87", "ISO 2022 IR 13"}},
		{"ISO 2022 IR 87 alone, padded", "ISO 2022 IR 87 ", "Yamada^Tarou", []string{"ISO 2022 IR 87"}},
		{"Latin-1", "ISO_IR 100", "M\xfcller^J\xfcrgen", []string{"ISO_IR 100"}},
		{"none", "", "Smith^John", nil},
	}
	for _, c := range cases {
		var ds bytes.Buffer
		if c.value != "" {
			ds.Write(explicitElement(0x0008, 0x0005, "CS", []byte(evenText(c.value))))
		}
		ds.Write(explicitElement(0x0010, 0x0010, "PN", []byte(evenText(c.name1))))
		raw := buildFile("1.2.840.10008.1.2.1", ds.Bytes(), false)

		df := readFile(t, raw)
		if got := df.DeclaredCharacterSet(); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: declared %q, want %q", c.name, got, c.want)
		}
		file, err := attributes.Read(filebase.NewFileReader(bytes.NewReader(raw)), attributes.ReadOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if got := file.DeclaredCharacterSet(); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: attributes.File declared %q, want %q", c.name, got, c.want)
		}

		// The data set says UTF-8 once it has decoded, when the file named a
		// set at all, and the file's own declaration is still there to ask.
		decoded := df.GetDataset()
		if c.want != nil {
			elem, ok := decoded.Get(tag.New(0x0008, 0x0005))
			if !ok {
				t.Fatalf("%s: the data set has no Specific Character Set", c.name)
			}
			if got := string(elem.GetValue().([]byte)); !strings.Contains(got, "ISO_IR 192") {
				t.Errorf("%s: the data set says %q, want ISO_IR 192", c.name, got)
			}
		}
		if got := df.DeclaredCharacterSet(); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: after GetDataset, declared %q, want %q", c.name, got, c.want)
		}
	}
}

func evenText(s string) string {
	if len(s)%2 == 1 {
		return s + " "
	}
	return s
}
