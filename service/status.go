package service

// Comprehensive DICOM status codes organized by service class.
// Reference: DICOM PS3.4, pynetdicom status.py

// --- General Status Codes (all services) ---
const (
	// StatusNoSuchSOPInstance is 0112H. PS3.7 Annex C gives that code to "No
	// Such SOP Instance"; "Refused: Out of Resources" is a C-service status in
	// the A7xxH range, and this constant carried that name (#137). A handler
	// reporting exhaustion with it told the peer the instance did not exist,
	// and a peer that retries on a resource failure would not retry.
	StatusNoSuchSOPInstance uint16 = 0x0112

	StatusRefusedSOPClassNotSupported uint16 = 0x0122
	StatusRefusedNotAuthorized        uint16 = 0x0124
	StatusInvalidArgumentValue        uint16 = 0x0115
	StatusInvalidObjectInstance       uint16 = 0x0117
	StatusMissingAttribute            uint16 = 0x0120
	StatusMistypedArgument            uint16 = 0x0212
	StatusNoSuchArgument              uint16 = 0x0114
	StatusNoSuchSOPClass              uint16 = 0x0118
	StatusProcessingFailure           uint16 = 0x0110
	StatusResourceLimitation          uint16 = 0x0213
	StatusUnrecognizedOperation       uint16 = 0x0211
	StatusDuplicateInvocation         uint16 = 0x0210

	// StatusInvalidAttributeValue is 0106H, Invalid attribute value (PS3.7
	// C.4.2): an attribute the request carried has a value the SCP cannot
	// accept, named by Offending Element (0000,0901).
	StatusInvalidAttributeValue uint16 = 0x0106
)

// --- Storage Service Status Codes ---
const (
	StatusStorageCoercionOfDataElements  uint16 = 0xB000
	StatusStorageDataSetNotMatchSOPClass uint16 = 0xB007
	StatusStorageElementsDiscarded       uint16 = 0xB006
)

// --- Query/Retrieve Service Status Codes ---
const (
	StatusQROptionalKeysNotSupported  uint16 = 0x0001
	StatusQRSubOpsOneOrMoreFailures   uint16 = 0xB000
	StatusQRRefusedOutOfResourcesFind uint16 = 0xA700
	StatusQRRefusedOutOfResourcesMove uint16 = 0xA701
	StatusQRIdentifierNotMatch        uint16 = 0xA900
	StatusQRMoveDestinationUnknown    uint16 = 0xA801
	StatusQRCancelMatchingTerminated  uint16 = 0xFE00
	StatusQRPendingMatches            uint16 = 0xFF00
	StatusQRPendingMatchesWarning     uint16 = 0xFF01
)

// --- Print Management Service Status Codes ---
const (
	StatusPrintFilmSessionEmpty        uint16 = 0xB600
	StatusPrintFilmSessionPrintingDone uint16 = 0xB601
	StatusPrintFilmSessionSomePrinted  uint16 = 0xB602
	StatusPrintFilmBoxEmpty            uint16 = 0xB603
	StatusPrintImageDemagnified        uint16 = 0xB604
	StatusPrintMinMaxDensityOutOfRange uint16 = 0xB605
	StatusPrintImageCropped            uint16 = 0xB609
	StatusPrintImageDecimated          uint16 = 0xB60A
)

// --- Modality Worklist Status Codes ---
const (
	StatusWorklistRefusedOutOfResources uint16 = 0xA700
	StatusWorklistIdentifierNotMatch    uint16 = 0xA900
	StatusWorklistCancelMatchTerminated uint16 = 0xFE00
	StatusWorklistPendingMatches        uint16 = 0xFF00
	StatusWorklistPendingMatchesWarning uint16 = 0xFF01
)

// --- Unified Procedure Step Status Codes ---
//
// PS3.4 Table CC.2.5-3 and CC.2.6-3. Five of the six constants that used to be
// here had values belonging to a different condition than their names described
// — 0xC301 is a missing Transaction UID, not an unupdatable step, and "already
// IN PROGRESS" is 0xC302 rather than 0xC310. Nothing used them, so they are
// corrected rather than aliased.
const (
	// StatusUPSNotUpdatable is returned when the step has reached a final state.
	StatusUPSNotUpdatable uint16 = 0xC300

	// StatusUPSTransactionUIDMissing is returned when the Transaction UID is
	// absent or does not match the one issued when the step went IN PROGRESS.
	// It is the lock that keeps two performers from updating one step.
	StatusUPSTransactionUIDMissing uint16 = 0xC301

	// StatusUPSAlreadyInProgress is returned when a step is asked to start twice.
	StatusUPSAlreadyInProgress uint16 = 0xC302

	// StatusUPSMayOnlyBeScheduledByCreate is returned when SCHEDULED is
	// requested by N-SET or N-ACTION; a step only enters that state at creation.
	StatusUPSMayOnlyBeScheduledByCreate uint16 = 0xC303

	// StatusUPSFinalStateRequirementsNotMet is returned when the attributes a
	// state change requires are absent.
	StatusUPSFinalStateRequirementsNotMet uint16 = 0xC304

	// StatusUPSNoSuchProcedureStep is returned for a SOP Instance UID this SCP
	// does not manage.
	StatusUPSNoSuchProcedureStep uint16 = 0xC307

	// StatusUPSUnknownReceivingAE is returned when a requested receiving AE
	// title is not one this SCP knows.
	StatusUPSUnknownReceivingAE uint16 = 0xC308

	// StatusUPSStateWasNotScheduled is returned when a step created with a state
	// other than SCHEDULED was expected to be scheduled.
	StatusUPSStateWasNotScheduled uint16 = 0xC309

	// StatusUPSNotInProgress is returned when an update requires the step to be
	// running and it is not.
	StatusUPSNotInProgress uint16 = 0xC310

	// StatusUPSAlreadyCompleted is returned when a completed step is asked to
	// change state.
	StatusUPSAlreadyCompleted uint16 = 0xC311

	// StatusUPSPerformerCannotBeContacted and StatusUPSPerformerChoosesNotToCancel
	// answer a cancellation request that the performer did not honor.
	StatusUPSPerformerCannotBeContacted  uint16 = 0xC312
	StatusUPSPerformerChoosesNotToCancel uint16 = 0xC313

	// StatusUPSActionNotAppropriate is returned for an action type that does not
	// apply to the named instance.
	StatusUPSActionNotAppropriate uint16 = 0xC314

	// StatusUPSEventReportsNotSupported is returned by an SCP that does not
	// implement the Watch service's event reporting.
	StatusUPSEventReportsNotSupported uint16 = 0xC315

	// Warnings: the operation succeeded, with something worth saying.
	StatusUPSCreatedWithModifications uint16 = 0xB300
	StatusUPSDeletionLockNotGranted   uint16 = 0xB301
	StatusUPSAlreadyCanceled          uint16 = 0xB304
	StatusUPSCoercedInvalidValues     uint16 = 0xB305
	StatusUPSAlreadyInStateCompleted  uint16 = 0xB306
)

// --- Storage Commitment Status Codes ---
const (
	StatusStorageCommitmentRefused            uint16 = 0x0110
	StatusStorageCommitmentNoSuchObject       uint16 = 0x0112
	StatusStorageCommitmentResourceLimitation uint16 = 0x0213 // not 0xA700, a C-service status (#114)
)

// StatusCategory represents the category of a DICOM status code.
type StatusCategory int

const (
	StatusCategorySuccess StatusCategory = iota
	StatusCategoryPending
	StatusCategoryCancel
	StatusCategoryWarning
	StatusCategoryFailure
	StatusCategoryUnknown
)

// String returns the name of the status category.
func (sc StatusCategory) String() string {
	switch sc {
	case StatusCategorySuccess:
		return "Success"
	case StatusCategoryPending:
		return "Pending"
	case StatusCategoryCancel:
		return "Cancel"
	case StatusCategoryWarning:
		return "Warning"
	case StatusCategoryFailure:
		return "Failure"
	default:
		return "Unknown"
	}
}

// CategorizeStatus returns the category of a DICOM status code, by the
// encoding of PS3.7 Annex C: Warning is 0001, Bxxx, 0107 (Attribute list
// error) and 0116 (Attribute Value out of range); Failure is Axxx, Cxxx and
// every other 01xx and 02xx. 0107 and 0116 are N-service warnings: the
// attributes that could be read or set were, and the operation was
// performed.
func CategorizeStatus(status uint16) StatusCategory {
	switch {
	case status == 0x0000:
		return StatusCategorySuccess
	case status == 0xFE00:
		return StatusCategoryCancel
	case status == 0xFF00 || status == 0xFF01:
		return StatusCategoryPending
	case status&0xF000 == 0xB000:
		return StatusCategoryWarning
	case status == 0x0001, status == 0x0107, status == 0x0116:
		return StatusCategoryWarning
	default:
		return StatusCategoryFailure
	}
}

// IsSuccess returns true if the status indicates success.
func IsSuccess(status uint16) bool {
	return CategorizeStatus(status) == StatusCategorySuccess
}

// IsFailure returns true if the status indicates failure.
func IsFailure(status uint16) bool {
	return CategorizeStatus(status) == StatusCategoryFailure
}

// IsWarning returns true if the status indicates a warning.
func IsWarning(status uint16) bool {
	return CategorizeStatus(status) == StatusCategoryWarning
}

// IsCancel returns true if the status indicates cancellation.
func IsCancel(status uint16) bool {
	return CategorizeStatus(status) == StatusCategoryCancel
}

// DICOM status values.
const (
	StatusSuccess        uint16 = 0x0000
	StatusCancel         uint16 = 0xFE00
	StatusPending        uint16 = 0xFF00
	StatusPendingWarning uint16 = 0xFF01
	StatusWarning        uint16 = 0x0001 // Coercion of Data Elements warning
	StatusOutOfResources uint16 = 0xA700
	// StatusOutOfResourcesSubOperations is A702, Refused: Out of resources -
	// Unable to perform sub-operations (PS3.4 C.4.2.1.5): the failure status of
	// a retrieval whose every sub-operation failed.
	StatusOutOfResourcesSubOperations uint16 = 0xA702
	StatusUnableToProcess             uint16 = 0xC000
	StatusDataSetNotMatch             uint16 = 0xA900
	StatusMoveDestUnknown             uint16 = 0xA801
	StatusClassNotSupported           uint16 = 0x0122
	StatusDuplicateSOPInstance        uint16 = 0x0111

	// StatusGetWarningPartial reports that a C-GET or C-MOVE completed but one
	// or more sub-operations failed (PS3.4 Annex C.4.3.1.4).
	StatusGetWarningPartial uint16 = 0xB000
)

// IsPending returns true if the status indicates more results to follow.
func IsPending(status uint16) bool {
	return status == StatusPending || status == StatusPendingWarning
}
