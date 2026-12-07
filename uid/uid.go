package uid

import (
	"sort"
	"strings"
)

// UID represents a DICOM Unique Identifier in dotted decimal format.
type UID struct {
	value string
}

// UIDInfo contains detailed information about a UID.
type UIDInfo struct {
	UID  string
	Name string
	// Keyword is the standard's keyword for the UID, such as
	// "CTImageStorage".
	Keyword string
	// Type is the standard's UID Type without its spaces: "SOPClass",
	// "TransferSyntax", "MetaSOPClass", "ServiceClass", "Well-knownSOPInstance",
	// "CodingScheme" and so on.
	Type        string
	IsRetired   bool
	Description string
}

// New creates a new UID from a string.
func New(value string) UID {
	return UID{value: value}
}

// String returns the string representation of the UID.
func (u UID) String() string {
	return u.value
}

// IsEmpty returns true if the UID is empty.
func (u UID) IsEmpty() bool {
	return u.value == ""
}

// maxLength is the most characters a UID may have (PS3.5 9.1).
const maxLength = 64

// IsValid reports whether the UID is well formed as PS3.5 9.1 defines it:
// dotted decimal with at least two components, no component empty or
// beginning with a zero unless it is the single digit "0", and at most 64
// characters.
func (u UID) IsValid() bool {
	if u.value == "" || len(u.value) > maxLength {
		return false
	}
	parts := strings.Split(u.value, ".")
	if len(parts) < 2 {
		return false
	}
	for _, part := range parts {
		if part == "" || (len(part) > 1 && part[0] == '0') {
			return false
		}
		// Check if all characters are digits
		for _, ch := range part {
			if ch < '0' || ch > '9' {
				return false
			}
		}
	}
	return true
}

// Equals checks if two UIDs are equal.
func (u UID) Equals(other UID) bool {
	return u.value == other.value
}

// Info returns detailed information about the UID if it exists in the database.
func (u UID) Info() *UIDInfo {
	return GetUIDInfo(u.value)
}

// descriptions are the notes the library has always given some UIDs, which
// the standard's table has no column for, keyed by the registry's keyword (the
// UID is looked up in the registry, not typed here; see uidOf). The registry's
// other fields are the standard's, in gen_registry.go.
var descriptions = map[string]string{
	"ImplicitVRLittleEndian":          "Default transfer syntax for DICOM files",
	"ExplicitVRLittleEndian":          "Standard explicit VR transfer syntax",
	"ExplicitVRBigEndian":             "Big-endian explicit VR transfer syntax, retired",
	"JPEGBaseline8Bit":                "JPEG lossy compression",
	"JPEGExtended12Bit":               "JPEG extended lossy compression",
	"JPEGLossless":                    "JPEG lossless compression, any prediction selection value",
	"JPEGLosslessSV1":                 "JPEG lossless compression fixed to selection value 1",
	"JPEGLSLossless":                  "JPEG-LS lossless compression",
	"JPEGLSNearLossless":              "JPEG-LS near-lossless compression",
	"JPEG2000Lossless":                "JPEG 2000 lossless compression",
	"JPEG2000":                        "JPEG 2000 compression, lossless or lossy",
	"JPEG2000MCLossless":              "JPEG 2000 Part 2 multicomponent lossless",
	"JPEG2000MC":                      "JPEG 2000 Part 2 multicomponent lossy",
	"JPEGXLLossless":                  "JPEG XL lossless compression",
	"JPEGXLJPEGRecompression":         "JPEG XL lossless recompression of a JPEG baseline image",
	"JPEGXL":                          "JPEG XL compression, lossless or lossy",
	"HTJ2KLossless":                   "HTJ2K lossless compression",
	"HTJ2KLosslessRPCL":               "HTJ2K lossless compression, RPCL progression order",
	"HTJ2K":                           "HTJ2K compression, lossless or lossy",
	"RLELossless":                     "Run-Length Encoding lossless compression",
	"DeflatedImageFrameCompression":   "Each frame deflated by itself, lossless",
	"Verification":                    "Used for verification of DICOM communication",
	"ComputedRadiographyImageStorage": "Computed Radiography image storage",
	"CTImageStorage":                  "Computed Tomography image storage",
	"EnhancedCTImageStorage":          "Enhanced (multi-frame) Computed Tomography image storage",
	"MRImageStorage":                  "Magnetic Resonance image storage",
	"UltrasoundImageStorage":          "Ultrasound image storage",
}

// uidOf returns the UID the registry gives a keyword, of a transfer syntax or
// of a SOP class. It panics on a keyword the registry does not have: the
// keywords of this package are fixed, and TestDescriptionsAreOfRegistryUIDs
// holds them to the registry.
func uidOf(keyword string) string {
	if u, ok := uidByKeyword[keyword]; ok {
		return u
	}
	panic("uid: no UID with the keyword " + keyword)
}

// uidByKeyword are the UIDs of the registry by keyword.
var uidByKeyword = func() map[string]string {
	m := make(map[string]string, len(generatedUIDs))
	for _, info := range generatedUIDs {
		m[info.Keyword] = info.UID
	}
	return m
}()

// uids is the global UID database: every UID of PS3.6 Annex A, Tables A-1 and
// A-2 (see gen_registry.go), with the descriptions above.
var uids = func() map[string]*UIDInfo {
	registry := make(map[string]*UIDInfo, len(generatedUIDs))
	for uid, info := range generatedUIDs {
		entry := *info
		registry[uid] = &entry
	}
	for keyword, description := range descriptions {
		registry[uidOf(keyword)].Description = description
	}
	return registry
}()

// GetUIDInfo retrieves information about a UID from the database.
func GetUIDInfo(uid string) *UIDInfo {
	if info, ok := uids[uid]; ok {
		return info
	}
	return nil
}

// IsTransferSyntax checks if a UID is a transfer syntax.
func IsTransferSyntax(uid string) bool {
	info := GetUIDInfo(uid)
	return info != nil && info.Type == "TransferSyntax"
}

// IsSOPClass checks if a UID is a SOP class.
func IsSOPClass(uid string) bool {
	info := GetUIDInfo(uid)
	return info != nil && info.Type == "SOPClass"
}

// AllUIDs returns all registered UIDs sorted.
func AllUIDs() []UID {
	result := make([]UID, 0, len(uids))
	for uidStr := range uids {
		result = append(result, New(uidStr))
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].String() < result[j].String()
	})
	return result
}

// AllUIDInfos returns all registered UID information structures sorted.
func AllUIDInfos() []*UIDInfo {
	infos := make([]*UIDInfo, 0, len(uids))
	for _, info := range uids {
		infos = append(infos, info)
	}
	sort.Slice(infos, func(i, j int) bool {
		return infos[i].UID < infos[j].UID
	})
	return infos
}

// GetByName finds a UID by its name in a case-insensitive manner.
func GetByName(name string) *UID {
	name = strings.ToLower(strings.TrimSpace(name))
	for _, info := range uids {
		if strings.ToLower(info.Name) == name {
			u := New(info.UID)
			return &u
		}
	}
	return nil
}

// GetByType returns all UIDs of a specific type sorted.
func GetByType(typeStr string) []UID {
	var result []UID
	for _, info := range uids {
		if info.Type == typeStr {
			result = append(result, New(info.UID))
		}
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].String() < result[j].String()
	})
	return result
}

// LittleEndianTransferSyntaxes returns common little-endian transfer syntaxes.
func LittleEndianTransferSyntaxes() []UID {
	return []UID{
		ImplicitVRLittleEndian(),
		ExplicitVRLittleEndian(),
	}
}

// BigEndianTransferSyntax returns the big-endian explicit VR transfer syntax UID.
func BigEndianTransferSyntax() UID {
	return New(uidOf("ExplicitVRBigEndian"))
}

// ImplicitVRLittleEndian returns the implicit VR little endian transfer syntax UID.
func ImplicitVRLittleEndian() UID {
	return New(uidOf("ImplicitVRLittleEndian"))
}

// ExplicitVRLittleEndian returns the explicit VR little endian transfer syntax UID.
func ExplicitVRLittleEndian() UID {
	return New(uidOf("ExplicitVRLittleEndian"))
}

// CompressedTransferSyntaxes returns every transfer syntax that compresses
// something, sorted: the JPEG, JPEG-LS, JPEG 2000 (Part 1 and Part 2), HTJ2K,
// JPEG XL, RLE, video and JPIP syntaxes, the deflated frame syntax and
// Deflated Explicit VR Little Endian, retired ones included. It reads
// TransferSyntaxFacts, as IsCompressed does.
//
// Up to 1.12 it listed ten syntaxes and left out most of these.
func CompressedTransferSyntaxes() []UID {
	var out []UID
	for _, f := range AllTransferSyntaxFacts() {
		if f.Compressed {
			out = append(out, New(f.UID))
		}
	}
	return out
}

// IsCompressed checks if a UID represents a transfer syntax that compresses
// the pixel data or the data set. A UID that is not a transfer syntax is not.
// Whether Pixel Data is fragments is a different question, which
// compress.IsEncapsulated answers from the same facts.
func IsCompressed(uid UID) bool {
	f, ok := GetTransferSyntaxFacts(uid.String())
	return ok && f.Compressed
}

// IsLossless checks if a UID represents a transfer syntax that cannot lose
// information: the native and uncompressed syntaxes and the lossless ones. A
// syntax that may be lossy (JPEG 2000 .91, HTJ2K .203, JPEG XL .112) is not,
// and a UID that is not a transfer syntax is not. See TransferSyntaxFacts.
func IsLossless(uid UID) bool {
	f, ok := GetTransferSyntaxFacts(uid.String())
	return ok && f.Lossless
}

// SupportsMultipleFrames checks if a UID represents a transfer syntax that
// carries a multi-frame Pixel Data in the data set. The JPIP syntaxes, the
// DICOM-RTV flows and the document encodings do not, and a UID that is not a
// transfer syntax does not. See TransferSyntaxFacts.
func SupportsMultipleFrames(uid UID) bool {
	f, ok := GetTransferSyntaxFacts(uid.String())
	return ok && f.MultiFrame
}

// VerificationSOPClass returns the Verification SOP class UID.
func VerificationSOPClass() UID {
	return New(uidOf("Verification"))
}

// CTImageStorage returns the CT Image Storage SOP class UID.
//
// Up to 1.8.0 it returned Enhanced CT Image Storage, which is
// EnhancedCTImageStorage (#264).
func CTImageStorage() UID {
	return New(uidOf("CTImageStorage"))
}

// EnhancedCTImageStorage returns the Enhanced CT Image Storage SOP class UID.
func EnhancedCTImageStorage() UID {
	return New(uidOf("EnhancedCTImageStorage"))
}

// MRImageStorage returns the MR Image Storage SOP class UID.
func MRImageStorage() UID {
	return New(uidOf("MRImageStorage"))
}
