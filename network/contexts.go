package network

// Pre-built presentation context collections for all DICOM service types.
// Equivalent to pynetdicom's presentation module collections.

// AllStoragePresentationContexts returns presentation contexts for the first
// 128 storage SOP classes of AllStorageSOPClassUIDs, the common ones.
//
// An association carries at most 128 presentation contexts, since an ID is
// an odd number from 1 to 255 (PS3.8 9.3.2.2). With more classes than that,
// the IDs wrapped and repeated, and a peer refused or misread the request.
// To offer every class, split them over associations, as storescu does.
func AllStoragePresentationContexts() []PresentationContextItem {
	uids := AllStorageSOPClassUIDs()
	if len(uids) > maxPresentationContexts {
		uids = uids[:maxPresentationContexts]
	}
	ts := DefaultTransferSyntaxes()
	contexts := make([]PresentationContextItem, len(uids))
	for i, uid := range uids {
		contexts[i] = PresentationContextItem{
			ID:               byte(2*i + 1),
			AbstractSyntax:   uid,
			TransferSyntaxes: ts,
		}
	}
	return contexts
}

// VerificationPresentationContexts returns presentation contexts for C-ECHO.
func VerificationPresentationContexts() []PresentationContextItem {
	return DefaultVerificationContexts()
}

// QueryRetrievePresentationContexts returns presentation contexts for Q/R services.
func QueryRetrievePresentationContexts() []PresentationContextItem {
	return DefaultQueryRetrieveContexts()
}

// BasicWorklistPresentationContexts returns presentation contexts for Modality Worklist.
func BasicWorklistPresentationContexts() []PresentationContextItem {
	ts := DefaultTransferSyntaxes()
	return []PresentationContextItem{
		{ID: 1, AbstractSyntax: ModalityWorklistInformationModelFindUID, TransferSyntaxes: ts},
	}
}

// StorageCommitmentPresentationContexts returns contexts for Storage Commitment.
func StorageCommitmentPresentationContexts() []PresentationContextItem {
	ts := DefaultTransferSyntaxes()
	return []PresentationContextItem{
		{ID: 1, AbstractSyntax: StorageCommitmentPushModelUID, TransferSyntaxes: ts},
	}
}

// PrintManagementPresentationContexts returns contexts for Print Management.
func PrintManagementPresentationContexts() []PresentationContextItem {
	ts := DefaultTransferSyntaxes()
	uids := []string{
		BasicGrayscalePrintManagementUID,
		BasicColorPrintManagementUID,
		BasicFilmSessionSOPClassUID,
		BasicFilmBoxSOPClassUID,
		BasicGrayscaleImageBoxSOPClassUID,
		BasicColorImageBoxSOPClassUID,
		PrinterSOPClassUID,
		PrintJobSOPClassUID,
		PrinterConfigurationRetrievalUID,
	}
	contexts := make([]PresentationContextItem, len(uids))
	for i, uid := range uids {
		contexts[i] = PresentationContextItem{
			ID:               byte(2*i + 1),
			AbstractSyntax:   uid,
			TransferSyntaxes: ts,
		}
	}
	return contexts
}

// ModalityPerformedProcedurePresentationContexts returns contexts for MPPS.
func ModalityPerformedProcedurePresentationContexts() []PresentationContextItem {
	ts := DefaultTransferSyntaxes()
	uids := []string{
		ModalityPerformedProcedureStepUID,
		ModalityPerformedProcedureStepRetrUID,
		ModalityPerformedProcedureStepNotifUID,
	}
	contexts := make([]PresentationContextItem, len(uids))
	for i, uid := range uids {
		contexts[i] = PresentationContextItem{
			ID:               byte(2*i + 1),
			AbstractSyntax:   uid,
			TransferSyntaxes: ts,
		}
	}
	return contexts
}

// UnifiedProcedureStepPresentationContexts returns contexts for UPS.
func UnifiedProcedureStepPresentationContexts() []PresentationContextItem {
	ts := DefaultTransferSyntaxes()
	uids := []string{
		UnifiedProcedureStepPushUID,
		UnifiedProcedureStepWatchUID,
		UnifiedProcedureStepPullUID,
		UnifiedProcedureStepEventUID,
		UnifiedProcedureStepQueryUID,
	}
	contexts := make([]PresentationContextItem, len(uids))
	for i, uid := range uids {
		contexts[i] = PresentationContextItem{
			ID:               byte(2*i + 1),
			AbstractSyntax:   uid,
			TransferSyntaxes: ts,
		}
	}
	return contexts
}

// InstanceAvailabilityPresentationContexts returns contexts for Instance Availability.
func InstanceAvailabilityPresentationContexts() []PresentationContextItem {
	ts := DefaultTransferSyntaxes()
	return []PresentationContextItem{
		{ID: 1, AbstractSyntax: InstanceAvailabilityNotificationUID, TransferSyntaxes: ts},
	}
}

// SubstanceAdministrationPresentationContexts returns contexts for Substance Administration.
func SubstanceAdministrationPresentationContexts() []PresentationContextItem {
	ts := DefaultTransferSyntaxes()
	uids := []string{
		SubstanceAdministrationLoggingUID,
		ProductCharacteristicsQueryUID,
		SubstanceApprovalQueryUID,
	}
	contexts := make([]PresentationContextItem, len(uids))
	for i, uid := range uids {
		contexts[i] = PresentationContextItem{
			ID:               byte(2*i + 1),
			AbstractSyntax:   uid,
			TransferSyntaxes: ts,
		}
	}
	return contexts
}

// NonPatientObjectPresentationContexts returns contexts for every non-patient SOP
// class — the storage classes and the information models used to query and
// retrieve them.
//
// See AllNonPatientSOPClassUIDs for the list and why both halves are in it.
func NonPatientObjectPresentationContexts() []PresentationContextItem {
	return contextsFor(AllNonPatientSOPClassUIDs()...)
}

// AllNonPatientSOPClassUIDs returns every non-patient SOP class: the storage
// classes and the information models used to query and retrieve them.
//
// Both halves are here because both are needed to do anything useful. Storing a
// hanging protocol and never being able to find it again is not a workflow, and
// this helper used to propose only the five storage classes — so the documented
// way to reach these services could store but not query, which a test of the SOP
// class list alone would not have caught.
//
// An SCP passes this to SetSupportedAbstractSyntaxes; an SCU gets the same set as
// presentation contexts from NonPatientObjectPresentationContexts.
func AllNonPatientSOPClassUIDs() []string {
	return []string{
		// Storage.
		HangingProtocolStorageUID,
		ColorPaletteStorageUID,
		GenericImplantTemplateUID,
		ImplantAssemblyTemplateUID,
		ImplantTemplateGroupUID,
		ProtocolApprovalStorageUID,

		// The information models. Query/retrieve against a single level, with no
		// QueryRetrieveLevel: a non-patient object is not filed under a patient, so
		// there is no hierarchy to descend (PS3.4 GG.2).
		HangingProtocolInformationModelFindUID,
		HangingProtocolInformationModelMoveUID,
		HangingProtocolInformationModelGetUID,

		ColorPaletteInformationModelFindUID,
		ColorPaletteInformationModelMoveUID,
		ColorPaletteInformationModelGetUID,

		DefinedProcedureProtocolInformationModelFindUID,
		DefinedProcedureProtocolInformationModelMoveUID,
		DefinedProcedureProtocolInformationModelGetUID,

		GenericImplantTemplateInformationModelFindUID,
		GenericImplantTemplateInformationModelMoveUID,
		GenericImplantTemplateInformationModelGetUID,

		ImplantAssemblyTemplateInformationModelFindUID,
		ImplantAssemblyTemplateInformationModelMoveUID,
		ImplantAssemblyTemplateInformationModelGetUID,

		ImplantTemplateGroupInformationModelFindUID,
		ImplantTemplateGroupInformationModelMoveUID,
		ImplantTemplateGroupInformationModelGetUID,

		ProtocolApprovalInformationModelFindUID,
		ProtocolApprovalInformationModelMoveUID,
		ProtocolApprovalInformationModelGetUID,
	}
}

// RelevantPatientInformationPresentationContexts returns contexts for the three
// Relevant Patient Information Query SOP classes.
//
// The service is C-FIND, so an SCP serving it implements FindHandler and
// distinguishes the model by the abstract syntax the request arrived on —
// FindWithSOPClass on the requesting side names one explicitly.
func RelevantPatientInformationPresentationContexts() []PresentationContextItem {
	return contextsFor(
		GeneralRelevantPatientInfoQueryUID,
		BreastImagingRelevantPatientInfoQueryUID,
		CardiacRelevantPatientInfoQueryUID,
	)
}

// DisplaySystemPresentationContexts returns contexts for the Display System SOP
// class, whose service is N-GET against DisplaySystemInstanceUID.
func DisplaySystemPresentationContexts() []PresentationContextItem {
	return contextsFor(DisplaySystemUID)
}

// MediaCreationManagementPresentationContexts returns contexts for Media
// Creation Management, whose services are N-CREATE, N-ACTION and N-GET.
func MediaCreationManagementPresentationContexts() []PresentationContextItem {
	return contextsFor(MediaCreationManagementUID)
}

// EventLoggingPresentationContexts returns contexts for the two logging SOP
// classes, whose service is N-ACTION against a well-known instance.
func EventLoggingPresentationContexts() []PresentationContextItem {
	return contextsFor(ProceduralEventLoggingUID, SubstanceAdministrationLoggingUID)
}

// contextsFor builds one presentation context per abstract syntax, numbered with
// the odd IDs the standard requires.
func contextsFor(abstractSyntaxes ...string) []PresentationContextItem {
	contexts := make([]PresentationContextItem, 0, len(abstractSyntaxes))
	for i, syntax := range abstractSyntaxes {
		contexts = append(contexts, PresentationContextItem{
			ID:               byte(i*2 + 1),
			AbstractSyntax:   syntax,
			TransferSyntaxes: DefaultTransferSyntaxes(),
		})
	}
	return contexts
}

// maxPresentationContexts is how many presentation contexts an association
// may propose: their IDs are the odd numbers from 1 to 255 (PS3.8 9.3.2.2).
const maxPresentationContexts = 128

// uncompressedSyntaxes are the syntaxes of the uncompressed context GetContexts
// proposes for each class.
var uncompressedSyntaxes = []string{ExplicitVRLittleEndianUID, ImplicitVRLittleEndianUID}

// GetContexts proposes the presentation contexts of a C-GET: retrieveClass
// first, then, for each storage class in the order given, one context of
// Explicit and Implicit VR Little Endian and one context for each syntax of
// compressed, each alone, so that an instance stored in any of them can be
// sent back as stored. A peer that accepts a context of several syntaxes
// takes one of them, so only a context of one syntax promises that syntax.
//
// An association holds at most 128 contexts. Classes that do not fit are
// left out, and the last class that fits only in part keeps its uncompressed
// context and as many of its compressed ones as fit.
//
// As a C-GET requestor this side is the SCP of the storage contexts, and a
// peer that holds to PS3.7 D.3.3.4 sends on them only when the requestor
// proposed the SCP role for their classes; propose it with
// ExtendedNegotiation.RoleSelections, which DefaultGetRoleSelections gives
// for these contexts.
func GetContexts(retrieveClass string, classes, compressed []string) []PresentationContextItem {
	contexts := []PresentationContextItem{{ID: 1, AbstractSyntax: retrieveClass,
		TransferSyntaxes: []string{ExplicitVRLittleEndianUID, ImplicitVRLittleEndianUID}}}
	return appendStorageContexts(contexts, classes, compressed)
}

// appendStorageContexts adds GetContexts' storage contexts for classes to
// contexts, numbering on from the last, up to the limit.
func appendStorageContexts(contexts []PresentationContextItem, classes, compressed []string) []PresentationContextItem {
	add := func(class string, syntaxes []string) bool {
		if len(contexts) >= maxPresentationContexts {
			return false
		}
		contexts = append(contexts, PresentationContextItem{ID: byte(2*len(contexts) + 1),
			AbstractSyntax: class, TransferSyntaxes: append([]string(nil), syntaxes...)})
		return true
	}
	for _, class := range classes {
		if !add(class, uncompressedSyntaxes) {
			break
		}
		for _, syntax := range compressed {
			if !add(class, []string{syntax}) {
				break
			}
		}
	}
	return contexts
}

// GetImageClasses are the image storage classes DefaultGetContexts proposes
// in compressed syntaxes, the commonest first.
func GetImageClasses() []string {
	return []string{
		CTImageStorageUID, MRImageStorageUID, CRImageStorageUID, DigitalXRayImageStorageUID,
		DigitalMammographyImageStoragePresentUID, USImageStorageUID, UltrasoundMultiFrameImageStorageUID,
		SecondaryCaptureImageStorageUID, XRayAngiographicImageStorageUID, XRayRadiofluoroscopicImageStorageUID,
		PositronEmissionTomographyImageUID, NuclearMedicineImageStorageUID, EnhancedCTImageStorageUID,
		EnhancedMRImageStorageUID,
	}
}

// GetDocumentClasses are the classes DefaultGetContexts proposes in the
// uncompressed syntaxes alone, which have no pixel data to compress.
func GetDocumentClasses() []string {
	return []string{
		BasicTextSRStorageUID, EnhancedSRStorageUID, ComprehensiveSRStorageUID, KeyObjectSelectionDocumentUID,
		GrayscaleSoftcopyPresentationStateUID, EncapsulatedPDFStorageUID,
	}
}

// GetCompressedSyntaxes are the compressed syntaxes DefaultGetContexts
// proposes for each image class: those an archive most often holds.
func GetCompressedSyntaxes() []string {
	return []string{
		JPEGLosslessSV1UID, JPEGLosslessProcess14UID, JPEGBaselineUID, JPEG2000LosslessUID, JPEG2000UID,
		JPEGLSLosslessUID, RLELosslessUID,
	}
}

// DefaultGetContexts is GetContexts for a retrieve whose SOP classes are not
// known beforehand, as when a node does not answer SOP Classes in Study:
// GetDocumentClasses in the uncompressed syntaxes, then GetImageClasses each
// uncompressed and in each of GetCompressedSyntaxes. That is 119
// contexts, within the 128 an association holds.
func DefaultGetContexts(retrieveClass string) []PresentationContextItem {
	contexts := GetContexts(retrieveClass, GetDocumentClasses(), nil)
	return appendStorageContexts(contexts, GetImageClasses(), GetCompressedSyntaxes())
}

// DefaultGetRoleSelections proposes the SCP role for every storage class of
// contexts, as GetContexts made them with the retrieve class first: what a
// C-GET requestor proposes so that a peer that holds to PS3.7 D.3.3.4 sends
// on them.
func DefaultGetRoleSelections(contexts []PresentationContextItem) []SCPSCURoleSelection {
	var roles []SCPSCURoleSelection
	seen := map[string]bool{}
	for _, c := range contexts[min(1, len(contexts)):] {
		if !seen[c.AbstractSyntax] {
			seen[c.AbstractSyntax] = true
			roles = append(roles, SCPSCURoleSelection{SOPClassUID: c.AbstractSyntax, SCPRole: true})
		}
	}
	return roles
}
