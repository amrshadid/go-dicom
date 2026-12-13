package tag

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// DictionaryFormat names the format of a dictionary file LoadDictionary
// reads.
type DictionaryFormat int

const (
	// DCMTKDic is the text format of DCMTK's dicom.dic and private.dic: one
	// entry per line, five fields separated by tabs (tag, VR, name, VM,
	// version), and comments starting with '#'. A public tag is written
	// (gggg,eeee) and a private one (gggg,"CREATOR",ee). A group may be a
	// range, gggg-gggg for its even groups, gggg-o-gggg for its odd ones and
	// gggg-u-gggg for both, and an element may be a range eeee-eeee. The
	// version field may be left out.
	DCMTKDic DictionaryFormat = iota

	// DictionaryJSON is a JSON object with a "private" and a "public" list:
	//
	//	{
	//	  "private": [{"creator": "ACME 1.0", "group": "0029", "element": "10",
	//	               "vr": "LO", "vm": "1", "name": "Scanner Mode",
	//	               "keyword": "ScannerMode", "retired": false, "safe": false}],
	//	  "public":  [{"tag": "(0071,0010)", "vr": "CS", "vm": "1",
	//	               "name": "Site Code", "keyword": "SiteCode", "override": false}]
	//	}
	//
	// group and element are hexadecimal; element is the element within the
	// creator's block, xx of (gggg,10xx). An unknown field is an error, so a
	// misspelled one is not silently dropped.
	DictionaryJSON
)

// String names the format.
func (f DictionaryFormat) String() string {
	switch f {
	case DCMTKDic:
		return "DCMTK dic"
	case DictionaryJSON:
		return "JSON"
	}
	return fmt.Sprintf("DictionaryFormat(%d)", int(f))
}

// LoadDictionary reads a dictionary file and registers its entries, as
// RegisterPrivate and RegisterPublic do, and returns how many it registered.
//
// Private entries replace the built-in table's for the same creator, group
// and element. A public entry for a tag the built-in edition already
// defines is skipped, not counted and not an error, so DCMTK's own
// dicom.dic loads cleanly and adds what the edition lacks; a JSON entry
// with "override" true replaces the edition's (OverridePublic). Group
// length elements, (gggg,0000), are skipped: PS3.5 7.2 defines them for
// every group, and the dictionary needs no entry. A DCMTK entry whose VR is
// "na", the item and delimitation tags, is skipped likewise.
//
// A file with a line that does not parse registers nothing, and the error
// names the line. An entry of a DCMTK file whose element is written with
// four digits, (gggg,"CREATOR",eeee), which DCMTK reserves to that one
// block, is registered for its element within whatever block the creator
// has, as every other private entry is.
func LoadDictionary(r io.Reader, format DictionaryFormat) (int, error) {
	var (
		private   []PrivateEntry
		public    []TagInfo
		overrides []TagInfo
		err       error
	)
	switch format {
	case DCMTKDic:
		private, public, err = parseDCMTKDic(r)
	case DictionaryJSON:
		private, public, overrides, err = parseDictionaryJSON(r)
	default:
		return 0, fmt.Errorf("unknown dictionary format %v", format)
	}
	if err != nil {
		return 0, err
	}

	// The edition's tags are dropped first, so registering what is left
	// cannot be refused for them.
	kept := public[:0]
	for _, e := range public {
		if builtinEntry(Tag(e.Tag)) == nil {
			kept = append(kept, e)
		}
	}
	public = kept

	// Within a file, a later line replaces an earlier one, as in DCMTK.
	private = lastPrivate(private)
	public = lastPublic(public)
	overrides = lastPublic(overrides)

	for i, e := range private {
		e.Creator = trimCreator(e.Creator)
		if err := checkPrivateEntry(e); err != nil {
			return 0, err
		}
		private[i] = e
	}
	for _, e := range append(append([]TagInfo{}, public...), overrides...) {
		if !validDictionaryVR(e.VR) {
			return 0, fmt.Errorf("%s: VR %q is not a value representation", Tag(e.Tag), e.VR)
		}
	}

	update(func(o *overlay) {
		for _, e := range private {
			o.putPrivate(e)
		}
		for _, e := range append(public, overrides...) {
			info := e
			o.public[info.Tag] = &info
			if info.Keyword != "" {
				o.keywords[info.Keyword] = info.Tag
			}
		}
	})
	return len(private) + len(public) + len(overrides), nil
}

// lastPrivate keeps the last of entries naming the same attribute, in the
// order they first appeared.
func lastPrivate(entries []PrivateEntry) []PrivateEntry {
	type key struct {
		creator string
		tag     uint32
	}
	at := map[key]int{}
	var out []PrivateEntry
	for _, e := range entries {
		k := key{trimCreator(e.Creator), privateBlockKey(e.Group, e.Element)}
		if i, ok := at[k]; ok {
			out[i] = e
			continue
		}
		at[k] = len(out)
		out = append(out, e)
	}
	return out
}

// lastPublic keeps the last of entries for the same tag.
func lastPublic(entries []TagInfo) []TagInfo {
	at := map[uint32]int{}
	var out []TagInfo
	for _, e := range entries {
		if i, ok := at[e.Tag]; ok {
			out[i] = e
			continue
		}
		at[e.Tag] = len(out)
		out = append(out, e)
	}
	return out
}

// maxRangeEntries bounds what one line's ranges may expand to. The widest
// range DCMTK writes, (6000-60FF,eeee) for its even groups, is 128.
const maxRangeEntries = 1 << 16

// dcmtkVRs maps DCMTK's own lower-case VR names to PS3.6's. "na" (no VR,
// the item and delimitation tags) maps to "", which is skipped.
var dcmtkVRs = map[string]string{
	"ox": "OB or OW",       // OB or OW, depending on the data
	"px": "OB or OW",       // Pixel Data
	"xs": "US or SS",       // US or SS, depending on Pixel Representation
	"lt": "US or SS or OW", // LUT data
	"up": "UL",             // an offset in a DICOMDIR
	"na": "",
}

// parseDCMTKDic reads DCMTK's dictionary text format.
func parseDCMTKDic(r io.Reader) ([]PrivateEntry, []TagInfo, error) {
	var private []PrivateEntry
	var public []TagInfo

	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	line := 0
	for scanner.Scan() {
		line++
		text := strings.TrimRight(scanner.Text(), "\r")
		if strings.HasPrefix(strings.TrimSpace(text), "#") || strings.TrimSpace(text) == "" {
			continue
		}
		var fields []string
		for _, f := range strings.Split(text, "\t") {
			if f = strings.TrimSpace(f); f != "" {
				fields = append(fields, f)
			}
		}
		if len(fields) < 4 || len(fields) > 5 {
			return nil, nil, fmt.Errorf("line %d: %d fields, want tag, VR, name, VM and an optional version", line, len(fields))
		}
		vr, err := dcmtkVR(fields[1])
		if err != nil {
			return nil, nil, fmt.Errorf("line %d: %w", line, err)
		}
		if vr == "" {
			continue
		}
		keyword := fields[2]
		retired := false
		if k, ok := strings.CutPrefix(keyword, "RETIRED_"); ok {
			keyword, retired = k, true
		}
		if len(fields) == 5 && strings.Contains(strings.ToLower(fields[4]), "retired") {
			retired = true
		}
		vm := fields[3]

		spec, err := parseDCMTKTag(fields[0])
		if err != nil {
			return nil, nil, fmt.Errorf("line %d: %w", line, err)
		}
		if spec.creator != "" {
			err = spec.eachPrivate(func(group uint16, element uint8) {
				private = append(private, PrivateEntry{
					Creator: spec.creator, Group: group, Element: element,
					VR: vr, VM: vm, Name: keyword, Keyword: keyword, Retired: retired,
				})
			})
		} else {
			err = spec.eachPublic(func(t Tag) {
				public = append(public, TagInfo{
					Tag: uint32(t), VR: vr, VM: vm, Name: keyword, Keyword: keyword, Retired: retired,
				})
			})
		}
		if err != nil {
			return nil, nil, fmt.Errorf("line %d: %w", line, err)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, nil, err
	}
	return private, public, nil
}

// dcmtkVR is a DCMTK VR field as PS3.6 writes the VR.
func dcmtkVR(field string) (string, error) {
	if vr, ok := dcmtkVRs[field]; ok {
		return vr, nil
	}
	if dictionaryVRs[field] {
		return field, nil
	}
	return "", fmt.Errorf("VR %q is not a value representation", field)
}

// dcmtkTag is the tag field of a DCMTK dictionary line.
type dcmtkTag struct {
	creator          string
	groupLo, groupHi uint16
	groupParity      byte // 'e' even numbers, 'o' odd, 'u' both
	elemLo, elemHi   uint16
	elemParity       byte
	elemDigits       int
}

// parseDCMTKTag parses (gggg,eeee) or (gggg,"CREATOR",ee), with ranges.
func parseDCMTKTag(field string) (dcmtkTag, error) {
	var spec dcmtkTag
	if len(field) < 2 || field[0] != '(' || field[len(field)-1] != ')' {
		return spec, fmt.Errorf("tag %q is not in parentheses", field)
	}
	inner := field[1 : len(field)-1]

	var groupPart, elemPart string
	if open := strings.IndexByte(inner, '"'); open >= 0 {
		end := strings.LastIndexByte(inner, '"')
		if end == open || open == 0 || inner[open-1] != ',' || end+1 >= len(inner) || inner[end+1] != ',' {
			return spec, fmt.Errorf("tag %q: the private creator is not between quotes and commas", field)
		}
		groupPart, spec.creator, elemPart = inner[:open-1], inner[open+1:end], inner[end+2:]
		if strings.TrimSpace(spec.creator) == "" {
			return spec, fmt.Errorf("tag %q: empty private creator", field)
		}
	} else {
		var ok bool
		groupPart, elemPart, ok = strings.Cut(inner, ",")
		if !ok {
			return spec, fmt.Errorf("tag %q has no element", field)
		}
	}

	var err error
	if spec.groupLo, spec.groupHi, spec.groupParity, _, err = parseHexRange(groupPart); err != nil {
		return spec, fmt.Errorf("tag %q: group: %w", field, err)
	}
	if spec.elemLo, spec.elemHi, spec.elemParity, spec.elemDigits, err = parseHexRange(elemPart); err != nil {
		return spec, fmt.Errorf("tag %q: element: %w", field, err)
	}
	return spec, nil
}

// parseHexRange parses hhhh, hhhh-hhhh, hhhh-o-hhhh, hhhh-e-hhhh and
// hhhh-u-hhhh. A plain range is its even numbers, as DCMTK reads it; -o-
// is its odd ones and -u- all. digits is the width of the first number.
func parseHexRange(s string) (lo, hi uint16, parity byte, digits int, err error) {
	parity = 'e'
	parts := strings.Split(s, "-")
	switch {
	case len(parts) == 1:
		parts = []string{parts[0], parts[0]}
		parity = 'u'
	case len(parts) == 2:
	case len(parts) == 3 && len(parts[1]) == 1 && strings.ContainsAny(parts[1], "oeu"):
		parity = parts[1][0]
		parts = []string{parts[0], parts[2]}
	default:
		return 0, 0, 0, 0, fmt.Errorf("%q is not a number or a range", s)
	}
	l, err := strconv.ParseUint(parts[0], 16, 16)
	if err != nil || len(parts[0]) > 4 {
		return 0, 0, 0, 0, fmt.Errorf("%q is not hexadecimal", parts[0])
	}
	h, err := strconv.ParseUint(parts[1], 16, 16)
	if err != nil || len(parts[1]) > 4 || h < l {
		return 0, 0, 0, 0, fmt.Errorf("%q is not a range", s)
	}
	return uint16(l), uint16(h), parity, len(parts[0]), nil
}

// admits reports whether a number is one a range's parity stands for.
func admits(parity byte, n uint32) bool {
	switch parity {
	case 'e':
		return n%2 == 0
	case 'o':
		return n%2 == 1
	}
	return true
}

// each calls yield with each group and element the spec stands for whose
// group keep admits, and fails past maxRangeEntries.
func (s dcmtkTag) each(keep func(group uint32) bool, yield func(group, element uint16)) error {
	n := 0
	for g := uint32(s.groupLo); g <= uint32(s.groupHi); g++ {
		if !admits(s.groupParity, g) || !keep(g) {
			continue
		}
		for e := uint32(s.elemLo); e <= uint32(s.elemHi); e++ {
			if !admits(s.elemParity, e) {
				continue
			}
			if n++; n > maxRangeEntries {
				return errors.New("the ranges stand for too many entries")
			}
			yield(uint16(g), uint16(e))
		}
	}
	return nil
}

// eachPrivate calls yield with each group and element within the block a
// private line stands for. Its groups are the odd ones of its range: a
// private creator owns odd groups only (PS3.5 7.8).
func (s dcmtkTag) eachPrivate(yield func(group uint16, element uint8)) error {
	if s.elemDigits > 2 && s.elemLo < 0x1000 {
		return fmt.Errorf("element %04X is not in a private block (PS3.5 7.8.1)", s.elemLo)
	}
	if s.groupLo == s.groupHi && s.groupLo%2 == 0 {
		return fmt.Errorf("group %04X is not odd, so holds no private creator (PS3.5 7.8)", s.groupLo)
	}
	if s.elemDigits <= 2 && s.elemHi > 0xFF {
		return fmt.Errorf("element range %X-%X is wider than a block", s.elemLo, s.elemHi)
	}
	return s.each(func(g uint32) bool { return g%2 == 1 }, func(group, element uint16) {
		yield(group, uint8(element))
	})
}

// eachPublic calls yield with each tag a public line stands for. Its odd
// groups are left out: DCMTK's dicom.dic describes every private creator
// element, (gggg,0010-00FF) of every odd group, in public form, and a
// private creator is LO by definition (PS3.5 7.8.1) without an entry. Group
// lengths are left out too.
func (s dcmtkTag) eachPublic(yield func(Tag)) error {
	return s.each(func(g uint32) bool { return g%2 == 0 }, func(group, element uint16) {
		if element != 0 {
			yield(New(group, element))
		}
	})
}

// jsonDictionary is the DictionaryJSON format.
type jsonDictionary struct {
	Private []struct {
		Creator string `json:"creator"`
		Group   string `json:"group"`
		Element string `json:"element"`
		VR      string `json:"vr"`
		VM      string `json:"vm"`
		Name    string `json:"name"`
		Keyword string `json:"keyword"`
		Retired bool   `json:"retired"`
		Safe    bool   `json:"safe"`
	} `json:"private"`
	Public []struct {
		Tag      string `json:"tag"`
		VR       string `json:"vr"`
		VM       string `json:"vm"`
		Name     string `json:"name"`
		Keyword  string `json:"keyword"`
		Retired  bool   `json:"retired"`
		Override bool   `json:"override"`
	} `json:"public"`
}

// parseDictionaryJSON reads the DictionaryJSON format.
func parseDictionaryJSON(r io.Reader) (private []PrivateEntry, public, overrides []TagInfo, err error) {
	var doc jsonDictionary
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&doc); err != nil {
		return nil, nil, nil, fmt.Errorf("dictionary JSON: %w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, nil, nil, errors.New("dictionary JSON: more than one value")
	}
	for i, e := range doc.Private {
		group, err := strconv.ParseUint(e.Group, 16, 16)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("dictionary JSON: private entry %d: group %q is not hexadecimal", i, e.Group)
		}
		element, err := strconv.ParseUint(e.Element, 16, 8)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("dictionary JSON: private entry %d: element %q is not a hexadecimal byte", i, e.Element)
		}
		private = append(private, PrivateEntry{
			Creator: e.Creator, Group: uint16(group), Element: uint8(element),
			VR: e.VR, VM: e.VM, Name: e.Name, Keyword: e.Keyword, Retired: e.Retired, Safe: e.Safe,
		})
	}
	for i, e := range doc.Public {
		t, err := ParseTag(e.Tag)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("dictionary JSON: public entry %d: %w", i, err)
		}
		if t.IsPrivate() {
			return nil, nil, nil, fmt.Errorf("dictionary JSON: public entry %d: %s is a private tag", i, t)
		}
		info := TagInfo{Tag: uint32(t), VR: e.VR, VM: e.VM, Name: e.Name, Keyword: e.Keyword, Retired: e.Retired}
		if e.Override {
			overrides = append(overrides, info)
		} else {
			public = append(public, info)
		}
	}
	return private, public, overrides, nil
}
