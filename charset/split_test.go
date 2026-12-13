package charset_test

import (
	"reflect"
	"testing"

	"github.com/amrshadid/go-dicom/charset"
)

// TestSplitValuesKeepsAGBKTrailByte: under GBK and GB18030 a backslash byte
// that ends a two-byte character is not a delimiter (PS3.5 6.1.3); in other
// sets it is.
func TestSplitValuesKeepsAGBKTrailByte(t *testing.T) {
	zhen := string([]byte{0xD5, 0x5C})             // 誠 in GBK
	four := string([]byte{0x81, 0x30, 0x81, 0x30}) // a four-byte GB18030 character
	for _, c := range []struct {
		raw       string
		encodings []string
		want      []string
	}{
		{zhen + "A", []string{"GBK"}, []string{zhen + "A"}},
		{zhen + `A\B`, []string{"GB18030"}, []string{zhen + "A", "B"}},
		{four + `\` + zhen, []string{"GB18030"}, []string{four, zhen}},
		{`A\B`, []string{"ISO-8859-1"}, []string{"A", "B"}},
		{"\xd5\\A", nil, []string{"\xd5", "A"}},
	} {
		if got := charset.SplitValues([]byte(c.raw), c.encodings); !reflect.DeepEqual(got, c.want) {
			t.Errorf("% X under %v: %q, want %q", c.raw, c.encodings, got, c.want)
		}
	}
}
