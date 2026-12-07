package dataelem

import vrfacts "github.com/amrshadid/go-dicom/internal/vr"

// These answer from internal/vr, which the file parser shares, so that
// what is a VR and what is text is decided in one place. GetVRInfo's table
// describes the same VRs, and a test holds the two to each other.

// IsValidVR checks if a VR string is valid.
func IsValidVR(vr VR) bool {
	return vrfacts.IsValid(string(vr))
}

// IsTextVR checks if a VR is text-based.
func IsTextVR(vr VR) bool {
	return vrfacts.IsText(string(vr))
}

// IsBinaryVR reports whether a VR holds bytes, words and floats in bulk rather
// than text or a few numbers: OB, OD, OF, OL, OV, OW and UN (PS3.5 Table
// 6.2-1; PS3.18 F.2.7 carries them as InlineBinary). It is the one list of
// them: the JSON writers, the converter and the command line read it.
func IsBinaryVR(vr VR) bool {
	return vrfacts.IsBinary(string(vr))
}

// IsCharacterSetVR reports whether Specific Character Set (0008,0005) applies
// to values of the VR: SH, LO, UC, ST, LT, UT and PN (PS3.5 6.1.2.3, Table
// 6.2-1). The other text VRs are in the default repertoire whatever it says.
func IsCharacterSetVR(vr VR) bool {
	return vrfacts.IsCharacterSet(string(vr))
}

// PadToEven returns value with the VR's padding byte appended when its length
// is odd (PS3.5 7.1.1, Table 6.2-1): a space for the character strings, NUL for
// a UID, the binary VRs and any VR that is not standard. An even value is
// returned as it is. The result never shares spare capacity with value, which
// may be an element's stored bytes and must not be written.
func PadToEven(vr VR, value []byte) []byte {
	if len(value)%2 == 0 {
		return value
	}
	pad := byte(0x00)
	if info := GetVRInfo(vr); info != nil {
		pad = info.PadValue
	}
	padded := make([]byte, len(value)+1)
	copy(padded, value)
	padded[len(value)] = pad
	return padded
}
