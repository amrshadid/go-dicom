package network

import (
	"context"
	"net"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
)

// serviceCase is one documented permission, a class it grants and a request
// of it.
type serviceCase struct {
	service AccessService
	class   string
	request func(id uint16) *dataset.Dataset
	refused uint16
}

// everyService is every AccessService but AccessAll, each with a request a
// caller granted it may make.
func everyService() []serviceCase {
	return []serviceCase{
		{AccessVerification, VerificationSOPClassUID,
			func(id uint16) *dataset.Dataset { return BuildCEchoRQ(id) }, StatusUnrecognizedOperation},
		{AccessStorage, CTImageStorageUID,
			func(id uint16) *dataset.Dataset { return BuildCStoreRQ(id, CTImageStorageUID, "1.2.3.4", 0) }, StatusRefusedNotAuthorized},
		{AccessFind, StudyRootQueryRetrieveFind,
			func(id uint16) *dataset.Dataset { return BuildCFindRQ(id, StudyRootQueryRetrieveFind, 0) }, StatusRefusedNotAuthorized},
		{AccessMove, StudyRootQueryRetrieveMove,
			func(id uint16) *dataset.Dataset { return BuildCMoveRQ(id, StudyRootQueryRetrieveMove, "DEST", 0) }, StatusRefusedNotAuthorized},
		{AccessGet, StudyRootQueryRetrieveGet,
			func(id uint16) *dataset.Dataset { return BuildCGetRQ(id, StudyRootQueryRetrieveGet, 0) }, StatusRefusedNotAuthorized},
		{AccessWorklist, ModalityWorklistInformationModelFindUID,
			func(id uint16) *dataset.Dataset { return BuildCFindRQ(id, ModalityWorklistInformationModelFindUID, 0) }, StatusRefusedNotAuthorized},
		{AccessCommitment, StorageCommitmentPushModelUID,
			func(id uint16) *dataset.Dataset {
				return BuildNActionRQ(id, StorageCommitmentPushModelUID, StorageCommitmentSOPInstanceUID, StorageCommitmentActionType, true)
			}, StatusRefusedNotAuthorized},
		{AccessMPPS, ModalityPerformedProcedureStepUID,
			func(id uint16) *dataset.Dataset {
				return BuildNCreateRQ(id, ModalityPerformedProcedureStepUID, "1.2.3.5", true)
			}, StatusRefusedNotAuthorized},
		{AccessIAN, InstanceAvailabilityNotificationUID,
			func(id uint16) *dataset.Dataset {
				return BuildNCreateRQ(id, InstanceAvailabilityNotificationUID, "1.2.3.6", true)
			}, StatusRefusedNotAuthorized},
		{AccessUPSPush, UnifiedProcedureStepPushUID,
			func(id uint16) *dataset.Dataset {
				return BuildNCreateRQ(id, UnifiedProcedureStepPushUID, "1.2.3.7", true)
			}, StatusRefusedNotAuthorized},
		{AccessUPSPull, UnifiedProcedureStepPullUID,
			func(id uint16) *dataset.Dataset { return BuildNSetRQ(id, UnifiedProcedureStepPushUID, "1.2.3.7") }, StatusRefusedNotAuthorized},
		{AccessUPSWatch, UnifiedProcedureStepWatchUID,
			func(id uint16) *dataset.Dataset {
				return BuildNActionRQ(id, UnifiedProcedureStepPushUID, UPSGlobalSubscriptionInstanceUID, UPSActionSubscribe, true)
			}, StatusRefusedNotAuthorized},
		{AccessUPSEvent, UnifiedProcedureStepEventUID,
			func(id uint16) *dataset.Dataset {
				return BuildNEventReportRQ(id, UnifiedProcedureStepPushUID, "1.2.3.7", UPSEventStateReport, true)
			}, StatusUnrecognizedOperation},
		{AccessUPSQuery, UnifiedProcedureStepQueryUID,
			func(id uint16) *dataset.Dataset { return BuildCFindRQ(id, UnifiedProcedureStepQueryUID, 0) }, StatusRefusedNotAuthorized},
	}
}

// accessSyntaxes are the classes of every service, which the access servers
// support, so that only the policy decides.
func accessSyntaxes() []string {
	var out []string
	for _, c := range everyService() {
		out = append(out, c.class)
	}
	return out
}

// startAccessServer starts an SCP answering to ARCHIVE and ARCHIVE_QR that
// supports every service's class, under the policy.
func startAccessServer(t *testing.T, policy *AccessPolicy, h Handler) *Server {
	t.Helper()
	server, err := StartServer(context.Background(), SCPConfig{
		AETitle: "ARCHIVE", AETitles: []string{"ARCHIVE_QR"}, Port: 0, BindAddress: "127.0.0.1",
		AbstractSyntaxes: accessSyntaxes(), Access: policy,
	}, h)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Stop)
	return server
}

// request sends a request, with a small data set when its command says one
// follows, and returns the status it is answered with.
func request(ctx context.Context, t *testing.T, scu *SCU, contextID byte, command *dataset.Dataset) uint16 {
	t.Helper()
	assoc := scu.Association()
	cmd, err := EncodeCommandDataset(command)
	if err != nil {
		t.Fatal(err)
	}
	if err := assoc.SendPData(ctx, contextID, cmd, true); err != nil {
		t.Fatal(err)
	}
	if HasDataSet(command) {
		data := []byte{0x08, 0x00, 0x16, 0x00, 'U', 'I', 0x02, 0x00, '1', 0}
		if err := assoc.SendPData(ctx, contextID, data, false); err != nil {
			t.Fatal(err)
		}
	}
	_, rsp, isCmd, err := assoc.ReceivePData(ctx)
	if err != nil || !isCmd {
		t.Fatalf("no response command: %v", err)
	}
	rspDS, err := DecodeCommandDataset(rsp)
	if err != nil {
		t.Fatal(err)
	}
	status, err := getUSValue(rspDS, tagStatus)
	if err != nil {
		t.Fatal(err)
	}
	return status
}

// TestAccessRefusalSaysNoMoreThanTable921: a caller no rule matches is
// refused before anything is negotiated, calling-AE-title-not-recognized
// only when every rule that would take its address names titles and none
// names its own, and no-reason-given otherwise (PS3.8 Table 9-21).
func TestAccessRefusalSaysNoMoreThanTable921(t *testing.T) {
	all := []AccessService{AccessAll}
	r := func(s string) AddressRange {
		a, ok := ParseAddressRange(s)
		if !ok {
			t.Fatalf("%q", s)
		}
		return a
	}
	policy := &AccessPolicy{Rules: []AccessRule{
		{CallingAE: []string{"CT1"}, Address: []AddressRange{r("10.0.0.0/8")}, Services: all},
		{CallingAE: []string{"MR1"}, Address: []AddressRange{r("192.168.1.5")}, Services: all},
		{Address: []AddressRange{r("172.16.0.0/12")}, Services: all},
	}}
	tcp := func(ip string) net.Addr { return &net.TCPAddr{IP: net.ParseIP(ip), Port: 40000} }
	title := RejectCallingAE()
	for _, tc := range []struct {
		calling string
		addr    net.Addr
		want    *AssociationRejection
	}{
		{"CT1", tcp("10.1.2.3"), nil},
		{"ANYONE", tcp("172.16.9.9"), nil},
		{"ANYONE", tcp("::ffff:172.16.9.9"), nil},
		{"NOBODY", tcp("10.1.2.3"), title},
		{"NOBODY", tcp("192.168.1.5"), title},
		{"MR1", tcp("10.1.2.3"), &rejectNoReason},
		{"CT1", tcp("203.0.113.1"), &rejectNoReason},
		{"NOBODY", tcp("203.0.113.1"), &rejectNoReason},
		{"NOBODY", nil, &rejectNoReason},
	} {
		got, why := policy.Refusal(&AssociationRequest{CallingAE: tc.calling, RemoteAddr: tc.addr})
		switch {
		case tc.want == nil && got != nil:
			t.Errorf("%s from %v refused %s (%s), want admitted", tc.calling, tc.addr, got, why)
		case tc.want != nil && (got == nil || *got != *tc.want):
			t.Errorf("%s from %v: %v, want %s", tc.calling, tc.addr, got, tc.want)
		case tc.want != nil && why == "":
			t.Errorf("%s from %v: refused without a reason for the log", tc.calling, tc.addr)
		}
	}
}

// TestAnUnmatchedCallerIsRefusedWhicheverTitleItCalls: on the wire, a caller
// no rule matches is refused before the called title is compared, so a wrong
// title and a right one get the same answer and no title is confirmed; a
// matched caller calling a wrong title is told the title is not recognized.
func TestAnUnmatchedCallerIsRefusedWhicheverTitleItCalls(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	server := startAccessServer(t, &AccessPolicy{Rules: []AccessRule{
		{CallingAE: []string{"CT1"}, Services: []AccessService{AccessVerification}},
	}}, &accessHandler{})
	for _, called := range []string{"ARCHIVE", "NOT_MINE"} {
		_, err := associateWith(ctx, t, server, "STRANGER", called, accessContexts(VerificationSOPClassUID), nil)
		if result, source, reason := rejectionOf(t, err); result != 1 || source != 1 || reason != RJReasonCallingAETitleNotRecognized {
			t.Errorf("a stranger calling %q was refused %d/%d/%d, want 1/1/3", called, result, source, reason)
		}
	}
	_, err := associateWith(ctx, t, server, "CT1", "NOT_MINE", accessContexts(VerificationSOPClassUID), nil)
	if result, source, reason := rejectionOf(t, err); result != 1 || source != 1 || reason != RJReasonCalledAETitleNotRecognized {
		t.Errorf("CT1 calling a title not answered was refused %d/%d/%d, want 1/1/7", result, source, reason)
	}
	if _, err := associateWith(ctx, t, server, "CT1", "ARCHIVE_QR", accessContexts(VerificationSOPClassUID), nil); err != nil {
		t.Errorf("CT1 calling ARCHIVE_QR: %v", err)
	}
}

// TestEachServiceIsRefusedAtNegotiationUnlessGranted: for every documented
// service, a caller granted everything else has the service's context
// rejected, abstract syntax not supported (PS3.8 9.3.3.2, Table 9-18,
// result 3), and a caller granted it alone has it accepted.
func TestEachServiceIsRefusedAtNegotiationUnlessGranted(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	cases := everyService()
	for _, c := range cases {
		var others []AccessService
		for _, o := range cases {
			if o.service != c.service {
				others = append(others, o.service)
			}
		}
		server := startAccessServer(t, &AccessPolicy{Rules: []AccessRule{
			{CallingAE: []string{"WITHOUT"}, Services: others},
			{CallingAE: []string{"WITH"}, Services: []AccessService{c.service}},
		}}, &accessHandler{})

		probe := VerificationSOPClassUID
		if c.service == AccessVerification {
			probe = CTImageStorageUID
		}
		scu, err := associateWith(ctx, t, server, "WITHOUT", "ARCHIVE", accessContexts(c.class, probe), nil)
		if err != nil {
			t.Fatalf("%s: %v", c.service, err)
		}
		if pc := scu.Association().RefusedContexts()[1]; pc == nil || pc.Result != PCResultAbstractSyntaxNotSupported {
			t.Errorf("%s not granted: its context was %+v, want rejected with result 3", c.service, pc)
		}
		if acceptedSyntax(scu, 3) == "" {
			t.Errorf("%s not granted: the granted context was refused too", c.service)
		}
		_ = scu.Release(ctx)

		scu, err = associateWith(ctx, t, server, "WITH", "ARCHIVE", accessContexts(c.class), nil)
		if err != nil {
			t.Fatalf("%s granted: %v", c.service, err)
		}
		if acceptedSyntax(scu, 1) == "" {
			t.Errorf("%s granted: its context was refused", c.service)
		}
		_ = scu.Release(ctx)
		server.Stop()
	}
}

// TestEachServiceIsRefusedInTheHandlerUnlessGranted: the second check. With
// the grant taken away once the context is negotiated, a request of each
// documented service is answered Refused: Not Authorized (0124H, PS3.7
// C.5.25), or Unrecognized Operation (0211H) for C-ECHO and N-EVENT-REPORT
// whose status tables have no 0124H, and its handler is never asked.
func TestEachServiceIsRefusedInTheHandlerUnlessGranted(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	testHookGrant = func(*accessGrant) *accessGrant {
		return &accessGrant{services: map[AccessService]bool{}, classes: map[string]bool{}}
	}
	defer func() { testHookGrant = nil }()

	handler := &accessHandler{}
	server := startAccessServer(t, &AccessPolicy{Rules: []AccessRule{{Services: []AccessService{AccessAll}}}}, handler)
	cases := everyService()
	scu, err := associateWith(ctx, t, server, "ANY", "ARCHIVE", accessContexts(accessSyntaxes()...), nil)
	if err != nil {
		t.Fatal(err)
	}
	for i, c := range cases {
		id := byte(2*i + 1)
		if acceptedSyntax(scu, id) == "" {
			t.Fatalf("%s: the context was not accepted", c.service)
		}
		if status := request(ctx, t, scu, id, c.request(uint16(i+1))); status != c.refused {
			t.Errorf("%s: answered 0x%04X, want 0x%04X", c.service, status, c.refused)
		}
	}
	if n := handler.calls.Load(); n != 0 {
		t.Errorf("handlers were asked %d times for requests that were not granted", n)
	}
}

// TestAGetOnlyCallerIsSentButMayNotStore: a caller granted C-GET and not
// storage has the storage contexts it proposes with the SCP role accepted,
// its SCU role turned down in the role selection reply (PS3.7 D.3.3.4); a
// C-STORE it sends on one anyway is answered 0124H. A storage context it
// proposes without the SCP role is rejected.
func TestAGetOnlyCallerIsSentButMayNotStore(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	handler := &accessHandler{}
	server := startAccessServer(t, &AccessPolicy{Rules: []AccessRule{
		{CallingAE: []string{"VIEWER"}, Services: []AccessService{AccessGet}},
	}}, handler)
	ext := &ExtendedNegotiation{RoleSelections: []SCPSCURoleSelection{
		{SOPClassUID: CTImageStorageUID, SCURole: true, SCPRole: true}}}
	scu, err := associateWith(ctx, t, server, "VIEWER", "ARCHIVE",
		accessContexts(StudyRootQueryRetrieveGet, CTImageStorageUID, MRImageStorageUID), ext)
	if err != nil {
		t.Fatal(err)
	}
	if acceptedSyntax(scu, 3) == "" {
		t.Fatal("the CT storage context proposed with the SCP role was refused")
	}
	if acceptedSyntax(scu, 5) != "" {
		t.Error("the MR storage context proposed without the SCP role was accepted")
	}
	if reply, ok := scu.Association().RoleSelectionFor(CTImageStorageUID); !ok || reply.SCURole || !reply.SCPRole {
		t.Errorf("the role selection reply was %+v (%v), want SCU role 0 and SCP role 1", reply, ok)
	}
	if status := request(ctx, t, scu, 3, BuildCStoreRQ(1, CTImageStorageUID, "1.2.3.4", 0)); status != StatusRefusedNotAuthorized {
		t.Errorf("a C-STORE on the C-GET's storage context: 0x%04X, want 0124H", status)
	}
	if n := handler.calls.Load(); n != 0 {
		t.Errorf("the handler was asked %d times", n)
	}
}

// TestARoleAgreedAsSCPAloneIsKeptWithoutAPolicy: a requestor that proposes
// a storage class as SCP alone, and is agreed so, may not store on its
// context, with no access policy as with one: the C-STORE is answered 0124H
// and the handler is never asked. Without a policy it was stored (R4
// review). Agreed both roles, it stores.
func TestARoleAgreedAsSCPAloneIsKeptWithoutAPolicy(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	handler := &accessHandler{}
	server := startAccessServer(t, nil, handler)
	store := func(scuRole bool) uint16 {
		ext := &ExtendedNegotiation{RoleSelections: []SCPSCURoleSelection{
			{SOPClassUID: CTImageStorageUID, SCURole: scuRole, SCPRole: true}}}
		scu, err := associateWith(ctx, t, server, "VIEWER", "ARCHIVE", accessContexts(CTImageStorageUID), ext)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = scu.Release(ctx) }()
		if reply, ok := scu.Association().RoleSelectionFor(CTImageStorageUID); !ok || reply.SCURole != scuRole || !reply.SCPRole {
			t.Fatalf("the role selection reply was %+v (%v), want SCU role %v and SCP role 1", reply, ok, scuRole)
		}
		return request(ctx, t, scu, 1, BuildCStoreRQ(1, CTImageStorageUID, "1.2.3.4", 0))
	}
	if status := store(false); status != StatusRefusedNotAuthorized {
		t.Errorf("a C-STORE on the context agreed as SCP alone: 0x%04X, want 0124H", status)
	}
	if n := handler.calls.Load(); n != 0 {
		t.Errorf("the handler was asked %d times", n)
	}
	if status := store(true); status != StatusSuccess {
		t.Errorf("a C-STORE on the context agreed both roles: 0x%04X", status)
	}
}

// TestUPSRequestsKeepToTheirSOPClass: a caller granted UPS Watch alone may
// subscribe on its Watch context, and an N-CREATE it sends there, which
// names the UPS Push SOP Class as every UPS request does (PS3.4 CC.3.1), is
// answered 0124H: N-CREATE is a UPS Push service (PS3.4 Table CC.2-1), not
// one of Watch's (Table CC.2-3).
func TestUPSRequestsKeepToTheirSOPClass(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	handler := &accessHandler{}
	server := startAccessServer(t, &AccessPolicy{Rules: []AccessRule{
		{CallingAE: []string{"WATCHER"}, Services: []AccessService{AccessUPSWatch}},
	}}, handler)
	scu, err := associateWith(ctx, t, server, "WATCHER", "ARCHIVE", accessContexts(UnifiedProcedureStepWatchUID), nil)
	if err != nil {
		t.Fatal(err)
	}
	subscribe := BuildNActionRQ(1, UnifiedProcedureStepPushUID, UPSGlobalSubscriptionInstanceUID, UPSActionSubscribe, true)
	if status := request(ctx, t, scu, 1, subscribe); status != StatusSuccess {
		t.Errorf("subscribe on the Watch context: 0x%04X, want success", status)
	}
	create := BuildNCreateRQ(2, UnifiedProcedureStepPushUID, "1.2.3.7", true)
	if status := request(ctx, t, scu, 1, create); status != StatusRefusedNotAuthorized {
		t.Errorf("N-CREATE on the Watch context: 0x%04X, want 0124H", status)
	}
	if n := handler.calls.Load(); n != 1 {
		t.Errorf("the handler was asked %d times, want once, for the subscription", n)
	}
}

// TestACallerWithNothingGrantedIsRefusedWhole: a caller a rule matches but
// that proposes nothing the rules grant is refused at association time,
// rejected-permanent, service-user, no-reason-given, not given an
// association with no context to use.
func TestACallerWithNothingGrantedIsRefusedWhole(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	server := startAccessServer(t, &AccessPolicy{Rules: []AccessRule{
		{CallingAE: []string{"CT1"}, Services: []AccessService{AccessStorage}},
	}}, &accessHandler{})
	_, err := associateWith(ctx, t, server, "CT1", "ARCHIVE", accessContexts(StudyRootQueryRetrieveFind, StudyRootQueryRetrieveMove), nil)
	if result, source, reason := rejectionOf(t, err); result != 1 || source != 1 || reason != RJReasonUserNoReason {
		t.Errorf("refused %d/%d/%d, want 1/1/1", result, source, reason)
	}
}

// TestAccessPolicyCheckFindsWhatGrantsNothing: Check names a rule with no
// service, an unknown service, a title that is not one and an empty
// range, and passes a sound policy and a SOP class UID as a service.
func TestAccessPolicyCheckFindsWhatGrantsNothing(t *testing.T) {
	sound := &AccessPolicy{Rules: []AccessRule{{CallingAE: []string{"CT1"},
		Services: []AccessService{AccessStorage, "1.2.840.10008.5.1.4.1.1.2", "1.3.6.1.4.1.9590.100.1.2.1"}}}}
	if err := sound.Check(); err != nil {
		t.Errorf("a sound policy: %v", err)
	}
	var nilPolicy *AccessPolicy
	if err := nilPolicy.Check(); err != nil {
		t.Errorf("no policy: %v", err)
	}
	bad := &AccessPolicy{Rules: []AccessRule{
		{Description: "empty"},
		{Services: []AccessService{"stroage", "1..2"}},
		{CallingAE: []string{"A\\B", strings.Repeat("X", 17)}, Address: []AddressRange{{}}, Services: []AccessService{AccessFind}},
	}}
	err := bad.Check()
	if err == nil {
		t.Fatal("a faulty policy passed")
	}
	for _, want := range []string{"rule 1 (empty) grants no service", `"stroage"`, `"1..2"`, `"A\\B"`, "XXXXXXXXXXXXXXXXX", "empty"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error does not mention %s:\n%v", want, err)
		}
	}
	if err := (&AccessPolicy{}).Check(); err == nil {
		t.Error("a policy with no rule passed")
	}
}

// TestServiceClassesComeFromTheRegistry: the query services are read from
// the PS3.6 names, worklists apart, and a private class is in none.
func TestServiceClassesComeFromTheRegistry(t *testing.T) {
	for class, want := range map[string]AccessService{
		StudyRootQueryRetrieveFind:              AccessFind,
		"1.2.840.10008.5.1.4.38.2":              AccessFind, // Hanging Protocol FIND
		"1.2.840.10008.5.1.4.1.2.4.2":           AccessMove, // Composite Instance Root Retrieve - MOVE
		"1.2.840.10008.5.1.4.1.2.5.3":           AccessGet,  // Without Bulk Data - GET
		ModalityWorklistInformationModelFindUID: AccessWorklist,
		"1.2.840.10008.5.1.4.32.1":              AccessWorklist, // General Purpose Worklist (retired)
		"1.2.840.10008.5.1.4.1.1.6":             AccessStorage,  // US Image Storage (Retired)
		UnifiedProcedureStepQueryUID:            AccessUPSQuery,
		"1.3.6.1.4.1.9590.100.1.2.1":            "",
	} {
		if got := serviceOf(class, nil); got != want {
			t.Errorf("%s is in %q, want %q", class, got, want)
		}
	}
	if got := serviceOf("1.3.6.1.4.1.9590.100.1.2.1", map[string]bool{"1.3.6.1.4.1.9590.100.1.2.1": true}); got != AccessStorage {
		t.Errorf("a private class accepted as storage is in %q", got)
	}
}

// TestNoPolicyChangesNothing: without Access, every class the SCP supports
// is negotiated for any caller naming one of its titles, as before.
func TestNoPolicyChangesNothing(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	server := startAccessServer(t, nil, &accessHandler{})
	scu, err := associateWith(ctx, t, server, "ANYONE", "ARCHIVE", accessContexts(accessSyntaxes()...), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(scu.Association().AcceptedContexts()); got != len(accessSyntaxes()) {
		t.Errorf("%d contexts accepted, want all %d", got, len(accessSyntaxes()))
	}
}
