package values

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"strconv"
	"strings"

	vrfacts "github.com/amrshadid/go-dicom/internal/vr"
)

// ConvertValue converts raw bytes to appropriate Go type based on VR.
//
// A binary number (FD, FL, SL, SS, UL, US) is float64, int64 or uint64 when
// the element holds one value, and a []float64, []int64 or []uint64 of every
// value when it holds more. (Before 1.12.1 only the first was returned.)
// Bytes left over after the last whole value are ignored.
func ConvertValue(vr string, rawValue []byte, isLittleEndian bool) (interface{}, error) {
	if len(rawValue) == 0 {
		return nil, nil
	}

	switch vr {
	case "PN":
		return string(rawValue), nil

	case "DS":
		trimmed := strings.TrimSpace(string(rawValue))
		f, err := strconv.ParseFloat(trimmed, 64)
		if err != nil {
			return trimmed, nil
		}
		return f, nil

	case "IS":
		trimmed := strings.TrimSpace(string(rawValue))
		i, err := strconv.ParseInt(trimmed, 10, 64)
		if err != nil {
			return trimmed, nil
		}
		return i, nil

	case "FD", "FL", "SL", "SS", "UL", "US":
		return binaryNumbers(vr, rawValue, isLittleEndian)

	case "AT":
		if len(rawValue) >= 4 {
			return rawValue, nil
		}
		return nil, fmt.Errorf("AT value too short: %d bytes", len(rawValue))

	case "SQ":
		return rawValue, nil

	default:
		// The other character strings are trimmed; the binary VRs (OB, OD,
		// OF, OL, OV, OW, UN) and any VR not known are the bytes as they are.
		if vrfacts.IsText(vr) {
			return string(bytes.TrimSpace(rawValue)), nil
		}
		return rawValue, nil
	}
}

// binaryNumbers reads the binary numbers of an FD, FL, SL, SS, UL or US value:
// the one value as a scalar, or all of them as a slice when there are more.
func binaryNumbers(vr string, rawValue []byte, isLittleEndian bool) (interface{}, error) {
	size := map[string]int{"FD": 8, "FL": 4, "SL": 4, "SS": 2, "UL": 4, "US": 2}[vr]
	if len(rawValue) < size {
		return nil, fmt.Errorf("%s value too short: %d bytes", vr, len(rawValue))
	}
	var order binary.ByteOrder = binary.BigEndian
	if isLittleEndian {
		order = binary.LittleEndian
	}
	n := len(rawValue) / size
	switch vr {
	case "FD", "FL":
		out := make([]float64, n)
		for i := range out {
			b := rawValue[i*size:]
			if vr == "FD" {
				out[i] = math.Float64frombits(order.Uint64(b))
			} else {
				out[i] = float64(math.Float32frombits(order.Uint32(b)))
			}
		}
		if n == 1 {
			return out[0], nil
		}
		return out, nil
	case "SL", "SS":
		out := make([]int64, n)
		for i := range out {
			b := rawValue[i*size:]
			if vr == "SL" {
				out[i] = int64(int32(order.Uint32(b)))
			} else {
				out[i] = int64(int16(order.Uint16(b)))
			}
		}
		if n == 1 {
			return out[0], nil
		}
		return out, nil
	default: // UL, US
		out := make([]uint64, n)
		for i := range out {
			b := rawValue[i*size:]
			if vr == "UL" {
				out[i] = uint64(order.Uint32(b))
			} else {
				out[i] = uint64(order.Uint16(b))
			}
		}
		if n == 1 {
			return out[0], nil
		}
		return out, nil
	}
}

// MultiString splits a multi-valued string separated by backslash.
func MultiString(value string, converter func(string) interface{}) []interface{} {
	if value == "" {
		return []interface{}{}
	}

	items := strings.Split(value, "\\")
	result := make([]interface{}, len(items))

	for i, item := range items {
		if converter != nil {
			result[i] = converter(strings.TrimSpace(item))
		} else {
			result[i] = strings.TrimSpace(item)
		}
	}

	return result
}

// MultiStringInt parses multi-valued integer strings separated by backslash.
func MultiStringInt(value string) []int64 {
	if value == "" {
		return []int64{}
	}

	items := strings.Split(value, "\\")
	result := make([]int64, 0, len(items))

	for _, item := range items {
		trimmed := strings.TrimSpace(item)
		if i, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
			result = append(result, i)
		}
	}

	return result
}

// MultiStringFloat parses multi-valued decimal strings separated by backslash.
func MultiStringFloat(value string) []float64 {
	if value == "" {
		return []float64{}
	}

	items := strings.Split(value, "\\")
	result := make([]float64, 0, len(items))

	for _, item := range items {
		trimmed := strings.TrimSpace(item)
		if f, err := strconv.ParseFloat(trimmed, 64); err == nil {
			result = append(result, f)
		}
	}

	return result
}

// ConvertTag converts raw bytes to a DICOM tag group and element.
func ConvertTag(rawTag []byte, isLittleEndian bool) (uint16, uint16, error) {
	if len(rawTag) < 4 {
		return 0, 0, fmt.Errorf("tag bytes too short: %d", len(rawTag))
	}

	reader := bytes.NewReader(rawTag[:4])
	var group, element uint16

	if isLittleEndian {
		if err := binary.Read(reader, binary.LittleEndian, &group); err != nil {
			return 0, 0, fmt.Errorf("failed to read tag group: %w", err)
		}
		if err := binary.Read(reader, binary.LittleEndian, &element); err != nil {
			return 0, 0, fmt.Errorf("failed to read tag element: %w", err)
		}
	} else {
		if err := binary.Read(reader, binary.BigEndian, &group); err != nil {
			return 0, 0, fmt.Errorf("failed to read tag group: %w", err)
		}
		if err := binary.Read(reader, binary.BigEndian, &element); err != nil {
			return 0, 0, fmt.Errorf("failed to read tag element: %w", err)
		}
	}

	return group, element, nil
}

// EncodeValue converts a Go value to bytes for a given VR.
//
// The character strings take a string, the binary VRs (OB, OD, OF, OL, OV, OW,
// UN), AT and SQ take bytes, and the numbers take a number; DS and IS take
// either a number or a string.
func EncodeValue(vr string, value interface{}, isLittleEndian bool) ([]byte, error) {
	if vrfacts.IsText(vr) && vr != "DS" && vr != "IS" {
		if str, ok := value.(string); ok {
			return []byte(str), nil
		}
		return nil, fmt.Errorf("expected string for VR %s, got %T", vr, value)
	}
	if vrfacts.IsBinary(vr) || vr == "AT" || vr == "SQ" {
		if bytes, ok := value.([]byte); ok {
			return bytes, nil
		}
		return nil, fmt.Errorf("expected []byte for VR %s, got %T", vr, value)
	}

	switch vr {
	case "DS":
		if f, ok := value.(float64); ok {
			return []byte(fmt.Sprintf("%.6f", f)), nil
		}
		if str, ok := value.(string); ok {
			return []byte(str), nil
		}
		return nil, fmt.Errorf("expected float64 or string for VR DS, got %T", value)

	case "IS":
		if i, ok := value.(int64); ok {
			return []byte(fmt.Sprintf("%d", i)), nil
		}
		if str, ok := value.(string); ok {
			return []byte(str), nil
		}
		return nil, fmt.Errorf("expected int64 or string for VR IS, got %T", value)

	case "FD":
		if f, ok := value.(float64); ok {
			buf := new(bytes.Buffer)
			if isLittleEndian {
				if err := binary.Write(buf, binary.LittleEndian, f); err != nil {
					return nil, fmt.Errorf("failed to write FD value: %w", err)
				}
			} else {
				if err := binary.Write(buf, binary.BigEndian, f); err != nil {
					return nil, fmt.Errorf("failed to write FD value: %w", err)
				}
			}
			return buf.Bytes(), nil
		}
		return nil, fmt.Errorf("expected float64 for VR FD, got %T", value)

	case "FL":
		if f, ok := value.(float64); ok {
			buf := new(bytes.Buffer)
			f32 := float32(f)
			if isLittleEndian {
				if err := binary.Write(buf, binary.LittleEndian, f32); err != nil {
					return nil, fmt.Errorf("failed to write FL value: %w", err)
				}
			} else {
				if err := binary.Write(buf, binary.BigEndian, f32); err != nil {
					return nil, fmt.Errorf("failed to write FL value: %w", err)
				}
			}
			return buf.Bytes(), nil
		}
		return nil, fmt.Errorf("expected float64 for VR FL, got %T", value)

	case "SL":
		if i, ok := value.(int64); ok {
			buf := new(bytes.Buffer)
			if isLittleEndian {
				if err := binary.Write(buf, binary.LittleEndian, int32(i)); err != nil {
					return nil, fmt.Errorf("failed to write SL value: %w", err)
				}
			} else {
				if err := binary.Write(buf, binary.BigEndian, int32(i)); err != nil {
					return nil, fmt.Errorf("failed to write SL value: %w", err)
				}
			}
			return buf.Bytes(), nil
		}
		return nil, fmt.Errorf("expected int64 for VR SL, got %T", value)

	case "SS":
		if i, ok := value.(int64); ok {
			buf := new(bytes.Buffer)
			if isLittleEndian {
				if err := binary.Write(buf, binary.LittleEndian, int16(i)); err != nil {
					return nil, fmt.Errorf("failed to write SS value: %w", err)
				}
			} else {
				if err := binary.Write(buf, binary.BigEndian, int16(i)); err != nil {
					return nil, fmt.Errorf("failed to write SS value: %w", err)
				}
			}
			return buf.Bytes(), nil
		}
		return nil, fmt.Errorf("expected int64 for VR SS, got %T", value)

	case "UL":
		if i, ok := value.(uint64); ok {
			buf := new(bytes.Buffer)
			if isLittleEndian {
				if err := binary.Write(buf, binary.LittleEndian, uint32(i)); err != nil {
					return nil, fmt.Errorf("failed to write UL value: %w", err)
				}
			} else {
				if err := binary.Write(buf, binary.BigEndian, uint32(i)); err != nil {
					return nil, fmt.Errorf("failed to write UL value: %w", err)
				}
			}
			return buf.Bytes(), nil
		}
		return nil, fmt.Errorf("expected uint64 for VR UL, got %T", value)

	case "US":
		if i, ok := value.(uint64); ok {
			buf := new(bytes.Buffer)
			if isLittleEndian {
				if err := binary.Write(buf, binary.LittleEndian, uint16(i)); err != nil {
					return nil, fmt.Errorf("failed to write US value: %w", err)
				}
			} else {
				if err := binary.Write(buf, binary.BigEndian, uint16(i)); err != nil {
					return nil, fmt.Errorf("failed to write US value: %w", err)
				}
			}
			return buf.Bytes(), nil
		}
		return nil, fmt.Errorf("expected uint64 for VR US, got %T", value)

	default:
		return nil, fmt.Errorf("unsupported VR: %s", vr)
	}
}

// RawDataElement represents raw DICOM data before value conversion.
type RawDataElement struct {
	Tag   string
	VR    *string
	Value []byte
}

// ParsedValue represents a parsed DICOM value.
type ParsedValue struct {
	VR      string
	Value   interface{}
	IsMulti bool
}

// SanitizeString removes null bytes and trailing spaces from a string.
func SanitizeString(s string) string {
	s = strings.ReplaceAll(s, "\x00", "")
	return strings.TrimRight(s, " ")
}

// PadString pads a string to a given length with spaces.
func PadString(s string, length int) string {
	if len(s) >= length {
		return s[:length]
	}
	return s + strings.Repeat(" ", length-len(s))
}

// ValidateNumericString checks if a string can be parsed as a number.
func ValidateNumericString(vr string, value string) error {
	switch vr {
	case "DS":
		_, err := strconv.ParseFloat(value, 64)
		return err
	case "IS":
		_, err := strconv.ParseInt(value, 10, 64)
		return err
	default:
		return fmt.Errorf("VR %s is not numeric", vr)
	}
}
