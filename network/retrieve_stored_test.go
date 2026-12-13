package network

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/dataset"
)

// Tests of retrieval from stored bytes, of the Move Originator on a streamed
// C-STORE, of the final responses of C-MOVE and C-GET, and of the outbound
// resolver. They use this library's own SCU and SCP.

// storedInstance is an instance a test archive holds: its identity, the
// transfer syntax it is in, and the bytes it sends.
type storedInstance struct {
	class, uid, syntax string
	data               []byte
	// openErr makes opening it fail.
	openErr error
	// maxBytes is its Request.MaxBytes.
	maxBytes int64
}

func (i storedInstance) item(opened, closed *int32, mu *sync.Mutex) RetrieveItem {
	return RetrieveItem{
		Request: StoreStreamRequest{SOPClassUID: i.class, SOPInstanceUID: i.uid, TransferSyntaxUID: i.syntax,
			MaxBytes: i.maxBytes},
		Open: func(context.Context) (io.ReadCloser, error) {
			if i.openErr != nil {
				return nil, i.openErr
			}
			mu.Lock()
			*opened++
			mu.Unlock()
			return &countedCloser{Reader: bytes.NewReader(i.data), closed: closed, mu: mu}, nil
		},
	}
}

type countedCloser struct {
	io.Reader
	closed *int32
	mu     *sync.Mutex
}

func (c *countedCloser) Close() error {
	c.mu.Lock()
	*c.closed++
	c.mu.Unlock()
	return nil
}

// storedArchive answers C-MOVE and C-GET with stored instances.
type storedArchive struct {
	BaseHandler
	instances []storedInstance
	planErr   error

	mu             sync.Mutex
	opened, closed int32
}

func (a *storedArchive) plan() (*RetrievePlan, error) {
	if a.planErr != nil {
		return nil, a.planErr
	}
	plan := &RetrievePlan{Count: len(a.instances)}
	for _, i := range a.instances {
		plan.Contexts = append(plan.Contexts, RetrieveContext{i.class, i.syntax})
	}
	return plan, nil
}

func (a *storedArchive) emit(ctx context.Context, out chan<- RetrieveItem) error {
	for _, i := range a.instances {
		select {
		case out <- i.item(&a.opened, &a.closed, &a.mu):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

func (a *storedArchive) PlanCMove(context.Context, *CMoveRequest) (*RetrievePlan, error) {
	return a.plan()
}
func (a *storedArchive) SendCMove(ctx context.Context, _ *CMoveRequest, out chan<- RetrieveItem) error {
	return a.emit(ctx, out)
}
func (a *storedArchive) PlanCGet(context.Context, *CGetRequest) (*RetrievePlan, error) {
	return a.plan()
}
func (a *storedArchive) SendCGet(ctx context.Context, _ *CGetRequest, out chan<- RetrieveItem) error {
	return a.emit(ctx, out)
}

// received is what a destination's store handler was given.
type received struct {
	class, uid, syntax string
	data               []byte
	originatorAE       string
	originatorID       uint16
}

// destination is a C-STORE SCP that records what it is sent, and answers the
// status given for an instance (success for any not named).
type destination struct {
	BaseHandler
	mu     sync.Mutex
	got    []received
	status map[string]uint16
}

func (d *destination) HandleCStoreStream(_ context.Context, req *CStoreRequest, syntax string,
	data io.Reader) (*CStoreResponse, error) {
	all, err := io.ReadAll(data)
	if err != nil {
		return nil, err
	}
	d.mu.Lock()
	d.got = append(d.got, received{req.AffectedSOPClass, req.AffectedSOPInstance, syntax, all,
		req.MoveOriginatorAE, req.MoveOriginatorMsgID})
	status := d.status[req.AffectedSOPInstance]
	d.mu.Unlock()
	return &CStoreResponse{Status: status}, nil
}

func (d *destination) received() []received {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]received(nil), d.got...)
}

// startDestination starts a store SCP that accepts every storage class and
// transfer syntax.
func startDestination(t *testing.T, ctx context.Context, d *destination) *Server {
	t.Helper()
	server, err := StartServer(ctx, SCPConfig{AETitle: "DEST", Port: 0, BindAddress: "127.0.0.1",
		AbstractSyntaxes: StorageAndVerificationSyntaxes()}, d)
	if err != nil {
		t.Fatal(err)
	}
	server.SetSupportedTransferSyntaxes(AllTransferSyntaxes())
	t.Cleanup(server.Stop)
	return server
}

// startArchive starts a query and retrieve SCP over handler, moving to the
// destination at address through its config.
func startArchive(t *testing.T, ctx context.Context, handler Handler, config SCPConfig) (*Server, *SCU) {
	t.Helper()
	config.AETitle, config.Port, config.BindAddress = "ARCHIVE", 0, "127.0.0.1"
	config.AbstractSyntaxes = append(StorageAndVerificationSyntaxes(),
		PatientRootQueryRetrieveMove, PatientRootQueryRetrieveGet, StudyRootQueryRetrieveMove, StudyRootQueryRetrieveGet)
	server, err := StartServer(ctx, config, handler)
	if err != nil {
		t.Fatal(err)
	}
	server.SetSupportedTransferSyntaxes(AllTransferSyntaxes())
	t.Cleanup(server.Stop)
	return server, nil
}

// requestor associates an SCU with the archive, proposing the retrieval
// classes and, for a C-GET, the storage classes in the syntaxes given.
func requestor(t *testing.T, ctx context.Context, address string, contexts []PresentationContextItem,
	onStore func(context.Context, string, string, *dataset.Dataset) uint16) *SCU {
	t.Helper()
	scu := NewSCU(SCUConfig{CallingAE: "REQUESTOR", CalledAE: "ARCHIVE", Address: address, OnCStore: onStore})
	if err := scu.Associate(ctx, contexts); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = scu.Association().transport.Close() })
	return scu
}

// final is the last response of a retrieval, as it came.
type final struct {
	status                     uint16
	hasRemaining               bool
	completed, failed, warning uint16
	hasIdentifier              bool
	failedUIDs                 string
	pendingRemaining           []uint16
	comment                    string
}

// retrieveRaw sends a C-MOVE or C-GET and reads every response, answering the
// C-STORE sub-operations of a C-GET with refuse's status for the instance.
func retrieveRaw(t *testing.T, ctx context.Context, scu *SCU, get bool, destination string,
	refuse func(uid string) uint16) final {
	t.Helper()
	assoc := scu.Association()
	class, build := PatientRootQueryRetrieveMove, func() []byte {
		b, _ := EncodeCommandDataset(BuildCMoveRQ(77, PatientRootQueryRetrieveMove, destination, PriorityMedium))
		return b
	}
	if get {
		class = PatientRootQueryRetrieveGet
		build = func() []byte {
			b, _ := EncodeCommandDataset(BuildCGetRQ(77, PatientRootQueryRetrieveGet, PriorityMedium))
			return b
		}
	}
	pcID, ok := FindPresentationContextID(assoc.AcceptedContexts(), class)
	if !ok {
		t.Fatalf("no context for %s", class)
	}
	query, err := EncodeDataset(dataset.NewDataset(), assoc.TransferSyntaxFor(pcID))
	if err != nil {
		t.Fatal(err)
	}
	if err := assoc.SendPData(ctx, pcID, build(), true); err != nil {
		t.Fatal(err)
	}
	if err := assoc.SendPData(ctx, pcID, query, false); err != nil {
		t.Fatal(err)
	}

	var out final
	for {
		ctxID, cmdData, isCmd, err := assoc.ReceivePData(ctx)
		if err != nil {
			t.Fatalf("reading a response: %v", err)
		}
		if !isCmd {
			continue
		}
		cmd, err := decodeCommandDataset(assoc.logContext(ctx), cmdData)
		if err != nil {
			t.Fatal(err)
		}
		field, id, status, _ := ParseCommandDataset(cmd)
		if field == CommandCStoreRQ {
			if _, _, _, err := assoc.ReceivePData(ctx); err != nil {
				t.Fatal(err)
			}
			sopClass, _ := GetAffectedSOPClassUID(cmd)
			sopInstance, _ := GetAffectedSOPInstanceUID(cmd)
			code := StatusSuccess
			if refuse != nil {
				code = refuse(sopInstance)
			}
			rsp, _ := EncodeCommandDataset(BuildCStoreRSP(id, sopClass, sopInstance, code))
			if err := assoc.SendPData(ctx, ctxID, rsp, true); err != nil {
				t.Fatal(err)
			}
			continue
		}
		remaining, errRemaining := getUSValue(cmd, tagNumberOfRemainingSuboperations)
		if IsPending(status) {
			if errRemaining != nil {
				t.Errorf("a pending response without Number of Remaining Sub-operations")
			}
			out.pendingRemaining = append(out.pendingRemaining, remaining)
			continue
		}
		out.status = status
		if elem, ok := cmd.Get(tagErrorComment); ok {
			out.comment = extractStringValue(elem)
		}
		out.hasRemaining = errRemaining == nil
		out.completed, _ = getUSValue(cmd, tagNumberOfCompletedSuboperations)
		out.failed, _ = getUSValue(cmd, tagNumberOfFailedSuboperations)
		out.warning, _ = getUSValue(cmd, tagNumberOfWarningSuboperations)
		out.hasIdentifier = HasDataSet(cmd)
		if out.hasIdentifier {
			_, data, isCmd, err := assoc.ReceivePData(ctx)
			if err != nil || isCmd {
				t.Fatalf("the identifier of the final response: %v", err)
			}
			ds, err := decodeDataset(assoc.logContext(ctx), data, assoc.TransferSyntaxFor(ctxID))
			if err != nil {
				t.Fatal(err)
			}
			if elem, ok := ds.Get(tagFailedSOPInstanceUIDList); ok {
				out.failedUIDs = extractStringValue(elem)
			}
			if ds.Length() != 1 {
				t.Errorf("the identifier holds %d elements, want the one list", ds.Length())
			}
		}
		return out
	}
}

func timeout(t *testing.T) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 60*time.Second)
}

// twoClassStudy is instances of three (class, syntax) pairs, in the syntaxes
// they were stored in, each with bytes of its own.
func twoClassStudy() []storedInstance {
	return []storedInstance{
		{class: CTImageStorageUID, uid: "1.2.3.1", syntax: ExplicitVRLittleEndianUID, data: bytes.Repeat([]byte{1, 2, 3}, 50_000)},
		{class: MRImageStorageUID, uid: "1.2.3.2", syntax: ImplicitVRLittleEndianUID, data: []byte("mr in implicit")},
		{class: CTImageStorageUID, uid: "1.2.3.3", syntax: RLELosslessUID, data: []byte("ct as stored in rle")},
		{class: MRImageStorageUID, uid: "1.2.3.4", syntax: ImplicitVRLittleEndianUID, data: []byte("another mr")},
	}
}

// TestStoreStreamCarriesTheMoveOriginator: a C-STORE sent with an originator
// carries (0000,1030) and (0000,1031), and the receiver reads them; one sent
// with none carries neither (PS3.7 9.1.1.1, 9.3.1.1).
func TestStoreStreamCarriesTheMoveOriginator(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	d := &destination{}
	server := startDestination(t, ctx, d)
	scu := NewSCU(SCUConfig{CallingAE: "SENDER", CalledAE: "DEST", Address: server.Addr()})
	if err := scu.Associate(ctx, []PresentationContextItem{
		{ID: 1, AbstractSyntax: CTImageStorageUID, TransferSyntaxes: []string{ExplicitVRLittleEndianUID}},
	}); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = scu.Association().transport.Close() }()

	send := func(uid, ae string, id uint16) {
		status, err := scu.StoreStream(ctx, StoreStreamRequest{
			SOPClassUID: CTImageStorageUID, SOPInstanceUID: uid, TransferSyntaxUID: ExplicitVRLittleEndianUID,
			DataSet: strings.NewReader("data"), MoveOriginatorAETitle: ae, MoveOriginatorMessageID: id,
		})
		if err != nil || status != StatusSuccess {
			t.Fatalf("%s: %d, %v", uid, status, err)
		}
	}
	send("1.1", "ORIGINATOR", 42)
	send("1.2", "", 0)
	send("1.3", "ONLYAE", 0)
	send("1.4", "", 9)

	got := d.received()
	want := []struct {
		ae string
		id uint16
	}{{"ORIGINATOR", 42}, {"", 0}, {"ONLYAE", 0}, {"", 9}}
	if len(got) != len(want) {
		t.Fatalf("%d instances arrived", len(got))
	}
	for i, w := range want {
		if got[i].originatorAE != w.ae || got[i].originatorID != w.id {
			t.Errorf("instance %d: originator %q, %d; want %q, %d", i, got[i].originatorAE, got[i].originatorID, w.ae, w.id)
		}
	}
}

// TestStoredMoveSendsTheWholeStudyAsStored: a move of instances of several SOP
// classes in several syntaxes arrives complete, each instance byte for byte on
// the context of exactly its own class and syntax, carrying the move's
// originator; the pending responses count down and the final one says success
// with no Remaining and no Identifier.
func TestStoredMoveSendsTheWholeStudyAsStored(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	d := &destination{}
	dest := startDestination(t, ctx, d)
	archive := &storedArchive{instances: twoClassStudy()}
	server, _ := startArchive(t, ctx, archive, SCPConfig{MoveDestinations: map[string]string{"DEST": dest.Addr()}})
	scu := requestor(t, ctx, server.Addr(), nil, nil)

	result := retrieveRaw(t, ctx, scu, false, "DEST", nil)
	if result.status != StatusSuccess || result.hasRemaining || result.hasIdentifier ||
		result.completed != 4 || result.failed != 0 || result.warning != 0 {
		t.Errorf("final response: %+v", result)
	}
	if want := []uint16{3, 2, 1, 0}; len(result.pendingRemaining) != 4 {
		t.Errorf("pending Remaining %v, want %v", result.pendingRemaining, want)
	} else {
		for i := range want {
			if result.pendingRemaining[i] != want[i] {
				t.Errorf("pending Remaining %v, want %v", result.pendingRemaining, want)
				break
			}
		}
	}

	got := d.received()
	if len(got) != 4 {
		t.Fatalf("%d of 4 instances arrived", len(got))
	}
	byUID := map[string]received{}
	for _, r := range got {
		byUID[r.uid] = r
	}
	for _, want := range archive.instances {
		r, ok := byUID[want.uid]
		if !ok || r.class != want.class || r.syntax != want.syntax || !bytes.Equal(r.data, want.data) {
			t.Errorf("%s: arrived %v as %s %s, %d bytes; want %s %s, %d bytes", want.uid, ok, r.class, r.syntax,
				len(r.data), want.class, want.syntax, len(want.data))
		}
		if r.originatorAE != "REQUESTOR" || r.originatorID != 77 {
			t.Errorf("%s: originator %q, %d; want REQUESTOR, 77", want.uid, r.originatorAE, r.originatorID)
		}
	}
	archive.mu.Lock()
	defer archive.mu.Unlock()
	if archive.opened != 4 || archive.closed != 4 {
		t.Errorf("%d opened and %d closed; want 4 and 4", archive.opened, archive.closed)
	}
}

// TestStoredGetUsesTheRequestorsContexts: a C-GET sends each instance on the
// context the requestor offered for exactly its class and syntax. An instance
// with none fails alone, and the others arrive.
func TestStoredGetUsesTheRequestorsContexts(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	archive := &storedArchive{instances: twoClassStudy()}
	server, _ := startArchive(t, ctx, archive, SCPConfig{})

	var mu sync.Mutex
	arrived := map[string]string{}
	contexts := []PresentationContextItem{
		{ID: 1, AbstractSyntax: PatientRootQueryRetrieveGet, TransferSyntaxes: []string{ExplicitVRLittleEndianUID}},
		{ID: 3, AbstractSyntax: CTImageStorageUID, TransferSyntaxes: []string{ExplicitVRLittleEndianUID}},
		{ID: 5, AbstractSyntax: MRImageStorageUID, TransferSyntaxes: []string{ImplicitVRLittleEndianUID}},
		// CT in RLE is not offered, so 1.2.3.3 has no context to travel on.
	}
	scu := requestor(t, ctx, server.Addr(), contexts, nil)
	result := retrieveRaw(t, ctx, scu, true, "", func(uid string) uint16 {
		mu.Lock()
		arrived[uid] = "stored"
		mu.Unlock()
		return StatusSuccess
	})
	if result.status != StatusGetWarningPartial || result.hasRemaining || result.completed != 3 || result.failed != 1 ||
		!result.hasIdentifier || result.failedUIDs != "1.2.3.3" {
		t.Errorf("final response: %+v", result)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(arrived) != 3 || arrived["1.2.3.3"] != "" {
		t.Errorf("arrived %v, want all but 1.2.3.3", arrived)
	}
}

// TestFinalRetrieveResponses: the last response of C-MOVE and of C-GET, by
// PS3.4 C.4.2.1.4.2 to C.4.2.1.9 and C.4.3.3.1: success has no Remaining and no
// Identifier; a partial failure is B000 with the Failed SOP Instance UID List as
// its Identifier and no Remaining; every sub-operation failing is A702 with the
// list, and no Remaining. The Identifier holds that one attribute, exactly.
func TestFinalRetrieveResponses(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	study := []storedInstance{
		{class: CTImageStorageUID, uid: "1.9.1", syntax: ExplicitVRLittleEndianUID, data: []byte("a")},
		{class: CTImageStorageUID, uid: "1.9.2", syntax: ExplicitVRLittleEndianUID, data: []byte("b")},
		{class: CTImageStorageUID, uid: "1.9.3", syntax: ExplicitVRLittleEndianUID, data: []byte("c")},
	}
	contexts := []PresentationContextItem{
		{ID: 1, AbstractSyntax: PatientRootQueryRetrieveGet, TransferSyntaxes: []string{ExplicitVRLittleEndianUID}},
		{ID: 3, AbstractSyntax: PatientRootQueryRetrieveMove, TransferSyntaxes: []string{ExplicitVRLittleEndianUID}},
		{ID: 5, AbstractSyntax: CTImageStorageUID, TransferSyntaxes: []string{ExplicitVRLittleEndianUID}},
	}
	refuse := func(failing map[string]bool) func(string) uint16 {
		return func(uid string) uint16 {
			if failing[uid] {
				return StatusOutOfResources
			}
			return StatusSuccess
		}
	}
	cases := []struct {
		name    string
		failing map[string]bool
		status  uint16
		done    uint16
		failed  uint16
		list    string
	}{
		{"nothing fails", nil, StatusSuccess, 3, 0, ""},
		{"one fails", map[string]bool{"1.9.2": true}, StatusGetWarningPartial, 2, 1, "1.9.2"},
		{"two fail", map[string]bool{"1.9.1": true, "1.9.3": true}, StatusGetWarningPartial, 1, 2, `1.9.1\1.9.3`},
		{"every one fails", map[string]bool{"1.9.1": true, "1.9.2": true, "1.9.3": true}, StatusOutOfResourcesSubOperations, 0, 3,
			`1.9.1\1.9.2\1.9.3`},
	}
	for _, c := range cases {
		for _, get := range []bool{true, false} {
			name := c.name + " by C-MOVE"
			if get {
				name = c.name + " by C-GET"
			}
			d := &destination{status: map[string]uint16{}}
			for uid := range c.failing {
				d.status[uid] = StatusOutOfResources
			}
			dest := startDestination(t, ctx, d)
			archive := &storedArchive{instances: study}
			server, _ := startArchive(t, ctx, archive, SCPConfig{MoveDestinations: map[string]string{"DEST": dest.Addr()}})
			scu := requestor(t, ctx, server.Addr(), contexts, nil)
			result := retrieveRaw(t, ctx, scu, get, "DEST", refuse(c.failing))
			if result.status != c.status || result.hasRemaining || result.completed != c.done || result.failed != c.failed ||
				result.warning != 0 || result.failedUIDs != c.list || result.hasIdentifier != (c.list != "") {
				t.Errorf("%s: %+v; want status 0x%04X, %d completed, %d failed, list %q", name, result, c.status, c.done, c.failed, c.list)
			}
		}
	}
}

// TestFailedSubOperationsOfHandlersThatReturnDataSets: the handlers that give
// the SCP decoded data sets get the same final responses, so a caller of either
// kind learns which instances failed.
func TestFailedSubOperationsOfHandlersThatReturnDataSets(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	handler := &QueryRetrieveHandler{
		OnGet: func(context.Context, string, *dataset.Dataset) ([]*dataset.Dataset, error) {
			return []*dataset.Dataset{
				makeInstance(CTImageStorageUID, "1.8.1", "A"), makeInstance(CTImageStorageUID, "1.8.2", "B"),
			}, nil
		},
	}
	server, _ := startArchive(t, ctx, handler, SCPConfig{})
	contexts := []PresentationContextItem{
		{ID: 1, AbstractSyntax: PatientRootQueryRetrieveGet, TransferSyntaxes: []string{ExplicitVRLittleEndianUID}},
		{ID: 3, AbstractSyntax: CTImageStorageUID, TransferSyntaxes: []string{ExplicitVRLittleEndianUID}},
	}
	scu := requestor(t, ctx, server.Addr(), contexts, nil)
	result := retrieveRaw(t, ctx, scu, true, "", func(uid string) uint16 {
		if uid == "1.8.2" {
			return StatusOutOfResources
		}
		return StatusSuccess
	})
	if result.status != StatusGetWarningPartial || result.hasRemaining || result.completed != 1 || result.failed != 1 ||
		result.failedUIDs != "1.8.2" {
		t.Errorf("final response: %+v", result)
	}
}

// TestPlanFailureAndEmptyPlan: a handler whose plan fails is answered with
// Unable to process, and a plan of nothing with success, for both.
func TestPlanFailureAndEmptyPlan(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	contexts := []PresentationContextItem{
		{ID: 1, AbstractSyntax: PatientRootQueryRetrieveGet, TransferSyntaxes: []string{ExplicitVRLittleEndianUID}},
		{ID: 3, AbstractSyntax: PatientRootQueryRetrieveMove, TransferSyntaxes: []string{ExplicitVRLittleEndianUID}},
	}
	for _, get := range []bool{true, false} {
		failing := &storedArchive{planErr: errors.New("the archive is down")}
		server, _ := startArchive(t, ctx, failing, SCPConfig{})
		scu := requestor(t, ctx, server.Addr(), contexts, nil)
		if result := retrieveRaw(t, ctx, scu, get, "DEST", nil); result.status != StatusUnableToProcess || result.hasRemaining {
			t.Errorf("get=%v, a plan that fails: %+v", get, result)
		}
		empty := &storedArchive{}
		server, _ = startArchive(t, ctx, empty, SCPConfig{})
		scu = requestor(t, ctx, server.Addr(), contexts, nil)
		if result := retrieveRaw(t, ctx, scu, get, "DEST", nil); result.status != StatusSuccess || result.hasRemaining || result.hasIdentifier {
			t.Errorf("get=%v, a plan of nothing: %+v", get, result)
		}
	}
}

// TestMoveToAnUnreachableDestinationFailsEveryInstance: the destination cannot
// be reached, so no sub-operation can be done: every instance is failed and
// named, with A702.
func TestMoveToAnUnreachableDestinationFailsEveryInstance(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	archive := &storedArchive{instances: twoClassStudy()[:2]}
	server, _ := startArchive(t, ctx, archive, SCPConfig{MoveDestinations: map[string]string{"DEST": "127.0.0.1:1"}})
	scu := requestor(t, ctx, server.Addr(), nil, nil)
	result := retrieveRaw(t, ctx, scu, false, "DEST", nil)
	if result.status != StatusOutOfResourcesSubOperations || result.failed != 2 || result.failedUIDs != `1.2.3.1\1.2.3.2` || result.hasRemaining {
		t.Errorf("final response: %+v", result)
	}
}
