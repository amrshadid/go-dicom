package dataset

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/valuerep"
)

// A path names an attribute inside a data set, and inside the items of the
// sequences on the way to it. It is the syntax `go-dicom modify` takes, and
// the one dataset.Diff reports where a difference is:
//
//	PatientName
//	(0010,0010)
//	ReferencedSeriesSequence[0].SeriesInstanceUID
//	ReferencedSeriesSequence[*].(0008,1150)
//	(0009,xx01,"ACME 1.0")
//	(0009,xx01,"ACME 1.0",LO)
//
// Components are joined by ".". An attribute is a keyword, or (gggg,eeee), or
// gggg,eeee, or eight hexadecimal digits; a private one is given by the
// creator of its block (PS3.5 7.8.1), as the block number is the file's own.
// A sequence is followed by [n], the item counting from 0, or [*] for every
// item. FormatPath writes the form ParsePath reads back.

// PathStep is one component of a path: an attribute, and for a sequence the
// item or items the next component is looked for in.
type PathStep struct {
	Tag tag.Tag

	// Creator names the private block a private attribute is in, and Offset
	// is its element number within the block (the ee of xxee). The block
	// number itself is not known until the data set is looked at: PS3.5
	// 7.8.1 lets each file reserve a different one for the same creator.
	Creator string
	Offset  uint8

	// VR is a private attribute's VR when the path gives it.
	VR dataelem.VR

	// Item is the item from 0, -1 for none; All is [*].
	Item int
	All  bool
}

// HasItem reports whether the step names an item, or all of them.
func (s PathStep) HasItem() bool { return s.Item >= 0 || s.All }

// IndexOutside returns the index of the first c outside double quotes and
// parentheses, or -1.
func IndexOutside(s string, c byte) int {
	depth, quoted := 0, false
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '"':
			quoted = !quoted
		case quoted:
		case s[i] == '(':
			depth++
		case s[i] == ')':
			depth--
		case s[i] == c && depth == 0:
			return i
		}
	}
	return -1
}

// ParsePath reads a path: components joined by ".", each an attribute with
// an optional [n] or [*].
func ParsePath(text string) ([]PathStep, error) {
	if strings.TrimSpace(text) == "" {
		return nil, errors.New("the path is empty")
	}
	var steps []PathStep
	for rest := text; ; {
		at := IndexOutside(rest, '.')
		component := rest
		if at >= 0 {
			component = rest[:at]
		}
		step, err := ParsePathStep(component)
		if err != nil {
			return nil, err
		}
		steps = append(steps, step)
		if at < 0 {
			break
		}
		rest = rest[at+1:]
	}
	for _, step := range steps[:len(steps)-1] {
		if !step.HasItem() {
			return nil, fmt.Errorf("%s is followed by another attribute, so it needs an item: [0] for the first, [*] for all", step.Tag)
		}
	}
	return steps, nil
}

// ParsePathStep reads one component.
func ParsePathStep(text string) (PathStep, error) {
	step := PathStep{Item: -1}
	text = strings.TrimSpace(text)
	if strings.HasSuffix(text, "]") {
		open := strings.LastIndex(text, "[")
		if open < 0 {
			return step, fmt.Errorf("%q has a ] with no [", text)
		}
		index := text[open+1 : len(text)-1]
		text = text[:open]
		if index == "*" {
			step.All = true
		} else {
			n, err := strconv.Atoi(index)
			if err != nil || n < 0 {
				return step, fmt.Errorf("[%s] is not an item number; items count from 0, or [*] for all", index)
			}
			step.Item = n
		}
	}

	if strings.HasPrefix(text, "(") && strings.HasSuffix(text, ")") {
		fields := splitOutsideQuotes(text[1:len(text)-1], ',')
		switch len(fields) {
		case 2:
			t, err := parseGroupElement(fields[0], fields[1])
			step.Tag = t
			return step, err
		case 3, 4:
			return parsePrivateStep(step, fields)
		}
		return step, fmt.Errorf("%q is not a tag: (gggg,eeee) or (gggg,xxee,\"CREATOR\")", text)
	}
	if group, element, ok := strings.Cut(text, ","); ok {
		t, err := parseGroupElement(group, element)
		step.Tag = t
		return step, err
	}
	if len(text) == 8 && isHex(text) {
		n, _ := strconv.ParseUint(text, 16, 32)
		step.Tag = tag.Tag(n)
		return step, nil
	}
	t := tag.GlobalDictionary().GetByKeyword(text)
	if t == 0 {
		return step, fmt.Errorf("%q is neither a tag nor a keyword the dictionary knows", text)
	}
	step.Tag = t
	return step, nil
}

// parsePrivateStep reads (gggg,xxee,"CREATOR") and (gggg,xxee,"CREATOR",VR).
func parsePrivateStep(step PathStep, fields []string) (PathStep, error) {
	group, err := strconv.ParseUint(strings.TrimSpace(fields[0]), 16, 16)
	if err != nil || group%2 == 0 {
		return step, fmt.Errorf("a private creator is given for group %s, which is not a private (odd) group", fields[0])
	}
	element := strings.ToLower(strings.TrimSpace(fields[1]))
	if len(element) != 4 || !strings.HasPrefix(element, "xx") || !isHex(element[2:]) {
		return step, fmt.Errorf("%q: with a creator the element is xxee, where the block xx is the file's own", fields[1])
	}
	offset, _ := strconv.ParseUint(element[2:], 16, 8)
	creator := strings.TrimSpace(fields[2])
	if len(creator) < 2 || creator[0] != '"' || creator[len(creator)-1] != '"' {
		return step, fmt.Errorf("the private creator %s must be in double quotes", creator)
	}
	creator = creator[1 : len(creator)-1]
	if creator == "" {
		return step, errors.New("the private creator is empty")
	}
	step.Tag = tag.New(uint16(group), 0x1000|uint16(offset))
	step.Creator = creator
	step.Offset = uint8(offset)
	if len(fields) == 4 {
		vr := dataelem.VR(strings.ToUpper(strings.TrimSpace(fields[3])))
		if !valuerep.IsValidVR(string(vr)) {
			return step, fmt.Errorf("%q is not a VR", fields[3])
		}
		step.VR = vr
	}
	return step, nil
}

// parseGroupElement reads the two hexadecimal halves of a tag.
func parseGroupElement(group, element string) (tag.Tag, error) {
	g, errG := strconv.ParseUint(strings.TrimSpace(group), 16, 16)
	e, errE := strconv.ParseUint(strings.TrimSpace(element), 16, 16)
	if errG != nil || errE != nil {
		return 0, fmt.Errorf("(%s,%s) is not a tag of four hexadecimal digits each", group, element)
	}
	return tag.New(uint16(g), uint16(e)), nil
}

func isHex(s string) bool {
	for _, c := range s {
		if !strings.ContainsRune("0123456789abcdefABCDEF", c) {
			return false
		}
	}
	return s != ""
}

// splitOutsideQuotes splits s at sep where sep is not inside double quotes.
func splitOutsideQuotes(s string, sep byte) []string {
	var parts []string
	quoted, start := false, 0
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '"':
			quoted = !quoted
		case s[i] == sep && !quoted:
			parts = append(parts, s[start:i])
			start = i + 1
		}
	}
	return append(parts, s[start:])
}

// FormatPath writes a path in the syntax ParsePath reads: an attribute by its
// keyword where the dictionary has one and as (gggg,eeee) where it does not, a
// private attribute by its creator, and an item as [n] or [*].
func FormatPath(steps []PathStep) string {
	parts := make([]string, len(steps))
	for i, s := range steps {
		var name string
		switch {
		case s.Creator != "":
			name = fmt.Sprintf("(%04X,xx%02X,%q", s.Tag.Group(), s.Offset, s.Creator)
			if s.VR != "" {
				name += "," + string(s.VR)
			}
			name += ")"
		case s.Tag.IsPrivate() || s.Tag.GetKeyword() == "":
			name = s.Tag.String()
		default:
			name = s.Tag.GetKeyword()
		}
		switch {
		case s.All:
			name += "[*]"
		case s.Item >= 0:
			name += "[" + strconv.Itoa(s.Item) + "]"
		}
		parts[i] = name
	}
	return strings.Join(parts, ".")
}
