package dataelem

import (
	"testing"

	"github.com/amrshadid/go-dicom/tag"
)

// Text is the one reader of a text value: the same answer for a value held as
// bytes, a string, a []string or a number, with the padding at the end gone
// and a leading space kept (PS3.5 Table 6.2-1).
func TestTextReadsAValueHeldAnyWay(t *testing.T) {
	cases := []struct {
		name  string
		vr    VR
		value any
		want  string
		ok    bool
	}{
		{"bytes, space padded", LO, []byte("ABC "), "ABC", true},
		{"bytes, NUL padded UID", UI, []byte("1.2.3\x00"), "1.2.3", true},
		{"string", LO, "ABC ", "ABC", true},
		{"[]string joins with a backslash", CS, []string{"A", "B"}, `A\B`, true},
		{"a leading space is content", LT, " ABC", " ABC", true},
		{"a number in an IS", IS, 12, "12", true},
		{"a number in a DS", DS, []float64{0.5, 1.25}, `0.5\1.25`, true},
		{"nil is empty text", LO, nil, "", true},
		{"a sequence holds no text", SQ, struct{}{}, "", false},
	}
	for _, c := range cases {
		got, ok := NewDataElement(tag.New(0x0010, 0x0010), c.vr, c.value).Text()
		if got != c.want || ok != c.ok {
			t.Errorf("%s: Text() = %q, %v; want %q, %v", c.name, got, ok, c.want, c.ok)
		}
	}
	if got, ok := (*DataElement)(nil).Text(); got != "" || ok {
		t.Errorf("nil element: %q, %v", got, ok)
	}
}
