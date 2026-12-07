package multiframe

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// Tags the conversion reads or writes by name. Everything that is a table of
// the standard is read from package validate instead.
var (
	tagSOPClassUID        = tag.New(0x0008, 0x0016)
	tagSOPInstanceUID     = tag.New(0x0008, 0x0018)
	tagImageType          = tag.New(0x0008, 0x0008)
	tagFrameType          = tag.New(0x0008, 0x9007)
	tagStudyInstanceUID   = tag.New(0x0020, 0x000D)
	tagSeriesInstanceUID  = tag.New(0x0020, 0x000E)
	tagInstanceNumber     = tag.New(0x0020, 0x0013)
	tagContentDate        = tag.New(0x0008, 0x0023)
	tagContentTime        = tag.New(0x0008, 0x0033)
	tagFrameOfReference   = tag.New(0x0020, 0x0052)
	tagNumberOfFrames     = tag.New(0x0028, 0x0008)
	tagPixelData          = tag.New(0x7FE0, 0x0010)
	tagRows               = tag.New(0x0028, 0x0010)
	tagColumns            = tag.New(0x0028, 0x0011)
	tagSamplesPerPixel    = tag.New(0x0028, 0x0002)
	tagPhotometric        = tag.New(0x0028, 0x0004)
	tagBitsAllocated      = tag.New(0x0028, 0x0100)
	tagBitsStored         = tag.New(0x0028, 0x0101)
	tagHighBit            = tag.New(0x0028, 0x0102)
	tagPixelRepresent     = tag.New(0x0028, 0x0103)
	tagPlanarConfig       = tag.New(0x0028, 0x0006)
	tagSmallestPixel      = tag.New(0x0028, 0x0106)
	tagLargestPixel       = tag.New(0x0028, 0x0107)
	tagPixelPadding       = tag.New(0x0028, 0x0120)
	tagWindowCenter       = tag.New(0x0028, 0x1050)
	tagWindowWidth        = tag.New(0x0028, 0x1051)
	tagVOILUTFunction     = tag.New(0x0028, 0x1056)
	tagRescaleIntercept   = tag.New(0x0028, 0x1052)
	tagRescaleSlope       = tag.New(0x0028, 0x1053)
	tagRescaleType        = tag.New(0x0028, 0x1054)
	tagSharedGroups       = tag.New(0x5200, 0x9229)
	tagPerFrameGroups     = tag.New(0x5200, 0x9230)
	tagModality           = tag.New(0x0008, 0x0060)
	tagBodyPartExamined   = tag.New(0x0018, 0x0015)
	tagAnatomicRegionSeq  = tag.New(0x0008, 0x2218)
	tagLaterality         = tag.New(0x0020, 0x0060)
	tagSpecificCharset    = tag.New(0x0008, 0x0005)
	tagPatientID          = tag.New(0x0010, 0x0020)
	tagPatientName        = tag.New(0x0010, 0x0010)
	tagStudyDate          = tag.New(0x0008, 0x0020)
	tagStudyTime          = tag.New(0x0008, 0x0030)
	tagContributingEquip  = tag.New(0x0018, 0xA001)
	tagUnassignedShared   = tag.New(0x0020, 0x9170)
	tagUnassignedPerFrame = tag.New(0x0020, 0x9171)
	tagConversionSource   = tag.New(0x0020, 0x9172)
	tagRefSOPClass        = tag.New(0x0008, 0x1150)
	tagRefSOPInstance     = tag.New(0x0008, 0x1155)
)

// textOf is an element's value as text with its padding removed, "" when the
// data set has none.
func textOf(ds *dataset.Dataset, t tag.Tag) string {
	e, ok := ds.Get(t)
	if !ok {
		return ""
	}
	s, _ := e.Text()
	return s
}

// valuesOf is the values of a text element.
func valuesOf(ds *dataset.Dataset, t tag.Tag) []string {
	s := textOf(ds, t)
	if s == "" {
		return nil
	}
	parts := strings.Split(s, `\`)
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

// uintOf is an unsigned number, from a US or UL value or the text of an IS.
func uintOf(ds *dataset.Dataset, t tag.Tag) (uint32, bool) {
	e, ok := ds.Get(t)
	if !ok {
		return 0, false
	}
	b, ok := e.Bytes()
	if !ok {
		return 0, false
	}
	switch e.GetVR() {
	case dataelem.US:
		if len(b) >= 2 {
			return uint32(b[0]) | uint32(b[1])<<8, true
		}
		return 0, false
	case dataelem.UL:
		if len(b) >= 4 {
			return uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24, true
		}
		return 0, false
	}
	n, err := strconv.ParseUint(strings.TrimSpace(strings.TrimRight(string(b), " \x00")), 10, 32)
	return uint32(n), err == nil
}

// text builds a text element of the VR from its values.
func text(t tag.Tag, vr dataelem.VR, values ...string) *dataelem.DataElement {
	return dataelem.NewDataElement(t, vr, strings.Join(values, `\`))
}

// us builds a US element.
func us(t tag.Tag, v uint16) *dataelem.DataElement {
	return dataelem.NewDataElement(t, dataelem.US, []byte{byte(v), byte(v >> 8)})
}

// seq builds a sequence element of the items.
func seq(t tag.Tag, items ...*dataset.Dataset) (*dataelem.DataElement, error) {
	s := sequence.New()
	for _, it := range items {
		if err := s.Append(it); err != nil {
			return nil, err
		}
	}
	return dataelem.NewDataElement(t, dataelem.SQ, s), nil
}

// itemsOf is the items of the sequence at t; nil when the data set has no such
// sequence.
func itemsOf(ds *dataset.Dataset, t tag.Tag) []*dataset.Dataset {
	e, ok := ds.Get(t)
	if !ok {
		return nil
	}
	s, ok := e.GetValue().(*sequence.Sequence)
	if !ok {
		return nil
	}
	var out []*dataset.Dataset
	for i := 0; i < s.Length(); i++ {
		it, err := s.Get(i)
		if err != nil {
			return nil
		}
		if d, ok := it.(*dataset.Dataset); ok {
			out = append(out, d)
		}
	}
	return out
}

// copyElement is a copy of an element that shares no sequence items with it.
func copyElement(e *dataelem.DataElement) (*dataelem.DataElement, error) {
	tmp := dataset.NewDataset()
	if err := tmp.Add(e); err != nil {
		return nil, err
	}
	t := e.MustTag()
	c, _ := tmp.Clone().Get(t)
	return c, nil
}

// put adds a copy of e to ds.
func put(ds *dataset.Dataset, e *dataelem.DataElement) error {
	c, err := copyElement(e)
	if err != nil {
		return err
	}
	return ds.Add(c)
}

// add adds an element built here, wrapping the error with its tag.
func add(ds *dataset.Dataset, e *dataelem.DataElement) error {
	if err := ds.Add(e); err != nil {
		return fmt.Errorf("multiframe: adding %s: %w", e.MustTag(), err)
	}
	return nil
}

// carry is the element's value under another tag, as that tag's VR holds it:
// a number held as an Integer String under one tag is an unsigned short under the
// other (Acquisition Number (0020,0012) IS, Frame Acquisition Number (0020,9156)
// US), and text stays text.
func carry(e *dataelem.DataElement, to tag.Tag) (*dataelem.DataElement, error) {
	want := dataelem.VR(to.GetVR())
	have := e.GetVR()
	if want == "" || want == have {
		return copyAs(e, to, have)
	}
	switch {
	case (have == dataelem.IS || have == dataelem.DS) && (want == dataelem.US || want == dataelem.UL):
		s, _ := e.Text()
		n, err := strconv.ParseUint(strings.TrimSpace(s), 10, 32)
		if err != nil {
			return nil, fmt.Errorf("multiframe: %s value %q is not an unsigned number", e.MustTag(), s)
		}
		if want == dataelem.US {
			return us(to, uint16(n)), nil
		}
		return dataelem.NewDataElement(to, want, []byte{byte(n), byte(n >> 8), byte(n >> 16), byte(n >> 24)}), nil
	case (have == dataelem.US || have == dataelem.UL) && (want == dataelem.IS || want == dataelem.DS):
		tmp := dataset.NewDataset()
		if err := tmp.Add(e); err != nil {
			return nil, err
		}
		n, _ := uintOf(tmp, e.MustTag())
		return text(to, want, strconv.FormatUint(uint64(n), 10)), nil
	}
	return copyAs(e, to, want)
}

// copyAs is a copy of the element under another tag and VR.
func copyAs(e *dataelem.DataElement, to tag.Tag, vr dataelem.VR) (*dataelem.DataElement, error) {
	c, err := copyElement(e)
	if err != nil {
		return nil, err
	}
	c.SetTag(to)
	c.SetVR(vr)
	return c, nil
}

// only is a data set holding just the element at t of ds.
func only(ds *dataset.Dataset, t tag.Tag) *dataset.Dataset {
	out := dataset.NewDataset()
	if e, ok := ds.Get(t); ok {
		_ = out.Add(e.Clone())
	}
	return out
}

// sameValue reports whether the elements at t of two data sets are the same:
// both absent, or both present with the same VR and value, sequences by their
// items in order (PS3.3 C.7.6.16.2.25: "Sequence Attributes match when they have
// the same number of Items and Item contents in the same order"). An attribute
// absent from a Classic image counts as the same as one present with no value.
func sameValue(a, b *dataset.Dataset, t tag.Tag) bool {
	ea, oka := a.Get(t)
	eb, okb := b.Get(t)
	if oka && !okb {
		return isEmpty(ea)
	}
	if okb && !oka {
		return isEmpty(eb)
	}
	if !oka && !okb {
		return true
	}
	return len(dataset.Diff(only(a, t), only(b, t), dataset.DiffOptions{})) == 0
}

// isEmpty reports whether an element has no value: no bytes, or no items.
func isEmpty(e *dataelem.DataElement) bool {
	if s, ok := e.GetValue().(*sequence.Sequence); ok {
		return s.Length() == 0
	}
	b, ok := e.Bytes()
	if !ok {
		return false
	}
	if isBinary(e.GetVR()) {
		return len(b) == 0
	}
	return len(strings.TrimRight(string(b), " \x00")) == 0
}

// isBinary reports whether a VR's value is not text, so that a NUL in it is data.
func isBinary(vr dataelem.VR) bool {
	info := dataelem.GetVRInfo(vr)
	return info == nil || !info.IsText
}

// sameItem reports whether two data sets hold the same elements.
func sameItem(a, b *dataset.Dataset) bool {
	return len(dataset.Diff(a, b, dataset.DiffOptions{})) == 0
}

// frameElements is every element of a data set in tag order.
func frameElements(ds *dataset.Dataset) []*dataelem.DataElement {
	return ds.ElementsInTagOrder()
}
