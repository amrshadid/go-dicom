package network

import (
	"errors"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// isRefusal reports whether a handler's error is a refusal it chose rather
// than a fault: a StatusError, an error naming its own DIMSE status (as
// matching.HierarchyError does for an identifier that does not match its
// model), or BaseHandler's answer for a service the handler does not
// implement. A refusal is the handler doing its job and is logged as a
// warning; any other error is logged as an error.
func isRefusal(err error) bool {
	var chosen *StatusError
	if errors.As(err, &chosen) && chosen != nil {
		return true
	}
	var coded interface{ DIMSEStatus() uint16 }
	if errors.As(err, &coded) {
		return true
	}
	var dimse *DIMSEError
	return errors.As(err, &dimse) && dimse.Code == "NOT_IMPLEMENTED"
}

// logHandlerError logs a handler's error: a refusal (isRefusal) as a
// warning, anything else as an error.
func (s *SCP) logHandlerError(err error, format string, args ...interface{}) {
	if isRefusal(err) {
		s.log().Warn(format, args...)
		return
	}
	s.log().Error(format, args...)
}

// maxErrorComment is the longest Error Comment (0000,0902), an LO (PS3.5
// Table 6.2-1).
const maxErrorComment = 64

var tagErrorComment = tag.New(0x0000, 0x0902)

// isFailureStatus reports whether status is one a Q/R handler may choose for
// a failure: A700 to A9FF, or Cxxx.
func isFailureStatus(status uint16) bool {
	return (status >= 0xA700 && status <= 0xA9FF) || status&0xF000 == 0xC000
}

// statusOf is the status and the error comment of the final response to a
// request whose handler returned err: the StatusError's, when err holds one
// that is a failure status, and C000 without a comment otherwise.
func statusOf(err error) (status uint16, comment string) {
	var chosen *StatusError
	if errors.As(err, &chosen) && chosen != nil && isFailureStatus(chosen.Status) {
		return chosen.Status, chosen.Comment
	}
	// An error of another package that names its own status, as the
	// *matching.HierarchyError of an identifier that does not match the SOP
	// class does (A900), with its message as the comment.
	var coded interface{ DIMSEStatus() uint16 }
	if errors.As(err, &coded) && isFailureStatus(coded.DIMSEStatus()) {
		return coded.DIMSEStatus(), err.Error()
	}
	return StatusUnableToProcess, ""
}

// truncateComment is the comment as the command set can hold it: the
// command group has no Specific Character Set, so only the default repertoire
// is sent, anything else as "?", and a backslash, which would split the value,
// as "/"; and cut to the 64 characters of an LO.
func truncateComment(comment string) string {
	out := make([]byte, 0, maxErrorComment)
	for _, r := range comment {
		if len(out) == maxErrorComment {
			break
		}
		switch {
		case r == '\\':
			out = append(out, '/')
		case r < 0x20 || r > 0x7E:
			out = append(out, '?')
		default:
			out = append(out, byte(r))
		}
	}
	return string(out)
}

// addErrorComment puts Error Comment (0000,0902) in a response, when there is
// a comment to put.
func addErrorComment(rsp *dataset.Dataset, comment string) {
	if comment == "" {
		return
	}
	data := []byte(truncateComment(comment))
	if len(data)%2 != 0 {
		data = append(data, ' ')
	}
	rsp.Remove(tagErrorComment)
	_ = rsp.Add(dataelem.NewDataElement(tagErrorComment, dataelem.LO, data))
}
