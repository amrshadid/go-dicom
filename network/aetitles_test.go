package network

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/servicecore"
)

// accessHandler answers every request and counts those it is asked, so a
// test can tell a request refused before its handler from one served.
type accessHandler struct {
	BaseHandler
	calls atomic.Int32
}

func (h *accessHandler) HandleCEcho(ctx context.Context, req *CEchoRequest) (*CEchoResponse, error) {
	h.calls.Add(1)
	return h.BaseHandler.HandleCEcho(ctx, req)
}

func (h *accessHandler) HandleCStore(_ context.Context, req *CStoreRequest) (*CStoreResponse, error) {
	h.calls.Add(1)
	return &CStoreResponse{MessageIDRespondedTo: req.MessageID, Status: StatusSuccess}, nil
}

func (h *accessHandler) HandleCFind(context.Context, *CFindRequest) ([]*CFindResponse, error) {
	h.calls.Add(1)
	return nil, nil
}

func (h *accessHandler) HandleCMove(context.Context, *CMoveRequest) (*CMoveResponse, error) {
	h.calls.Add(1)
	return &CMoveResponse{}, nil
}

func (h *accessHandler) HandleCGet(context.Context, *CGetRequest) (*CGetResponse, error) {
	h.calls.Add(1)
	return &CGetResponse{}, nil
}

func (h *accessHandler) HandleNEventReport(context.Context, *NEventReportRequest) (*NEventReportResponse, error) {
	h.calls.Add(1)
	return &NEventReportResponse{Status: StatusSuccess}, nil
}

func (h *accessHandler) HandleNGet(context.Context, *NGetRequest) (*NGetResponse, error) {
	h.calls.Add(1)
	return &NGetResponse{Status: StatusSuccess}, nil
}

func (h *accessHandler) HandleNSet(context.Context, *NSetRequest) (*NSetResponse, error) {
	h.calls.Add(1)
	return &NSetResponse{Status: StatusSuccess}, nil
}

func (h *accessHandler) HandleNAction(context.Context, *NActionRequest) (*NActionResponse, error) {
	h.calls.Add(1)
	return &NActionResponse{Status: StatusSuccess}, nil
}

func (h *accessHandler) HandleNCreate(context.Context, *NCreateRequest) (*NCreateResponse, error) {
	h.calls.Add(1)
	return &NCreateResponse{Status: StatusSuccess}, nil
}

func (h *accessHandler) HandleNDelete(context.Context, *NDeleteRequest) (*NDeleteResponse, error) {
	h.calls.Add(1)
	return &NDeleteResponse{Status: StatusSuccess}, nil
}

func (h *accessHandler) HandleStorageCommitment(context.Context, *StorageCommitmentRequest) (*StorageCommitmentResult, error) {
	h.calls.Add(1)
	return &StorageCommitmentResult{}, nil
}

// accessContexts proposes one context for each class, ID 2i+1.
func accessContexts(classes ...string) []PresentationContextItem {
	out := make([]PresentationContextItem, len(classes))
	for i, class := range classes {
		out[i] = PresentationContextItem{ID: byte(2*i + 1), AbstractSyntax: class,
			TransferSyntaxes: []string{ExplicitVRLittleEndianUID}}
	}
	return out
}

// associateAs proposes the contexts as callingAE, calling calledAE, and
// returns the association, or the refusal.
func associateWith(ctx context.Context, t *testing.T, server *Server, callingAE, calledAE string,
	contexts []PresentationContextItem, ext *ExtendedNegotiation) (*SCU, error) {
	t.Helper()
	scu := NewSCU(SCUConfig{CallingAE: callingAE, CalledAE: calledAE, Address: server.Addr(), ExtendedNegotiation: ext})
	if err := scu.Associate(ctx, contexts); err != nil {
		return nil, err
	}
	transport := scu.Association().transport
	t.Cleanup(func() { _ = transport.Close() })
	return scu, nil
}

// rejectionOf is the A-ASSOCIATE-RJ an association attempt ended with.
func rejectionOf(t *testing.T, err error) (result, source, reason byte) {
	t.Helper()
	var rj *AssociationError
	if !errors.As(err, &rj) || rj.Code != "ASSOCIATION_REJECTED" {
		t.Fatalf("want an A-ASSOCIATE-RJ, got %v", err)
	}
	return rj.Result, rj.Source, rj.Reason
}

// TestSeveralAETitlesAreAnsweredAndOthersRefused: an SCP with AETitle and
// AETitles admits a caller for either, echoes the called title in the
// A-ASSOCIATE-AC (PS3.8 Table 9-17) and shows it to the handler; a title
// outside them is refused rejected-permanent, service-user,
// called-AE-title-not-recognized (PS3.8 Table 9-21). With AETitle empty the
// first of AETitles stands for it, and the default GODICOM is not answered.
func TestSeveralAETitlesAreAnsweredAndOthersRefused(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	called := make(chan string, 4)
	handler := &calledRecorder{called: called}
	for _, cfg := range []SCPConfig{
		{AETitle: "ARCHIVE", AETitles: []string{"ARCHIVE_QR", " PADDED "}},
		{AETitles: []string{"ARCHIVE", "ARCHIVE_QR", "PADDED"}},
	} {
		cfg.Port, cfg.BindAddress = 0, "127.0.0.1"
		server, err := StartServer(ctx, cfg, handler)
		if err != nil {
			t.Fatal(err)
		}
		for _, title := range []string{"ARCHIVE", "ARCHIVE_QR", "PADDED"} {
			scu, err := associateWith(ctx, t, server, "CALLER", title, accessContexts(VerificationSOPClassUID), nil)
			if err != nil {
				t.Fatalf("%+v: calling %q: %v", cfg, title, err)
			}
			if err := scu.Echo(ctx); err != nil {
				t.Fatal(err)
			}
			if got := <-called; got != title {
				t.Errorf("%+v: the handler saw called title %q, want %q", cfg, got, title)
			}
			_ = scu.Release(ctx)
		}
		for _, title := range []string{"OTHER", DefaultAETitle} {
			_, err := associateWith(ctx, t, server, "CALLER", title, accessContexts(VerificationSOPClassUID), nil)
			result, source, reason := rejectionOf(t, err)
			if result != RJResultRejectedPermanent || source != RJSourceServiceUser || reason != RJReasonCalledAETitleNotRecognized {
				t.Errorf("%+v: calling %q was refused %d/%d/%d, want 1/1/7", cfg, title, result, source, reason)
			}
		}
		server.Stop()
	}
}

// moveOne answers a C-MOVE with one instance to send.
type moveOne struct {
	BaseHandler
	instance *dataset.Dataset
}

func (h *moveOne) HandleCMove(_ context.Context, req *CMoveRequest) (*CMoveResponse, error) {
	return &CMoveResponse{MessageIDRespondedTo: req.MessageID, Status: StatusSuccess,
		Instances: []*dataset.Dataset{h.instance}}, nil
}

// calledRecorder answers C-ECHO and records the called title it was asked
// under.
type calledRecorder struct {
	BaseHandler
	called chan string
}

func (h *calledRecorder) HandleCEcho(ctx context.Context, req *CEchoRequest) (*CEchoResponse, error) {
	h.called <- AssociationInfoFromContext(ctx).CalledAE
	return h.BaseHandler.HandleCEcho(ctx, req)
}

// TestOutboundAssociationsCallUnderTheCalledTitle: the association a C-MOVE
// opens to its destination, and the one a storage commitment result is
// reported on, call out under the title the request called, not AETitle;
// with no request in the context, under AETitle.
func TestOutboundAssociationsCallUnderTheCalledTitle(t *testing.T) {
	config := SCPConfig{AETitle: "ARCHIVE", AETitles: []string{"ARCHIVE_QR"},
		MoveDestinations: map[string]string{"DEST": "127.0.0.1:1"}}
	config.applyDefaults()
	scp := NewSCP(config)
	for _, tc := range []struct {
		ctx  context.Context
		want string
	}{
		{ContextWithAssociationInfo(context.Background(), &AssociationInfo{CalledAE: "ARCHIVE_QR"}), "ARCHIVE_QR"},
		{ContextWithAssociationInfo(context.Background(), &AssociationInfo{CalledAE: "ARCHIVE"}), "ARCHIVE"},
		{context.Background(), "ARCHIVE"},
	} {
		target, err := scp.config.resolveOutbound(tc.ctx, OutboundMove, "DEST")
		if err != nil {
			t.Fatal(err)
		}
		if got := scp.outboundConfig().OutboundSCUConfig(target).CallingAE; got != tc.want {
			t.Errorf("a C-MOVE sub-operation association calls as %q, want %q", got, tc.want)
		}
	}

	// A resolver that names a calling title keeps it; one that leaves it
	// empty gets the called title.
	config.ResolveOutbound = func(_ context.Context, r OutboundRequest) (*OutboundTarget, error) {
		if r.PeerAE == "NAMED" {
			return &OutboundTarget{Address: "127.0.0.1:1", CallingAE: "CHOSEN"}, nil
		}
		return &OutboundTarget{Address: "127.0.0.1:1"}, nil
	}
	ctx := ContextWithAssociationInfo(context.Background(), &AssociationInfo{CalledAE: "ARCHIVE_QR"})
	for peer, want := range map[string]string{"NAMED": "CHOSEN", "OTHER": "ARCHIVE_QR"} {
		target, err := config.resolveOutbound(ctx, OutboundCommitment, peer)
		if err != nil {
			t.Fatal(err)
		}
		if target.CallingAE != want {
			t.Errorf("resolver target for %s calls as %q, want %q", peer, target.CallingAE, want)
		}
	}
}

// TestAMoveCallsTheDestinationUnderTheCalledTitle: end to end, a C-MOVE
// asked of ARCHIVE_QR reaches its destination with ARCHIVE_QR as the calling
// AE title, which the destination's own list of callers would compare.
func TestAMoveCallsTheDestinationUnderTheCalledTitle(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	callers := make(chan string, 4)
	dest, err := StartServer(ctx, SCPConfig{AETitle: "DEST", Port: 0, BindAddress: "127.0.0.1",
		Admit: func(_ context.Context, req *AssociationRequest) *AssociationRejection {
			callers <- req.CallingAE
			return nil
		}}, &accessHandler{})
	if err != nil {
		t.Fatal(err)
	}
	defer dest.Stop()
	archive, err := StartServer(ctx, SCPConfig{AETitle: "ARCHIVE", AETitles: []string{"ARCHIVE_QR"}, Port: 0,
		BindAddress: "127.0.0.1", MoveDestinations: map[string]string{"DEST": dest.Addr()}},
		&moveOne{instance: ctImageDataset()})
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Stop()

	scu, err := associateWith(ctx, t, archive, "VIEWER", "ARCHIVE_QR", accessContexts(StudyRootQueryRetrieveMove), nil)
	if err != nil {
		t.Fatal(err)
	}
	keys := dataset.NewDataset()
	if _, err := scu.MoveWithSOPClass(ctx, StudyRootQueryRetrieveMove, keys, "DEST", RetrieveOptions{}); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-callers:
		if got != "ARCHIVE_QR" {
			t.Errorf("the destination was called by %q, want ARCHIVE_QR", got)
		}
	case <-ctx.Done():
		t.Fatal("the destination was never called")
	}
}

// TestACallerCannotChooseTheTitleTheSCPCallsOutUnder: with AcceptAnyCalledAE
// and an Admit that lets every title through, the caller picks the called
// title. Calling out under it would let the caller have the SCP reach a move
// destination as any AE it names, a trusted peer's for one, so a called title
// that is not one of the SCP's own leaves the SCP calling as its AETitle.
func TestACallerCannotChooseTheTitleTheSCPCallsOutUnder(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	callers := make(chan string, 4)
	dest, err := StartServer(ctx, SCPConfig{AETitle: "DEST", Port: 0, BindAddress: "127.0.0.1",
		Admit: func(_ context.Context, req *AssociationRequest) *AssociationRejection {
			callers <- req.CallingAE
			return nil
		}}, &accessHandler{})
	if err != nil {
		t.Fatal(err)
	}
	defer dest.Stop()
	archive, err := StartServer(ctx, SCPConfig{AETitle: "ARCHIVE", AETitles: []string{"ARCHIVE_QR"}, Port: 0,
		BindAddress: "127.0.0.1", MoveDestinations: map[string]string{"DEST": dest.Addr()},
		AcceptAnyCalledAE: true,
		Admit:             func(context.Context, *AssociationRequest) *AssociationRejection { return nil }},
		&moveOne{instance: ctImageDataset()})
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Stop()

	scu, err := associateWith(ctx, t, archive, "VIEWER", "SOMEONE_ELSE", accessContexts(StudyRootQueryRetrieveMove), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := scu.MoveWithSOPClass(ctx, StudyRootQueryRetrieveMove, dataset.NewDataset(), "DEST", RetrieveOptions{}); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-callers:
		if got != "ARCHIVE" {
			t.Errorf("the destination was called by %q, want the SCP's AETitle ARCHIVE", got)
		}
	case <-ctx.Done():
		t.Fatal("the destination was never called")
	}

	// UPS event reports keep to the same rule, whether the title comes from
	// the subscription or from the request.
	scp := NewSCP(SCPConfig{AETitle: "ARCHIVE", AETitles: []string{"WORKLIST"}, AcceptAnyCalledAE: true,
		Admit: func(context.Context, *AssociationRequest) *AssociationRejection { return nil }})
	for _, c := range []context.Context{
		servicecore.WithReportingAE(context.Background(), "SOMEONE_ELSE"),
		ContextWithAssociationInfo(context.Background(), &AssociationInfo{CalledAE: "SOMEONE_ELSE"}),
	} {
		if got := scp.upsCallingAE(c); got != "ARCHIVE" {
			t.Errorf("a UPS event goes out as %q, want ARCHIVE", got)
		}
	}
}

// TestUPSEventsGoOutUnderTheTitleSubscribedTo: a subscription records the
// title the subscriber called, and the event reports for it go out under
// that title, not the title the performer called.
func TestUPSEventsGoOutUnderTheTitleSubscribedTo(t *testing.T) {
	scp := NewSCP(SCPConfig{AETitle: "ARCHIVE", AETitles: []string{"WORKLIST"}})
	performer := ContextWithAssociationInfo(context.Background(), &AssociationInfo{CalledAE: "ARCHIVE"})
	for _, tc := range []struct {
		ctx  context.Context
		want string
	}{
		{servicecore.WithReportingAE(performer, "WORKLIST"), "WORKLIST"},
		{servicecore.WithReportingAE(performer, ""), "ARCHIVE"},
		{ContextWithAssociationInfo(context.Background(), &AssociationInfo{CalledAE: "WORKLIST"}), "WORKLIST"},
		{context.Background(), "ARCHIVE"},
	} {
		if got := scp.upsCallingAE(tc.ctx); got != tc.want {
			t.Errorf("a UPS event goes out as %q, want %q", got, tc.want)
		}
	}

	// Subscribe records the called title from the subscriber's association.
	store := NewUPSMemoryStore()
	subs := NewUPSMemorySubscriptions()
	notifier := &recordingNotifier{}
	service := &UPSService{Store: store, Subscriptions: subs, Notifier: notifier}
	subscriber := ContextWithAssociationInfo(context.Background(), &AssociationInfo{CallingAE: "WATCHER", CalledAE: "WORKLIST"})
	if status, err := service.Subscribe(subscriber, "WATCHER", UPSGlobalSubscriptionInstanceUID, false, nil); err != nil || status != StatusSuccess {
		t.Fatalf("subscribe: 0x%04X %v", status, err)
	}
	got, _ := subs.SubscribersOfUPS(context.Background(), &UPSStep{})
	if len(got) != 1 || got[0].CalledAE != "WORKLIST" {
		t.Fatalf("the subscription recorded %+v, want CalledAE WORKLIST", got)
	}
	step := &UPSStep{SOPInstanceUID: "1.2.3", State: UPSScheduled, Attributes: dataset.NewDataset()}
	if err := store.CreateUPS(context.Background(), step); err != nil {
		t.Fatal(err)
	}
	// The performer's request to cancel raises an event for the subscriber.
	if status, err := service.RequestCancel(performer, "1.2.3", nil); err != nil || status != StatusSuccess {
		t.Fatalf("request cancel: 0x%04X %v", status, err)
	}
	if len(notifier.titles) != 1 || notifier.titles[0] != "WORKLIST" {
		t.Errorf("the event went out under %v, want WORKLIST", notifier.titles)
	}
}

// recordingNotifier records the title each event would go out under from an
// SCP answering to ARCHIVE and WORKLIST.
type recordingNotifier struct{ titles []string }

func (n *recordingNotifier) ReportUPSEvent(ctx context.Context, _ string, _ *UPSEvent) error {
	n.titles = append(n.titles, NewSCP(SCPConfig{AETitle: "ARCHIVE", AETitles: []string{"WORKLIST"}}).upsCallingAE(ctx))
	return nil
}
