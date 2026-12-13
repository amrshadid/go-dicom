package validate

import (
	"bytes"
	"fmt"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// privateRef is where the rules of private data elements are.
const privateRef = "PS3.5 7.8.1"

// privateElements checks the private data elements of a data set and of
// the items of its sequences against PS3.5 7.8.1, each data set on its own,
// as an item does not inherit the reservations of the data set it is in:
//
//   - a Private Creator (gggg,0010-00FF) is LO, of one value, not empty, in
//     the Default Character Repertoire, and not used for two blocks of a
//     group;
//   - each private data element (gggg,1000-FFFF) has the Private Creator
//     of its block, (gggg,00xx) for (gggg,xxee);
//   - no element is in (gggg,0001-000F) or (gggg,0100-0FFF), and none in
//     the groups 0001, 0003, 0005, 0007 and FFFF, which "shall not be used".
//
// The retired Group Length (gggg,0000) of a private group is left to the
// retired check.
func (c *checker) privateElements(top *dataset.Dataset) {
	walk(top, "", nil, func(ds *dataset.Dataset, t tag.Tag, elem *dataelem.DataElement, where string, _ []*dataset.Dataset) {
		// Every odd group: the private ones, and those PS3.5 7.1.1 reserves,
		// which tag.IsPrivate does not count and this rule reports.
		if t.Group()&1 != 1 || t.Element() == 0x0000 {
			return
		}
		add := func(format string, args ...any) {
			c.add(privateFinding(t, where, format, args...))
		}
		g, e := t.Group(), t.Element()
		switch {
		case g <= 0x0007 || g == 0xFFFF:
			add("an element of group %04X, which shall not be used", g)
		case e < 0x0010 || e >= 0x0100 && e < 0x1000:
			add("an element in (%04X,0001-000F) or (%04X,0100-0FFF), which are not for use", g, g)
		case t.IsPrivateCreator():
			c.privateCreator(ds, t, elem, where)
		default:
			if _, ok := ds.Get(tag.New(g, e>>8)); !ok {
				add("a private data element without its Private Creator %s", tag.New(g, e>>8))
			}
		}
	})
}

// privateCreator checks a Private Creator data element (PS3.5 7.8.1).
func (c *checker) privateCreator(ds *dataset.Dataset, t tag.Tag, elem *dataelem.DataElement, where string) {
	add := func(format string, args ...any) {
		c.add(privateFinding(t, where, format, args...))
	}
	if _, isSeq := elem.GetValue().(*sequence.Sequence); isSeq {
		add("a Private Creator of VR SQ; its VR is LO")
		return
	}
	if vr := elem.GetVR(); vr != dataelem.LO && vr != dataelem.UN {
		add("a Private Creator of VR %s; its VR is LO", vr)
	}
	raw, ok := elem.Bytes()
	if !ok {
		return
	}
	value := bytes.TrimRight(raw, " \x00")
	switch {
	case len(value) == 0:
		add("an empty Private Creator; it identifies the implementer reserving the block")
		return
	case bytes.IndexByte(value, '\\') >= 0:
		add("a Private Creator of more than one value; its VM is 1")
	}
	for _, b := range value {
		if b < 0x20 || b > 0x7E {
			add("a Private Creator with the byte %02X, outside the Default Character Repertoire", b)
			break
		}
	}
	for el := uint16(0x0010); el < t.Element(); el++ {
		other, ok := ds.Get(tag.New(t.Group(), el))
		if !ok {
			continue
		}
		if b, ok := other.Bytes(); ok && bytes.Equal(bytes.TrimRight(b, " \x00"), value) {
			add("%q reserves a block of the group already, at %s; an identifier is used once in a group", value, tag.New(t.Group(), el))
			return
		}
	}
}

// privateFinding is an error of a private data element.
func privateFinding(t tag.Tag, where, format string, args ...any) Finding {
	return Finding{Severity: Error, Tag: t.String(), Path: where, Name: "Private", Module: "Private Data Elements",
		Reference: privateRef, Rule: RulePrivate, Message: fmt.Sprintf(format, args...)}
}
