package multiframe

import (
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// The Contribution Descriptions PS3.4 C.3.5 gives the conversions.
const (
	madeEnhanced      = "Legacy Enhanced Image created from Classic Images"
	madeClassic       = "Classic Image created from Enhanced Image"
	updatedReferences = "Updated UID references during Legacy Enhanced Classic conversion"
)

// appendEquipment appends the converting equipment to Contributing Equipment
// Sequence (0018,A001) of ds when Options names it, after the items the
// sequence already holds (PS3.4 C.3.5: "a new Item shall be appended to the
// copy of the sequence in the new Composite Instance"). The purpose is the
// code C.3.5 names, (109106, DCM, "Enhanced Multi-frame Conversion
// Equipment"), and the description one of its three.
func appendEquipment(ds *dataset.Dataset, opts Options, description string) error {
	return appendEquipmentFor(ds, opts, "109106", "Enhanced Multi-frame Conversion Equipment", description)
}

// appendEquipmentFor is appendEquipment with the purpose of reference, a DCM
// code and its meaning, and the Contribution Description.
func appendEquipmentFor(ds *dataset.Dataset, opts Options, code, meaning, description string) error {
	eq := opts.Equipment
	if eq == nil {
		return nil
	}
	purposeItem := dataset.NewDataset()
	for _, e := range []*dataelem.DataElement{
		text(tag.New(0x0008, 0x0100), dataelem.SH, code),
		text(tag.New(0x0008, 0x0102), dataelem.SH, "DCM"),
		text(tag.New(0x0008, 0x0104), dataelem.LO, meaning),
	} {
		if err := add(purposeItem, e); err != nil {
			return err
		}
	}
	purpose, err := seq(tag.New(0x0040, 0xA170), purposeItem)
	if err != nil {
		return err
	}
	item := dataset.NewDataset()
	elements := []*dataelem.DataElement{purpose, text(tag.New(0x0008, 0x0070), dataelem.LO, eq.Manufacturer)}
	if eq.ModelName != "" {
		elements = append(elements, text(tag.New(0x0008, 0x1090), dataelem.LO, eq.ModelName))
	}
	if eq.SoftwareVersions != "" {
		elements = append(elements, text(tag.New(0x0018, 0x1020), dataelem.LO, eq.SoftwareVersions))
	}
	if !opts.ContributionTime.IsZero() {
		elements = append(elements, text(tag.New(0x0018, 0xA002), dataelem.DT, opts.ContributionTime.Format("20060102150405")))
	}
	elements = append(elements, text(tag.New(0x0018, 0xA003), dataelem.ST, description))
	for _, e := range elements {
		if err := add(item, e); err != nil {
			return err
		}
	}
	if e, ok := ds.Get(tagContributingEquip); ok {
		if s, ok := e.GetValue().(*sequence.Sequence); ok {
			return s.Append(item)
		}
	}
	s, err := seq(tagContributingEquip, item)
	if err != nil {
		return err
	}
	return add(ds, s)
}
