package planemap

import (
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// SequenceElement is the sequence element at t of one item: what a Functional
// Group Macro adds to an item of the Shared or the Per-Frame Functional Groups
// Sequence.
func SequenceElement(t tag.Tag, item *dataset.Dataset) *dataelem.DataElement {
	holder := dataset.NewDataset()
	_ = holder.SetSequence(t, item)
	e, _ := holder.Get(t)
	return e
}

// Index is one dimension of the Multi-frame Dimension Module (PS3.3 C.7.6.17):
// the attribute whose value indexes the frames (Pointer, in the functional
// group Group) and its label.
type Index struct {
	Pointer, Group tag.Tag
	Label          string
}

// WriteDimensions writes the Multi-frame Dimension Module into ds: one
// Dimension Organization of the given UID, Dimension Organization Type 3D, and
// the indexes in the order given (the first is the slowest varying).
func WriteDimensions(ds *dataset.Dataset, organizationUID string, indexes ...Index) error {
	org := dataset.NewDataset()
	if err := org.Add(dataelem.NewDataElement(tag.New(0x0020, 0x9164), dataelem.UI, organizationUID)); err != nil {
		return err
	}
	if err := ds.SetSequence(tag.New(0x0020, 0x9221), org); err != nil {
		return err
	}
	ds.Remove(tag.New(0x0020, 0x9311))
	if err := ds.Add(dataelem.NewDataElement(tag.New(0x0020, 0x9311), dataelem.CS, "3D")); err != nil {
		return err
	}
	items := make([]*dataset.Dataset, len(indexes))
	for i, ix := range indexes {
		it := dataset.NewDataset()
		for _, e := range []*dataelem.DataElement{
			dataelem.NewDataElement(tag.New(0x0020, 0x9165), dataelem.AT, ix.Pointer),
			dataelem.NewDataElement(tag.New(0x0020, 0x9167), dataelem.AT, ix.Group),
			dataelem.NewDataElement(tag.New(0x0020, 0x9164), dataelem.UI, organizationUID),
			dataelem.NewDataElement(tag.New(0x0020, 0x9421), dataelem.LO, ix.Label),
		} {
			if err := it.Add(e); err != nil {
				return err
			}
		}
		items[i] = it
	}
	return ds.SetSequence(tag.New(0x0020, 0x9222), items...)
}
