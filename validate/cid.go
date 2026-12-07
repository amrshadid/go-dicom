package validate

import (
	"fmt"
	"strings"

	"github.com/amrshadid/go-dicom/codes"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

var (
	tagCodeValue        = tag.New(0x0008, 0x0100)
	tagCodingScheme     = tag.New(0x0008, 0x0102)
	tagLongCodeValue    = tag.New(0x0008, 0x0119)
	tagURNCodeValue     = tag.New(0x0008, 0x0120)
	measurementUnitsCID = 82
)

// contextGroup checks the code of each item of a code sequence against the
// context group PS3.3 names for it (PS3.16 Annex B). A code not in a
// non-extensible group the attribute is defined by (DCID) is an Error: the
// group lists every code allowed (PS3.16 5.3). Not in an extensible
// defined group, it is a Warning: an application may extend the group, but
// most such codes are mistakes. A baseline group (BCID) is a suggestion
// (PS3.16 5.3), and a code outside it is not reported, as dciodvfy does not
// report it either.
//
// The codes of Measurement Units (CID 82) are not listed: they are UCUM
// expressions, and a code of another scheme is the Warning (PS3.16 CID 82).
func (c *checker) contextGroup(seq []any, n *node, where, module string) {
	r := n.row
	g, ok := codes.ContextGroup(r.ContextGroup)
	if !ok {
		return
	}
	ref := fmt.Sprintf("PS3.3 %s (%s), PS3.16 CID %d", n.table.Section, n.table.Name, g.Number)
	for i, raw := range seq {
		item, ok := raw.(*dataset.Dataset)
		if !ok {
			continue
		}
		scheme := strings.TrimSpace(text(item, tagCodingScheme))
		value := firstText(item, tagCodeValue, tagLongCodeValue, tagURNCodeValue)
		if scheme == "" || value == "" {
			continue // a Code Sequence item without its code is the Type checks' to report
		}
		f := Finding{Severity: Warning, Tag: tag.Tag(r.Tag).String(), Path: fmt.Sprintf("%s[%d]", where, i+1),
			Name: r.Name, Module: module, Reference: ref, Rule: RuleContextGroup}
		if g.Number == measurementUnitsCID {
			if scheme != "UCUM" {
				f.Tag, f.Path, f.Name = tagCodingScheme.String(), f.Path+" "+tagCodingScheme.String(), "Coding Scheme Designator"
				f.Message = fmt.Sprintf("(%s, %s) is a unit of scheme %s; the units of CID 82 are UCUM", value, scheme, scheme)
				c.add(f)
			}
			continue
		}
		if !r.ContextGroupDefined || len(g.Codes) == 0 || g.Contains(scheme, value) {
			continue
		}
		if !g.Extensible {
			f.Severity = Error
		}
		ext := "extensible"
		if !g.Extensible {
			ext = "non-extensible"
		}
		f.Message = fmt.Sprintf("(%s, %s) is not in DCID %d %q, which is %s", value, scheme, g.Number, g.Name, ext)
		c.add(f)
	}
}

// firstText is the text of the first of the tags the data set has.
func firstText(ds *dataset.Dataset, tags ...tag.Tag) string {
	for _, t := range tags {
		if s := strings.TrimSpace(text(ds, t)); s != "" {
			return s
		}
	}
	return ""
}

// codingSchemes warns of each Coding Scheme Designator (0008,0102) in the
// data set and its items that names a scheme PS3.16 Table 8-1 deprecates
// (SRT, for the SNOMED-RT style codes), or a private scheme whose designator
// is not alphanumeric: PS3.16 8 identifies a private scheme "by an
// alphanumeric identifier beginning with the characters "99"". A designator
// the tables of PS3.16 do not list is not reported: any scheme of the HL7
// registry may be used by its symbolic name (PS3.16 8).
func (c *checker) codingSchemes(top *dataset.Dataset) {
	walk(top, "", nil, func(ds *dataset.Dataset, t tag.Tag, _ *dataelem.DataElement, where string, _ []*dataset.Dataset) {
		if t != tagCodingScheme {
			return
		}
		designator := strings.TrimSpace(text(ds, t))
		f := Finding{Severity: Warning, Tag: t.String(), Path: where, Name: "Coding Scheme Designator",
			Module: "Context Group", Reference: "PS3.16 8", Rule: RuleContextGroup}
		if strings.HasPrefix(designator, "99") {
			for _, r := range designator {
				if (r < 'A' || r > 'Z') && (r < 'a' || r > 'z') && (r < '0' || r > '9') {
					f.Message = fmt.Sprintf("%s is a private coding scheme, whose designator is alphanumeric; %q is not", designator, r)
					c.add(f)
					return
				}
			}
			return
		}
		if s, known := codes.Scheme(designator); known && s.Deprecated {
			f.Reference = "PS3.16 Table 8-1"
			f.Message = fmt.Sprintf("%s is a coding scheme PS3.16 Table 8-1 deprecates", designator)
			c.add(f)
		}
	})
}
