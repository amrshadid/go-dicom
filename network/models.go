package network

// The service class models (statuses, SOP Class and Transfer Syntax UIDs,
// UPS, Storage Commitment, Instance Availability, worklist streaming, the
// Query/Retrieve extended negotiation) are in package service, which knows no
// transport; network serves them over DIMSE. Their names here are aliases of
// the ones there, kept so that code written against network compiles
// unchanged and a network.UPSService is a service.UPSService.

import (
	"context"
	"errors"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/servicecore"
	"github.com/amrshadid/go-dicom/service"
)

const (
	// StatusSuccess is [service.StatusSuccess].
	StatusSuccess uint16 = service.StatusSuccess
	// StatusCancel is [service.StatusCancel].
	StatusCancel uint16 = service.StatusCancel
	// StatusPending is [service.StatusPending].
	StatusPending uint16 = service.StatusPending
	// StatusPendingWarning is [service.StatusPendingWarning].
	StatusPendingWarning uint16 = service.StatusPendingWarning
	// StatusWarning is [service.StatusWarning].
	StatusWarning uint16 = service.StatusWarning
	// StatusOutOfResources is [service.StatusOutOfResources].
	StatusOutOfResources uint16 = service.StatusOutOfResources
	// StatusOutOfResourcesSubOperations is [service.StatusOutOfResourcesSubOperations].
	StatusOutOfResourcesSubOperations uint16 = service.StatusOutOfResourcesSubOperations
	// StatusUnableToProcess is [service.StatusUnableToProcess].
	StatusUnableToProcess uint16 = service.StatusUnableToProcess
	// StatusDataSetNotMatch is [service.StatusDataSetNotMatch].
	StatusDataSetNotMatch uint16 = service.StatusDataSetNotMatch
	// StatusMoveDestUnknown is [service.StatusMoveDestUnknown].
	StatusMoveDestUnknown uint16 = service.StatusMoveDestUnknown
	// StatusClassNotSupported is [service.StatusClassNotSupported].
	StatusClassNotSupported uint16 = service.StatusClassNotSupported
	// StatusDuplicateSOPInstance is [service.StatusDuplicateSOPInstance].
	StatusDuplicateSOPInstance uint16 = service.StatusDuplicateSOPInstance
	// StatusGetWarningPartial is [service.StatusGetWarningPartial].
	StatusGetWarningPartial uint16 = service.StatusGetWarningPartial
)

// IsPending is [service.IsPending].
func IsPending(status uint16) bool {
	return service.IsPending(status)
}

// StorageCommitmentProvider is [service.StorageCommitmentProvider].
type StorageCommitmentProvider = service.StorageCommitmentProvider

const (
	// AvailabilityOnline is [service.AvailabilityOnline].
	AvailabilityOnline = service.AvailabilityOnline
	// AvailabilityNearline is [service.AvailabilityNearline].
	AvailabilityNearline = service.AvailabilityNearline
	// AvailabilityOffline is [service.AvailabilityOffline].
	AvailabilityOffline = service.AvailabilityOffline
	// AvailabilityUnavailable is [service.AvailabilityUnavailable].
	AvailabilityUnavailable = service.AvailabilityUnavailable
)

// InstanceAvailability is [service.InstanceAvailability].
type InstanceAvailability = service.InstanceAvailability

// AvailableSeries is [service.AvailableSeries].
type AvailableSeries = service.AvailableSeries

// AvailableInstance is [service.AvailableInstance].
type AvailableInstance = service.AvailableInstance

// BuildInstanceAvailability is [service.BuildInstanceAvailability].
func BuildInstanceAvailability(n *InstanceAvailability) (*dataset.Dataset, error) {
	return service.BuildInstanceAvailability(n)
}

// ParseInstanceAvailability is [service.ParseInstanceAvailability].
func ParseInstanceAvailability(ds *dataset.Dataset) (*InstanceAvailability, error) {
	return service.ParseInstanceAvailability(ds)
}

const (
	// VerificationSOPClassUID is [service.VerificationSOPClassUID].
	VerificationSOPClassUID = service.VerificationSOPClassUID
	// CTImageStorageUID is [service.CTImageStorageUID].
	CTImageStorageUID = service.CTImageStorageUID
	// EnhancedCTImageStorageUID is [service.EnhancedCTImageStorageUID].
	EnhancedCTImageStorageUID = service.EnhancedCTImageStorageUID
	// MRImageStorageUID is [service.MRImageStorageUID].
	MRImageStorageUID = service.MRImageStorageUID
	// EnhancedMRImageStorageUID is [service.EnhancedMRImageStorageUID].
	EnhancedMRImageStorageUID = service.EnhancedMRImageStorageUID
	// USImageStorageUID is [service.USImageStorageUID].
	USImageStorageUID = service.USImageStorageUID
	// SecondaryCaptureImageStorageUID is [service.SecondaryCaptureImageStorageUID].
	SecondaryCaptureImageStorageUID = service.SecondaryCaptureImageStorageUID
	// XRayAngiographicImageStorageUID is [service.XRayAngiographicImageStorageUID].
	XRayAngiographicImageStorageUID = service.XRayAngiographicImageStorageUID
	// DigitalXRayImageStorageUID is [service.DigitalXRayImageStorageUID].
	DigitalXRayImageStorageUID = service.DigitalXRayImageStorageUID
	// CRImageStorageUID is [service.CRImageStorageUID].
	CRImageStorageUID = service.CRImageStorageUID
	// PatientRootQueryRetrieveFind is [service.PatientRootQueryRetrieveFind].
	PatientRootQueryRetrieveFind = service.PatientRootQueryRetrieveFind
	// PatientRootQueryRetrieveMove is [service.PatientRootQueryRetrieveMove].
	PatientRootQueryRetrieveMove = service.PatientRootQueryRetrieveMove
	// PatientRootQueryRetrieveGet is [service.PatientRootQueryRetrieveGet].
	PatientRootQueryRetrieveGet = service.PatientRootQueryRetrieveGet
	// StudyRootQueryRetrieveFind is [service.StudyRootQueryRetrieveFind].
	StudyRootQueryRetrieveFind = service.StudyRootQueryRetrieveFind
	// StudyRootQueryRetrieveMove is [service.StudyRootQueryRetrieveMove].
	StudyRootQueryRetrieveMove = service.StudyRootQueryRetrieveMove
	// StudyRootQueryRetrieveGet is [service.StudyRootQueryRetrieveGet].
	StudyRootQueryRetrieveGet = service.StudyRootQueryRetrieveGet
	// PatientStudyOnlyQueryRetrieveFind is [service.PatientStudyOnlyQueryRetrieveFind].
	PatientStudyOnlyQueryRetrieveFind = service.PatientStudyOnlyQueryRetrieveFind
	// PatientStudyOnlyQueryRetrieveMove is [service.PatientStudyOnlyQueryRetrieveMove].
	PatientStudyOnlyQueryRetrieveMove = service.PatientStudyOnlyQueryRetrieveMove
	// PatientStudyOnlyQueryRetrieveGet is [service.PatientStudyOnlyQueryRetrieveGet].
	PatientStudyOnlyQueryRetrieveGet = service.PatientStudyOnlyQueryRetrieveGet
)

const (
	// ImplicitVRLittleEndianUID is [service.ImplicitVRLittleEndianUID].
	ImplicitVRLittleEndianUID = service.ImplicitVRLittleEndianUID
	// ExplicitVRLittleEndianUID is [service.ExplicitVRLittleEndianUID].
	ExplicitVRLittleEndianUID = service.ExplicitVRLittleEndianUID
	// DeflatedExplicitVRLittleEndianUID is [service.DeflatedExplicitVRLittleEndianUID].
	DeflatedExplicitVRLittleEndianUID = service.DeflatedExplicitVRLittleEndianUID
	// ExplicitVRBigEndianUID is [service.ExplicitVRBigEndianUID].
	ExplicitVRBigEndianUID = service.ExplicitVRBigEndianUID
	// JPEGBaselineUID is [service.JPEGBaselineUID].
	JPEGBaselineUID = service.JPEGBaselineUID
	// JPEGExtendedUID is [service.JPEGExtendedUID].
	JPEGExtendedUID = service.JPEGExtendedUID
	// JPEGLosslessProcess14UID is [service.JPEGLosslessProcess14UID].
	JPEGLosslessProcess14UID = service.JPEGLosslessProcess14UID
	// JPEGLosslessSV1UID is [service.JPEGLosslessSV1UID].
	JPEGLosslessSV1UID = service.JPEGLosslessSV1UID
	// Deprecated: use JPEGLosslessSV1UID, which names the same syntax
	// accurately. Retained so existing callers keep compiling.
	JPEGLosslessUID = JPEGLosslessSV1UID
	// JPEGLSLosslessUID is [service.JPEGLSLosslessUID].
	JPEGLSLosslessUID = service.JPEGLSLosslessUID
	// JPEGLSNearLosslessUID is [service.JPEGLSNearLosslessUID].
	JPEGLSNearLosslessUID = service.JPEGLSNearLosslessUID
	// JPEG2000LosslessUID is [service.JPEG2000LosslessUID].
	JPEG2000LosslessUID = service.JPEG2000LosslessUID
	// JPEG2000UID is [service.JPEG2000UID].
	JPEG2000UID = service.JPEG2000UID
	// JPEG2000Part2MultiComponentLosslessUID is [service.JPEG2000Part2MultiComponentLosslessUID].
	JPEG2000Part2MultiComponentLosslessUID = service.JPEG2000Part2MultiComponentLosslessUID
	// JPEG2000Part2MultiComponentUID is [service.JPEG2000Part2MultiComponentUID].
	JPEG2000Part2MultiComponentUID = service.JPEG2000Part2MultiComponentUID
	// JPIPReferencedUID is [service.JPIPReferencedUID].
	JPIPReferencedUID = service.JPIPReferencedUID
	// JPIPReferencedDeflateUID is [service.JPIPReferencedDeflateUID].
	JPIPReferencedDeflateUID = service.JPIPReferencedDeflateUID
	// MPEG2MainProfileUID is [service.MPEG2MainProfileUID].
	MPEG2MainProfileUID = service.MPEG2MainProfileUID
	// MPEG2MainProfileFragmentUID is [service.MPEG2MainProfileFragmentUID].
	MPEG2MainProfileFragmentUID = service.MPEG2MainProfileFragmentUID
	// MPEG2MainProfileHighUID is [service.MPEG2MainProfileHighUID].
	MPEG2MainProfileHighUID = service.MPEG2MainProfileHighUID
	// MPEG2MainProfileHighFragmentUID is [service.MPEG2MainProfileHighFragmentUID].
	MPEG2MainProfileHighFragmentUID = service.MPEG2MainProfileHighFragmentUID
	// MPEG4AVCH264HighProfileUID is [service.MPEG4AVCH264HighProfileUID].
	MPEG4AVCH264HighProfileUID = service.MPEG4AVCH264HighProfileUID
	// MPEG4AVCH264HighProfileFragmentUID is [service.MPEG4AVCH264HighProfileFragmentUID].
	MPEG4AVCH264HighProfileFragmentUID = service.MPEG4AVCH264HighProfileFragmentUID
	// MPEG4AVCH264BDCompatibleUID is [service.MPEG4AVCH264BDCompatibleUID].
	MPEG4AVCH264BDCompatibleUID = service.MPEG4AVCH264BDCompatibleUID
	// MPEG4AVCH264BDCompatibleFragmentUID is [service.MPEG4AVCH264BDCompatibleFragmentUID].
	MPEG4AVCH264BDCompatibleFragmentUID = service.MPEG4AVCH264BDCompatibleFragmentUID
	// MPEG4AVCH264HighProfile2DUID is [service.MPEG4AVCH264HighProfile2DUID].
	MPEG4AVCH264HighProfile2DUID = service.MPEG4AVCH264HighProfile2DUID
	// MPEG4AVCH264HighProfile2DFragmentUID is [service.MPEG4AVCH264HighProfile2DFragmentUID].
	MPEG4AVCH264HighProfile2DFragmentUID = service.MPEG4AVCH264HighProfile2DFragmentUID
	// MPEG4AVCH264HighProfile3DUID is [service.MPEG4AVCH264HighProfile3DUID].
	MPEG4AVCH264HighProfile3DUID = service.MPEG4AVCH264HighProfile3DUID
	// MPEG4AVCH264HighProfile3DFragmentUID is [service.MPEG4AVCH264HighProfile3DFragmentUID].
	MPEG4AVCH264HighProfile3DFragmentUID = service.MPEG4AVCH264HighProfile3DFragmentUID
	// MPEG4AVCH264StereoHighProfileUID is [service.MPEG4AVCH264StereoHighProfileUID].
	MPEG4AVCH264StereoHighProfileUID = service.MPEG4AVCH264StereoHighProfileUID
	// MPEG4AVCH264StereoHighFragmentUID is [service.MPEG4AVCH264StereoHighFragmentUID].
	MPEG4AVCH264StereoHighFragmentUID = service.MPEG4AVCH264StereoHighFragmentUID
	// HEVCH265MainProfileUID is [service.HEVCH265MainProfileUID].
	HEVCH265MainProfileUID = service.HEVCH265MainProfileUID
	// HEVCH265Main10ProfileUID is [service.HEVCH265Main10ProfileUID].
	HEVCH265Main10ProfileUID = service.HEVCH265Main10ProfileUID
	// JPEGXLLosslessUID is [service.JPEGXLLosslessUID].
	JPEGXLLosslessUID = service.JPEGXLLosslessUID
	// JPEGXLJPEGRecompressionUID is [service.JPEGXLJPEGRecompressionUID].
	JPEGXLJPEGRecompressionUID = service.JPEGXLJPEGRecompressionUID
	// JPEGXLUID is [service.JPEGXLUID].
	JPEGXLUID = service.JPEGXLUID
	// HTJ2KLosslessUID is [service.HTJ2KLosslessUID].
	HTJ2KLosslessUID = service.HTJ2KLosslessUID
	// HTJ2KLosslessRPCLUID is [service.HTJ2KLosslessRPCLUID].
	HTJ2KLosslessRPCLUID = service.HTJ2KLosslessRPCLUID
	// HTJ2KUID is [service.HTJ2KUID].
	HTJ2KUID = service.HTJ2KUID
	// JPIPHTJ2KReferencedUID is [service.JPIPHTJ2KReferencedUID].
	JPIPHTJ2KReferencedUID = service.JPIPHTJ2KReferencedUID
	// JPIPHTJ2KReferencedDeflateUID is [service.JPIPHTJ2KReferencedDeflateUID].
	JPIPHTJ2KReferencedDeflateUID = service.JPIPHTJ2KReferencedDeflateUID
	// RLELosslessUID is [service.RLELosslessUID].
	RLELosslessUID = service.RLELosslessUID
	// DeflatedImageFrameCompressionUID is [service.DeflatedImageFrameCompressionUID].
	DeflatedImageFrameCompressionUID = service.DeflatedImageFrameCompressionUID
	// SMPTEST2110UncompressedProgressiveUID is [service.SMPTEST2110UncompressedProgressiveUID].
	SMPTEST2110UncompressedProgressiveUID = service.SMPTEST2110UncompressedProgressiveUID
	// SMPTEST2110UncompressedInterlacedUID is [service.SMPTEST2110UncompressedInterlacedUID].
	SMPTEST2110UncompressedInterlacedUID = service.SMPTEST2110UncompressedInterlacedUID
	// SMPTEST2110PCMDigitalAudioUID is [service.SMPTEST2110PCMDigitalAudioUID].
	SMPTEST2110PCMDigitalAudioUID = service.SMPTEST2110PCMDigitalAudioUID
)

// DefaultTransferSyntaxes is [service.DefaultTransferSyntaxes].
func DefaultTransferSyntaxes() []string {
	return service.DefaultTransferSyntaxes()
}

// QueryExtendedNegotiation is [service.QueryExtendedNegotiation].
type QueryExtendedNegotiation = service.QueryExtendedNegotiation

// DecodeQueryExtendedNegotiation is [service.DecodeQueryExtendedNegotiation].
func DecodeQueryExtendedNegotiation(info []byte) QueryExtendedNegotiation {
	return service.DecodeQueryExtendedNegotiation(info)
}

// RetrieveExtendedNegotiation is [service.RetrieveExtendedNegotiation].
type RetrieveExtendedNegotiation = service.RetrieveExtendedNegotiation

// DecodeRetrieveExtendedNegotiation is [service.DecodeRetrieveExtendedNegotiation].
func DecodeRetrieveExtendedNegotiation(info []byte) RetrieveExtendedNegotiation {
	return service.DecodeRetrieveExtendedNegotiation(info)
}

// AnswerQueryRetrieveNegotiation is [service.AnswerQueryRetrieveNegotiation].
func AnswerQueryRetrieveNegotiation(find QueryExtendedNegotiation,
	retrieve RetrieveExtendedNegotiation) func(sopClassUID string, proposed []byte) ([]byte, bool) {
	return service.AnswerQueryRetrieveNegotiation(find, retrieve)
}

const (
	// ComputedRadiographyImageStorageUID is [service.ComputedRadiographyImageStorageUID].
	ComputedRadiographyImageStorageUID = service.ComputedRadiographyImageStorageUID
	// DigitalXRayImageStorageForPresentationUID is [service.DigitalXRayImageStorageForPresentationUID].
	DigitalXRayImageStorageForPresentationUID = service.DigitalXRayImageStorageForPresentationUID
	// DigitalXRayImageStorageForProcessingUID is [service.DigitalXRayImageStorageForProcessingUID].
	DigitalXRayImageStorageForProcessingUID = service.DigitalXRayImageStorageForProcessingUID
	// DigitalMammographyImageStoragePresentUID is [service.DigitalMammographyImageStoragePresentUID].
	DigitalMammographyImageStoragePresentUID = service.DigitalMammographyImageStoragePresentUID
	// DigitalMammographyImageStorageProcessUID is [service.DigitalMammographyImageStorageProcessUID].
	DigitalMammographyImageStorageProcessUID = service.DigitalMammographyImageStorageProcessUID
	// DigitalIntraOralXRayImageStoragePresentUID is [service.DigitalIntraOralXRayImageStoragePresentUID].
	DigitalIntraOralXRayImageStoragePresentUID = service.DigitalIntraOralXRayImageStoragePresentUID
	// DigitalIntraOralXRayImageStorageProcessUID is [service.DigitalIntraOralXRayImageStorageProcessUID].
	DigitalIntraOralXRayImageStorageProcessUID = service.DigitalIntraOralXRayImageStorageProcessUID
)

const (
	// CTImageStorageSOP is [service.CTImageStorageSOP].
	CTImageStorageSOP = service.CTImageStorageSOP
	// EnhancedCTImageStorageSOP is [service.EnhancedCTImageStorageSOP].
	EnhancedCTImageStorageSOP = service.EnhancedCTImageStorageSOP
	// LegacyConvertedEnhancedCTImageUID is [service.LegacyConvertedEnhancedCTImageUID].
	LegacyConvertedEnhancedCTImageUID = service.LegacyConvertedEnhancedCTImageUID
	// MRImageStorageSOP is [service.MRImageStorageSOP].
	MRImageStorageSOP = service.MRImageStorageSOP
	// EnhancedMRImageStorageSOP is [service.EnhancedMRImageStorageSOP].
	EnhancedMRImageStorageSOP = service.EnhancedMRImageStorageSOP
	// MRSpectroscopyStorageUID is [service.MRSpectroscopyStorageUID].
	MRSpectroscopyStorageUID = service.MRSpectroscopyStorageUID
	// EnhancedMRColorImageStorageUID is [service.EnhancedMRColorImageStorageUID].
	EnhancedMRColorImageStorageUID = service.EnhancedMRColorImageStorageUID
	// LegacyConvertedEnhancedMRImageUID is [service.LegacyConvertedEnhancedMRImageUID].
	LegacyConvertedEnhancedMRImageUID = service.LegacyConvertedEnhancedMRImageUID
)

const (
	// UltrasoundMultiFrameImageStorageRetiredUID is [service.UltrasoundMultiFrameImageStorageRetiredUID].
	UltrasoundMultiFrameImageStorageRetiredUID = service.UltrasoundMultiFrameImageStorageRetiredUID
	// UltrasoundMultiFrameImageStorageUID is [service.UltrasoundMultiFrameImageStorageUID].
	UltrasoundMultiFrameImageStorageUID = service.UltrasoundMultiFrameImageStorageUID
	// UltrasoundImageStorageRetiredUID is [service.UltrasoundImageStorageRetiredUID].
	UltrasoundImageStorageRetiredUID = service.UltrasoundImageStorageRetiredUID
	// UltrasoundImageStorageSOP is [service.UltrasoundImageStorageSOP].
	UltrasoundImageStorageSOP = service.UltrasoundImageStorageSOP
	// EnhancedUSVolumeStorageUID is [service.EnhancedUSVolumeStorageUID].
	EnhancedUSVolumeStorageUID = service.EnhancedUSVolumeStorageUID
	// PhotoacousticImageStorageUID is [service.PhotoacousticImageStorageUID].
	PhotoacousticImageStorageUID = service.PhotoacousticImageStorageUID
)

const (
	// SecondaryCaptureImageStorageSOP is [service.SecondaryCaptureImageStorageSOP].
	SecondaryCaptureImageStorageSOP = service.SecondaryCaptureImageStorageSOP
	// MultiFrameSingleBitSecondaryCaptureUID is [service.MultiFrameSingleBitSecondaryCaptureUID].
	MultiFrameSingleBitSecondaryCaptureUID = service.MultiFrameSingleBitSecondaryCaptureUID
	// MultiFrameGrayscaleByteSecondaryCaptureUID is [service.MultiFrameGrayscaleByteSecondaryCaptureUID].
	MultiFrameGrayscaleByteSecondaryCaptureUID = service.MultiFrameGrayscaleByteSecondaryCaptureUID
	// MultiFrameGrayscaleWordSecondaryCaptureUID is [service.MultiFrameGrayscaleWordSecondaryCaptureUID].
	MultiFrameGrayscaleWordSecondaryCaptureUID = service.MultiFrameGrayscaleWordSecondaryCaptureUID
	// MultiFrameTrueColorSecondaryCaptureUID is [service.MultiFrameTrueColorSecondaryCaptureUID].
	MultiFrameTrueColorSecondaryCaptureUID = service.MultiFrameTrueColorSecondaryCaptureUID
)

const (
	// NuclearMedicineImageStorageRetiredUID is [service.NuclearMedicineImageStorageRetiredUID].
	NuclearMedicineImageStorageRetiredUID = service.NuclearMedicineImageStorageRetiredUID
	// NuclearMedicineImageStorageUID is [service.NuclearMedicineImageStorageUID].
	NuclearMedicineImageStorageUID = service.NuclearMedicineImageStorageUID
	// PositronEmissionTomographyImageUID is [service.PositronEmissionTomographyImageUID].
	PositronEmissionTomographyImageUID = service.PositronEmissionTomographyImageUID
	// EnhancedPETImageStorageUID is [service.EnhancedPETImageStorageUID].
	EnhancedPETImageStorageUID = service.EnhancedPETImageStorageUID
	// LegacyConvertedEnhancedPETImageUID is [service.LegacyConvertedEnhancedPETImageUID].
	LegacyConvertedEnhancedPETImageUID = service.LegacyConvertedEnhancedPETImageUID
)

const (
	// RTImageStorageUID is [service.RTImageStorageUID].
	RTImageStorageUID = service.RTImageStorageUID
	// RTDoseStorageUID is [service.RTDoseStorageUID].
	RTDoseStorageUID = service.RTDoseStorageUID
	// RTStructureSetStorageUID is [service.RTStructureSetStorageUID].
	RTStructureSetStorageUID = service.RTStructureSetStorageUID
	// RTBeamsTreatmentRecordUID is [service.RTBeamsTreatmentRecordUID].
	RTBeamsTreatmentRecordUID = service.RTBeamsTreatmentRecordUID
	// RTPlanStorageUID is [service.RTPlanStorageUID].
	RTPlanStorageUID = service.RTPlanStorageUID
	// RTBrachyTreatmentRecordUID is [service.RTBrachyTreatmentRecordUID].
	RTBrachyTreatmentRecordUID = service.RTBrachyTreatmentRecordUID
	// RTTreatmentSummaryRecordUID is [service.RTTreatmentSummaryRecordUID].
	RTTreatmentSummaryRecordUID = service.RTTreatmentSummaryRecordUID
	// RTIonPlanStorageUID is [service.RTIonPlanStorageUID].
	RTIonPlanStorageUID = service.RTIonPlanStorageUID
	// RTIonBeamsTreatmentRecordUID is [service.RTIonBeamsTreatmentRecordUID].
	RTIonBeamsTreatmentRecordUID = service.RTIonBeamsTreatmentRecordUID
	// RTBeamsDeliveryInstructionUID is [service.RTBeamsDeliveryInstructionUID].
	RTBeamsDeliveryInstructionUID = service.RTBeamsDeliveryInstructionUID
	// RTPatientPositionAcquisitionInstrUID is [service.RTPatientPositionAcquisitionInstrUID].
	RTPatientPositionAcquisitionInstrUID = service.RTPatientPositionAcquisitionInstrUID
)

const (
	// XRayAngiographicImageStorageSOP is [service.XRayAngiographicImageStorageSOP].
	XRayAngiographicImageStorageSOP = service.XRayAngiographicImageStorageSOP
	// EnhancedXAImageStorageUID is [service.EnhancedXAImageStorageUID].
	EnhancedXAImageStorageUID = service.EnhancedXAImageStorageUID
	// XRayRadiofluoroscopicImageStorageUID is [service.XRayRadiofluoroscopicImageStorageUID].
	XRayRadiofluoroscopicImageStorageUID = service.XRayRadiofluoroscopicImageStorageUID
	// EnhancedXRFImageStorageUID is [service.EnhancedXRFImageStorageUID].
	EnhancedXRFImageStorageUID = service.EnhancedXRFImageStorageUID
	// XRay3DAngiographicImageStorageUID is [service.XRay3DAngiographicImageStorageUID].
	XRay3DAngiographicImageStorageUID = service.XRay3DAngiographicImageStorageUID
	// XRay3DCraniofacialImageStorageUID is [service.XRay3DCraniofacialImageStorageUID].
	XRay3DCraniofacialImageStorageUID = service.XRay3DCraniofacialImageStorageUID
	// BreastTomosynthesisImageStorageUID is [service.BreastTomosynthesisImageStorageUID].
	BreastTomosynthesisImageStorageUID = service.BreastTomosynthesisImageStorageUID
	// BreastProjectionXRayImageStoragePUID is [service.BreastProjectionXRayImageStoragePUID].
	BreastProjectionXRayImageStoragePUID = service.BreastProjectionXRayImageStoragePUID
	// BreastProjectionXRayImageStoragePrUID is [service.BreastProjectionXRayImageStoragePrUID].
	BreastProjectionXRayImageStoragePrUID = service.BreastProjectionXRayImageStoragePrUID
)

const (
	// VLEndoscopicImageStorageUID is [service.VLEndoscopicImageStorageUID].
	VLEndoscopicImageStorageUID = service.VLEndoscopicImageStorageUID
	// VideoEndoscopicImageStorageUID is [service.VideoEndoscopicImageStorageUID].
	VideoEndoscopicImageStorageUID = service.VideoEndoscopicImageStorageUID
	// VLMicroscopicImageStorageUID is [service.VLMicroscopicImageStorageUID].
	VLMicroscopicImageStorageUID = service.VLMicroscopicImageStorageUID
	// VideoMicroscopicImageStorageUID is [service.VideoMicroscopicImageStorageUID].
	VideoMicroscopicImageStorageUID = service.VideoMicroscopicImageStorageUID
	// VLSlideCoordinatesMicroscopicUID is [service.VLSlideCoordinatesMicroscopicUID].
	VLSlideCoordinatesMicroscopicUID = service.VLSlideCoordinatesMicroscopicUID
	// VLPhotographicImageStorageUID is [service.VLPhotographicImageStorageUID].
	VLPhotographicImageStorageUID = service.VLPhotographicImageStorageUID
	// VideoPhotographicImageStorageUID is [service.VideoPhotographicImageStorageUID].
	VideoPhotographicImageStorageUID = service.VideoPhotographicImageStorageUID
	// OphthalmicPhotography8BitUID is [service.OphthalmicPhotography8BitUID].
	OphthalmicPhotography8BitUID = service.OphthalmicPhotography8BitUID
	// OphthalmicPhotography16BitUID is [service.OphthalmicPhotography16BitUID].
	OphthalmicPhotography16BitUID = service.OphthalmicPhotography16BitUID
	// StereometricRelationshipStorageUID is [service.StereometricRelationshipStorageUID].
	StereometricRelationshipStorageUID = service.StereometricRelationshipStorageUID
	// OphthalmicTomographyImageUID is [service.OphthalmicTomographyImageUID].
	OphthalmicTomographyImageUID = service.OphthalmicTomographyImageUID
	// WideFieldOphthalmicStereoProjectionUID is [service.WideFieldOphthalmicStereoProjectionUID].
	WideFieldOphthalmicStereoProjectionUID = service.WideFieldOphthalmicStereoProjectionUID
	// WideFieldOphthalmic3DCoordinatesUID is [service.WideFieldOphthalmic3DCoordinatesUID].
	WideFieldOphthalmic3DCoordinatesUID = service.WideFieldOphthalmic3DCoordinatesUID
	// OphthalmicOCTEnFaceImageUID is [service.OphthalmicOCTEnFaceImageUID].
	OphthalmicOCTEnFaceImageUID = service.OphthalmicOCTEnFaceImageUID
	// OphthalmicOCTBscanVolumeAnalysisUID is [service.OphthalmicOCTBscanVolumeAnalysisUID].
	OphthalmicOCTBscanVolumeAnalysisUID = service.OphthalmicOCTBscanVolumeAnalysisUID
	// VLWholeSlideMicroscopyImageUID is [service.VLWholeSlideMicroscopyImageUID].
	VLWholeSlideMicroscopyImageUID = service.VLWholeSlideMicroscopyImageUID
	// DermoscopicPhotographyImageStorageUID is [service.DermoscopicPhotographyImageStorageUID].
	DermoscopicPhotographyImageStorageUID = service.DermoscopicPhotographyImageStorageUID
	// ConfocalMicroscopyImageStorageUID is [service.ConfocalMicroscopyImageStorageUID].
	ConfocalMicroscopyImageStorageUID = service.ConfocalMicroscopyImageStorageUID
	// ConfocalMicroscopyTiledPyramidalImageUID is [service.ConfocalMicroscopyTiledPyramidalImageUID].
	ConfocalMicroscopyTiledPyramidalImageUID = service.ConfocalMicroscopyTiledPyramidalImageUID
)

const (
	// LensometryMeasurementsStorageUID is [service.LensometryMeasurementsStorageUID].
	LensometryMeasurementsStorageUID = service.LensometryMeasurementsStorageUID
	// AutorefractionMeasurementsStorageUID is [service.AutorefractionMeasurementsStorageUID].
	AutorefractionMeasurementsStorageUID = service.AutorefractionMeasurementsStorageUID
	// KeratometryMeasurementsStorageUID is [service.KeratometryMeasurementsStorageUID].
	KeratometryMeasurementsStorageUID = service.KeratometryMeasurementsStorageUID
	// SubjectiveRefractionMeasurementsUID is [service.SubjectiveRefractionMeasurementsUID].
	SubjectiveRefractionMeasurementsUID = service.SubjectiveRefractionMeasurementsUID
	// VisualAcuityMeasurementsStorageUID is [service.VisualAcuityMeasurementsStorageUID].
	VisualAcuityMeasurementsStorageUID = service.VisualAcuityMeasurementsStorageUID
	// SpectaclePrescriptionReportStorageUID is [service.SpectaclePrescriptionReportStorageUID].
	SpectaclePrescriptionReportStorageUID = service.SpectaclePrescriptionReportStorageUID
	// OphthalmicAxialMeasurementsStorageUID is [service.OphthalmicAxialMeasurementsStorageUID].
	OphthalmicAxialMeasurementsStorageUID = service.OphthalmicAxialMeasurementsStorageUID
	// IntraocularLensCalculationsStorageUID is [service.IntraocularLensCalculationsStorageUID].
	IntraocularLensCalculationsStorageUID = service.IntraocularLensCalculationsStorageUID
	// MacularGridThicknessVolumeReportUID is [service.MacularGridThicknessVolumeReportUID].
	MacularGridThicknessVolumeReportUID = service.MacularGridThicknessVolumeReportUID
	// OphthalmicVisualFieldStaticPerimetryUID is [service.OphthalmicVisualFieldStaticPerimetryUID].
	OphthalmicVisualFieldStaticPerimetryUID = service.OphthalmicVisualFieldStaticPerimetryUID
	// OphthalmicThicknessMapStorageUID is [service.OphthalmicThicknessMapStorageUID].
	OphthalmicThicknessMapStorageUID = service.OphthalmicThicknessMapStorageUID
	// CornealTopographyMapStorageUID is [service.CornealTopographyMapStorageUID].
	CornealTopographyMapStorageUID = service.CornealTopographyMapStorageUID
)

const (
	// IntravascularOCTImageStoragePresentUID is [service.IntravascularOCTImageStoragePresentUID].
	IntravascularOCTImageStoragePresentUID = service.IntravascularOCTImageStoragePresentUID
	// IntravascularOCTImageStorageProcessUID is [service.IntravascularOCTImageStorageProcessUID].
	IntravascularOCTImageStorageProcessUID = service.IntravascularOCTImageStorageProcessUID
)

const (
	// RTPhysicianIntentStorageUID is [service.RTPhysicianIntentStorageUID].
	RTPhysicianIntentStorageUID = service.RTPhysicianIntentStorageUID
	// RTSegmentAnnotationStorageUID is [service.RTSegmentAnnotationStorageUID].
	RTSegmentAnnotationStorageUID = service.RTSegmentAnnotationStorageUID
	// RTRadiationSetStorageUID is [service.RTRadiationSetStorageUID].
	RTRadiationSetStorageUID = service.RTRadiationSetStorageUID
	// CArmPhotonElectronRadiationStorageUID is [service.CArmPhotonElectronRadiationStorageUID].
	CArmPhotonElectronRadiationStorageUID = service.CArmPhotonElectronRadiationStorageUID
	// TomotherapeuticRadiationStorageUID is [service.TomotherapeuticRadiationStorageUID].
	TomotherapeuticRadiationStorageUID = service.TomotherapeuticRadiationStorageUID
	// RoboticArmRadiationStorageUID is [service.RoboticArmRadiationStorageUID].
	RoboticArmRadiationStorageUID = service.RoboticArmRadiationStorageUID
	// RTRadiationRecordSetStorageUID is [service.RTRadiationRecordSetStorageUID].
	RTRadiationRecordSetStorageUID = service.RTRadiationRecordSetStorageUID
	// RTRadiationSalvageRecordStorageUID is [service.RTRadiationSalvageRecordStorageUID].
	RTRadiationSalvageRecordStorageUID = service.RTRadiationSalvageRecordStorageUID
	// TomotherapeuticRadiationRecordStorageUID is [service.TomotherapeuticRadiationRecordStorageUID].
	TomotherapeuticRadiationRecordStorageUID = service.TomotherapeuticRadiationRecordStorageUID
	// CArmPhotonElectronRadiationRecordUID is [service.CArmPhotonElectronRadiationRecordUID].
	CArmPhotonElectronRadiationRecordUID = service.CArmPhotonElectronRadiationRecordUID
	// RoboticArmRadiationRecordStorageUID is [service.RoboticArmRadiationRecordStorageUID].
	RoboticArmRadiationRecordStorageUID = service.RoboticArmRadiationRecordStorageUID
	// RTRadiationSetDeliveryInstructionUID is [service.RTRadiationSetDeliveryInstructionUID].
	RTRadiationSetDeliveryInstructionUID = service.RTRadiationSetDeliveryInstructionUID
	// RTTreatmentPreparationStorageUID is [service.RTTreatmentPreparationStorageUID].
	RTTreatmentPreparationStorageUID = service.RTTreatmentPreparationStorageUID
	// EnhancedRTImageStorageUID is [service.EnhancedRTImageStorageUID].
	EnhancedRTImageStorageUID = service.EnhancedRTImageStorageUID
	// EnhancedContinuousRTImageStorageUID is [service.EnhancedContinuousRTImageStorageUID].
	EnhancedContinuousRTImageStorageUID = service.EnhancedContinuousRTImageStorageUID
	// RTBrachyApplicationSetupDeliveryInstUID is [service.RTBrachyApplicationSetupDeliveryInstUID].
	RTBrachyApplicationSetupDeliveryInstUID = service.RTBrachyApplicationSetupDeliveryInstUID
)

const (
	// ExtensibleSRStorageUID is [service.ExtensibleSRStorageUID].
	ExtensibleSRStorageUID = service.ExtensibleSRStorageUID
	// PlannedImagingAgentAdministrationSRUID is [service.PlannedImagingAgentAdministrationSRUID].
	PlannedImagingAgentAdministrationSRUID = service.PlannedImagingAgentAdministrationSRUID
	// PerformedImagingAgentAdministrationSRUID is [service.PerformedImagingAgentAdministrationSRUID].
	PerformedImagingAgentAdministrationSRUID = service.PerformedImagingAgentAdministrationSRUID
	// EnhancedXRayRadiationDoseSRStorageUID is [service.EnhancedXRayRadiationDoseSRStorageUID].
	EnhancedXRayRadiationDoseSRStorageUID = service.EnhancedXRayRadiationDoseSRStorageUID
	// WaveformAnnotationSRStorageUID is [service.WaveformAnnotationSRStorageUID].
	WaveformAnnotationSRStorageUID = service.WaveformAnnotationSRStorageUID
	// ContentAssessmentResultsStorageUID is [service.ContentAssessmentResultsStorageUID].
	ContentAssessmentResultsStorageUID = service.ContentAssessmentResultsStorageUID
	// MicroscopyBulkSimpleAnnotationsStorageUID is [service.MicroscopyBulkSimpleAnnotationsStorageUID].
	MicroscopyBulkSimpleAnnotationsStorageUID = service.MicroscopyBulkSimpleAnnotationsStorageUID
)

const (
	// GrayscalePlanarMPRVolumetricPresentUID is [service.GrayscalePlanarMPRVolumetricPresentUID].
	GrayscalePlanarMPRVolumetricPresentUID = service.GrayscalePlanarMPRVolumetricPresentUID
	// CompositingPlanarMPRVolumetricPresentUID is [service.CompositingPlanarMPRVolumetricPresentUID].
	CompositingPlanarMPRVolumetricPresentUID = service.CompositingPlanarMPRVolumetricPresentUID
	// AdvancedBlendingPresentationStateUID is [service.AdvancedBlendingPresentationStateUID].
	AdvancedBlendingPresentationStateUID = service.AdvancedBlendingPresentationStateUID
	// VolumeRenderingVolumetricPresentUID is [service.VolumeRenderingVolumetricPresentUID].
	VolumeRenderingVolumetricPresentUID = service.VolumeRenderingVolumetricPresentUID
	// SegmentedVolumeRenderingVolumetricPresentUID is [service.SegmentedVolumeRenderingVolumetricPresentUID].
	SegmentedVolumeRenderingVolumetricPresentUID = service.SegmentedVolumeRenderingVolumetricPresentUID
	// MultipleVolumeRenderingVolumetricPresentUID is [service.MultipleVolumeRenderingVolumetricPresentUID].
	MultipleVolumeRenderingVolumetricPresentUID = service.MultipleVolumeRenderingVolumetricPresentUID
	// VariableModalityLUTSoftcopyPresentUID is [service.VariableModalityLUTSoftcopyPresentUID].
	VariableModalityLUTSoftcopyPresentUID = service.VariableModalityLUTSoftcopyPresentUID
	// WaveformPresentationStateStorageUID is [service.WaveformPresentationStateStorageUID].
	WaveformPresentationStateStorageUID = service.WaveformPresentationStateStorageUID
	// WaveformAcquisitionPresentationStateUID is [service.WaveformAcquisitionPresentationStateUID].
	WaveformAcquisitionPresentationStateUID = service.WaveformAcquisitionPresentationStateUID
)

const (
	// General32bitECGWaveformStorageUID is [service.General32bitECGWaveformStorageUID].
	General32bitECGWaveformStorageUID = service.General32bitECGWaveformStorageUID
	// BasicVoiceAudioWaveformStorageUID is [service.BasicVoiceAudioWaveformStorageUID].
	BasicVoiceAudioWaveformStorageUID = service.BasicVoiceAudioWaveformStorageUID
)

const (
	// BasicStructuredDisplayStorageUID is [service.BasicStructuredDisplayStorageUID].
	BasicStructuredDisplayStorageUID = service.BasicStructuredDisplayStorageUID
	// CTPerformedProcedureProtocolStorageUID is [service.CTPerformedProcedureProtocolStorageUID].
	CTPerformedProcedureProtocolStorageUID = service.CTPerformedProcedureProtocolStorageUID
	// XAPerformedProcedureProtocolStorageUID is [service.XAPerformedProcedureProtocolStorageUID].
	XAPerformedProcedureProtocolStorageUID = service.XAPerformedProcedureProtocolStorageUID
	// CTDefinedProcedureProtocolStorageUID is [service.CTDefinedProcedureProtocolStorageUID].
	CTDefinedProcedureProtocolStorageUID = service.CTDefinedProcedureProtocolStorageUID
	// ProtocolApprovalStorageUID is [service.ProtocolApprovalStorageUID].
	ProtocolApprovalStorageUID = service.ProtocolApprovalStorageUID
	// XADefinedProcedureProtocolStorageUID is [service.XADefinedProcedureProtocolStorageUID].
	XADefinedProcedureProtocolStorageUID = service.XADefinedProcedureProtocolStorageUID
	// InventoryStorageUID is [service.InventoryStorageUID].
	InventoryStorageUID = service.InventoryStorageUID
	// TractographyResultsStorageUID is [service.TractographyResultsStorageUID].
	TractographyResultsStorageUID = service.TractographyResultsStorageUID
	// LabelMapSegmentationStorageUID is [service.LabelMapSegmentationStorageUID].
	LabelMapSegmentationStorageUID = service.LabelMapSegmentationStorageUID
	// MediaStorageDirectoryStorageUID is [service.MediaStorageDirectoryStorageUID].
	MediaStorageDirectoryStorageUID = service.MediaStorageDirectoryStorageUID
)

const (
	// TwelveLeadECGWaveformStorageUID is [service.TwelveLeadECGWaveformStorageUID].
	TwelveLeadECGWaveformStorageUID = service.TwelveLeadECGWaveformStorageUID
	// GeneralECGWaveformStorageUID is [service.GeneralECGWaveformStorageUID].
	GeneralECGWaveformStorageUID = service.GeneralECGWaveformStorageUID
	// AmbulatoryECGWaveformStorageUID is [service.AmbulatoryECGWaveformStorageUID].
	AmbulatoryECGWaveformStorageUID = service.AmbulatoryECGWaveformStorageUID
	// HemodynamicWaveformStorageUID is [service.HemodynamicWaveformStorageUID].
	HemodynamicWaveformStorageUID = service.HemodynamicWaveformStorageUID
	// BasicCardiacElectrophysiologyUID is [service.BasicCardiacElectrophysiologyUID].
	BasicCardiacElectrophysiologyUID = service.BasicCardiacElectrophysiologyUID
	// ArterialPulseWaveformStorageUID is [service.ArterialPulseWaveformStorageUID].
	ArterialPulseWaveformStorageUID = service.ArterialPulseWaveformStorageUID
	// RespiratoryWaveformStorageUID is [service.RespiratoryWaveformStorageUID].
	RespiratoryWaveformStorageUID = service.RespiratoryWaveformStorageUID
	// GeneralAudioWaveformStorageUID is [service.GeneralAudioWaveformStorageUID].
	GeneralAudioWaveformStorageUID = service.GeneralAudioWaveformStorageUID
	// MultichannelRespiratoryWaveformUID is [service.MultichannelRespiratoryWaveformUID].
	MultichannelRespiratoryWaveformUID = service.MultichannelRespiratoryWaveformUID
	// RoutineScalpElectroencephalogramUID is [service.RoutineScalpElectroencephalogramUID].
	RoutineScalpElectroencephalogramUID = service.RoutineScalpElectroencephalogramUID
	// ElectromyogramWaveformStorageUID is [service.ElectromyogramWaveformStorageUID].
	ElectromyogramWaveformStorageUID = service.ElectromyogramWaveformStorageUID
	// ElectrooculogramWaveformStorageUID is [service.ElectrooculogramWaveformStorageUID].
	ElectrooculogramWaveformStorageUID = service.ElectrooculogramWaveformStorageUID
	// SleepElectroencephalogramUID is [service.SleepElectroencephalogramUID].
	SleepElectroencephalogramUID = service.SleepElectroencephalogramUID
	// BodyPositionWaveformStorageUID is [service.BodyPositionWaveformStorageUID].
	BodyPositionWaveformStorageUID = service.BodyPositionWaveformStorageUID
)

const (
	// BasicTextSRStorageUID is [service.BasicTextSRStorageUID].
	BasicTextSRStorageUID = service.BasicTextSRStorageUID
	// EnhancedSRStorageUID is [service.EnhancedSRStorageUID].
	EnhancedSRStorageUID = service.EnhancedSRStorageUID
	// ComprehensiveSRStorageUID is [service.ComprehensiveSRStorageUID].
	ComprehensiveSRStorageUID = service.ComprehensiveSRStorageUID
	// Comprehensive3DSRStorageUID is [service.Comprehensive3DSRStorageUID].
	Comprehensive3DSRStorageUID = service.Comprehensive3DSRStorageUID
	// ProcedureLogStorageUID is [service.ProcedureLogStorageUID].
	ProcedureLogStorageUID = service.ProcedureLogStorageUID
	// MammographyCADSRStorageUID is [service.MammographyCADSRStorageUID].
	MammographyCADSRStorageUID = service.MammographyCADSRStorageUID
	// KeyObjectSelectionDocumentUID is [service.KeyObjectSelectionDocumentUID].
	KeyObjectSelectionDocumentUID = service.KeyObjectSelectionDocumentUID
	// ChestCADSRStorageUID is [service.ChestCADSRStorageUID].
	ChestCADSRStorageUID = service.ChestCADSRStorageUID
	// XRayRadiationDoseSRStorageUID is [service.XRayRadiationDoseSRStorageUID].
	XRayRadiationDoseSRStorageUID = service.XRayRadiationDoseSRStorageUID
	// RadiopharmaceuticalRadiationDoseSRUID is [service.RadiopharmaceuticalRadiationDoseSRUID].
	RadiopharmaceuticalRadiationDoseSRUID = service.RadiopharmaceuticalRadiationDoseSRUID
	// ColonCADSRStorageUID is [service.ColonCADSRStorageUID].
	ColonCADSRStorageUID = service.ColonCADSRStorageUID
	// ImplantationPlanSRStorageUID is [service.ImplantationPlanSRStorageUID].
	ImplantationPlanSRStorageUID = service.ImplantationPlanSRStorageUID
	// AcquisitionContextSRStorageUID is [service.AcquisitionContextSRStorageUID].
	AcquisitionContextSRStorageUID = service.AcquisitionContextSRStorageUID
	// SimplifiedAdultEchoSRStorageUID is [service.SimplifiedAdultEchoSRStorageUID].
	SimplifiedAdultEchoSRStorageUID = service.SimplifiedAdultEchoSRStorageUID
	// PatientRadiationDoseSRStorageUID is [service.PatientRadiationDoseSRStorageUID].
	PatientRadiationDoseSRStorageUID = service.PatientRadiationDoseSRStorageUID
)

const (
	// GrayscaleSoftcopyPresentationStateUID is [service.GrayscaleSoftcopyPresentationStateUID].
	GrayscaleSoftcopyPresentationStateUID = service.GrayscaleSoftcopyPresentationStateUID
	// ColorSoftcopyPresentationStateUID is [service.ColorSoftcopyPresentationStateUID].
	ColorSoftcopyPresentationStateUID = service.ColorSoftcopyPresentationStateUID
	// PseudoColorSoftcopyPresentationUID is [service.PseudoColorSoftcopyPresentationUID].
	PseudoColorSoftcopyPresentationUID = service.PseudoColorSoftcopyPresentationUID
	// BlendingSoftcopyPresentationStateUID is [service.BlendingSoftcopyPresentationStateUID].
	BlendingSoftcopyPresentationStateUID = service.BlendingSoftcopyPresentationStateUID
	// XAXRFGrayscaleSoftcopyPresentUID is [service.XAXRFGrayscaleSoftcopyPresentUID].
	XAXRFGrayscaleSoftcopyPresentUID = service.XAXRFGrayscaleSoftcopyPresentUID
)

const (
	// SegmentationStorageUID is [service.SegmentationStorageUID].
	SegmentationStorageUID = service.SegmentationStorageUID
	// SurfaceSegmentationStorageUID is [service.SurfaceSegmentationStorageUID].
	SurfaceSegmentationStorageUID = service.SurfaceSegmentationStorageUID
	// SurfaceScanMeshStorageUID is [service.SurfaceScanMeshStorageUID].
	SurfaceScanMeshStorageUID = service.SurfaceScanMeshStorageUID
	// SurfaceScanPointCloudUID is [service.SurfaceScanPointCloudUID].
	SurfaceScanPointCloudUID = service.SurfaceScanPointCloudUID
)

const (
	// ParametricMapStorageUID is [service.ParametricMapStorageUID].
	ParametricMapStorageUID = service.ParametricMapStorageUID
	// RealWorldValueMappingUID is [service.RealWorldValueMappingUID].
	RealWorldValueMappingUID = service.RealWorldValueMappingUID
	// RawDataStorageUID is [service.RawDataStorageUID].
	RawDataStorageUID = service.RawDataStorageUID
	// SpatialRegistrationStorageUID is [service.SpatialRegistrationStorageUID].
	SpatialRegistrationStorageUID = service.SpatialRegistrationStorageUID
	// SpatialFiducialsStorageUID is [service.SpatialFiducialsStorageUID].
	SpatialFiducialsStorageUID = service.SpatialFiducialsStorageUID
	// DeformableSpatialRegUID is [service.DeformableSpatialRegUID].
	DeformableSpatialRegUID = service.DeformableSpatialRegUID
)

const (
	// EncapsulatedPDFStorageUID is [service.EncapsulatedPDFStorageUID].
	EncapsulatedPDFStorageUID = service.EncapsulatedPDFStorageUID
	// EncapsulatedCDAStorageUID is [service.EncapsulatedCDAStorageUID].
	EncapsulatedCDAStorageUID = service.EncapsulatedCDAStorageUID
	// EncapsulatedSTLStorageUID is [service.EncapsulatedSTLStorageUID].
	EncapsulatedSTLStorageUID = service.EncapsulatedSTLStorageUID
	// EncapsulatedOBJStorageUID is [service.EncapsulatedOBJStorageUID].
	EncapsulatedOBJStorageUID = service.EncapsulatedOBJStorageUID
	// EncapsulatedMTLStorageUID is [service.EncapsulatedMTLStorageUID].
	EncapsulatedMTLStorageUID = service.EncapsulatedMTLStorageUID
)

const (
	// ModalityWorklistInformationModelFindUID is [service.ModalityWorklistInformationModelFindUID].
	ModalityWorklistInformationModelFindUID = service.ModalityWorklistInformationModelFindUID
	// ModalityPerformedProcedureStepUID is [service.ModalityPerformedProcedureStepUID].
	ModalityPerformedProcedureStepUID = service.ModalityPerformedProcedureStepUID
	// ModalityPerformedProcedureStepRetrUID is [service.ModalityPerformedProcedureStepRetrUID].
	ModalityPerformedProcedureStepRetrUID = service.ModalityPerformedProcedureStepRetrUID
	// ModalityPerformedProcedureStepNotifUID is [service.ModalityPerformedProcedureStepNotifUID].
	ModalityPerformedProcedureStepNotifUID = service.ModalityPerformedProcedureStepNotifUID
)

const (
	// BasicFilmSessionSOPClassUID is [service.BasicFilmSessionSOPClassUID].
	BasicFilmSessionSOPClassUID = service.BasicFilmSessionSOPClassUID
	// BasicFilmBoxSOPClassUID is [service.BasicFilmBoxSOPClassUID].
	BasicFilmBoxSOPClassUID = service.BasicFilmBoxSOPClassUID
	// BasicGrayscaleImageBoxSOPClassUID is [service.BasicGrayscaleImageBoxSOPClassUID].
	BasicGrayscaleImageBoxSOPClassUID = service.BasicGrayscaleImageBoxSOPClassUID
	// BasicColorImageBoxSOPClassUID is [service.BasicColorImageBoxSOPClassUID].
	BasicColorImageBoxSOPClassUID = service.BasicColorImageBoxSOPClassUID
	// PrintJobSOPClassUID is [service.PrintJobSOPClassUID].
	PrintJobSOPClassUID = service.PrintJobSOPClassUID
	// BasicGrayscalePrintManagementUID is [service.BasicGrayscalePrintManagementUID].
	BasicGrayscalePrintManagementUID = service.BasicGrayscalePrintManagementUID
	// BasicColorPrintManagementUID is [service.BasicColorPrintManagementUID].
	BasicColorPrintManagementUID = service.BasicColorPrintManagementUID
	// PrinterSOPClassUID is [service.PrinterSOPClassUID].
	PrinterSOPClassUID = service.PrinterSOPClassUID
	// PrinterConfigurationRetrievalUID is [service.PrinterConfigurationRetrievalUID].
	PrinterConfigurationRetrievalUID = service.PrinterConfigurationRetrievalUID
)

const (
	// StorageCommitmentPushModelUID is [service.StorageCommitmentPushModelUID].
	StorageCommitmentPushModelUID = service.StorageCommitmentPushModelUID
)

const (
	// InstanceAvailabilityNotificationUID is [service.InstanceAvailabilityNotificationUID].
	InstanceAvailabilityNotificationUID = service.InstanceAvailabilityNotificationUID
)

const (
	// UnifiedProcedureStepPushUID is [service.UnifiedProcedureStepPushUID].
	UnifiedProcedureStepPushUID = service.UnifiedProcedureStepPushUID
	// UnifiedProcedureStepWatchUID is [service.UnifiedProcedureStepWatchUID].
	UnifiedProcedureStepWatchUID = service.UnifiedProcedureStepWatchUID
	// UnifiedProcedureStepPullUID is [service.UnifiedProcedureStepPullUID].
	UnifiedProcedureStepPullUID = service.UnifiedProcedureStepPullUID
	// UnifiedProcedureStepEventUID is [service.UnifiedProcedureStepEventUID].
	UnifiedProcedureStepEventUID = service.UnifiedProcedureStepEventUID
	// UnifiedProcedureStepQueryUID is [service.UnifiedProcedureStepQueryUID].
	UnifiedProcedureStepQueryUID = service.UnifiedProcedureStepQueryUID
)

const (
	// GeneralRelevantPatientInfoQueryUID is [service.GeneralRelevantPatientInfoQueryUID].
	GeneralRelevantPatientInfoQueryUID = service.GeneralRelevantPatientInfoQueryUID
	// BreastImagingRelevantPatientInfoQueryUID is [service.BreastImagingRelevantPatientInfoQueryUID].
	BreastImagingRelevantPatientInfoQueryUID = service.BreastImagingRelevantPatientInfoQueryUID
	// CardiacRelevantPatientInfoQueryUID is [service.CardiacRelevantPatientInfoQueryUID].
	CardiacRelevantPatientInfoQueryUID = service.CardiacRelevantPatientInfoQueryUID
)

const (
	// DisplaySystemUID is [service.DisplaySystemUID].
	DisplaySystemUID = service.DisplaySystemUID
	// DisplaySystemInstanceUID is [service.DisplaySystemInstanceUID].
	DisplaySystemInstanceUID = service.DisplaySystemInstanceUID
)

// MediaCreationManagementUID is [service.MediaCreationManagementUID].
const MediaCreationManagementUID = service.MediaCreationManagementUID

const (
	// ProceduralEventLoggingUID is [service.ProceduralEventLoggingUID].
	ProceduralEventLoggingUID = service.ProceduralEventLoggingUID
	// SubstanceAdministrationLoggingUID is [service.SubstanceAdministrationLoggingUID].
	SubstanceAdministrationLoggingUID = service.SubstanceAdministrationLoggingUID
	// ProductCharacteristicsQueryUID is [service.ProductCharacteristicsQueryUID].
	ProductCharacteristicsQueryUID = service.ProductCharacteristicsQueryUID
	// SubstanceApprovalQueryUID is [service.SubstanceApprovalQueryUID].
	SubstanceApprovalQueryUID = service.SubstanceApprovalQueryUID
)

const (
	// HangingProtocolStorageUID is [service.HangingProtocolStorageUID].
	HangingProtocolStorageUID = service.HangingProtocolStorageUID
	// ColorPaletteStorageUID is [service.ColorPaletteStorageUID].
	ColorPaletteStorageUID = service.ColorPaletteStorageUID
	// GenericImplantTemplateUID is [service.GenericImplantTemplateUID].
	GenericImplantTemplateUID = service.GenericImplantTemplateUID
	// ImplantAssemblyTemplateUID is [service.ImplantAssemblyTemplateUID].
	ImplantAssemblyTemplateUID = service.ImplantAssemblyTemplateUID
	// ImplantTemplateGroupUID is [service.ImplantTemplateGroupUID].
	ImplantTemplateGroupUID = service.ImplantTemplateGroupUID
)

// StorageAndVerificationSyntaxes is [service.StorageAndVerificationSyntaxes].
func StorageAndVerificationSyntaxes() []string {
	return service.StorageAndVerificationSyntaxes()
}

// AllStorageSOPClassUIDs is [service.AllStorageSOPClassUIDs].
func AllStorageSOPClassUIDs() []string {
	return service.AllStorageSOPClassUIDs()
}

// AllQueryRetrieveSOPClassUIDs is [service.AllQueryRetrieveSOPClassUIDs].
func AllQueryRetrieveSOPClassUIDs() []string {
	return service.AllQueryRetrieveSOPClassUIDs()
}

// AllWorklistSOPClassUIDs is [service.AllWorklistSOPClassUIDs].
func AllWorklistSOPClassUIDs() []string {
	return service.AllWorklistSOPClassUIDs()
}

// AllTransferSyntaxUIDs is [service.AllTransferSyntaxUIDs].
func AllTransferSyntaxUIDs() []string {
	return service.AllTransferSyntaxUIDs()
}

// UncompressedTransferSyntaxUIDs is [service.UncompressedTransferSyntaxUIDs].
func UncompressedTransferSyntaxUIDs() []string {
	return service.UncompressedTransferSyntaxUIDs()
}

// IsStorageSOPClass is [service.IsStorageSOPClass].
func IsStorageSOPClass(uid string) bool {
	return service.IsStorageSOPClass(uid)
}

// IsQueryRetrieveSOPClass is [service.IsQueryRetrieveSOPClass].
func IsQueryRetrieveSOPClass(uid string) bool {
	return service.IsQueryRetrieveSOPClass(uid)
}

const (
	// HangingProtocolInformationModelFindUID is [service.HangingProtocolInformationModelFindUID].
	HangingProtocolInformationModelFindUID = service.HangingProtocolInformationModelFindUID
	// HangingProtocolInformationModelMoveUID is [service.HangingProtocolInformationModelMoveUID].
	HangingProtocolInformationModelMoveUID = service.HangingProtocolInformationModelMoveUID
	// HangingProtocolInformationModelGetUID is [service.HangingProtocolInformationModelGetUID].
	HangingProtocolInformationModelGetUID = service.HangingProtocolInformationModelGetUID
	// ColorPaletteInformationModelFindUID is [service.ColorPaletteInformationModelFindUID].
	ColorPaletteInformationModelFindUID = service.ColorPaletteInformationModelFindUID
	// ColorPaletteInformationModelMoveUID is [service.ColorPaletteInformationModelMoveUID].
	ColorPaletteInformationModelMoveUID = service.ColorPaletteInformationModelMoveUID
	// ColorPaletteInformationModelGetUID is [service.ColorPaletteInformationModelGetUID].
	ColorPaletteInformationModelGetUID = service.ColorPaletteInformationModelGetUID
	// DefinedProcedureProtocolInformationModelFindUID is [service.DefinedProcedureProtocolInformationModelFindUID].
	DefinedProcedureProtocolInformationModelFindUID = service.DefinedProcedureProtocolInformationModelFindUID
	// DefinedProcedureProtocolInformationModelMoveUID is [service.DefinedProcedureProtocolInformationModelMoveUID].
	DefinedProcedureProtocolInformationModelMoveUID = service.DefinedProcedureProtocolInformationModelMoveUID
	// DefinedProcedureProtocolInformationModelGetUID is [service.DefinedProcedureProtocolInformationModelGetUID].
	DefinedProcedureProtocolInformationModelGetUID = service.DefinedProcedureProtocolInformationModelGetUID
	// GenericImplantTemplateInformationModelFindUID is [service.GenericImplantTemplateInformationModelFindUID].
	GenericImplantTemplateInformationModelFindUID = service.GenericImplantTemplateInformationModelFindUID
	// GenericImplantTemplateInformationModelMoveUID is [service.GenericImplantTemplateInformationModelMoveUID].
	GenericImplantTemplateInformationModelMoveUID = service.GenericImplantTemplateInformationModelMoveUID
	// GenericImplantTemplateInformationModelGetUID is [service.GenericImplantTemplateInformationModelGetUID].
	GenericImplantTemplateInformationModelGetUID = service.GenericImplantTemplateInformationModelGetUID
	// ImplantAssemblyTemplateInformationModelFindUID is [service.ImplantAssemblyTemplateInformationModelFindUID].
	ImplantAssemblyTemplateInformationModelFindUID = service.ImplantAssemblyTemplateInformationModelFindUID
	// ImplantAssemblyTemplateInformationModelMoveUID is [service.ImplantAssemblyTemplateInformationModelMoveUID].
	ImplantAssemblyTemplateInformationModelMoveUID = service.ImplantAssemblyTemplateInformationModelMoveUID
	// ImplantAssemblyTemplateInformationModelGetUID is [service.ImplantAssemblyTemplateInformationModelGetUID].
	ImplantAssemblyTemplateInformationModelGetUID = service.ImplantAssemblyTemplateInformationModelGetUID
	// ImplantTemplateGroupInformationModelFindUID is [service.ImplantTemplateGroupInformationModelFindUID].
	ImplantTemplateGroupInformationModelFindUID = service.ImplantTemplateGroupInformationModelFindUID
	// ImplantTemplateGroupInformationModelMoveUID is [service.ImplantTemplateGroupInformationModelMoveUID].
	ImplantTemplateGroupInformationModelMoveUID = service.ImplantTemplateGroupInformationModelMoveUID
	// ImplantTemplateGroupInformationModelGetUID is [service.ImplantTemplateGroupInformationModelGetUID].
	ImplantTemplateGroupInformationModelGetUID = service.ImplantTemplateGroupInformationModelGetUID
	// ProtocolApprovalInformationModelFindUID is [service.ProtocolApprovalInformationModelFindUID].
	ProtocolApprovalInformationModelFindUID = service.ProtocolApprovalInformationModelFindUID
	// ProtocolApprovalInformationModelMoveUID is [service.ProtocolApprovalInformationModelMoveUID].
	ProtocolApprovalInformationModelMoveUID = service.ProtocolApprovalInformationModelMoveUID
	// ProtocolApprovalInformationModelGetUID is [service.ProtocolApprovalInformationModelGetUID].
	ProtocolApprovalInformationModelGetUID = service.ProtocolApprovalInformationModelGetUID
)

const (
	// CompositeInstanceRootRetrieveMoveUID is [service.CompositeInstanceRootRetrieveMoveUID].
	CompositeInstanceRootRetrieveMoveUID = service.CompositeInstanceRootRetrieveMoveUID
	// CompositeInstanceRootRetrieveGetUID is [service.CompositeInstanceRootRetrieveGetUID].
	CompositeInstanceRootRetrieveGetUID = service.CompositeInstanceRootRetrieveGetUID
	// CompositeInstanceRetrieveWithoutBulkDataUID is [service.CompositeInstanceRetrieveWithoutBulkDataUID].
	CompositeInstanceRetrieveWithoutBulkDataUID = service.CompositeInstanceRetrieveWithoutBulkDataUID
)

const (
	// InventoryFindUID is [service.InventoryFindUID].
	InventoryFindUID = service.InventoryFindUID
	// InventoryMoveUID is [service.InventoryMoveUID].
	InventoryMoveUID = service.InventoryMoveUID
	// InventoryGetUID is [service.InventoryGetUID].
	InventoryGetUID = service.InventoryGetUID
	// InventoryCreationUID is [service.InventoryCreationUID].
	InventoryCreationUID = service.InventoryCreationUID
	// RepositoryQueryUID is [service.RepositoryQueryUID].
	RepositoryQueryUID = service.RepositoryQueryUID
	// StorageManagementInstanceUID is [service.StorageManagementInstanceUID].
	StorageManagementInstanceUID = service.StorageManagementInstanceUID
)

const (
	// RTConventionalMachineVerificationUID is [service.RTConventionalMachineVerificationUID].
	RTConventionalMachineVerificationUID = service.RTConventionalMachineVerificationUID
	// RTIonMachineVerificationUID is [service.RTIonMachineVerificationUID].
	RTIonMachineVerificationUID = service.RTIonMachineVerificationUID
)

const (
	// ProceduralEventLoggingInstanceUID is [service.ProceduralEventLoggingInstanceUID].
	ProceduralEventLoggingInstanceUID = service.ProceduralEventLoggingInstanceUID
	// SubstanceAdministrationLoggingInstanceUID is [service.SubstanceAdministrationLoggingInstanceUID].
	SubstanceAdministrationLoggingInstanceUID = service.SubstanceAdministrationLoggingInstanceUID
	// PrinterInstanceUID is [service.PrinterInstanceUID].
	PrinterInstanceUID = service.PrinterInstanceUID
	// PrinterConfigurationRetrievalInstanceUID is [service.PrinterConfigurationRetrievalInstanceUID].
	PrinterConfigurationRetrievalInstanceUID = service.PrinterConfigurationRetrievalInstanceUID
	// UPSGlobalSubscriptionInstanceUID is [service.UPSGlobalSubscriptionInstanceUID].
	UPSGlobalSubscriptionInstanceUID = service.UPSGlobalSubscriptionInstanceUID
	// UPSFilteredGlobalSubscriptionInstanceUID is [service.UPSFilteredGlobalSubscriptionInstanceUID].
	UPSFilteredGlobalSubscriptionInstanceUID = service.UPSFilteredGlobalSubscriptionInstanceUID
)

const (
	// BasicAnnotationBoxSOPClassUID is [service.BasicAnnotationBoxSOPClassUID].
	BasicAnnotationBoxSOPClassUID = service.BasicAnnotationBoxSOPClassUID
	// PresentationLUTSOPClassUID is [service.PresentationLUTSOPClassUID].
	PresentationLUTSOPClassUID = service.PresentationLUTSOPClassUID
)

const (
	// StatusNoSuchSOPInstance is [service.StatusNoSuchSOPInstance].
	StatusNoSuchSOPInstance uint16 = service.StatusNoSuchSOPInstance

	// Deprecated: 0x0112 is No Such SOP Instance. Use StatusNoSuchSOPInstance
	// for that, StatusOutOfResources (0xA700) for a C-service that is out of
	// resources, or StatusResourceLimitation (0x0213) for an N-service.
	StatusRefusedOutOfResources = StatusNoSuchSOPInstance

	// StatusRefusedSOPClassNotSupported is [service.StatusRefusedSOPClassNotSupported].
	StatusRefusedSOPClassNotSupported uint16 = service.StatusRefusedSOPClassNotSupported
	// StatusRefusedNotAuthorized is [service.StatusRefusedNotAuthorized].
	StatusRefusedNotAuthorized uint16 = service.StatusRefusedNotAuthorized
	// StatusInvalidArgumentValue is [service.StatusInvalidArgumentValue].
	StatusInvalidArgumentValue uint16 = service.StatusInvalidArgumentValue
	// StatusInvalidObjectInstance is [service.StatusInvalidObjectInstance].
	StatusInvalidObjectInstance uint16 = service.StatusInvalidObjectInstance
	// StatusMissingAttribute is [service.StatusMissingAttribute].
	StatusMissingAttribute uint16 = service.StatusMissingAttribute
	// StatusMistypedArgument is [service.StatusMistypedArgument].
	StatusMistypedArgument uint16 = service.StatusMistypedArgument
	// StatusNoSuchArgument is [service.StatusNoSuchArgument].
	StatusNoSuchArgument uint16 = service.StatusNoSuchArgument
	// StatusNoSuchSOPClass is [service.StatusNoSuchSOPClass].
	StatusNoSuchSOPClass uint16 = service.StatusNoSuchSOPClass
	// StatusProcessingFailure is [service.StatusProcessingFailure].
	StatusProcessingFailure uint16 = service.StatusProcessingFailure
	// StatusResourceLimitation is [service.StatusResourceLimitation].
	StatusResourceLimitation uint16 = service.StatusResourceLimitation
	// StatusUnrecognizedOperation is [service.StatusUnrecognizedOperation].
	StatusUnrecognizedOperation uint16 = service.StatusUnrecognizedOperation
	// StatusDuplicateInvocation is [service.StatusDuplicateInvocation].
	StatusDuplicateInvocation uint16 = service.StatusDuplicateInvocation
	// StatusInvalidAttributeValue is [service.StatusInvalidAttributeValue].
	StatusInvalidAttributeValue uint16 = service.StatusInvalidAttributeValue
)

const (
	// StatusStorageCoercionOfDataElements is [service.StatusStorageCoercionOfDataElements].
	StatusStorageCoercionOfDataElements uint16 = service.StatusStorageCoercionOfDataElements
	// StatusStorageDataSetNotMatchSOPClass is [service.StatusStorageDataSetNotMatchSOPClass].
	StatusStorageDataSetNotMatchSOPClass uint16 = service.StatusStorageDataSetNotMatchSOPClass
	// StatusStorageElementsDiscarded is [service.StatusStorageElementsDiscarded].
	StatusStorageElementsDiscarded uint16 = service.StatusStorageElementsDiscarded
)

const (
	// StatusQROptionalKeysNotSupported is [service.StatusQROptionalKeysNotSupported].
	StatusQROptionalKeysNotSupported uint16 = service.StatusQROptionalKeysNotSupported
	// StatusQRSubOpsOneOrMoreFailures is [service.StatusQRSubOpsOneOrMoreFailures].
	StatusQRSubOpsOneOrMoreFailures uint16 = service.StatusQRSubOpsOneOrMoreFailures
	// StatusQRRefusedOutOfResourcesFind is [service.StatusQRRefusedOutOfResourcesFind].
	StatusQRRefusedOutOfResourcesFind uint16 = service.StatusQRRefusedOutOfResourcesFind
	// StatusQRRefusedOutOfResourcesMove is [service.StatusQRRefusedOutOfResourcesMove].
	StatusQRRefusedOutOfResourcesMove uint16 = service.StatusQRRefusedOutOfResourcesMove
	// StatusQRIdentifierNotMatch is [service.StatusQRIdentifierNotMatch].
	StatusQRIdentifierNotMatch uint16 = service.StatusQRIdentifierNotMatch
	// StatusQRMoveDestinationUnknown is [service.StatusQRMoveDestinationUnknown].
	StatusQRMoveDestinationUnknown uint16 = service.StatusQRMoveDestinationUnknown
	// StatusQRCancelMatchingTerminated is [service.StatusQRCancelMatchingTerminated].
	StatusQRCancelMatchingTerminated uint16 = service.StatusQRCancelMatchingTerminated
	// StatusQRPendingMatches is [service.StatusQRPendingMatches].
	StatusQRPendingMatches uint16 = service.StatusQRPendingMatches
	// StatusQRPendingMatchesWarning is [service.StatusQRPendingMatchesWarning].
	StatusQRPendingMatchesWarning uint16 = service.StatusQRPendingMatchesWarning
)

const (
	// StatusPrintFilmSessionEmpty is [service.StatusPrintFilmSessionEmpty].
	StatusPrintFilmSessionEmpty uint16 = service.StatusPrintFilmSessionEmpty
	// StatusPrintFilmSessionPrintingDone is [service.StatusPrintFilmSessionPrintingDone].
	StatusPrintFilmSessionPrintingDone uint16 = service.StatusPrintFilmSessionPrintingDone
	// StatusPrintFilmSessionSomePrinted is [service.StatusPrintFilmSessionSomePrinted].
	StatusPrintFilmSessionSomePrinted uint16 = service.StatusPrintFilmSessionSomePrinted
	// StatusPrintFilmBoxEmpty is [service.StatusPrintFilmBoxEmpty].
	StatusPrintFilmBoxEmpty uint16 = service.StatusPrintFilmBoxEmpty
	// StatusPrintImageDemagnified is [service.StatusPrintImageDemagnified].
	StatusPrintImageDemagnified uint16 = service.StatusPrintImageDemagnified
	// StatusPrintMinMaxDensityOutOfRange is [service.StatusPrintMinMaxDensityOutOfRange].
	StatusPrintMinMaxDensityOutOfRange uint16 = service.StatusPrintMinMaxDensityOutOfRange
	// StatusPrintImageCropped is [service.StatusPrintImageCropped].
	StatusPrintImageCropped uint16 = service.StatusPrintImageCropped
	// StatusPrintImageDecimated is [service.StatusPrintImageDecimated].
	StatusPrintImageDecimated uint16 = service.StatusPrintImageDecimated
)

const (
	// StatusWorklistRefusedOutOfResources is [service.StatusWorklistRefusedOutOfResources].
	StatusWorklistRefusedOutOfResources uint16 = service.StatusWorklistRefusedOutOfResources
	// StatusWorklistIdentifierNotMatch is [service.StatusWorklistIdentifierNotMatch].
	StatusWorklistIdentifierNotMatch uint16 = service.StatusWorklistIdentifierNotMatch
	// StatusWorklistCancelMatchTerminated is [service.StatusWorklistCancelMatchTerminated].
	StatusWorklistCancelMatchTerminated uint16 = service.StatusWorklistCancelMatchTerminated
	// StatusWorklistPendingMatches is [service.StatusWorklistPendingMatches].
	StatusWorklistPendingMatches uint16 = service.StatusWorklistPendingMatches
	// StatusWorklistPendingMatchesWarning is [service.StatusWorklistPendingMatchesWarning].
	StatusWorklistPendingMatchesWarning uint16 = service.StatusWorklistPendingMatchesWarning
)

const (
	// StatusUPSNotUpdatable is [service.StatusUPSNotUpdatable].
	StatusUPSNotUpdatable uint16 = service.StatusUPSNotUpdatable
	// StatusUPSTransactionUIDMissing is [service.StatusUPSTransactionUIDMissing].
	StatusUPSTransactionUIDMissing uint16 = service.StatusUPSTransactionUIDMissing
	// StatusUPSAlreadyInProgress is [service.StatusUPSAlreadyInProgress].
	StatusUPSAlreadyInProgress uint16 = service.StatusUPSAlreadyInProgress
	// StatusUPSMayOnlyBeScheduledByCreate is [service.StatusUPSMayOnlyBeScheduledByCreate].
	StatusUPSMayOnlyBeScheduledByCreate uint16 = service.StatusUPSMayOnlyBeScheduledByCreate
	// StatusUPSFinalStateRequirementsNotMet is [service.StatusUPSFinalStateRequirementsNotMet].
	StatusUPSFinalStateRequirementsNotMet uint16 = service.StatusUPSFinalStateRequirementsNotMet
	// StatusUPSNoSuchProcedureStep is [service.StatusUPSNoSuchProcedureStep].
	StatusUPSNoSuchProcedureStep uint16 = service.StatusUPSNoSuchProcedureStep
	// StatusUPSUnknownReceivingAE is [service.StatusUPSUnknownReceivingAE].
	StatusUPSUnknownReceivingAE uint16 = service.StatusUPSUnknownReceivingAE
	// StatusUPSStateWasNotScheduled is [service.StatusUPSStateWasNotScheduled].
	StatusUPSStateWasNotScheduled uint16 = service.StatusUPSStateWasNotScheduled
	// StatusUPSNotInProgress is [service.StatusUPSNotInProgress].
	StatusUPSNotInProgress uint16 = service.StatusUPSNotInProgress
	// StatusUPSAlreadyCompleted is [service.StatusUPSAlreadyCompleted].
	StatusUPSAlreadyCompleted uint16 = service.StatusUPSAlreadyCompleted
	// StatusUPSPerformerCannotBeContacted is [service.StatusUPSPerformerCannotBeContacted].
	StatusUPSPerformerCannotBeContacted uint16 = service.StatusUPSPerformerCannotBeContacted
	// StatusUPSPerformerChoosesNotToCancel is [service.StatusUPSPerformerChoosesNotToCancel].
	StatusUPSPerformerChoosesNotToCancel uint16 = service.StatusUPSPerformerChoosesNotToCancel
	// StatusUPSActionNotAppropriate is [service.StatusUPSActionNotAppropriate].
	StatusUPSActionNotAppropriate uint16 = service.StatusUPSActionNotAppropriate
	// StatusUPSEventReportsNotSupported is [service.StatusUPSEventReportsNotSupported].
	StatusUPSEventReportsNotSupported uint16 = service.StatusUPSEventReportsNotSupported
	// StatusUPSCreatedWithModifications is [service.StatusUPSCreatedWithModifications].
	StatusUPSCreatedWithModifications uint16 = service.StatusUPSCreatedWithModifications
	// StatusUPSDeletionLockNotGranted is [service.StatusUPSDeletionLockNotGranted].
	StatusUPSDeletionLockNotGranted uint16 = service.StatusUPSDeletionLockNotGranted
	// StatusUPSAlreadyCanceled is [service.StatusUPSAlreadyCanceled].
	StatusUPSAlreadyCanceled uint16 = service.StatusUPSAlreadyCanceled
	// StatusUPSCoercedInvalidValues is [service.StatusUPSCoercedInvalidValues].
	StatusUPSCoercedInvalidValues uint16 = service.StatusUPSCoercedInvalidValues
	// StatusUPSAlreadyInStateCompleted is [service.StatusUPSAlreadyInStateCompleted].
	StatusUPSAlreadyInStateCompleted uint16 = service.StatusUPSAlreadyInStateCompleted
)

const (
	// StatusStorageCommitmentRefused is [service.StatusStorageCommitmentRefused].
	StatusStorageCommitmentRefused uint16 = service.StatusStorageCommitmentRefused
	// StatusStorageCommitmentNoSuchObject is [service.StatusStorageCommitmentNoSuchObject].
	StatusStorageCommitmentNoSuchObject uint16 = service.StatusStorageCommitmentNoSuchObject
	// StatusStorageCommitmentResourceLimitation is [service.StatusStorageCommitmentResourceLimitation].
	StatusStorageCommitmentResourceLimitation uint16 = service.StatusStorageCommitmentResourceLimitation
)

// StatusCategory is [service.StatusCategory].
type StatusCategory = service.StatusCategory

const (
	// StatusCategorySuccess is [service.StatusCategorySuccess].
	StatusCategorySuccess StatusCategory = service.StatusCategorySuccess
	// StatusCategoryPending is [service.StatusCategoryPending].
	StatusCategoryPending = service.StatusCategoryPending
	// StatusCategoryCancel is [service.StatusCategoryCancel].
	StatusCategoryCancel = service.StatusCategoryCancel
	// StatusCategoryWarning is [service.StatusCategoryWarning].
	StatusCategoryWarning = service.StatusCategoryWarning
	// StatusCategoryFailure is [service.StatusCategoryFailure].
	StatusCategoryFailure = service.StatusCategoryFailure
	// StatusCategoryUnknown is [service.StatusCategoryUnknown].
	StatusCategoryUnknown = service.StatusCategoryUnknown
)

// CategorizeStatus is [service.CategorizeStatus].
func CategorizeStatus(status uint16) StatusCategory {
	return service.CategorizeStatus(status)
}

// IsSuccess is [service.IsSuccess].
func IsSuccess(status uint16) bool {
	return service.IsSuccess(status)
}

// IsFailure is [service.IsFailure].
func IsFailure(status uint16) bool {
	return service.IsFailure(status)
}

// IsWarning is [service.IsWarning].
func IsWarning(status uint16) bool {
	return service.IsWarning(status)
}

// IsCancel is [service.IsCancel].
func IsCancel(status uint16) bool {
	return service.IsCancel(status)
}

// StatusError is [service.StatusError].
type StatusError = service.StatusError

// NewStatusError is [service.NewStatusError].
func NewStatusError(status uint16, comment string) *StatusError {
	return service.NewStatusError(status, comment)
}

const (
	// StorageCommitmentActionType is [service.StorageCommitmentActionType].
	StorageCommitmentActionType uint16 = service.StorageCommitmentActionType
	// StorageCommitmentEventComplete is [service.StorageCommitmentEventComplete].
	StorageCommitmentEventComplete uint16 = service.StorageCommitmentEventComplete
	// StorageCommitmentEventFailures is [service.StorageCommitmentEventFailures].
	StorageCommitmentEventFailures uint16 = service.StorageCommitmentEventFailures
	// StorageCommitmentSOPInstanceUID is [service.StorageCommitmentSOPInstanceUID].
	StorageCommitmentSOPInstanceUID = service.StorageCommitmentSOPInstanceUID
)

const (
	// StorageCommitmentFailureProcessingFailure is [service.StorageCommitmentFailureProcessingFailure].
	StorageCommitmentFailureProcessingFailure uint16 = service.StorageCommitmentFailureProcessingFailure
	// StorageCommitmentFailureNoSuchObject is [service.StorageCommitmentFailureNoSuchObject].
	StorageCommitmentFailureNoSuchObject uint16 = service.StorageCommitmentFailureNoSuchObject
	// StorageCommitmentFailureResourceLimitation is [service.StorageCommitmentFailureResourceLimitation].
	StorageCommitmentFailureResourceLimitation uint16 = service.StorageCommitmentFailureResourceLimitation
	// StorageCommitmentFailureClassNotSupported is [service.StorageCommitmentFailureClassNotSupported].
	StorageCommitmentFailureClassNotSupported uint16 = service.StorageCommitmentFailureClassNotSupported
	// StorageCommitmentFailureClassInstanceConflict is [service.StorageCommitmentFailureClassInstanceConflict].
	StorageCommitmentFailureClassInstanceConflict uint16 = service.StorageCommitmentFailureClassInstanceConflict
	// StorageCommitmentFailureDuplicateTransactionUID is [service.StorageCommitmentFailureDuplicateTransactionUID].
	StorageCommitmentFailureDuplicateTransactionUID uint16 = service.StorageCommitmentFailureDuplicateTransactionUID
)

// SOPInstanceReference is [service.SOPInstanceReference].
type SOPInstanceReference = service.SOPInstanceReference

// StorageCommitmentFailure is [service.StorageCommitmentFailure].
type StorageCommitmentFailure = service.StorageCommitmentFailure

// StorageCommitmentRequest is [service.StorageCommitmentRequest].
type StorageCommitmentRequest = service.StorageCommitmentRequest

// StorageCommitmentResult is [service.StorageCommitmentResult].
type StorageCommitmentResult = service.StorageCommitmentResult

// BuildStorageCommitmentRequest is [service.BuildStorageCommitmentRequest].
func BuildStorageCommitmentRequest(req *StorageCommitmentRequest) (*dataset.Dataset, error) {
	v, err := service.BuildStorageCommitmentRequest(req)
	return v, commitmentPDUError(err)
}

// ParseStorageCommitmentRequest is [service.ParseStorageCommitmentRequest].
func ParseStorageCommitmentRequest(ds *dataset.Dataset) (*StorageCommitmentRequest, error) {
	v, err := service.ParseStorageCommitmentRequest(ds)
	return v, commitmentPDUError(err)
}

// BuildStorageCommitmentResult is [service.BuildStorageCommitmentResult].
func BuildStorageCommitmentResult(result *StorageCommitmentResult) (*dataset.Dataset, error) {
	v, err := service.BuildStorageCommitmentResult(result)
	return v, commitmentPDUError(err)
}

// ParseStorageCommitmentResult is [service.ParseStorageCommitmentResult].
func ParseStorageCommitmentResult(ds *dataset.Dataset) (*StorageCommitmentResult, error) {
	v, err := service.ParseStorageCommitmentResult(ds)
	return v, commitmentPDUError(err)
}

// UPSState is [service.UPSState].
type UPSState = service.UPSState

const (
	// UPSScheduled is [service.UPSScheduled].
	UPSScheduled UPSState = service.UPSScheduled
	// UPSInProgress is [service.UPSInProgress].
	UPSInProgress UPSState = service.UPSInProgress
	// UPSCompleted is [service.UPSCompleted].
	UPSCompleted UPSState = service.UPSCompleted
	// UPSCanceled is [service.UPSCanceled].
	UPSCanceled UPSState = service.UPSCanceled
)

// UPSStep is [service.UPSStep].
type UPSStep = service.UPSStep

// UPSStore is [service.UPSStore].
type UPSStore = service.UPSStore

// WithRequestingAE is [service.WithRequestingAE].
func WithRequestingAE(ctx context.Context, aet string) context.Context {
	return service.WithRequestingAE(ctx, aet)
}

// UPSChannelNotifier is [service.UPSChannelNotifier].
type UPSChannelNotifier = service.UPSChannelNotifier

// UPSNotifiers is [service.UPSNotifiers].
type UPSNotifiers = service.UPSNotifiers

// ErrNoUPSChannel is [service.ErrNoUPSChannel].
var ErrNoUPSChannel = service.ErrNoUPSChannel

// UPSQueryStore is [service.UPSQueryStore].
type UPSQueryStore = service.UPSQueryStore

// UPSMatcher is [service.UPSMatcher].
type UPSMatcher = service.UPSMatcher

// UPSService is [service.UPSService].
type UPSService = service.UPSService

// DefaultMaxUPSSubscriptionsPerAE is [service.DefaultMaxUPSSubscriptionsPerAE].
const DefaultMaxUPSSubscriptionsPerAE = service.DefaultMaxUPSSubscriptionsPerAE

// UPSSubscriptionLookup is [service.UPSSubscriptionLookup].
type UPSSubscriptionLookup = service.UPSSubscriptionLookup

const (
	// UPSSCPRestarted is [service.UPSSCPRestarted].
	UPSSCPRestarted = service.UPSSCPRestarted
	// UPSSCPGoingDown is [service.UPSSCPGoingDown].
	UPSSCPGoingDown = service.UPSSCPGoingDown
)

const (
	// UPSListWarmStart is [service.UPSListWarmStart].
	UPSListWarmStart = service.UPSListWarmStart
	// UPSListColdStart is [service.UPSListColdStart].
	UPSListColdStart = service.UPSListColdStart
)

// UPSSCPStatusChange is [service.UPSSCPStatusChange].
type UPSSCPStatusChange = service.UPSSCPStatusChange

// UPSSubscriberLister is [service.UPSSubscriberLister].
type UPSSubscriberLister = service.UPSSubscriberLister

// UPSMemoryStore is [service.UPSMemoryStore].
type UPSMemoryStore = service.UPSMemoryStore

// NewUPSMemoryStore is [service.NewUPSMemoryStore].
func NewUPSMemoryStore() *UPSMemoryStore {
	return service.NewUPSMemoryStore()
}

// UPSFileStore is [service.UPSFileStore].
type UPSFileStore = service.UPSFileStore

// NewUPSFileStore is [service.NewUPSFileStore].
func NewUPSFileStore(dir string) (*UPSFileStore, error) {
	return service.NewUPSFileStore(dir)
}

const (
	// UPSEventStateReport is [service.UPSEventStateReport].
	UPSEventStateReport uint16 = service.UPSEventStateReport
	// UPSEventCancelRequested is [service.UPSEventCancelRequested].
	UPSEventCancelRequested uint16 = service.UPSEventCancelRequested
	// UPSEventProgressReport is [service.UPSEventProgressReport].
	UPSEventProgressReport uint16 = service.UPSEventProgressReport
	// UPSEventSCPStatusChange is [service.UPSEventSCPStatusChange].
	UPSEventSCPStatusChange uint16 = service.UPSEventSCPStatusChange
	// UPSEventAssigned is [service.UPSEventAssigned].
	UPSEventAssigned uint16 = service.UPSEventAssigned
	// UPSEventSOPInstanceUIDAssigned is event type 4.
	//
	// Deprecated: event type 4 is SCP Status Change (UPSEventSCPStatusChange)
	// in PS3.4 Table CC.2.4-1; the name was wrong. No event reports instances
	// a step created.
	UPSEventSOPInstanceUIDAssigned uint16 = 4
)

// UPSSubscription is [service.UPSSubscription].
type UPSSubscription = service.UPSSubscription

// UPSSubscriptionStore is [service.UPSSubscriptionStore].
type UPSSubscriptionStore = service.UPSSubscriptionStore

// UPSMemorySubscriptions is [service.UPSMemorySubscriptions].
type UPSMemorySubscriptions = service.UPSMemorySubscriptions

// NewUPSMemorySubscriptions is [service.NewUPSMemorySubscriptions].
func NewUPSMemorySubscriptions() *UPSMemorySubscriptions {
	return service.NewUPSMemorySubscriptions()
}

// UPSEventNotifier is [service.UPSEventNotifier].
type UPSEventNotifier = service.UPSEventNotifier

// UPSEvent is [service.UPSEvent].
type UPSEvent = service.UPSEvent

// WorklistMatch is [service.WorklistMatch].
type WorklistMatch = service.WorklistMatch

// WorklistStreamer is [service.WorklistStreamer].
type WorklistStreamer = service.WorklistStreamer

// WorklistFunc is [service.WorklistFunc].
type WorklistFunc = service.WorklistFunc

// commitmentPDUError is err, a Storage Commitment request or result the
// service could not build or read, as the *PDUError with the code
// STORAGE_COMMITMENT these functions have always returned.
func commitmentPDUError(err error) error {
	var failure *servicecore.CommitmentFailure
	if errors.As(err, &failure) {
		return NewPDUError("STORAGE_COMMITMENT", failure.Message)
	}
	return err
}

// StatusDetail is [service.StatusDetail].
type StatusDetail = service.StatusDetail

// MPPSErrorIDNotUpdatable is [service.MPPSErrorIDNotUpdatable].
const MPPSErrorIDNotUpdatable uint16 = service.MPPSErrorIDNotUpdatable

// MPPSStatus is [service.MPPSStatus].
type MPPSStatus = service.MPPSStatus

const (
	// MPPSInProgress is [service.MPPSInProgress].
	MPPSInProgress MPPSStatus = service.MPPSInProgress
	// MPPSCompleted is [service.MPPSCompleted].
	MPPSCompleted MPPSStatus = service.MPPSCompleted
	// MPPSDiscontinued is [service.MPPSDiscontinued].
	MPPSDiscontinued MPPSStatus = service.MPPSDiscontinued
)

// MPPSInstance is [service.MPPSInstance].
type MPPSInstance = service.MPPSInstance

// MPPSStore is [service.MPPSStore].
type MPPSStore = service.MPPSStore

// MPPSMemoryStore is [service.MPPSMemoryStore].
type MPPSMemoryStore = service.MPPSMemoryStore

// NewMPPSMemoryStore is [service.NewMPPSMemoryStore].
func NewMPPSMemoryStore() *MPPSMemoryStore {
	return service.NewMPPSMemoryStore()
}
