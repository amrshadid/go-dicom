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
// the standard's table has no column for. The registry's other fields are the
// standard's, in gen_registry.go.
var descriptions = map[string]string{
	"1.2.840.10008.1.2":           "Default transfer syntax for DICOM files",
	"1.2.840.10008.1.2.1":         "Standard explicit VR transfer syntax",
	"1.2.840.10008.1.2.2":         "Big-endian explicit VR transfer syntax, retired",
	"1.2.840.10008.1.2.4.50":      "JPEG lossy compression",
	"1.2.840.10008.1.2.4.51":      "JPEG extended lossy compression",
	"1.2.840.10008.1.2.4.57":      "JPEG lossless compression, any prediction selection value",
	"1.2.840.10008.1.2.4.70":      "JPEG lossless compression fixed to selection value 1",
	"1.2.840.10008.1.2.4.80":      "JPEG-LS lossless compression",
	"1.2.840.10008.1.2.4.81":      "JPEG-LS near-lossless compression",
	"1.2.840.10008.1.2.4.90":      "JPEG 2000 lossless compression",
	"1.2.840.10008.1.2.4.91":      "JPEG 2000 compression, lossless or lossy",
	"1.2.840.10008.1.2.4.92":      "JPEG 2000 Part 2 multicomponent lossless",
	"1.2.840.10008.1.2.4.93":      "JPEG 2000 Part 2 multicomponent lossy",
	"1.2.840.10008.1.2.4.110":     "JPEG XL lossless compression",
	"1.2.840.10008.1.2.4.111":     "JPEG XL lossless recompression of a JPEG baseline image",
	"1.2.840.10008.1.2.4.112":     "JPEG XL compression, lossless or lossy",
	"1.2.840.10008.1.2.4.201":     "HTJ2K lossless compression",
	"1.2.840.10008.1.2.4.202":     "HTJ2K lossless compression, RPCL progression order",
	"1.2.840.10008.1.2.4.203":     "HTJ2K compression, lossless or lossy",
	"1.2.840.10008.1.2.5":         "Run-Length Encoding lossless compression",
	"1.2.840.10008.1.2.8.1":       "Each frame deflated by itself, lossless",
	"1.2.840.10008.1.1":           "Used for verification of DICOM communication",
	"1.2.840.10008.5.1.4.1.1.1":   "Computed Radiography image storage",
	"1.2.840.10008.5.1.4.1.1.2":   "Computed Tomography image storage",
	"1.2.840.10008.5.1.4.1.1.2.1": "Enhanced (multi-frame) Computed Tomography image storage",
	"1.2.840.10008.5.1.4.1.1.4":   "Magnetic Resonance image storage",
	"1.2.840.10008.5.1.4.1.1.6.1": "Ultrasound image storage",
}

// uids is the global UID database: every UID of PS3.6 Annex A, Tables A-1 and
// A-2 (see gen_registry.go), with the descriptions above.
var uids = func() map[string]*UIDInfo {
	registry := make(map[string]*UIDInfo, len(generatedUIDs))
	for uid, info := range generatedUIDs {
		entry := *info
		if description, ok := descriptions[uid]; ok {
			entry.Description = description
		}
		registry[uid] = &entry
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
		New("1.2.840.10008.1.2"),   // Implicit VR Little Endian
		New("1.2.840.10008.1.2.1"), // Explicit VR Little Endian
	}
}

// BigEndianTransferSyntax returns the big-endian explicit VR transfer syntax UID.
func BigEndianTransferSyntax() UID {
	return New("1.2.840.10008.1.2.2")
}

// ImplicitVRLittleEndian returns the implicit VR little endian transfer syntax UID.
func ImplicitVRLittleEndian() UID {
	return New("1.2.840.10008.1.2")
}

// ExplicitVRLittleEndian returns the explicit VR little endian transfer syntax UID.
func ExplicitVRLittleEndian() UID {
	return New("1.2.840.10008.1.2.1")
}

// CompressedTransferSyntaxes returns all compressed transfer syntax UIDs.
func CompressedTransferSyntaxes() []UID {
	return []UID{
		New("1.2.840.10008.1.2.4.50"), // JPEG Baseline
		New("1.2.840.10008.1.2.4.51"), // JPEG Extended
		New("1.2.840.10008.1.2.4.57"), // JPEG Lossless (Process 14)
		New("1.2.840.10008.1.2.4.70"), // JPEG Lossless (Process 14 SV1)
		New("1.2.840.10008.1.2.4.80"), // JPEG-LS Lossless
		New("1.2.840.10008.1.2.4.81"), // JPEG-LS Lossy
		New("1.2.840.10008.1.2.4.90"), // JPEG 2000 Lossless
		New("1.2.840.10008.1.2.4.91"), // JPEG 2000 Lossy
		New("1.2.840.10008.1.2.5"),    // RLE Lossless
		New("1.2.840.10008.1.2.8.1"),  // Deflated Image Frame Compression
	}
}

// IsCompressed checks if a UID represents a compressed transfer syntax.
func IsCompressed(uid UID) bool {
	compressed := CompressedTransferSyntaxes()
	for _, c := range compressed {
		if c.Equals(uid) {
			return true
		}
	}
	return false
}

// IsLossless checks if a UID represents a lossless transfer syntax.
func IsLossless(uid UID) bool {
	lossless := []string{
		"1.2.840.10008.1.2",      // Implicit VR Little Endian
		"1.2.840.10008.1.2.1",    // Explicit VR Little Endian
		"1.2.840.10008.1.2.2",    // Explicit VR Big Endian
		"1.2.840.10008.1.2.4.57", // JPEG Lossless (Process 14)
		"1.2.840.10008.1.2.4.70", // JPEG Lossless (Process 14 SV1)
		"1.2.840.10008.1.2.4.80", // JPEG-LS Lossless
		"1.2.840.10008.1.2.4.90", // JPEG 2000 Lossless
		"1.2.840.10008.1.2.4.92", // JPEG 2000 Part 2 Multicomponent Lossless
		"1.2.840.10008.1.2.5",    // RLE Lossless
		"1.2.840.10008.1.2.8.1",  // Deflated Image Frame Compression
	}
	for _, l := range lossless {
		if uid.String() == l {
			return true
		}
	}
	return false
}

// SupportsMultipleFrames checks if a UID supports multiple frames.
func SupportsMultipleFrames(uid UID) bool {
	info := uid.Info()
	if info == nil {
		return false
	}
	return info.Type == "TransferSyntax"
}

// VerificationSOPClass returns the Verification SOP class UID.
func VerificationSOPClass() UID {
	return New("1.2.840.10008.1.1")
}

// CTImageStorage returns the CT Image Storage SOP class UID.
//
// Up to 1.8.0 it returned Enhanced CT Image Storage, which is
// EnhancedCTImageStorage (#264).
func CTImageStorage() UID {
	return New("1.2.840.10008.5.1.4.1.1.2")
}

// EnhancedCTImageStorage returns the Enhanced CT Image Storage SOP class UID.
func EnhancedCTImageStorage() UID {
	return New("1.2.840.10008.5.1.4.1.1.2.1")
}

// MRImageStorage returns the MR Image Storage SOP class UID.
func MRImageStorage() UID {
	return New("1.2.840.10008.5.1.4.1.1.4")
}
