package uid

import "testing"

// TestDescriptionsAreOfRegistryUIDs holds every keyword of the descriptions to
// a UID of the registry, and the notes to the UIDs they were first written for.
func TestDescriptionsAreOfRegistryUIDs(t *testing.T) {
	for keyword := range descriptions {
		u := uidOf(keyword)
		info := GetUIDInfo(u)
		if info == nil || info.Keyword != keyword {
			t.Errorf("%s: UID %s is not that keyword's in the registry", keyword, u)
		}
		if info != nil && info.Description != descriptions[keyword] {
			t.Errorf("%s: description %q, want %q", keyword, info.Description, descriptions[keyword])
		}
	}
	if got := GetUIDInfo("1.2.840.10008.1.2").Description; got != "Default transfer syntax for DICOM files" {
		t.Errorf("Implicit VR Little Endian's note is %q", got)
	}
}

// TestNamedUIDsAreTheStandards pins the accessors that name a UID to the values
// PS3.6 gives, which they once typed.
func TestNamedUIDsAreTheStandards(t *testing.T) {
	for want, got := range map[string]UID{
		"1.2.840.10008.1.2":           ImplicitVRLittleEndian(),
		"1.2.840.10008.1.2.1":         ExplicitVRLittleEndian(),
		"1.2.840.10008.1.2.2":         BigEndianTransferSyntax(),
		"1.2.840.10008.1.1":           VerificationSOPClass(),
		"1.2.840.10008.5.1.4.1.1.2":   CTImageStorage(),
		"1.2.840.10008.5.1.4.1.1.2.1": EnhancedCTImageStorage(),
		"1.2.840.10008.5.1.4.1.1.4":   MRImageStorage(),
	} {
		if got.String() != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
	if l := LittleEndianTransferSyntaxes(); len(l) != 2 || l[0].String() != "1.2.840.10008.1.2" || l[1].String() != "1.2.840.10008.1.2.1" {
		t.Errorf("LittleEndianTransferSyntaxes = %v", l)
	}
}
