package network_test

import (
	"testing"

	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/uid"
)

// The transfer syntax constants of this package are untyped string constants
// and stay so: a caller may use one as a case of a switch or in a constant
// expression, which a value computed from the uid registry could not be. This
// holds each to the registry by the keyword PS3.6 Table A-1 gives the syntax
// (as compress's registry_uids_test.go does), so a mistyped UID fails here.
func TestTransferSyntaxConstantsAreTheRegistrys(t *testing.T) {
	for keyword, value := range map[string]string{
		"ImplicitVRLittleEndian":         network.ImplicitVRLittleEndianUID,
		"ExplicitVRLittleEndian":         network.ExplicitVRLittleEndianUID,
		"DeflatedExplicitVRLittleEndian": network.DeflatedExplicitVRLittleEndianUID,
		"ExplicitVRBigEndian":            network.ExplicitVRBigEndianUID,
		"JPEGBaseline8Bit":               network.JPEGBaselineUID,
		"JPEGExtended12Bit":              network.JPEGExtendedUID,
		"JPEGLossless":                   network.JPEGLosslessProcess14UID,
		"JPEGLosslessSV1":                network.JPEGLosslessSV1UID,
		"JPEGLSLossless":                 network.JPEGLSLosslessUID,
		"JPEGLSNearLossless":             network.JPEGLSNearLosslessUID,
		"JPEG2000Lossless":               network.JPEG2000LosslessUID,
		"JPEG2000":                       network.JPEG2000UID,
		"JPEG2000MCLossless":             network.JPEG2000Part2MultiComponentLosslessUID,
		"JPEG2000MC":                     network.JPEG2000Part2MultiComponentUID,
		"JPIPReferenced":                 network.JPIPReferencedUID,
		"JPIPReferencedDeflate":          network.JPIPReferencedDeflateUID,
		"MPEG2MPML":                      network.MPEG2MainProfileUID,
		"MPEG2MPMLF":                     network.MPEG2MainProfileFragmentUID,
		"MPEG2MPHL":                      network.MPEG2MainProfileHighUID,
		"MPEG2MPHLF":                     network.MPEG2MainProfileHighFragmentUID,
		"MPEG4HP41":                      network.MPEG4AVCH264HighProfileUID,
		"MPEG4HP41F":                     network.MPEG4AVCH264HighProfileFragmentUID,
		"MPEG4HP41BD":                    network.MPEG4AVCH264BDCompatibleUID,
		"MPEG4HP41BDF":                   network.MPEG4AVCH264BDCompatibleFragmentUID,
		"MPEG4HP422D":                    network.MPEG4AVCH264HighProfile2DUID,
		"MPEG4HP422DF":                   network.MPEG4AVCH264HighProfile2DFragmentUID,
		"MPEG4HP423D":                    network.MPEG4AVCH264HighProfile3DUID,
		"MPEG4HP423DF":                   network.MPEG4AVCH264HighProfile3DFragmentUID,
		"MPEG4HP42STEREO":                network.MPEG4AVCH264StereoHighProfileUID,
		"MPEG4HP42STEREOF":               network.MPEG4AVCH264StereoHighFragmentUID,
		"HEVCMP51":                       network.HEVCH265MainProfileUID,
		"HEVCM10P51":                     network.HEVCH265Main10ProfileUID,
		"JPEGXLLossless":                 network.JPEGXLLosslessUID,
		"JPEGXLJPEGRecompression":        network.JPEGXLJPEGRecompressionUID,
		"JPEGXL":                         network.JPEGXLUID,
		"HTJ2KLossless":                  network.HTJ2KLosslessUID,
		"HTJ2KLosslessRPCL":              network.HTJ2KLosslessRPCLUID,
		"HTJ2K":                          network.HTJ2KUID,
		"JPIPHTJ2KReferenced":            network.JPIPHTJ2KReferencedUID,
		"JPIPHTJ2KReferencedDeflate":     network.JPIPHTJ2KReferencedDeflateUID,
		"RLELossless":                    network.RLELosslessUID,
		"DeflatedImageFrameCompression":  network.DeflatedImageFrameCompressionUID,
		"SMPTEST211020UncompressedProgressiveActiveVideo": network.SMPTEST2110UncompressedProgressiveUID,
		"SMPTEST211020UncompressedInterlacedActiveVideo":  network.SMPTEST2110UncompressedInterlacedUID,
		"SMPTEST211030PCMDigitalAudio":                    network.SMPTEST2110PCMDigitalAudioUID,
	} {
		want, ok := uid.TransferSyntaxByKeyword(keyword)
		if !ok {
			t.Errorf("%s is not a transfer syntax keyword of the registry", keyword)
			continue
		}
		if value != want {
			t.Errorf("%s: the constant is %q, the registry has %q", keyword, value, want)
		}
	}
}
