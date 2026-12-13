package dicomjson

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/tag"
)

// What package dataset reads DICOM JSON with that needs no data set,
// moved here from there (F9 of the 1.13 review).

// DecodeObject decodes with UseNumber: through float64, an integer above
// 2^53 is no longer the integer that was written.
func DecodeObject(data []byte) (map[string]Element, error) {
	if err := checkMemberNames(data); err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var m map[string]Element
	if err := decoder.Decode(&m); err != nil {
		return nil, err
	}
	return m, nil
}

// ErrMemberName is an attribute member whose name is one of the model's in
// another case.
var ErrMemberName = errors.New("dataset: DICOM JSON member names are case-sensitive")

// checkMemberNames refuses an attribute whose member is named "VR", "value"
// or the like: PS3.18 F.2 names them "vr", "Value", "InlineBinary" and
// "BulkDataURI", and Go's decoder matches a struct field in any case, so
// such a member was read as the field. A member of another name is left to
// the decoder, which passes over it.
func checkMemberNames(data []byte) error {
	var attrs map[string]json.RawMessage
	if json.Unmarshal(data, &attrs) != nil {
		return nil // the decoder says what is wrong
	}
	for key, raw := range attrs {
		var members map[string]json.RawMessage
		if json.Unmarshal(raw, &members) != nil {
			continue
		}
		for name := range members {
			for _, known := range []string{"vr", "Value", "InlineBinary", "BulkDataURI"} {
				if name != known && strings.EqualFold(name, known) {
					return fmt.Errorf("%w: %s has %q, not %q (PS3.18 F.2)", ErrMemberName, key, name, known)
				}
			}
		}
	}
	return nil
}

// ParseKey reads the eight-hex-digit member name.
func ParseKey(key string) (tag.Tag, error) {
	return ParseEightDigit(key, "DICOM JSON tag")
}

// ParseEightDigit reads a tag written as the eight hexadecimal digits Key
// writes, the form of a DICOM JSON member name and of a Native DICOM Model
// tag attribute, and nothing else. what names the form in an error.
func ParseEightDigit(s, what string) (tag.Tag, error) {
	if len(s) != 8 {
		return tag.Tag(0), fmt.Errorf("dataset: %q is not an eight-digit %s", s, what)
	}
	n, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return tag.Tag(0), fmt.Errorf("dataset: %q is not a hexadecimal %s", s, what)
	}
	return tag.New(uint16(n>>16), uint16(n)), nil
}

// AnyNull reports whether any value is null.
func AnyNull(values []any) bool {
	for _, v := range values {
		if v == nil {
			return true
		}
	}
	return false
}

// ReencodeItem converts a decoded sequence item back into typed elements.
//
// Round-tripping through JSON is the shortest correct path: the item arrives as
// map[string]any because Element was not the target type, and hand
// converting it would duplicate the decoding rules for every member.
func ReencodeItem(raw map[string]any) (map[string]Element, error) {
	b, err := json.Marshal(raw)
	if err != nil {
		return nil, fmt.Errorf("dataset: re-encoding a sequence item: %w", err)
	}
	out, err := DecodeObject(b)
	if err == nil {
		return out, nil
	}
	if errors.Is(err, ErrMemberName) {
		return nil, err
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, fmt.Errorf("dataset: decoding a sequence item: %w", err)
	}
	return out, nil
}

// Number reads a JSON value as a number, accepting the string spellings the
// float VRs use for values JSON cannot carry.
func Number(v any) (float64, bool) {
	switch value := v.(type) {
	case float64:
		return value, true
	case int:
		return float64(value), true
	case int64:
		return float64(value), true
	case json.Number:
		f, err := value.Float64()
		return f, err == nil
	case string:
		switch value {
		case "inf", "Infinity":
			return math.Inf(1), true
		case "-inf", "-Infinity":
			return math.Inf(-1), true
		case "NaN":
			return math.NaN(), true
		}
		f, err := strconv.ParseFloat(value, 64)
		return f, err == nil
	}
	return 0, false
}

// AllNull reports whether every value is null, which is an empty element.
func AllNull(values []any) bool {
	for _, v := range values {
		if v != nil {
			return false
		}
	}
	return true
}

// FormatNumber renders a number back into DS or IS text without the
// exponent Go's default would produce for large values, which DS does not allow.
func FormatNumber(f float64) string {
	if f == math.Trunc(f) && math.Abs(f) < 1e15 {
		return strconv.FormatInt(int64(f), 10)
	}
	return strconv.FormatFloat(f, 'g', -1, 64)
}
