package uid

import (
	"slices"
	"sort"
	"strings"
)

// TransferSyntaxFacts is what the standard says about one transfer syntax, in
// one place. IsCompressed, IsLossless and SupportsMultipleFrames answer from it,
// and so do compress.IsEncapsulated and compress.IsCompressed, so the library
// has one answer to each question.
//
// The UID, the keyword and whether the syntax is retired are the registry's
// (PS3.6 Table A-1, gen_registry.go). The rest is PS3.5, which has no
// machine-readable table: it is written once below, each group citing the
// section it comes from, and keyed by the registry's keyword so that no UID is
// typed here. TestEveryTransferSyntaxHasItsFacts fails when an edition adds a
// syntax this table does not classify.
type TransferSyntaxFacts struct {
	// UID and Keyword are the registry's.
	UID     string
	Keyword string
	// Retired is the registry's: the syntax is retired in PS3.6 Table A-1.
	Retired bool
	// Encapsulated is true when Pixel Data is not native sample bytes: it is
	// fragments (PS3.5 A.4), or, for the JPIP syntaxes (A.6, A.7, A.11, A.12)
	// and the syntaxes of a DICOM-RTV metadata flow (A.8 to A.10), it is not in
	// the data set at all. Everything the standard does not name as native is
	// treated this way, which is the safe direction: see compress.IsEncapsulated.
	Encapsulated bool
	// Compressed is true when the syntax compresses something: the whole data
	// set (Deflated, A.5), or the pixel data (the JPEG, JPEG-LS, JPEG 2000,
	// HTJ2K, JPEG XL, RLE, deflated frame and video syntaxes, and what JPIP
	// refers to). Encapsulated Uncompressed (A.4.11) is encapsulated and not
	// compressed.
	Compressed bool
	// Lossless is true when the coding cannot lose information: native and
	// uncompressed syntaxes, the lossless processes of JPEG, JPEG-LS, JPEG 2000,
	// HTJ2K and JPEG XL, RLE and the deflates. A syntax that may be lossy (JPEG
	// 2000 .91, HTJ2K .203, JPEG XL .112) is not, and neither is JPEG XL JPEG
	// Recompression (.111), which preserves the bits of a JPEG that may itself
	// be lossy. It is false for a syntax that holds no image.
	Lossless bool
	// MultiFrame is true when the standard defines the syntax as carrying a
	// multi-frame Pixel Data in the data set: native (A.1 to A.3), each frame
	// encoded separately (A.4.1 to A.4.4, A.4.11 to A.4.13, A.5) or a video
	// stream of frames (A.4.5 to A.4.10). It is false for the syntaxes of a
	// data set with no Pixel Data in it (the JPIP syntaxes, A.4: "shall only be
	// used when Pixel Data is present"; the RTV flows) and for the document
	// encodings.
	MultiFrame bool
	// Video is true when Pixel Data is one video bitstream for all frames
	// (MPEG-2, MPEG-4 AVC/H.264 and HEVC/H.265, PS3.5 8.2.5 to 8.2.11 and
	// A.4.5 to A.4.10), fragmented with no regard to where a frame ends, so
	// no frame can be read on its own.
	Video bool
	// ImplicitVR is true when the data set is encoded with Implicit VR
	// (PS3.5 A.1): Implicit VR Little Endian and the retired Papyrus 3
	// Implicit VR Little Endian. Every other syntax is Explicit VR.
	ImplicitVR bool
	// BigEndian is true when the data set is encoded Big Endian (PS3.5 A.3):
	// the retired Explicit VR Big Endian. Every other syntax is Little Endian.
	BigEndian bool
	// LossyMethod is the Defined Term of Lossy Image Compression Method
	// (0028,2114) for pixel data in the syntax that has lost information
	// (PS3.3 C.7.6.1.1.5.1): set for every syntax that holds an image and is
	// not Lossless, and empty for every other. See lossyMethods.
	LossyMethod string
}

// lossyMethods are the Defined Terms of Lossy Image Compression Method
// (0028,2114), PS3.3 C.7.6.1.1.5.1 (2026), each with the registry's keywords
// of the syntaxes whose coding it names. A syntax that may be lossless (JPEG
// 2000 .91, HTJ2K .203, JPEG XL .112) is here, since a lossy stream is in
// it; whether one stream lost anything is read from the stream. JPEG XL
// JPEG Recompression (.111) keeps the bits of a JPEG (PS3.5 8.2.15): what
// it may have lost, the JPEG lost, so its method is the JPEG's. The JPIP
// syntaxes refer to JPEG 2000 and HTJ2K streams. The video syntaxes are
// taken from videoKeywords by the prefix of their family.
var lossyMethods = []struct {
	method   string
	keywords []string
}{
	{"ISO_10918_1", []string{ // JPEG Lossy Compression
		"JPEGBaseline8Bit", "JPEGExtended12Bit", "JPEGExtended35",
		"JPEGSpectralSelectionNonHierarchical68", "JPEGSpectralSelectionNonHierarchical79",
		"JPEGFullProgressionNonHierarchical1012", "JPEGFullProgressionNonHierarchical1113",
		"JPEGExtendedHierarchical1618", "JPEGExtendedHierarchical1719",
		"JPEGSpectralSelectionHierarchical2022", "JPEGSpectralSelectionHierarchical2123",
		"JPEGFullProgressionHierarchical2426", "JPEGFullProgressionHierarchical2527",
		"JPEGXLJPEGRecompression"}},
	{"ISO_14495_1", []string{"JPEGLSNearLossless"}}, // JPEG-LS Near-lossless Compression
	{"ISO_15444_1", []string{ // JPEG 2000 Irreversible Compression
		"JPEG2000", "JPEG2000MC", "JPIPReferenced", "JPIPReferencedDeflate"}},
	{"ISO_15444_15", []string{ // High-Throughput JPEG 2000 Irreversible Compression
		"HTJ2K", "JPIPHTJ2KReferenced", "JPIPHTJ2KReferencedDeflate"}},
	{"ISO_18181_1", []string{"JPEGXL"}},    // JPEG XL Image Coding System - Part 1
	{"ISO_13818_2", videoFamily("MPEG2")},  // MPEG2 Compression
	{"ISO_14496_10", videoFamily("MPEG4")}, // MPEG-4 AVC/H.264 Compression
	{"ISO_23008_2", videoFamily("HEVC")},   // HEVC/H.265 Lossy Compression
}

// videoFamily is the keywords of videoKeywords that begin with prefix.
func videoFamily(prefix string) []string {
	var family []string
	for _, k := range videoKeywords {
		if strings.HasPrefix(k, prefix) {
			family = append(family, k)
		}
	}
	return family
}

// lossyMethodOf is the method of lossyMethods that names the keyword.
func lossyMethodOf(keyword string) string {
	for _, m := range lossyMethods {
		if slices.Contains(m.keywords, keyword) {
			return m.method
		}
	}
	return ""
}

// implicitVRKeywords and bigEndianKeywords are the syntaxes whose data set
// is not Explicit VR Little Endian, by registry keyword (PS3.5 A.1, A.3).
var (
	implicitVRKeywords = []string{"ImplicitVRLittleEndian", "Papyrus3ImplicitVRLittleEndian"}
	bigEndianKeywords  = []string{"ExplicitVRBigEndian"}
)

// videoKeywords are the registry's keywords of the video syntaxes, each with
// its fragmentable variant where the standard defines one (PS3.5 A.4.5 to
// A.4.10); TransferSyntaxFacts.Video is membership in it.
var videoKeywords = []string{
	"MPEG2MPML", "MPEG2MPMLF", "MPEG2MPHL", "MPEG2MPHLF",
	"MPEG4HP41", "MPEG4HP41F", "MPEG4HP41BD", "MPEG4HP41BDF",
	"MPEG4HP422D", "MPEG4HP422DF", "MPEG4HP423D", "MPEG4HP423DF",
	"MPEG4HP42STEREO", "MPEG4HP42STEREOF", "HEVCMP51", "HEVCM10P51",
}

// transferSyntaxGroups are the facts, by registry keyword.
var transferSyntaxGroups = []struct {
	// section is where PS3.5 gives the facts of the group.
	section string
	// keywords are the registry's keywords of the syntaxes in it.
	keywords                                       []string
	encapsulated, compressed, lossless, multiFrame bool
}{
	{"A.1, A.2, A.3: native Pixel Data", []string{
		"ImplicitVRLittleEndian", "ExplicitVRLittleEndian", "ExplicitVRBigEndian",
		"Papyrus3ImplicitVRLittleEndian"},
		false, false, true, true},
	{"A.5: the data set deflated, Pixel Data native within it", []string{
		"DeflatedExplicitVRLittleEndian"},
		false, true, true, true},
	{"A.4.11: frames uncompressed, one fragment each", []string{
		"EncapsulatedUncompressedExplicitVRLittleEndian"},
		true, false, true, true},
	{"A.4.1: JPEG, lossy processes", []string{
		"JPEGBaseline8Bit", "JPEGExtended12Bit", "JPEGExtended35",
		"JPEGSpectralSelectionNonHierarchical68", "JPEGSpectralSelectionNonHierarchical79",
		"JPEGFullProgressionNonHierarchical1012", "JPEGFullProgressionNonHierarchical1113",
		"JPEGExtendedHierarchical1618", "JPEGExtendedHierarchical1719",
		"JPEGSpectralSelectionHierarchical2022", "JPEGSpectralSelectionHierarchical2123",
		"JPEGFullProgressionHierarchical2426", "JPEGFullProgressionHierarchical2527"},
		true, true, false, true},
	{"A.4.1: JPEG, lossless processes (8.2.1)", []string{
		"JPEGLossless", "JPEGLosslessNonHierarchical15", "JPEGLosslessHierarchical28",
		"JPEGLosslessHierarchical29", "JPEGLosslessSV1"},
		true, true, true, true},
	{"A.4.2: RLE, lossless", []string{"RLELossless"},
		true, true, true, true},
	{"A.4.3: JPEG-LS lossless", []string{"JPEGLSLossless"},
		true, true, true, true},
	{"A.4.3: JPEG-LS near-lossless", []string{"JPEGLSNearLossless"},
		true, true, false, true},
	{"A.4.4: JPEG 2000 and HTJ2K, lossless only (8.2.4, 8.2.14)", []string{
		"JPEG2000Lossless", "JPEG2000MCLossless", "HTJ2KLossless", "HTJ2KLosslessRPCL"},
		true, true, true, true},
	{"A.4.4: JPEG 2000 and HTJ2K, lossless or lossy", []string{
		"JPEG2000", "JPEG2000MC", "HTJ2K"},
		true, true, false, true},
	{"A.4.12: JPEG XL lossless (8.2.15)", []string{"JPEGXLLossless"},
		true, true, true, true},
	{"A.4.12: JPEG XL recompression of a JPEG, and any JPEG XL coding", []string{
		"JPEGXLJPEGRecompression", "JPEGXL"},
		true, true, false, true},
	{"A.4.13: each frame deflated, lossless", []string{"DeflatedImageFrameCompression"},
		true, true, true, true},
	{"A.4.5 to A.4.10: MPEG2, MPEG-4 AVC/H.264 and HEVC/H.265 video, lossy", videoKeywords,
		true, true, false, true},
	{"A.6, A.7, A.11, A.12: JPIP, Pixel Data at a URL, not in the data set", []string{
		"JPIPReferenced", "JPIPReferencedDeflate", "JPIPHTJ2KReferenced", "JPIPHTJ2KReferencedDeflate"},
		true, true, false, false},
	{"A.8, A.9, A.10: DICOM-RTV metadata flows, uncompressed, no Pixel Data", []string{
		"SMPTEST211020UncompressedProgressiveActiveVideo", "SMPTEST211020UncompressedInterlacedActiveVideo",
		"SMPTEST211030PCMDigitalAudio"},
		true, false, true, false},
	{"retired document encodings: no image", []string{"RFC2557MIMEEncapsulation", "XMLEncoding"},
		true, false, false, false},
}

// transferSyntaxesByKeyword are the registry's transfer syntaxes by the keyword
// PS3.6 Table A-1 gives them.
var transferSyntaxesByKeyword = func() map[string]*UIDInfo {
	byKeyword := map[string]*UIDInfo{}
	for _, info := range generatedUIDs {
		if info.Type == "TransferSyntax" {
			byKeyword[info.Keyword] = info
		}
	}
	return byKeyword
}()

// MustTransferSyntaxUID returns the UID of the transfer syntax with the keyword
// PS3.6 Table A-1 gives it ("RLELossless", "JPEG2000", "ExplicitVRLittleEndian").
// It is how code that names a syntax gets its UID without typing it: a UID
// typed twice was once a UID mistyped (the Process 14 and deflated constants).
//
// It is for keywords known at compile time, and panics on one the registry does
// not have, which is a mistake in the program and not in the data. Where the
// keyword comes from outside, use TransferSyntaxByKeyword and handle the miss.
func MustTransferSyntaxUID(keyword string) string {
	u, ok := TransferSyntaxByKeyword(keyword)
	if !ok {
		panic("uid: no transfer syntax with the keyword " + keyword)
	}
	return u
}

// TransferSyntaxByKeyword returns the UID of the transfer syntax with the
// keyword PS3.6 Table A-1 gives it, and false when there is none.
func TransferSyntaxByKeyword(keyword string) (string, bool) {
	info, ok := transferSyntaxesByKeyword[keyword]
	if !ok {
		return "", false
	}
	return info.UID, true
}

// transferSyntaxFacts is transferSyntaxGroups resolved to UIDs through the
// registry.
var transferSyntaxFacts = func() map[string]TransferSyntaxFacts {
	byKeyword := transferSyntaxesByKeyword
	facts := map[string]TransferSyntaxFacts{}
	for _, g := range transferSyntaxGroups {
		for _, keyword := range g.keywords {
			info, ok := byKeyword[keyword]
			if !ok {
				continue // TestEveryTransferSyntaxHasItsFacts names it
			}
			facts[info.UID] = TransferSyntaxFacts{
				UID: info.UID, Keyword: keyword, Retired: info.IsRetired,
				Encapsulated: g.encapsulated, Compressed: g.compressed,
				Lossless: g.lossless, MultiFrame: g.multiFrame,
				Video:       isVideoKeyword(keyword),
				ImplicitVR:  slices.Contains(implicitVRKeywords, keyword),
				BigEndian:   slices.Contains(bigEndianKeywords, keyword),
				LossyMethod: lossyMethodOf(keyword),
			}
		}
	}
	return facts
}()

// GetTransferSyntaxFacts returns what the standard says about the transfer
// syntax with the UID, and false for a UID that is not a transfer syntax of
// PS3.6 Table A-1.
func GetTransferSyntaxFacts(uid string) (TransferSyntaxFacts, bool) {
	f, ok := transferSyntaxFacts[uid]
	return f, ok
}

// TransferSyntaxEncoding says how a data set in the transfer syntax ts is
// encoded: whether its VRs are explicit, and whether it is little endian. A
// syntax of PS3.6 Table A-1 answers from its facts; any other valid UID is
// taken as Explicit VR Little Endian, which every syntax a later edition
// adds has been; a value that is not a UID as Implicit VR Little Endian,
// the default of PS3.5 10.1. The file reader and writer both ask here, so
// they agree.
func TransferSyntaxEncoding(ts string) (explicitVR, littleEndian bool) {
	if f, ok := transferSyntaxFacts[ts]; ok {
		return !f.ImplicitVR, !f.BigEndian
	}
	if !New(ts).IsValid() {
		return false, true
	}
	return true, true
}

// AllTransferSyntaxFacts returns the facts of every transfer syntax of PS3.6
// Table A-1, sorted by UID.
func AllTransferSyntaxFacts() []TransferSyntaxFacts {
	out := make([]TransferSyntaxFacts, 0, len(transferSyntaxFacts))
	for _, f := range transferSyntaxFacts {
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UID < out[j].UID })
	return out
}

// InTransferSyntaxRoot reports whether a UID is in the part of the registry
// PS3.6 Annex A keeps for transfer syntaxes: Implicit VR Little Endian's UID,
// which is their root, and everything under it. A syntax a later edition adds
// is there too, which a list of them would not know. It says nothing of
// whether the UID is in the registry; see GetTransferSyntaxFacts for that.
func InTransferSyntaxRoot(u string) bool {
	root := ImplicitVRLittleEndian().String()
	return u == root || strings.HasPrefix(u, root+".")
}

func isVideoKeyword(keyword string) bool {
	for _, k := range videoKeywords {
		if k == keyword {
			return true
		}
	}
	return false
}
