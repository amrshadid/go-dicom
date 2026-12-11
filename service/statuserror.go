package service

import "fmt"

// StatusError is an error a Query/Retrieve handler returns to choose the
// status of the final response, in place of Unable to process (C000), which a
// plain error gets. It is used with errors.As, so a handler may wrap it.
//
// An error of any package with a DIMSEStatus() uint16 method does the same,
// with its message as the comment: matching.HierarchyError is one, A900.
//
// The status has to be a failure: A700 to A9FF or Cxxx, which are the ones
// PS3.4 C.4.1.1.4 (C-FIND) and C.4.2.1.5 and C.4.3.1.4 (C-MOVE and C-GET)
// give: A700 Out of resources, A701 and A702 Out of resources for a retrieve,
// A801 Move Destination unknown, A900 Identifier does not match SOP Class,
// Cxxx Unable to process. Any other value is not sent, and C000 is.
type StatusError struct {
	// Status is the DIMSE status of the final response.
	Status uint16
	// Comment is put in the final response as Error Comment (0000,0902) when
	// it is not empty. The attribute is an LO of at most 64 characters, so a
	// longer comment is cut at 64, and characters outside the default
	// repertoire are sent as "?".
	Comment string
}

// NewStatusError makes a StatusError.
func NewStatusError(status uint16, comment string) *StatusError {
	return &StatusError{Status: status, Comment: comment}
}

func (e *StatusError) Error() string {
	if e.Comment != "" {
		return fmt.Sprintf("status 0x%04X: %s", e.Status, e.Comment)
	}
	return fmt.Sprintf("status 0x%04X", e.Status)
}
