package dicomweb

import (
	"net/http"

	"github.com/amrshadid/go-dicom/service"
)

// The answer of each Worklist Service transaction (PS3.18 11) to each status
// the UPS service gives it (PS3.4 CC.2), in one table: the HTTP status, and
// the Warning text the transaction's Response Header Fields fix for it.
//
// PS3.18 maps no DIMSE status to an HTTP one itself; each transaction's
// Status Code table (Tables 11.4.3-1 to 11.12.3-1) gives the meaning of each
// HTTP status, and the row below names the meaning it answers. Where a
// transaction's table lists both 400 ("invalid given the current state") and
// 409 ("inconsistent with the current state", Table 11.7.3-1), a status that
// the request alone decides, whatever the state (a missing or wrong
// Transaction UID, a state no request may ask for), is 400, and one that a
// different state of the Workitem would have allowed is 409. A finished
// Workitem is 400 for Update, as 11.6.2 says in so many words ("If the
// Workitem is in the COMPLETED or CANCELED state, the response shall be a 400
// (Bad Request)"), and for Change State likewise.

// workitemTransaction names a transaction of PS3.18 11.
type workitemTransaction int

const (
	transactionCreate workitemTransaction = iota
	transactionRetrieve
	transactionUpdate
	transactionChangeState
	transactionCancel
	transactionSubscribe
	transactionUnsubscribe
	transactionSuspend
)

// workitemAnswer is the HTTP answer to one status.
type workitemAnswer struct {
	status int
	// warning is the text of the Warning header the transaction fixes for
	// this outcome (sent as 299, RFC 9111 5.5), or empty.
	warning string
}

// The fixed Warning texts of PS3.18 11.
const (
	warnCreatedModified    = "The Workitem was created with modifications."                                  // 11.4.3.2
	warnUpdatedModified    = "The Workitem was updated with modifications."                                  // 11.6.3.2
	warnOptionalRejected   = "Requested optional Attributes are not supported."                              // 11.6.3.2
	warnNotClaimed         = "The Target URI did not reference a claimed Workitem."                          // 11.6.3.2
	warnUpdateInconsistent = "The submitted request is inconsistent with the current state of the Workitem." // 11.6.3.2
	warnAlreadyCanceled    = "The UPS is already in the requested state of CANCELED."                        // 11.7.3.2, 11.8.3.2
	warnAlreadyCompleted   = "The UPS is already in the requested state of COMPLETED."                       // 11.7.3.2
	warnTUIDMissing        = "The Transaction UID is missing."                                               // 11.7.3.2
	warnTUIDIncorrect      = "The Transaction UID is incorrect."                                             // 11.7.3.2
	warnStateInconsistent  = "The submitted request is inconsistent with the state of the UPS Instance."     // 11.7.3.2
	warnCancelCompleted    = "The UPS is already COMPLETED."                                                 // 11.8.3.2
	warnNotCanceling       = "Performer chooses not to cancel."                                              // 11.8.3.2
	warnNoPerformer        = "The performer cannot be contacted."                                            // 11.8.3.2
	warnLockNotGranted     = "Deletion Lock not granted."                                                    // 11.10.3.2
	warnNoFiltered         = "Filtered Worklist Subscriptions are not supported."                            // 11.10.3.2
)

// workitemAnswers is the table, by transaction and then by status.
var workitemAnswers = map[workitemTransaction]map[uint16]workitemAnswer{
	// Create (11.4.3.1, Table 11.4.3-1), from the statuses of Table CC.2.5-4.
	transactionCreate: {
		service.StatusSuccess:                     {http.StatusCreated, ""},                  // 201: added to the Worklist
		service.StatusUPSCreatedWithModifications: {http.StatusCreated, warnCreatedModified}, // B300: 201 and 11.4.3.2's Warning
		service.StatusUPSStateWasNotScheduled:     {http.StatusBadRequest, ""},               // C309: the payload fails N-CREATE's requirements
		service.StatusDuplicateSOPInstance:        {http.StatusConflict, ""},                 // 0111: "The Target Workitem already exists."
		service.StatusMissingAttribute:            {http.StatusBadRequest, ""},               // 0120: N-CREATE requirements not met
		service.StatusInvalidAttributeValue:       {http.StatusBadRequest, ""},               // 0106: likewise
	},
	// Retrieve (11.5.3.1, Table 11.5.3-1), from Table CC.2.7-1.
	transactionRetrieve: {
		service.StatusSuccess:                {http.StatusOK, ""},       // 200
		service.StatusUPSNoSuchProcedureStep: {http.StatusNotFound, ""}, // C307: "no knowledge of the Target Workitem"
	},
	// Update (11.6.3.1, Table 11.6.3-1), from Table CC.2.6-1.
	transactionUpdate: {
		service.StatusSuccess:                       {http.StatusOK, ""},                             // 200: updated
		service.StatusUPSCoercedInvalidValues:       {http.StatusOK, warnUpdatedModified},            // B305: updated with modifications
		service.StatusWarning:                       {http.StatusOK, warnOptionalRejected},           // 0001: optional attributes not supported
		service.StatusUPSNotUpdatable:               {http.StatusBadRequest, warnUpdateInconsistent}, // C300: COMPLETED or CANCELED, 11.6.2
		service.StatusUPSTransactionUIDMissing:      {http.StatusBadRequest, warnNotClaimed},         // C301: TUID missing or incorrect
		service.StatusUPSNotInProgress:              {http.StatusConflict, warnUpdateInconsistent},   // C310: inconsistent with the state
		service.StatusUPSMayOnlyBeScheduledByCreate: {http.StatusBadRequest, warnUpdateInconsistent}, // C303: the Data Set asks for a state
		service.StatusUPSNoSuchProcedureStep:        {http.StatusNotFound, ""},                       // C307
		service.StatusMissingAttribute:              {http.StatusBadRequest, ""},                     // 0120: the Data Set does not conform
		service.StatusInvalidAttributeValue:         {http.StatusBadRequest, ""},                     // 0106: likewise
	},
	// Change State (11.7.3.1, Table 11.7.3-1), from Table CC.2.1-2. Success is
	// 200 with no payload (11.7.3.3).
	transactionChangeState: {
		service.StatusSuccess:                         {http.StatusOK, ""},                            // 200
		service.StatusUPSAlreadyCanceled:              {http.StatusOK, warnAlreadyCanceled},           // B304
		service.StatusUPSAlreadyInStateCompleted:      {http.StatusOK, warnAlreadyCompleted},          // B306
		service.StatusUPSNotUpdatable:                 {http.StatusBadRequest, warnStateInconsistent}, // C300: already finished
		service.StatusUPSTransactionUIDMissing:        {http.StatusBadRequest, warnTUIDIncorrect},     // C301: missing is told apart from the request
		service.StatusUPSAlreadyInProgress:            {http.StatusConflict, warnStateInconsistent},   // C302: claimed already
		service.StatusUPSMayOnlyBeScheduledByCreate:   {http.StatusBadRequest, warnStateInconsistent}, // C303: no request may ask for SCHEDULED
		service.StatusUPSFinalStateRequirementsNotMet: {http.StatusConflict, warnStateInconsistent},   // C304: the Workitem lacks what its end needs
		service.StatusUPSNoSuchProcedureStep:          {http.StatusNotFound, ""},                      // C307
		service.StatusUPSNotInProgress:                {http.StatusConflict, warnStateInconsistent},   // C310: not claimed yet
		service.StatusMissingAttribute:                {http.StatusBadRequest, ""},                    // 0120: no Data Set
	},
	// Request Cancellation (11.8.3.1, Table 11.8.3-1), from Table CC.2.2-2.
	transactionCancel: {
		service.StatusSuccess:                        {http.StatusAccepted, ""},                  // 202: acknowledged
		service.StatusUPSAlreadyCanceled:             {http.StatusAccepted, warnAlreadyCanceled}, // B304: 202 with 11.8.3.2's Warning
		service.StatusUPSAlreadyCompleted:            {http.StatusConflict, warnCancelCompleted}, // C311
		service.StatusUPSPerformerChoosesNotToCancel: {http.StatusConflict, warnNotCanceling},    // C313
		service.StatusUPSPerformerCannotBeContacted:  {http.StatusConflict, warnNoPerformer},     // C312
		service.StatusUPSNoSuchProcedureStep:         {http.StatusNotFound, ""},                  // C307
	},
	// Subscribe (11.10.3.1, Table 11.10.3-1), from Table CC.2.3-3.
	transactionSubscribe: {
		service.StatusSuccess:                     {http.StatusCreated, ""},                 // 201
		service.StatusUPSDeletionLockNotGranted:   {http.StatusCreated, warnLockNotGranted}, // B301
		service.StatusUPSNoSuchProcedureStep:      {http.StatusNotFound, ""},                // C307: the Target Resource was not found
		service.StatusUPSUnknownReceivingAE:       {http.StatusForbidden, ""},               // C308: refused for this subscriber
		service.StatusUPSActionNotAppropriate:     {http.StatusBadRequest, ""},              // C314
		service.StatusUPSEventReportsNotSupported: {http.StatusForbidden, ""},               // C315: refusing to perform it
		service.StatusResourceLimitation:          {http.StatusForbidden, ""},               // 0213: this subscriber holds the most allowed
	},
	// Unsubscribe (11.11.3.1, Table 11.11.3-1).
	transactionUnsubscribe: {
		service.StatusSuccess:                     {http.StatusOK, ""},
		service.StatusUPSEventReportsNotSupported: {http.StatusNotFound, ""}, // no subscription can exist
	},
	// Suspend Global Subscription (11.12.3.1, Table 11.12.3-1).
	transactionSuspend: {
		service.StatusSuccess:                     {http.StatusOK, ""},
		service.StatusUPSEventReportsNotSupported: {http.StatusNotFound, ""},
	},
}

// workitemAnswerOf is the answer of transaction to status. A status the
// table does not hold is a warning answered as the transaction's success,
// or a failure answered 500, which is how PS3.18 8.6.3 answers what the
// origin server could not process: the request was not refused for
// anything it can change.
func workitemAnswerOf(transaction workitemTransaction, status uint16) workitemAnswer {
	if answer, ok := workitemAnswers[transaction][status]; ok {
		return answer
	}
	if service.IsWarning(status) {
		return workitemAnswers[transaction][service.StatusSuccess]
	}
	return workitemAnswer{status: http.StatusInternalServerError}
}
