package service

// Common DICOM SOP Class UIDs used in networking.
const (
	VerificationSOPClassUID = "1.2.840.10008.1.1"

	// Storage SOP Classes
	CTImageStorageUID               = "1.2.840.10008.5.1.4.1.1.2"
	EnhancedCTImageStorageUID       = "1.2.840.10008.5.1.4.1.1.2.1"
	MRImageStorageUID               = "1.2.840.10008.5.1.4.1.1.4"
	EnhancedMRImageStorageUID       = "1.2.840.10008.5.1.4.1.1.4.1"
	USImageStorageUID               = "1.2.840.10008.5.1.4.1.1.6.1"
	SecondaryCaptureImageStorageUID = "1.2.840.10008.5.1.4.1.1.7"
	XRayAngiographicImageStorageUID = "1.2.840.10008.5.1.4.1.1.12.1"
	DigitalXRayImageStorageUID      = "1.2.840.10008.5.1.4.1.1.1.1"
	CRImageStorageUID               = "1.2.840.10008.5.1.4.1.1.1"

	// Query/Retrieve SOP Classes
	PatientRootQueryRetrieveFind = "1.2.840.10008.5.1.4.1.2.1.1"
	PatientRootQueryRetrieveMove = "1.2.840.10008.5.1.4.1.2.1.2"
	PatientRootQueryRetrieveGet  = "1.2.840.10008.5.1.4.1.2.1.3"
	StudyRootQueryRetrieveFind   = "1.2.840.10008.5.1.4.1.2.2.1"
	StudyRootQueryRetrieveMove   = "1.2.840.10008.5.1.4.1.2.2.2"
	StudyRootQueryRetrieveGet    = "1.2.840.10008.5.1.4.1.2.2.3"

	// Patient/Study Only Root is retired in the current standard but still
	// offered by some archives, so it is proposed after the two current models.
	PatientStudyOnlyQueryRetrieveFind = "1.2.840.10008.5.1.4.1.2.3.1"
	PatientStudyOnlyQueryRetrieveMove = "1.2.840.10008.5.1.4.1.2.3.2"
	PatientStudyOnlyQueryRetrieveGet  = "1.2.840.10008.5.1.4.1.2.3.3"
)

// DICOM Transfer Syntax UIDs — complete set matching pynetdicom.
const (
	// Uncompressed
	ImplicitVRLittleEndianUID         = "1.2.840.10008.1.2"
	ExplicitVRLittleEndianUID         = "1.2.840.10008.1.2.1"
	DeflatedExplicitVRLittleEndianUID = "1.2.840.10008.1.2.1.99"
	ExplicitVRBigEndianUID            = "1.2.840.10008.1.2.2"

	// JPEG
	JPEGBaselineUID = "1.2.840.10008.1.2.4.50"
	JPEGExtendedUID = "1.2.840.10008.1.2.4.51"
	// The two lossless syntaxes were named the wrong way round: .57 is Process
	// 14 with any selection value, and .70 is the one fixed to selection value
	// 1. A caller reaching for JPEGLosslessSV1UID got the syntax that is not
	// SV1, which is the sort of mistake a name is supposed to prevent.
	JPEGLosslessProcess14UID = "1.2.840.10008.1.2.4.57"
	JPEGLosslessSV1UID       = "1.2.840.10008.1.2.4.70"

	// JPEG-LS
	JPEGLSLosslessUID     = "1.2.840.10008.1.2.4.80"
	JPEGLSNearLosslessUID = "1.2.840.10008.1.2.4.81"

	// JPEG 2000
	JPEG2000LosslessUID                    = "1.2.840.10008.1.2.4.90"
	JPEG2000UID                            = "1.2.840.10008.1.2.4.91"
	JPEG2000Part2MultiComponentLosslessUID = "1.2.840.10008.1.2.4.92"
	JPEG2000Part2MultiComponentUID         = "1.2.840.10008.1.2.4.93"

	// JPIP
	JPIPReferencedUID        = "1.2.840.10008.1.2.4.94"
	JPIPReferencedDeflateUID = "1.2.840.10008.1.2.4.95"

	// MPEG2
	MPEG2MainProfileUID             = "1.2.840.10008.1.2.4.100"
	MPEG2MainProfileFragmentUID     = "1.2.840.10008.1.2.4.100.1"
	MPEG2MainProfileHighUID         = "1.2.840.10008.1.2.4.101"
	MPEG2MainProfileHighFragmentUID = "1.2.840.10008.1.2.4.101.1"

	// MPEG-4 AVC/H.264
	MPEG4AVCH264HighProfileUID           = "1.2.840.10008.1.2.4.102"
	MPEG4AVCH264HighProfileFragmentUID   = "1.2.840.10008.1.2.4.102.1"
	MPEG4AVCH264BDCompatibleUID          = "1.2.840.10008.1.2.4.103"
	MPEG4AVCH264BDCompatibleFragmentUID  = "1.2.840.10008.1.2.4.103.1"
	MPEG4AVCH264HighProfile2DUID         = "1.2.840.10008.1.2.4.104"
	MPEG4AVCH264HighProfile2DFragmentUID = "1.2.840.10008.1.2.4.104.1"
	MPEG4AVCH264HighProfile3DUID         = "1.2.840.10008.1.2.4.105"
	MPEG4AVCH264HighProfile3DFragmentUID = "1.2.840.10008.1.2.4.105.1"
	MPEG4AVCH264StereoHighProfileUID     = "1.2.840.10008.1.2.4.106"
	MPEG4AVCH264StereoHighFragmentUID    = "1.2.840.10008.1.2.4.106.1"

	// HEVC/H.265
	HEVCH265MainProfileUID   = "1.2.840.10008.1.2.4.107"
	HEVCH265Main10ProfileUID = "1.2.840.10008.1.2.4.108"

	// JPEG XL
	JPEGXLLosslessUID          = "1.2.840.10008.1.2.4.110"
	JPEGXLJPEGRecompressionUID = "1.2.840.10008.1.2.4.111"
	JPEGXLUID                  = "1.2.840.10008.1.2.4.112"

	// High-Throughput JPEG 2000
	HTJ2KLosslessUID              = "1.2.840.10008.1.2.4.201"
	HTJ2KLosslessRPCLUID          = "1.2.840.10008.1.2.4.202"
	HTJ2KUID                      = "1.2.840.10008.1.2.4.203"
	JPIPHTJ2KReferencedUID        = "1.2.840.10008.1.2.4.204"
	JPIPHTJ2KReferencedDeflateUID = "1.2.840.10008.1.2.4.205"

	// RLE
	RLELosslessUID = "1.2.840.10008.1.2.5"

	// DeflatedImageFrameCompressionUID deflates each frame by itself into a
	// fragment (PS3.5 A.4.13). It is not DeflatedExplicitVRLittleEndianUID,
	// which deflates the whole data set and leaves Pixel Data native.
	DeflatedImageFrameCompressionUID = "1.2.840.10008.1.2.8.1"

	// SMPTE ST 2110
	SMPTEST2110UncompressedProgressiveUID = "1.2.840.10008.1.2.7.1"
	SMPTEST2110UncompressedInterlacedUID  = "1.2.840.10008.1.2.7.2"
	SMPTEST2110PCMDigitalAudioUID         = "1.2.840.10008.1.2.7.3"
)

// DefaultTransferSyntaxes returns the default set of transfer syntaxes to propose.
// DefaultTransferSyntaxes returns the uncompressed transfer syntaxes proposed
// and accepted unless the caller asks for more.
//
// All four are fully supported: the data set codec encodes and decodes each of
// them, including the byte swap for big endian and the deflate stream. Only two
// were listed, so a peer offering deflated or big endian data had no context to
// send it on even though this library reads both.
//
// Compressed syntaxes are not here, matching pynetdicom, whose default is these
// same four with the rest behind ALL_TRANSFER_SYNTAXES. Use AllTransferSyntaxes
// to accept compressed pixel data, which an archive or router wants: it stores
// and forwards the bytes without needing to decode them.
//
// This default is deliberately conservative because it applies to every caller,
// including an SCU that will try to decode what it asked for — and for that case a
// compressed syntax with no decoder moves the failure from association time, where
// the error names the cause, to pixel access, where it does not.
//
// A server whose purpose is to store is the other case, and there the answer is
// the opposite: accept everything, since keeping an instance does not require
// decoding it. Both servers in this distribution do — see the storescp and qrscp
// commands, and dcmstore.SupportedTransferSyntaxes.
func DefaultTransferSyntaxes() []string {
	return []string{
		ExplicitVRLittleEndianUID,
		ImplicitVRLittleEndianUID,
		DeflatedExplicitVRLittleEndianUID,
		ExplicitVRBigEndianUID,
	}
}
