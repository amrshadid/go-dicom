package service

import "github.com/amrshadid/go-dicom/tag"

// StatusDetail is what an N-service response may say about its status
// beyond the code, by the status fields of PS3.7 C.4.2 and Annex C: an MPPS
// N-SET to a step already completed is 0110 with Error ID A710 and a
// comment, and an N-CREATE missing a Type 1 attribute is 0120 with the
// attributes in the Attribute Identifier List (PS3.4 F.7.2). The zero value
// says nothing more.
type StatusDetail struct {
	// ErrorComment is Error Comment (0000,0902): at most 64 characters of
	// the default repertoire; a longer one is cut and others are sent as "?".
	ErrorComment string
	// ErrorID is Error ID (0000,0903); 0 sends none.
	ErrorID uint16
	// OffendingElements is Offending Element (0000,0901): the attributes at
	// fault for statuses such as 0105 No such attribute and 0106 Invalid
	// attribute value.
	OffendingElements []tag.Tag
	// AttributeIdentifiers is Attribute Identifier List (0000,1005), for
	// statuses such as 0107 Attribute list error and 0120 Missing attribute.
	AttributeIdentifiers []tag.Tag
}
