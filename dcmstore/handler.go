package dcmstore

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/matching"
	"github.com/amrshadid/go-dicom/multiframe"
	"github.com/amrshadid/go-dicom/network"
)

// QueryNegotiation returns what a Store's matching does of the C-FIND behaviors
// SOP Class Extended Negotiation names (PS3.4 C.5.1.1.1), for an SCP to agree
// to with network.AnswerQueryRetrieveNegotiation: relational queries,
// combined datetime matching, fuzzy semantic matching of person names,
// timezone query adjustment, Enhanced Multi-Frame Image Conversion (the
// Query/Retrieve View, C.4.1.2.2.2), empty value matching and multiple value
// matching. The Handler applies what was agreed on each association to its
// queries (Store.QueryWith).
func QueryNegotiation() network.QueryExtendedNegotiation {
	return network.QueryExtendedNegotiation{RelationalQueries: true, CombinedDateTime: true, FuzzyNames: true,
		TimezoneAdjustment: true, EnhancedConversion: true, EmptyValueMatching: true, MultipleValueMatching: true}
}

// RetrieveNegotiation returns what a Store does of the C-MOVE and C-GET
// behaviors SOP Class Extended Negotiation names (PS3.4 C.5.3.1), for an SCP
// to agree to with network.AnswerQueryRetrieveNegotiation: relational
// retrieval, a retrieval by the unique key of its level alone, such as SOP
// Instance UID at IMAGE level with no study or series (C.4.2.2.2.1,
// C.4.3.2.2.1), which a Store does whether or not it was agreed; and
// Enhanced Multi-Frame Image Conversion, a retrieval in the Query/Retrieve
// View its identifier names (C.4.2.2.2.2, C.4.3.2.2.2).
func RetrieveNegotiation() network.RetrieveExtendedNegotiation {
	return network.RetrieveExtendedNegotiation{RelationalRetrieval: true, EnhancedConversion: true}
}

// Handler serves Verification, Storage and Query/Retrieve over a Store.
//
// It is the reference implementation of QueryRetrieveHandler's callbacks:
// receiving an instance, matching a query against what has been received, and
// resolving a retrieval to the instances to transfer. Wiring one up is the whole
// of a small archive:
//
//	store, err := dcmstore.Open("./archive")
//	if err != nil {
//		log.Fatal(err)
//	}
//	defer store.Close()
//
//	scp := network.NewSCP(network.SCPConfig{AETitle: "ARCHIVE", Port: 11112})
//	scp.SetHandler(dcmstore.NewHandler(store))
//	log.Fatal(scp.ListenAndServe(ctx))
//
// The streaming interfaces are implemented as well as the slice-returning ones,
// so a C-FIND, C-GET or C-MOVE against this store stops when the requestor sends
// C-CANCEL instead of running to completion with its results discarded. A
// C-STORE is taken as the bytes sent (HandleCStoreStream), and a C-GET or
// C-MOVE sends the bytes stored (PlanCGet, SendCGet, PlanCMove, SendCMove),
// which the SCP prefers to the decoding paths; HandleCStore, HandleCGet,
// HandleCMove, StreamCGet and StreamCMove remain for a caller that uses them
// directly.
type Handler struct {
	network.BaseHandler

	store *Store

	// OnStored, when set, is called after each instance is written. Use it to
	// forward, index elsewhere, or log; returning an error does not fail the
	// C-STORE, since the instance is already stored.
	OnStored func(ctx context.Context, inst *Instance) error

	// SendAsStored keeps a C-GET or C-MOVE to the bytes stored: an instance
	// goes in the transfer syntax its file holds, or fails, counted, when
	// the peer accepts no context of that syntax. By default such an
	// instance is re-encoded in a syntax the peer accepted, as the decoding
	// retrieval always did (network.RetrievePlan.Transcode); one in a syntax
	// this library cannot decode fails either way.
	SendAsStored bool
}

// NewHandler returns a Handler serving store.
func NewHandler(store *Store) *Handler {
	return &Handler{store: store}
}

// Store returns the store behind the handler.
func (h *Handler) Store() *Store { return h.store }

// HandleCEcho answers a verification request.
func (h *Handler) HandleCEcho(_ context.Context, req *network.CEchoRequest) (*network.CEchoResponse, error) {
	return &network.CEchoResponse{
		MessageIDRespondedTo: req.MessageID,
		AffectedSOPClass:     req.AffectedSOPClass,
		Status:               network.StatusSuccess,
	}, nil
}

// HandleCStore writes the instance to the store.
func (h *Handler) HandleCStore(ctx context.Context, req *network.CStoreRequest) (*network.CStoreResponse, error) {
	response := &network.CStoreResponse{
		MessageIDRespondedTo: req.MessageID,
		AffectedSOPClass:     req.AffectedSOPClass,
		AffectedSOPInstance:  req.AffectedSOPInstance,
		Status:               network.StatusSuccess,
	}

	if req.DataSet == nil {
		logf(ctx, slog.LevelWarn, "dcmstore: a C-STORE for %s carried no data set", req.AffectedSOPInstance)
		response.Status = network.StatusUnableToProcess
		return response, nil
	}

	inst, err := h.store.Store(ctx, req.DataSet)
	if err != nil {
		// Refusing with a status rather than returning an error: an error aborts
		// the association, and one instance this store will not take is not a
		// reason to discard the rest of what the peer is sending.
		logf(ctx, slog.LevelError, "dcmstore: refused %s: %v", req.AffectedSOPInstance, err)
		response.Status = network.StatusUnableToProcess
		return response, nil
	}

	if h.OnStored != nil {
		if err := h.OnStored(ctx, inst); err != nil {
			logf(ctx, slog.LevelWarn, "dcmstore: the OnStored callback for %s failed: %v",
				inst.SOPInstanceUID, err)
		}
	}

	return response, nil
}

// HandleStorageCommitment answers a Storage Commitment Push Model request
// (PS3.4 Annex J) from what the store holds.
//
// Successful is a promise that the instance is stored durably and can be
// retrieved, so it is made only for an instance the store holds under the SOP
// Class the requestor named, with its file on disk. The file is checked and not
// only the index: the index is a cache of the files, and committing on it
// alone would promise an instance whose file has gone. Everything else fails
// with the Failure Reason that says why (PS3.3 C.14.1.1):
//
//   - not in the store: 0112H, no such object instance;
//   - held under a different class: 0119H, class/instance conflict;
//   - in the index but its file is missing or unreadable: 0110H, processing
//     failure.
//
// The answer is given at once. A C-STORE here is complete when it is
// acknowledged, so there is nothing to wait for, and the SCP sends the result
// on the same association.
func (h *Handler) HandleStorageCommitment(ctx context.Context,
	req *network.StorageCommitmentRequest) (*network.StorageCommitmentResult, error) {

	result := &network.StorageCommitmentResult{TransactionUID: req.TransactionUID}
	for _, ref := range req.Instances {
		if err := ctx.Err(); err != nil {
			// Neither list may claim an instance that was not checked.
			return nil, err
		}
		reason, ok := h.commitment(ref)
		if ok {
			result.Successful = append(result.Successful, ref)
			continue
		}
		result.Failed = append(result.Failed, network.StorageCommitmentFailure{
			SOPInstanceReference: ref,
			Reason:               reason,
		})
	}
	return result, nil
}

// commitment decides one instance: whether it can be committed, and if not,
// the Failure Reason.
func (h *Handler) commitment(ref network.SOPInstanceReference) (uint16, bool) {
	inst, ok := h.store.Instance(ref.SOPInstanceUID)
	if !ok {
		return network.StorageCommitmentFailureNoSuchObject, false
	}
	if inst.SOPClassUID != ref.SOPClassUID {
		return network.StorageCommitmentFailureClassInstanceConflict, false
	}
	info, err := os.Stat(filepath.Join(h.store.Root(), filepath.FromSlash(inst.Path)))
	if err != nil || !info.Mode().IsRegular() {
		return network.StorageCommitmentFailureProcessingFailure, false
	}
	return 0, true
}

// HandleCFind matches a query against the store.
//
// The matching the association agreed by Extended Negotiation, which arrives
// in req.ExtendedNegotiation, is applied: see QueryNegotiation. A query on a
// non-patient model (network.NonPatientStorageSOPClasses) matches the
// stored instances of the model's storage classes.
func (h *Handler) HandleCFind(ctx context.Context, req *network.CFindRequest) ([]*network.CFindResponse, error) {
	if storage, ok := network.NonPatientStorageSOPClasses(req.AffectedSOPClass); ok {
		var responses []*network.CFindResponse
		err := h.findNonPatient(ctx, req.DataSet, storage, func(match *dataset.Dataset) error {
			responses = append(responses, pending(req, match))
			return nil
		})
		if err != nil {
			return nil, err
		}
		return responses, nil
	}
	opts, err := findOptions(ctx, req)
	var matches []*dataset.Dataset
	if err == nil {
		matches, err = h.store.QueryWith(ctx, req.DataSet, opts)
	}
	if err != nil {
		logf(ctx, slog.LevelWarn, "dcmstore: a C-FIND could not be answered: %v", err)
		if outOfResources(err) {
			return nil, err
		}
		return []*network.CFindResponse{{
			MessageIDRespondedTo: req.MessageID,
			AffectedSOPClass:     req.AffectedSOPClass,
			Status:               network.StatusQRIdentifierNotMatch,
		}}, nil
	}

	responses := make([]*network.CFindResponse, 0, len(matches))
	for _, match := range matches {
		responses = append(responses, pending(req, match))
	}
	return responses, nil
}

// outOfResources reports whether err refuses a request as out of resources
// (A700, A701), which the service answers with that status and the error's
// comment, rather than as an identifier that does not match.
func outOfResources(err error) bool {
	var refused *network.StatusError
	return errors.As(err, &refused) && (refused.Status == network.StatusQRRefusedOutOfResourcesFind ||
		refused.Status == network.StatusQRRefusedOutOfResourcesMove)
}

// pending is the pending response of a C-FIND that carries one match.
func pending(req *network.CFindRequest, match *dataset.Dataset) *network.CFindResponse {
	return &network.CFindResponse{
		MessageIDRespondedTo: req.MessageID,
		AffectedSOPClass:     req.AffectedSOPClass,
		Status:               network.StatusPending,
		DataSet:              match,
	}
}

// StreamCFind sends matches as they are found, stopping when ctx is canceled.
//
// The requestor sending C-CANCEL cancels ctx, so a query over a large archive
// stops rather than finishing and discarding what it produced.
func (h *Handler) StreamCFind(ctx context.Context, req *network.CFindRequest,
	out chan<- *network.CFindResponse) error {

	send := func(match *dataset.Dataset) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case out <- pending(req, match):
			return nil
		}
	}
	if storage, ok := network.NonPatientStorageSOPClasses(req.AffectedSOPClass); ok {
		return h.findNonPatient(ctx, req.DataSet, storage, send)
	}
	opts, err := findOptions(ctx, req)
	if err != nil {
		return err
	}
	matches, err := h.store.QueryWith(ctx, req.DataSet, opts)
	if err != nil {
		return err
	}
	for _, match := range matches {
		if err := send(match); err != nil {
			return err
		}
	}
	return nil
}

// findOptions are the options of a C-FIND: the model of its SOP class, what
// its association agreed, and the view its identifier names.
func findOptions(ctx context.Context, req *network.CFindRequest) (QueryOptions, error) {
	model, _ := matching.ModelOf(req.AffectedSOPClass)
	negotiated := network.DecodeQueryExtendedNegotiation(req.ExtendedNegotiation)
	view, err := requestView(ctx, negotiated.EnhancedConversion, req.DataSet)
	return QueryOptions{Model: model, Negotiated: negotiated, View: view}, err
}

// retrieveView is the view a C-MOVE or C-GET names.
func retrieveView(ctx context.Context, extended []byte, identifier *dataset.Dataset) (multiframe.View, error) {
	return requestView(ctx, network.DecodeRetrieveExtendedNegotiation(extended).EnhancedConversion, identifier)
}

// HandleCGet resolves a retrieval to the instances to send back.
func (h *Handler) HandleCGet(ctx context.Context, req *network.CGetRequest) (*network.CGetResponse, error) {
	instances, err := h.loadMatching(ctx, req.AffectedSOPClass, req.DataSet, req.ExtendedNegotiation)
	if err != nil {
		logf(ctx, slog.LevelWarn, "dcmstore: a C-GET could not be answered: %v", err)
		if outOfResources(err) {
			return nil, err
		}
		return &network.CGetResponse{
			MessageIDRespondedTo: req.MessageID,
			AffectedSOPClass:     req.AffectedSOPClass,
			Status:               network.StatusQRIdentifierNotMatch,
		}, nil
	}

	return &network.CGetResponse{
		MessageIDRespondedTo: req.MessageID,
		AffectedSOPClass:     req.AffectedSOPClass,
		Status:               network.StatusSuccess,
		Instances:            instances,
	}, nil
}

// CountCGetMatches reports how many instances a C-GET will transfer.
func (h *Handler) CountCGetMatches(ctx context.Context, req *network.CGetRequest) (int, error) {
	set, err := h.retrieveIn(ctx, req.AffectedSOPClass, req.DataSet, req.ExtendedNegotiation)
	if err != nil {
		return 0, err
	}
	return len(set.instances), nil
}

// StreamCGet sends each matching instance as it is read off disk.
//
// Reading one at a time is the point: a study of a thousand instances would
// otherwise be held in memory in full before the first was sent.
func (h *Handler) StreamCGet(ctx context.Context, req *network.CGetRequest,
	out chan<- *dataset.Dataset) error {
	return h.streamInstances(ctx, req.AffectedSOPClass, req.DataSet, req.ExtendedNegotiation, out)
}

// HandleCMove resolves a move to the instances to send to the destination.
func (h *Handler) HandleCMove(ctx context.Context, req *network.CMoveRequest) (*network.CMoveResponse, error) {
	instances, err := h.loadMatching(ctx, req.AffectedSOPClass, req.DataSet, req.ExtendedNegotiation)
	if err != nil {
		logf(ctx, slog.LevelWarn, "dcmstore: a C-MOVE could not be answered: %v", err)
		if outOfResources(err) {
			return nil, err
		}
		return &network.CMoveResponse{
			MessageIDRespondedTo: req.MessageID,
			AffectedSOPClass:     req.AffectedSOPClass,
			Status:               network.StatusQRIdentifierNotMatch,
		}, nil
	}

	return &network.CMoveResponse{
		MessageIDRespondedTo: req.MessageID,
		AffectedSOPClass:     req.AffectedSOPClass,
		Status:               network.StatusSuccess,
		Instances:            instances,
	}, nil
}

// CountCMoveMatches reports how many instances a C-MOVE will transfer.
func (h *Handler) CountCMoveMatches(ctx context.Context, req *network.CMoveRequest) (int, error) {
	set, err := h.retrieveIn(ctx, req.AffectedSOPClass, req.DataSet, req.ExtendedNegotiation)
	if err != nil {
		return 0, err
	}
	return len(set.instances), nil
}

// StreamCMove sends each matching instance as it is read off disk.
func (h *Handler) StreamCMove(ctx context.Context, req *network.CMoveRequest,
	out chan<- *dataset.Dataset) error {
	return h.streamInstances(ctx, req.AffectedSOPClass, req.DataSet, req.ExtendedNegotiation, out)
}

// retrieval returns the instances a C-MOVE or C-GET of a SOP class names.
//
// A level the model of the class does not have, such as PATIENT in Study
// Root, is refused with a *matching.HierarchyError, which is A900, as a
// C-FIND is, and so is an identifier that gives no value for the unique key
// of its level (PS3.4 C.4.2.2.1, C.4.3.2.1): it named nothing, and was
// taken as every instance the archive holds, which one request could then
// move anywhere the caller may send. Nothing else of the hierarchy is
// enforced: a retrieval by the unique key of its level alone is relational
// retrieval (RetrieveNegotiation), and one with other keys besides is
// matched as it always was. A class whose model ModelOf does not know is
// not checked.
//
// In a view, what is matched is the view's instances.
func (h *Handler) retrieval(ctx context.Context, sopClass string, query *dataset.Dataset,
	view *storeView) ([]*Instance, error) {
	if model, ok := matching.ModelOf(sopClass); ok {
		if query == nil {
			return nil, &matching.HierarchyError{Message: "a retrieval has an identifier (PS3.4 C.4.2.2.1)"}
		}
		// Read as a relational query: that checks the level and nothing else.
		if _, err := matching.Plan(query, matching.QueryModel{Model: model, Relational: true},
			matching.OperationFind); err != nil {
			return nil, err
		}
		if err := namesItsLevel(query); err != nil {
			return nil, err
		}
	}
	if view == nil {
		return h.store.MatchingInstances(ctx, query)
	}
	if _, err := QueryLevel(query); err != nil {
		return nil, err
	}
	matched, _, err := h.store.match(ctx, query, matching.Options{}, view.instances)
	return matched, err
}

// namesItsLevel checks that a retrieval's identifier gives the unique key
// of its level a value: one or more UIDs (a Patient ID), with no wildcard,
// which a unique key of a retrieval does not take (PS3.4 C.2.2.1.1).
func namesItsLevel(query *dataset.Dataset) error {
	level, err := matching.QueryLevel(query)
	if err != nil {
		return err
	}
	key := matching.UniqueKey(level)
	value := ""
	if elem, ok := query.Get(key); ok {
		value, _ = elem.Text()
	}
	if value = strings.Trim(value, " \x00\\"); value == "" || strings.ContainsAny(value, "*?") {
		return &matching.HierarchyError{Tag: key, Message: fmt.Sprintf(
			"a retrieval at the %s level names no %s, the unique key of its level, and would retrieve every instance (PS3.4 C.4.2.2.1)",
			level, key)}
	}
	return nil
}

// loadMatching reads every instance a retrieval names.
func (h *Handler) loadMatching(ctx context.Context, sopClass string, query *dataset.Dataset,
	extended []byte) ([]*dataset.Dataset, error) {
	set, err := h.retrieveIn(ctx, sopClass, query, extended)
	if err != nil {
		return nil, err
	}

	instances := make([]*dataset.Dataset, 0, len(set.instances))
	for _, inst := range set.instances {
		ds, err := h.load(ctx, set, inst)
		if err != nil {
			// One unreadable instance does not fail the retrieval. The sub-operation
			// counts report it as a failure, which is what the requestor needs to
			// know; refusing the whole retrieval would withhold the rest.
			logf(ctx, slog.LevelWarn, "dcmstore: skipping %s in a retrieval: %v", inst.SOPInstanceUID, err)
			continue
		}
		instances = append(instances, ds)
	}
	return instances, nil
}

// streamInstances reads and sends matching instances one at a time.
func (h *Handler) streamInstances(ctx context.Context, sopClass string, query *dataset.Dataset,
	extended []byte, out chan<- *dataset.Dataset) error {

	set, err := h.retrieveIn(ctx, sopClass, query, extended)
	if err != nil {
		return err
	}

	for _, inst := range set.instances {
		if err := ctx.Err(); err != nil {
			return err
		}

		ds, err := h.load(ctx, set, inst)
		if err != nil {
			logf(ctx, slog.LevelWarn, "dcmstore: skipping %s in a retrieval: %v", inst.SOPInstanceUID, err)
			continue
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case out <- ds:
		}
	}
	return nil
}

// SupportedSOPClasses returns the abstract syntaxes a store-backed SCP should
// accept: verification, every storage class (current and retired), the
// query/retrieve models (Patient Root, Study Root, the non-patient models,
// Composite Instance Root and Without Bulk Data), and the Storage Commitment
// Push Model, which Handler answers from the store.
//
// Provided because an archive that accepts a C-STORE for one SOP class and
// refuses another is a configuration mistake more often than a decision, and the
// list is long enough that assembling it by hand invites leaving something out.
func SupportedSOPClasses() []string {
	classes := make([]string, 0, 300)
	classes = append(classes, network.VerificationSOPClassUID)
	classes = append(classes, network.AllStorageSOPClassUIDs()...)
	classes = append(classes, network.RetiredStorageSOPClassUIDs()...)
	classes = append(classes, network.AllQueryRetrieveSOPClassUIDs()...)
	// The non-patient models and the retrievals rooted at the instance,
	// which Handler answers too. The storage classes among the non-patient
	// ones are in the lists above already.
	for _, c := range network.AllNonPatientSOPClassUIDs() {
		if _, ok := network.NonPatientStorageSOPClasses(c); ok {
			classes = append(classes, c)
		}
	}
	classes = append(classes, network.InstanceRetrieveSOPClassUIDs()...)
	// A modality commits what it stored so it can delete its own copy. Without
	// this the context was refused before the handler was reached, and
	// commitscu, which ships in this repository, had no go-dicom peer (#113).
	classes = append(classes, network.StorageCommitmentPushModelUID)
	return classes
}

// SupportedTransferSyntaxes returns every transfer syntax a store-backed SCP
// should accept, compressed ones included.
//
// This store keeps instances as it receives them, and it does not have to decode
// an instance to store it: a compressed instance is written with its encapsulated
// pixel data intact and served back unchanged. Refusing the compressed syntaxes —
// which is what the library proposes by default, matching pynetdicom — would turn
// away a modality that stores JPEG-LS or JPEG 2000 natively, which is most modern
// equipment.
//
// Pair it with SupportedSOPClasses:
//
//	scp.SetSupportedAbstractSyntaxes(dcmstore.SupportedSOPClasses())
//	scp.SetSupportedTransferSyntaxes(dcmstore.SupportedTransferSyntaxes())
func SupportedTransferSyntaxes() []string {
	return network.AllTransferSyntaxes()
}
