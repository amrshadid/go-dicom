package validate

import (
	"encoding/binary"
	"fmt"
	"strings"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

var (
	tagLUTDescriptor = tag.New(0x0028, 0x3002)
	tagLUTData       = tag.New(0x0028, 0x3006)
)

// lutTable is a sequence whose items are lookup tables, each a LUT
// Descriptor and its LUT Data, and the section that states their rules.
type lutTable struct {
	name, ref string
	// bits says what the third value of the LUT Descriptor may be, in an
	// IOD that is a presentation state or not.
	bits func(n int, presentationState bool) (ok bool, want string)
}

func eightOrSixteen(n int, _ bool) (bool, string) { return n == 8 || n == 16, "8 or 16" }

func eightToSixteen(n int, _ bool) (bool, string) { return n >= 8 && n <= 16, "between 8 and 16" }

// lutTables are the sequences of lookup tables PS3.3 C.11 defines.
var lutTables = map[tag.Tag]lutTable{
	// C.11.1.1.1: "It shall take the Value 8 or 16."
	tag.New(0x0028, 0x3000): {"Modality LUT", "PS3.3 C.11.1.1.1", eightOrSixteen},
	// C.11.2.1.1: "If the VOI LUT is included in an Image IOD, the third
	// Value ... shall be 8 or 16 bits, unless otherwise specialized. If
	// the VOI LUT is included in a Presentation State IOD, ... between 8
	// and 16 inclusive."
	tag.New(0x0028, 0x3010): {"VOI LUT", "PS3.3 C.11.2.1.1", func(n int, ps bool) (bool, string) {
		if ps {
			return eightToSixteen(n, ps)
		}
		return eightOrSixteen(n, ps)
	}},
	// C.11.6.1.1: "shall be between 8 and 16 inclusive."
	tag.New(0x2050, 0x0010): {"Presentation LUT", "PS3.3 C.11.6.1.1", eightToSixteen},
}

// lookupTables checks each lookup table of the data set, at any depth,
// against its LUT Descriptor (PS3.3 C.11.1.1.1, C.11.2.1.1, C.11.6.1.1):
// the number of bits of an entry is one the table allows; the LUT Data is
// as long as the number of entries in that many bits, "equivalent to 8
// bits allocated when the number of bits for each entry is 8, and 16 bits
// allocated when the number of bits for each entry is 16", one byte of
// padding allowed after an odd number of 8-bit entries; and no entry is
// larger than the bits hold, the output range being "0 to 2^n-1".
//
// 8-bit entries each in a 16-bit word, which "some implementations have
// encoded", are reported: the standard detects them to read them, but they
// are not the format it states.
func (c *checker) lookupTables(top *dataset.Dataset) {
	presentationState := strings.Contains(c.report.IOD, "Presentation State")
	walk(top, "", nil, func(_ *dataset.Dataset, t tag.Tag, elem *dataelem.DataElement, where string, _ []*dataset.Dataset) {
		table, ok := lutTables[t]
		if !ok {
			return
		}
		seq, isSeq := elem.GetValue().(*sequence.Sequence)
		if !isSeq {
			return
		}
		for i, raw := range seq.Items() {
			if item, ok := raw.(*dataset.Dataset); ok {
				c.lookupTable(item, fmt.Sprintf("%s[%d] ", where, i+1), table, presentationState)
			}
		}
	})
}

// lookupTable checks one item of a sequence of lookup tables.
func (c *checker) lookupTable(item *dataset.Dataset, path string, table lutTable, presentationState bool) {
	descriptor, ok := item.Get(tagLUTDescriptor)
	if !ok {
		return
	}
	d, ok := descriptor.Bytes()
	if !ok || len(d) < 6 {
		return // the VM rule reports a descriptor of fewer than three values
	}
	// The first and third values are unsigned whatever the VR (C.11.1.1.1).
	entries := int(binary.LittleEndian.Uint16(d))
	if entries == 0 {
		entries = 1 << 16
	}
	bits := int(binary.LittleEndian.Uint16(d[4:]))
	find := func(t tag.Tag, rule, format string, args ...any) Finding {
		return Finding{Severity: Error, Tag: t.String(), Path: path + t.String(), Name: tagName(t), Module: table.name,
			Reference: table.ref, Rule: rule, Message: fmt.Sprintf(format, args...)}
	}
	if ok, want := table.bits(bits, presentationState); !ok {
		c.add(find(tagLUTDescriptor, "Enumerated Values",
			"the third value, the bits of an entry of the %s, is %d; it is %s", table.name, bits, want))
		if bits < 1 || bits > 16 {
			return
		}
	}
	data, ok := item.Get(tagLUTData)
	if !ok {
		return
	}
	length, ok := valueLength(data)
	if !ok {
		return
	}
	want := int64(entries) * 2
	if bits <= 8 {
		want = int64(entries + entries%2)
	}
	switch {
	case length == want:
	case bits <= 8 && length == int64(entries)*2:
		c.add(find(tagLUTData, RuleConsistency,
			"%d bytes: %d entries of %d bits, each in a 16-bit word; 8-bit entries are stored as 8 bits allocated, %d bytes", length, entries, bits, want))
	default:
		c.add(find(tagLUTData, RuleConsistency,
			"%d bytes; the LUT Descriptor gives %d entries of %d bits, %d bytes", length, entries, bits, want))
	}
	if length != want || bits <= 8 || bits >= 16 {
		return
	}
	raw, ok := data.Bytes()
	if !ok {
		return
	}
	top := uint16(1<<bits - 1)
	for i := 0; i+1 < len(raw); i += 2 {
		if v := binary.LittleEndian.Uint16(raw[i:]); v > top {
			c.add(find(tagLUTData, RuleConsistency,
				"entry %d is %d, more than %d bits hold; the output range is 0 to %d", i/2+1, v, bits, top))
			return
		}
	}
}
