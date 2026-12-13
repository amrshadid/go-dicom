package valuerep

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	vrfacts "github.com/amrshadid/go-dicom/internal/vr"
)

// VRMetadata contains metadata about a Value Representation type.
type VRMetadata struct {
	Code       string
	Name       string
	MaxLength  int
	Padding    string
	IsNumeric  bool
	IsString   bool
	IsBinary   bool
	IsDateTime bool
}

// VRMetadataMap contains metadata for all standard DICOM Value Representations.
//
// The sizes of the numeric VRs (MaxLength of US, SS, UL, SL, FL, FD, SV, UV and
// AT) are written out, because the text of this declaration is the exported
// API that scripts/lib/sh/api-diff.sh compares; internal/vr.ValueSize is the one fact
// of them, and TestVRMetadataMapAgreesWithInternalVR holds the two equal.
var VRMetadataMap = map[string]VRMetadata{
	"AE": {Code: "AE", Name: "Application Entity", MaxLength: 16, Padding: " ", IsString: true},
	"AS": {Code: "AS", Name: "Age String", MaxLength: 4, Padding: " ", IsString: true},
	"CS": {Code: "CS", Name: "Code String", MaxLength: 16, Padding: " ", IsString: true},
	"DA": {Code: "DA", Name: "Date", MaxLength: 8, Padding: " ", IsString: true, IsDateTime: true},
	"DS": {Code: "DS", Name: "Decimal String", MaxLength: 16, Padding: " ", IsString: true, IsNumeric: true},
	"DT": {Code: "DT", Name: "DateTime", MaxLength: 26, Padding: " ", IsString: true, IsDateTime: true},
	"IS": {Code: "IS", Name: "Integer String", MaxLength: 12, Padding: " ", IsString: true, IsNumeric: true},
	"LO": {Code: "LO", Name: "Long String", MaxLength: 64, Padding: " ", IsString: true},
	"LT": {Code: "LT", Name: "Long Text", MaxLength: 10240, Padding: " ", IsString: true},
	"PN": {Code: "PN", Name: "Person Name", MaxLength: 64, Padding: " ", IsString: true},
	"SH": {Code: "SH", Name: "Short String", MaxLength: 16, Padding: " ", IsString: true},
	"ST": {Code: "ST", Name: "Short Text", MaxLength: 1024, Padding: " ", IsString: true},
	"TM": {Code: "TM", Name: "Time", MaxLength: 14, Padding: " ", IsString: true, IsDateTime: true},
	"UC": {Code: "UC", Name: "Unlimited Characters", MaxLength: 0, Padding: " ", IsString: true},
	"UI": {Code: "UI", Name: "Unique Identifier", MaxLength: 64, Padding: "\x00", IsString: true},
	"UR": {Code: "UR", Name: "Universal Resource Identifier", MaxLength: 0, Padding: " ", IsString: true},
	"UT": {Code: "UT", Name: "Unlimited Text", MaxLength: 0, Padding: " ", IsString: true},
	"OB": {Code: "OB", Name: "Other Byte", MaxLength: 0, IsBinary: true},
	"OD": {Code: "OD", Name: "Other Double", MaxLength: 0, IsBinary: true},
	"OF": {Code: "OF", Name: "Other Float", MaxLength: 0, IsBinary: true},
	"OL": {Code: "OL", Name: "Other Long", MaxLength: 0, IsBinary: true},
	"OV": {Code: "OV", Name: "Other 64-bit Very Long", MaxLength: 0, IsBinary: true},
	"OW": {Code: "OW", Name: "Other Word", MaxLength: 0, IsBinary: true},
	"FD": {Code: "FD", Name: "Floating Point Double", MaxLength: 8, IsNumeric: true, IsBinary: true},
	"FL": {Code: "FL", Name: "Floating Point Single", MaxLength: 4, IsNumeric: true, IsBinary: true},
	"SL": {Code: "SL", Name: "Signed Long", MaxLength: 4, IsNumeric: true, IsBinary: true},
	"SS": {Code: "SS", Name: "Signed Short", MaxLength: 2, IsNumeric: true, IsBinary: true},
	"SV": {Code: "SV", Name: "Signed 64-bit Very Long", MaxLength: 8, IsNumeric: true, IsBinary: true},
	"UL": {Code: "UL", Name: "Unsigned Long", MaxLength: 4, IsNumeric: true, IsBinary: true},
	"US": {Code: "US", Name: "Unsigned Short", MaxLength: 2, IsNumeric: true, IsBinary: true},
	"UV": {Code: "UV", Name: "Unsigned 64-bit Very Long", MaxLength: 8, IsNumeric: true, IsBinary: true},
	"AT": {Code: "AT", Name: "Attribute Tag", MaxLength: 4, IsBinary: true},
	"SQ": {Code: "SQ", Name: "Sequence of Items", MaxLength: 0, IsBinary: true},
	"UN": {Code: "UN", Name: "Unknown", MaxLength: 0, IsBinary: true},
}

// Validation regular expressions for VR formats.
var (
	reAE = regexp.MustCompile(`^[\x20-\x7e]*$`)
	reAS = regexp.MustCompile(`^\d\d\d[DWMY]$`)
	reCS = regexp.MustCompile(`^[A-Z0-9 _]*$`)
	reDS = regexp.MustCompile(`^ *[+\-]?(\d+|\d+\.\d*|\.\d+)([eE][+\-]?\d+)? *$`)
	reIS = regexp.MustCompile(`^ *[+\-]?\d+ *$`)
	// DA is YYYYMMDD of a date that exists; the pattern holds the ranges and
	// calendarDateExists the days of the month (PS3.5 Table 6.2-1).
	reDA = regexp.MustCompile(`^\d{4}(0[1-9]|1[0-2])(0[1-9]|[12]\d|3[01])$`)
	// TM is HH[MM[SS[.F{1,6}]]], the seconds up to 60 for a leap second
	// (PS3.5 Table 6.2-1). A fraction needs the seconds before it.
	reTM = regexp.MustCompile(`^([01]\d|2[0-3])([0-5]\d((60|[0-5]\d)(\.\d{1,6})?)?)?$`)
	// DT is YYYY[MM[DD[HH[MM[SS[.F{1,6}]]]]]][&ZZXX], each part only after the
	// one before it, and an offset from UTC of sign, hours and minutes, which
	// is -1200 to +1400 (PS3.5 Table 6.2-1).
	reDT = regexp.MustCompile(`^\d{4}((0[1-9]|1[0-2])((0[1-9]|[12]\d|3[01])(([01]\d|2[0-3])([0-5]\d((60|[0-5]\d)(\.\d{1,6})?)?)?)?)?)?(\+((0\d|1[0-3])[0-5]\d|1400)|-((0\d|11)[0-5]\d|1200))?$`)
	reUI = regexp.MustCompile(`^(0|[1-9][0-9]*)(\.(0|[1-9][0-9]*))*$`)
	reUR = regexp.MustCompile(`^[A-Za-z_\d:/?#\[\]@!$&'()*+,;=%\-.~]* *$`)
)

// ValidateType checks if a value is of the correct type for a VR.
func ValidateType(vr string, value interface{}) (bool, string) {
	metadata, exists := VRMetadataMap[vr]
	if !exists {
		return false, fmt.Sprintf("Unknown VR: %s", vr)
	}

	if value == nil {
		return true, ""
	}

	switch {
	case metadata.IsString:
		if _, ok := value.(string); !ok {
			if _, ok := value.([]byte); !ok {
				return false, fmt.Sprintf("VR %s requires string or []byte, got %T", vr, value)
			}
		}
	case metadata.IsNumeric && metadata.IsBinary:
		if _, ok := value.([]byte); !ok {
			return false, fmt.Sprintf("VR %s requires []byte, got %T", vr, value)
		}
	case metadata.IsBinary:
		if _, ok := value.([]byte); !ok {
			return false, fmt.Sprintf("VR %s requires []byte, got %T", vr, value)
		}
	}

	return true, ""
}

// ValidateVRLength checks if a value length is within the VR's constraints.
//
// PS3.5 Table 6.2-1 gives the maximum of LO, LT, PN, SH and ST in characters
// and the others in bytes, and the maximum of a value, not of a multi-valued
// element: "A\B" of two CS is two values of one byte each. A string is counted
// in runes, and so are bytes that are UTF-8; bytes that are not (a value still
// in the character set it was written in) can only be counted as bytes, which
// over-counts a multibyte set. A PN's limit is of each of its component groups.
func ValidateVRLength(vr string, value interface{}) (bool, string) {
	metadata, exists := VRMetadataMap[vr]
	if !exists {
		return false, fmt.Sprintf("Unknown VR: %s", vr)
	}

	if metadata.MaxLength == 0 {
		return true, ""
	}

	if metadata.IsBinary {
		// US, SS, UL, SL, FL, FD, AT, SV and UV: MaxLength is the size of one
		// value, and an element holds a whole number of them (PS3.5 Table
		// 6.2-1, 6.4).
		n := 0
		switch v := value.(type) {
		case string:
			n = len(v)
		case []byte:
			n = len(v)
		default:
			return true, ""
		}
		if n%metadata.MaxLength != 0 {
			return false, fmt.Sprintf("VR %s value length %d is not a multiple of %d", vr, n, metadata.MaxLength)
		}
		return true, ""
	}

	var text string
	switch v := value.(type) {
	case string:
		text = v
	case []byte:
		text = string(v)
	default:
		return true, ""
	}

	values := []string{text}
	if splitsOnBackslash(metadata) {
		values = strings.Split(text, `\`)
	}
	for _, v := range values {
		parts := []string{v}
		if vr == "PN" {
			parts = strings.Split(v, "=")
		}
		for _, part := range parts {
			length := len(part)
			if vrfacts.LengthInCharacters(vr) && utf8.ValidString(part) {
				length = utf8.RuneCountInString(part)
			}
			if length > metadata.MaxLength {
				return false, fmt.Sprintf("VR %s value length %d exceeds maximum %d", vr, length, metadata.MaxLength)
			}
		}
	}

	return true, ""
}

// splitsOnBackslash reports whether a backslash separates the values of an
// element of the VR: the character strings other than LT, ST, UT and UR, which
// hold one value (PS3.5 6.4).
func splitsOnBackslash(m VRMetadata) bool {
	return m.IsString && !vrfacts.IsSingleValued(m.Code)
}

// ValidateRegex validates a value against the VR's regex pattern.
func ValidateRegex(vr string, value interface{}) (bool, string) {
	var strValue string
	switch v := value.(type) {
	case string:
		strValue = v
	case []byte:
		strValue = string(v)
	default:
		return true, ""
	}

	var re *regexp.Regexp
	switch vr {
	case "AE":
		re = reAE
	case "AS":
		re = reAS
	case "CS":
		re = reCS
	case "DS":
		re = reDS
	case "IS":
		re = reIS
	case "DA":
		re = reDA
	case "TM":
		re = reTM
	case "DT":
		re = reDT
	case "UI":
		re = reUI
	case "UR":
		re = reUR
	default:
		return true, ""
	}

	// The pattern is of one value. A field holds several separated by
	// backslashes (PS3.5 6.4), and is padded to even length at its end, with
	// a NUL for a UI and a space for the others (PS3.5 6.2); the padding is
	// not part of the last value.
	strValue = trimPadding(vr, strValue)
	values := []string{strValue}
	if splitsOnBackslash(VRMetadataMap[vr]) {
		values = strings.Split(strValue, `\`)
	}
	for _, v := range values {
		// An empty value is no value, which any VR may hold: a Type 2
		// attribute that is unknown, or one value of several left empty.
		if v == "" {
			continue
		}
		if !re.MatchString(v) || ((vr == "DA" || vr == "DT") && !calendarDateExists(v)) {
			return false, fmt.Sprintf("VR %s value '%s' does not match expected format", vr, v)
		}
	}

	return true, ""
}

// trimPadding removes the padding at the end of a value field: the NULs of a
// UI, and the spaces (and the NULs some equipment pads with) of the other
// character strings.
func trimPadding(vr, s string) string {
	if vr == "UI" {
		return strings.TrimRight(s, "\x00")
	}
	return strings.TrimRight(s, " \x00")
}

// calendarDateExists reports whether the YYYY, MM and DD a DA or DT starts
// with name a day that exists: the pattern holds the ranges, and this the
// length of each month, leap years included. A value with no day (a DT of a
// year or a month) passes.
func calendarDateExists(s string) bool {
	if len(s) < 8 || !allNumerals(s[:8]) {
		return true
	}
	year, err1 := strconv.Atoi(s[0:4])
	month, err2 := strconv.Atoi(s[4:6])
	day, err3 := strconv.Atoi(s[6:8])
	if err1 != nil || err2 != nil || err3 != nil {
		return true
	}
	return day <= time.Date(year, time.Month(month)+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

func allNumerals(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// ValidateValue performs complete validation (type + length + regex).
func ValidateValue(vr string, value interface{}) error {
	valid, msg := ValidateType(vr, value)
	if !valid {
		return fmt.Errorf("type validation: %s", msg)
	}

	valid, msg = ValidateVRLength(vr, value)
	if !valid {
		return fmt.Errorf("length validation: %s", msg)
	}

	valid, msg = ValidateRegex(vr, value)
	if !valid {
		return fmt.Errorf("format validation: %s", msg)
	}

	// The range of an IS, which its format does not bound; CheckValue
	// judges it the same way.
	if vr == "IS" {
		var text string
		switch v := value.(type) {
		case string:
			text = v
		case []byte:
			text = string(v)
		}
		for _, one := range strings.Split(strings.TrimRight(text, " "), `\`) {
			if one = strings.TrimSpace(one); one == "" {
				continue
			}
			if msg := isRange(one); msg != "" {
				return fmt.Errorf("range validation: %s", msg)
			}
		}
	}
	return nil
}

// PersonName represents a DICOM Person Name value with components.
type PersonName struct {
	Alphabetic  string
	Ideographic string
	Phonetic    string
}

// GetComponent returns a specific component of the person name.
func (pn *PersonName) GetComponent(which string) string {
	switch which {
	case "alphabetic":
		return pn.Alphabetic
	case "ideographic":
		return pn.Ideographic
	case "phonetic":
		return pn.Phonetic
	default:
		return ""
	}
}

// ParsePersonName parses a PN value into its alphabetic, ideographic and
// phonetic component groups, which PS3.5 6.2.1.1 separates with "=". Each
// group keeps its own components, separated by "^": "Smith^John" is all
// alphabetic, and "Yamada^Tarou=山田^太郎" has an alphabetic and an
// ideographic group. (It used to split on "^", which put the given name in
// Ideographic.)
func ParsePersonName(value string) *PersonName {
	parts := strings.SplitN(value, "=", 3)
	pn := &PersonName{}

	if len(parts) > 0 {
		pn.Alphabetic = parts[0]
	}
	if len(parts) > 1 {
		pn.Ideographic = parts[1]
	}
	if len(parts) > 2 {
		pn.Phonetic = parts[2]
	}

	return pn
}

// DecimalString represents a DICOM DS (Decimal String) value.
type DecimalString struct {
	Value float64
	Raw   string
}

// ParseDecimalString parses a DS value into a float64.
func ParseDecimalString(value string) (*DecimalString, error) {
	trimmed := strings.TrimSpace(value)
	f, err := strconv.ParseFloat(trimmed, 64)
	if err != nil {
		return nil, fmt.Errorf("invalid decimal string: %s", value)
	}

	return &DecimalString{
		Value: f,
		Raw:   trimmed,
	}, nil
}

// IntegerString represents a DICOM IS (Integer String) value.
type IntegerString struct {
	Value int64
	Raw   string
}

// ParseIntegerString parses an IS value into an int64.
func ParseIntegerString(value string) (*IntegerString, error) {
	trimmed := strings.TrimSpace(value)
	i, err := strconv.ParseInt(trimmed, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("invalid integer string: %s", value)
	}

	return &IntegerString{
		Value: i,
		Raw:   trimmed,
	}, nil
}

// Date represents a DICOM DA (Date) value.
type Date struct {
	Value time.Time
	Raw   string
}

// ParseDate parses a DA value in YYYYMMDD format.
func ParseDate(value string) (*Date, error) {
	trimmed := strings.TrimSpace(value)
	if len(trimmed) != 8 {
		return nil, fmt.Errorf("invalid date format: %s (expected YYYYMMDD)", value)
	}

	t, err := time.Parse("20060102", trimmed)
	if err != nil {
		return nil, fmt.Errorf("invalid date: %s", value)
	}

	return &Date{
		Value: t,
		Raw:   trimmed,
	}, nil
}

// Time represents a DICOM TM (Time) value.
type Time struct {
	Value time.Time
	Raw   string
}

// ParseTime parses a TM value, HH[MM[SS[.F]]] with a fraction of one to six
// digits (PS3.5 Table 6.2-1), the form dataelem reads too. The value is
// checked with the same pattern ValidateRegex uses. A leap second (SS of 60)
// is a valid TM that a time.Time cannot hold, and is refused.
func ParseTime(value string) (*Time, error) {
	trimmed := strings.TrimSpace(value)

	if !reTM.MatchString(trimmed) {
		return nil, fmt.Errorf("invalid time: %s", value)
	}
	whole, fraction, _ := strings.Cut(trimmed, ".")
	var hour, minute, second, nanos int
	for i, p := range []*int{&hour, &minute, &second} {
		if len(whole) >= 2*i+2 {
			*p, _ = strconv.Atoi(whole[2*i : 2*i+2])
		}
	}
	if second > 59 {
		return nil, fmt.Errorf("invalid time: %s (a leap second cannot be held in a time.Time)", value)
	}
	if fraction != "" {
		nanos, _ = strconv.Atoi((fraction + "000000000")[:9])
	}

	return &Time{
		Value: time.Date(0, 1, 1, hour, minute, second, nanos, time.UTC),
		Raw:   trimmed,
	}, nil
}

// UniqueIdentifier represents a DICOM UI (UID) value.
type UniqueIdentifier struct {
	Value string
}

// ValidateUID checks if a UID is valid.
func ValidateUID(uid string) error {
	if !reUI.MatchString(uid) {
		return fmt.Errorf("invalid UID format: %s", uid)
	}
	// PS3.5 §9.1 caps a UID at 64 characters. The format alone was checked, so
	// a longer one passed — and a peer holding to the limit rejects the whole
	// object rather than the one attribute.
	if len(uid) > MaxUIDLength {
		return fmt.Errorf("UID is %d characters, exceeding the %d permitted: %s",
			len(uid), MaxUIDLength, uid)
	}
	return nil
}

// MaxUIDLength is the longest a UID may be (PS3.5 §9.1).
const MaxUIDLength = 64

// GetVRMetadata returns metadata for a VR code.
func GetVRMetadata(vrCode string) (VRMetadata, error) {
	metadata, exists := VRMetadataMap[vrCode]
	if !exists {
		return VRMetadata{}, fmt.Errorf("unknown VR: %s", vrCode)
	}
	return metadata, nil
}

// IsValidVR checks if a VR code is valid: one PS3.5 Table 6.2-1 defines. It
// answers from internal/vr, the one list of them.
func IsValidVR(vrCode string) bool {
	return vrfacts.IsValid(vrCode)
}

// GetAllVRCodes returns all valid VR codes.
func GetAllVRCodes() []string {
	codes := make([]string, 0, len(VRMetadataMap))
	for code := range VRMetadataMap {
		codes = append(codes, code)
	}
	return codes
}
