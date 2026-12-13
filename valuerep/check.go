package valuerep

import (
	"fmt"
	"strconv"
	"strings"

	vrfacts "github.com/amrshadid/go-dicom/internal/vr"
)

// Violation is one way a value field breaks its Value Representation.
type Violation struct {
	// Value is the value it is in, counted from 1, or 0 for the field as a
	// whole: its length, its padding.
	Value int
	// Message says what is wrong, in a sentence that names the rule.
	Message string
}

func (v Violation) String() string {
	if v.Value == 0 {
		return v.Message
	}
	return fmt.Sprintf("value %d: %s", v.Value, v.Message)
}

// CheckValue reports every way a value field, as it is in a file, breaks
// its VR (PS3.5 Table 6.2-1 and 6.4): a binary value whose length is not a
// whole number of its values; a character string padded with the wrong
// character (a UI pads with NUL, the others with a space); and, in each of
// its values, a value longer than the VR allows (by ValidateVRLength), not
// in the VR's form (by ValidateRegex), holding a control character the VR
// does not take, an IS outside the range of a signed 32-bit integer, a PN of
// more than three component groups or five components, or a UI under a root
// that is not an arc of ISO/IEC 9834-1 (0, 1 or 2, below 0 a second arc of 0 to
// 5 or 9, and below 1 one of 0 to 3).
//
// Characters beyond the default repertoire are not judged: whether they are
// allowed depends on the Specific Character Set (0008,0005), which the
// caller has. Lengths in characters are counted as ValidateVRLength counts
// them. A VR of no rule here, such as SQ, OB or UN, has no violation.
func CheckValue(vr string, raw []byte) []Violation {
	if unit := vrfacts.BinaryUnit(vr); unit != 0 {
		if len(raw)%unit != 0 {
			return []Violation{{0, fmt.Sprintf("%d bytes, not a multiple of %d, the size of a value of VR %s (PS3.5 Table 6.2-1)",
				len(raw), unit, vr)}}
		}
		return nil
	}
	meta, ok := VRMetadataMap[vr]
	if !ok || !meta.IsString || len(raw) == 0 {
		return nil
	}

	var out []Violation
	s := string(raw)
	switch last := s[len(s)-1]; {
	case vr == "UI" && last == ' ':
		out = append(out, Violation{0, "padded with a space; a UI is padded with NUL (PS3.5 6.2, 9.1)"})
		s = strings.TrimRight(s, " ")
	case vr != "UI" && last == 0:
		out = append(out, Violation{0, fmt.Sprintf("padded with NUL; a value of VR %s is padded with a space (PS3.5 6.2)", vr)})
	}
	s = trimPadding(vr, s)

	values := []string{s}
	if splitsOnBackslash(meta) {
		values = strings.Split(s, `\`)
	}
	for i, v := range values {
		if v == "" {
			continue
		}
		if msg := checkOne(vr, v); msg != "" {
			out = append(out, Violation{i + 1, msg})
		}
	}
	return out
}

// checkOne reports the first way one value of a character string breaks its
// VR, or "".
func checkOne(vr, v string) string {
	if c, ok := badControl(vr, v); ok {
		return fmt.Sprintf("holds the control character 0x%02X, which a value of VR %s may not (PS3.5 6.1.3, Table 6.2-1)", c, vr)
	}
	if ok, _ := ValidateRegex(vr, v); !ok {
		return fmt.Sprintf("%q is not in the format of VR %s (PS3.5 Table 6.2-1)", v, vr)
	}
	if ok, msg := ValidateVRLength(vr, v); !ok {
		return msg + " (PS3.5 Table 6.2-1)"
	}
	switch vr {
	case "IS":
		if msg := isRange(v); msg != "" {
			return msg
		}
	case "PN":
		groups := strings.Split(v, "=")
		if len(groups) > 3 {
			return fmt.Sprintf("%d component groups; a PN has at most three (PS3.5 6.2.1.1)", len(groups))
		}
		for _, g := range groups {
			if n := strings.Count(g, "^") + 1; n > 5 {
				return fmt.Sprintf("%d components in a group; a PN has at most five (PS3.5 6.2.1.1)", n)
			}
		}
	case "UI":
		if !rootIsAnArc(v) {
			return fmt.Sprintf("%q is not under a root of ISO/IEC 9834-1: the first arc is 0, 1 or 2, below 0 the second is "+
				"0 to 5 or 9, and below 1 it is 0 to 3 (PS3.5 9.1, ITU-T X.660 Annex A)", v)
		}
	}
	return ""
}

// badControl finds a control character (below 0x20, or DEL) a value of the VR
// may not hold. ESC introduces a code extension in any of the strings that
// may hold more than the default repertoire (PS3.5 6.1.2.5.3); LT, ST and UT
// also take TAB, LF, FF and CR (PS3.5 6.1.3).
func badControl(vr, v string) (byte, bool) {
	text := vr == "LT" || vr == "ST" || vr == "UT"
	extended := text || vr == "SH" || vr == "LO" || vr == "PN" || vr == "UC"
	for i := 0; i < len(v); i++ {
		c := v[i]
		if c >= 0x20 && c != 0x7F {
			continue
		}
		switch {
		case c == 0x1B && extended:
		case text && (c == '\t' || c == '\n' || c == '\f' || c == '\r'):
		default:
			return c, true
		}
	}
	return 0, false
}

// rootIsAnArc reports whether a UID's first two arcs can begin an OID. The
// first is 0 (itu-t), 1 (iso) or 2 (joint-iso-itu-t); below itu-t the second
// is 0 to 5 (recommendation, question, administration, network-operator,
// identified-organization, r-recommendation) or 9 (data), and below iso it is
// 0 to 3 (standard, registration-authority, member-body,
// identified-organization), the arcs ITU-T X.660 | ISO/IEC 9834-1 assigns in
// Annex A (A.2 and A.3). Below joint-iso-itu-t the second arc is allocated one
// number at a time by the joint registration authority (A.4), so only the form
// is held to: that needs the OID registry, which changes, and a UID is
// not refused for a number the registry has not got.
//
// A UID that is not in UID form at all is ValidateRegex's to report. Only
// CheckValue calls this, and only validate reports with that: a UID under an
// arc that does not exist is still read and written as it is.
func rootIsAnArc(uid string) bool {
	arcs := strings.SplitN(uid, ".", 3)
	switch arcs[0] {
	case "0", "1":
		if len(arcs) < 2 {
			return true
		}
		n, err := strconv.Atoi(arcs[1])
		if err != nil {
			return true
		}
		if arcs[0] == "1" {
			return n <= 3
		}
		return n <= 5 || n == 9
	case "2":
		return true
	}
	return false
}

// isRange reports an IS value outside a signed 32-bit integer, the range
// PS3.5 Table 6.2-1 gives it, or "". CheckValue and ValidateValue both judge
// it here.
func isRange(v string) string {
	if n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err != nil || n < -1<<31 || n > 1<<31-1 {
		return fmt.Sprintf("%q is out of the range of an IS, -2^31 to 2^31-1 (PS3.5 Table 6.2-1)", v)
	}
	return ""
}
