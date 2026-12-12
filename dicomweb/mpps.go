package dicomweb

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/service"
	"github.com/amrshadid/go-dicom/tag"
)

// The Modality Performed Procedure Step Service (PS3.18 15), over a
// service.MPPSService: the state machine an MPPS SCP enforces over DIMSE
// (PS3.4 F.7.2) answers over HTTP too, from the same store.
//
//	POST /modality-performed-procedure-steps/{mppsUID}          Create (15.4)
//	POST /modality-performed-procedure-steps/{mppsUID}?update   Update (15.5)
//	GET  /modality-performed-procedure-steps/{mppsUID}          Retrieve (15.6)
//
// Notifications are not part of the service (15.1).

// WithPerformedProcedureStepService has a Server answer the Modality
// Performed Procedure Step Service (PS3.18 15) at
// /modality-performed-procedure-steps from svc, and list it in its Retrieve
// Capabilities answer. Given the service a network.MPPSHandler answers with
// (its Service, or PerformedProcedureSteps), a step created or updated over
// HTTP is the one an N-SET over DIMSE then finds.
func WithPerformedProcedureStepService(svc *service.MPPSService) ServerOption {
	return func(server *Server) {
		server.mpps = svc
	}
}

// WithPerformedProcedureSteps is WithPerformedProcedureStepService with the
// service handler answers with.
//
// Deprecated: use WithPerformedProcedureStepService(handler.PerformedProcedureSteps()),
// or share one service.MPPSService between the handler (its Service field)
// and the server. The service has no transport, so a server built on it
// does not need package network.
func WithPerformedProcedureSteps(handler *network.MPPSHandler) ServerOption {
	if handler == nil {
		return WithPerformedProcedureStepService(nil)
	}
	return WithPerformedProcedureStepService(handler.PerformedProcedureSteps())
}

// mppsSegment is the resource of the service (Table 15.1.1-1).
const mppsSegment = "modality-performed-procedure-steps"

// mppsAnswers maps the status of the N-CREATE or N-SET an HTTP request is
// made into to the HTTP status of Table 15.4.3-1 (Create) or 15.5.3-1
// (Update). A success or warning is 201 (Create) or 200 (Update); a status
// not listed is 400 for an error in the payload and 503 otherwise.
var mppsAnswers = map[bool]map[uint16]int{
	// Create (Table 15.4.3-1).
	false: {
		// "the provided ... UID is already in use".
		service.StatusDuplicateSOPInstance: http.StatusConflict,
		// "errors in the request": the payload does not meet the N-CREATE
		// SCU requirements of Table F.7.2-1 (15.4.1.4).
		service.StatusMissingAttribute:      http.StatusBadRequest,
		service.StatusInvalidAttributeValue: http.StatusBadRequest,
		service.StatusNoSuchSOPClass:        http.StatusBadRequest,
	},
	// Update (Table 15.5.3-1).
	true: {
		// "no knowledge about the target".
		service.StatusNoSuchSOPInstance: http.StatusNotFound,
		// "the changes provided are incompatible with the data of the
		// target": a step COMPLETED or DISCONTINUED may no longer be
		// updated (F.7.2.2.2, Error ID A710).
		service.StatusProcessingFailure: http.StatusConflict,
		// "errors in the request".
		service.StatusMissingAttribute:      http.StatusBadRequest,
		service.StatusInvalidAttributeValue: http.StatusBadRequest,
		service.StatusNoSuchSOPClass:        http.StatusBadRequest,
	},
}

// mppsOutcome is the HTTP status of a create or update's DIMSE status, or
// of the error the handler or its store returned.
func mppsOutcome(update bool, status uint16, err error) (int, string) {
	if err != nil {
		var failed *service.StatusError
		if !errors.As(err, &failed) {
			return http.StatusServiceUnavailable, "the step could not be stored"
		}
		status = failed.Status
	}
	if !service.IsFailure(status) {
		if update {
			return http.StatusOK, ""
		}
		return http.StatusCreated, ""
	}
	if code, ok := mppsAnswers[update][status]; ok {
		return code, ""
	}
	return http.StatusServiceUnavailable, ""
}

// servePerformedStep answers a request to the service.
func (s *Server) servePerformedStep(w http.ResponseWriter, r *http.Request, segments []string) {
	if len(segments) != 2 {
		s.fail(w, r, refuse(http.StatusNotFound, "a performed procedure step is /%s/{mppsUID}", mppsSegment))
		return
	}
	uid := segments[1]
	if !validUID(uid) {
		s.fail(w, r, refuse(http.StatusBadRequest, "%q is not a UID", uid))
		return
	}
	switch r.Method {
	case http.MethodPost:
		s.writePerformedStep(w, r, uid)
	case http.MethodGet:
		s.retrievePerformedStep(w, r, uid)
	default:
		w.Header().Set("Allow", s.allowOf(r.URL.Path))
		s.fail(w, r, refuse(http.StatusMethodNotAllowed, "%s is not a method of this resource", r.Method))
	}
}

// writePerformedStep is Create (15.4), or Update (15.5) with ?update.
func (s *Server) writePerformedStep(w http.ResponseWriter, r *http.Request, uid string) {
	var update bool
	switch r.URL.RawQuery {
	case "":
	case "update":
		update = true
	default:
		s.fail(w, r, refuse(http.StatusBadRequest, "the query is ?update, for an Update, or none, for a Create (PS3.18 15.4.1.2, 15.5.1.2)"))
		return
	}
	ds, refused := readDataSetBody(r, DefaultMaxWorkitemBytes, false)
	if refused != nil {
		s.fail(w, r, refused)
		return
	}
	if given := uidText(ds, tagSOPInstanceUID); given != "" && given != uid {
		s.fail(w, r, refuse(http.StatusBadRequest, "the path names step %s and the payload %s", uid, given))
		return
	}
	ds.Remove(tagSOPInstanceUID)

	var out service.MPPSOutcome
	var err error
	if update {
		out, err = s.mpps.Set(r.Context(), service.ModalityPerformedProcedureStepUID, uid, ds)
	} else {
		out, err = s.mpps.Create(r.Context(), service.ModalityPerformedProcedureStepUID, uid, ds)
	}
	status := out.Status
	code, message := mppsOutcome(update, status, err)
	if code >= 300 {
		if message == "" {
			message = "the step was refused with DICOM status " + statusHex(status)
		}
		s.fail(w, r, refuse(code, "%s", message))
		return
	}
	if service.IsWarning(status) {
		addWarning(w, r, "The step was accepted with DICOM status "+statusHex(status)+".")
	}
	// A success has no payload (15.4.3.3, 15.5.3.3).
	w.WriteHeader(code)
}

// statusHex writes a DIMSE status as four hexadecimal digits.
func statusHex(status uint16) string {
	const digits = "0123456789ABCDEF"
	return string([]byte{digits[status>>12], digits[status>>8&0xF], digits[status>>4&0xF], digits[status&0xF]})
}

// retrievePerformedStep is Retrieve (15.6): the step, or the attributes
// includefield names of it (15.6.1.2).
func (s *Server) retrievePerformedStep(w http.ResponseWriter, r *http.Request, uid string) {
	media, refused := metadataMedia(r, "performed procedure steps")
	if refused != nil {
		s.fail(w, r, refused)
		return
	}
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		s.fail(w, r, refuse(http.StatusBadRequest, "the query string is not well formed"))
		return
	}
	var include []tag.Tag
	all := false
	for name, value := range values {
		switch name {
		case parameterIncludeField:
			for _, fields := range value {
				for _, field := range strings.Split(fields, ",") {
					field = strings.TrimSpace(field)
					if strings.EqualFold(field, "all") {
						all = true
						continue
					}
					path, refused := attributePath(field)
					if refused != nil {
						s.fail(w, r, refused)
						return
					}
					// A field inside a sequence returns the sequence.
					include = append(include, path[0])
				}
			}
		case parameterAccept, parameterCharset:
		default:
			s.fail(w, r, refuse(http.StatusBadRequest, "%q is not a parameter of a Retrieve (PS3.18 15.6.1.2)", name))
			return
		}
	}
	if all && len(include) > 0 {
		s.fail(w, r, refuse(http.StatusBadRequest, `includefield=all may not be given with other fields (PS3.18 15.6.1.2)`))
		return
	}

	step, found, err := s.mpps.Find(r.Context(), uid)
	if err != nil {
		s.fail(w, r, refuse(http.StatusServiceUnavailable, "the step could not be read"))
		return
	}
	if !found {
		s.fail(w, r, refuse(http.StatusNotFound, "no performed procedure step %s is known", uid))
		return
	}
	answer := dataset.NewDataset()
	if step.Attributes != nil {
		answer = step.Attributes.Clone()
	}
	if len(include) > 0 {
		kept := dataset.NewDataset()
		for _, t := range include {
			if elem, ok := answer.Get(t); ok {
				_ = kept.Add(elem)
			}
		}
		answer = kept
	}
	s.writeDataSets(w, r, media, 1, func(int) (*dataset.Dataset, error) { return answer, nil })
}
