package network

import (
	"errors"
	"fmt"
)

// performed reports whether a final status says the operation was carried
// out: Success, or a Warning, which PS3.7 Annex C.4 defines as "completed,
// but a deviation was detected". A C-STORE answered with a warning stored the
// instance (PS3.4 B.2.3); a C-MOVE or C-GET answered B000 sent what it could
// (PS3.4 C.4.2.1.5, C.4.3.1.4).
func performed(status uint16) bool {
	c := CategorizeStatus(status)
	return c == StatusCategorySuccess || c == StatusCategoryWarning
}

// statusError is the error an operation returns for its final status, by the
// one rule Store, StoreStream, Move, Get and the results' Err methods follow:
// nil when the operation was performed (Success or Warning), and a
// *DIMSEError carrying the status for a Failure or a Cancel.
func statusError(code, service string, status uint16) error {
	if performed(status) {
		return nil
	}
	return NewDIMSEError(code, fmt.Sprintf("%s failed with status 0x%04X", service, status), status)
}

// IsTransportError reports whether err says that no DIMSE status was
// obtained: the association was not up or had no presentation context for
// the request, the connection or the protocol failed (a message out of
// order is a *DIMSEError with the code "UNEXPECTED", and counts here), the
// context ended, or a reader the call was given failed. A peer that answered
// with a Failure or a Cancel status gives a *DIMSEError carrying that status,
// and IsTransportError is false for it, as it is for nil.
func IsTransportError(err error) bool {
	if err == nil {
		return false
	}
	var dimse *DIMSEError
	return !errors.As(err, &dimse) || dimse.Code == "UNEXPECTED"
}
