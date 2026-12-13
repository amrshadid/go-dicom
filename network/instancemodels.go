package network

import (
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// The query/retrieve models whose instances belong to no patient (PS3.4
// Annexes U, X, BB, HH and II), and the two retrieval models rooted at the
// instance (Annexes Y and Z). What an SCP needs to serve them beyond the
// SOP class constants: which stored instances a non-patient model holds,
// and what a retrieval without bulk data leaves out.

// NonPatientStorageSOPClasses returns the storage SOP classes whose
// instances the non-patient information model of sopClass holds, for the
// FIND, MOVE or GET class of any of them: Hanging Protocol (PS3.4 U.1.3),
// Color Palette (X.1.3), Generic Implant Template, Implant Assembly Template
// and Implant Template Group (BB.1.3), Defined Procedure Protocol, which
// holds the CT and XA Defined Procedure Protocols (HH.1.3), and Protocol
// Approval (II.1.3). ok is false for any other class. A new slice is
// returned each time.
//
// Each of these models has one level and no Query/Retrieve Level: a C-FIND
// matches the model's instances by their attributes, and a C-MOVE or C-GET
// names them by SOP Instance UID, one or a list (U.4.2, U.4.3).
func NonPatientStorageSOPClasses(sopClass string) (storage []string, ok bool) {
	switch sopClass {
	case HangingProtocolInformationModelFindUID, HangingProtocolInformationModelMoveUID,
		HangingProtocolInformationModelGetUID:
		return []string{HangingProtocolStorageUID}, true
	case ColorPaletteInformationModelFindUID, ColorPaletteInformationModelMoveUID,
		ColorPaletteInformationModelGetUID:
		return []string{ColorPaletteStorageUID}, true
	case GenericImplantTemplateInformationModelFindUID, GenericImplantTemplateInformationModelMoveUID,
		GenericImplantTemplateInformationModelGetUID:
		return []string{GenericImplantTemplateUID}, true
	case ImplantAssemblyTemplateInformationModelFindUID, ImplantAssemblyTemplateInformationModelMoveUID,
		ImplantAssemblyTemplateInformationModelGetUID:
		return []string{ImplantAssemblyTemplateUID}, true
	case ImplantTemplateGroupInformationModelFindUID, ImplantTemplateGroupInformationModelMoveUID,
		ImplantTemplateGroupInformationModelGetUID:
		return []string{ImplantTemplateGroupUID}, true
	case DefinedProcedureProtocolInformationModelFindUID, DefinedProcedureProtocolInformationModelMoveUID,
		DefinedProcedureProtocolInformationModelGetUID:
		return []string{CTDefinedProcedureProtocolStorageUID, XADefinedProcedureProtocolStorageUID}, true
	case ProtocolApprovalInformationModelFindUID, ProtocolApprovalInformationModelMoveUID,
		ProtocolApprovalInformationModelGetUID:
		return []string{ProtocolApprovalStorageUID}, true
	}
	return nil, false
}

// InstanceRetrieveSOPClassUIDs returns the retrieval models rooted at the
// instance: Composite Instance Root Retrieve MOVE and GET (PS3.4 Annex Y),
// and Composite Instance Retrieve Without Bulk Data GET (Annex Z). A new
// slice is returned each time.
func InstanceRetrieveSOPClassUIDs() []string {
	return []string{CompositeInstanceRootRetrieveMoveUID, CompositeInstanceRootRetrieveGetUID,
		CompositeInstanceRetrieveWithoutBulkDataUID}
}

// WithoutBulkData returns a copy of ds without the attributes PS3.4 Table
// Z.1-1 lists, which a Composite Instance Retrieve Without Bulk Data leaves
// out of what it sends (Z.4.2.3.1): Pixel Data, Float and Double Float Pixel
// Data, Pixel Data Provider URL, Spectroscopy Data, Overlay Data (60xx,3000),
// Curve Data (50xx,3000), Audio Sample Data (50xx,200C) and Encapsulated
// Document. They are left out of the items of sequences too, as of an Icon
// Image Sequence. Nothing else is changed. ds is not modified.
func WithoutBulkData(ds *dataset.Dataset) *dataset.Dataset {
	if ds == nil {
		return nil
	}
	out := ds.Clone()
	removeBulkData(out)
	return out
}

func removeBulkData(ds *dataset.Dataset) {
	for _, elem := range ds.ElementsInTagOrder() {
		t, ok := elem.Tag()
		if !ok {
			continue
		}
		if isBulkDataAttribute(t) {
			ds.Remove(t)
			continue
		}
		for _, item := range ds.Items(t) {
			removeBulkData(item)
		}
	}
}

// isBulkDataAttribute reports whether t is one of PS3.4 Table Z.1-1.
func isBulkDataAttribute(t tag.Tag) bool {
	g, e := t.Group(), t.Element()
	switch {
	case g == 0x7FE0:
		return e == 0x0010 || e == 0x0008 || e == 0x0009
	case g == 0x0028 && e == 0x7FE0, g == 0x5600 && e == 0x0020, g == 0x0042 && e == 0x0011:
		return true
	case g >= 0x6000 && g <= 0x601E && g%2 == 0:
		return e == 0x3000
	case g >= 0x5000 && g <= 0x501E && g%2 == 0:
		return e == 0x3000 || e == 0x200C
	}
	return false
}
