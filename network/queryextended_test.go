package network

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/dataset"
)

func TestQueryExtendedNegotiationBytes(t *testing.T) {
	q := QueryExtendedNegotiation{RelationalQueries: true, FuzzyNames: true, MultipleValueMatching: true}
	if got := q.Encode(); !bytes.Equal(got, []byte{1, 0, 1, 0, 0, 0, 1}) {
		t.Errorf("Encode = %v", got)
	}
	if back := DecodeQueryExtendedNegotiation(q.Encode()); back != q {
		t.Errorf("decoded %+v, want %+v", back, q)
	}
	// A short sub-item leaves the rest out, which is 0; a value but 1 is
	// not a request; bytes a later edition may add are ignored.
	if got := DecodeQueryExtendedNegotiation([]byte{1}); got != (QueryExtendedNegotiation{RelationalQueries: true}) {
		t.Errorf("one byte decoded as %+v", got)
	}
	if got := DecodeQueryExtendedNegotiation([]byte{2, 1, 0, 0, 0, 0, 0, 1, 1}); got != (QueryExtendedNegotiation{CombinedDateTime: true}) {
		t.Errorf("decoded as %+v", got)
	}
	r := RetrieveExtendedNegotiation{RelationalRetrieval: true}
	if got := r.Encode(); !bytes.Equal(got, []byte{1, 0}) || DecodeRetrieveExtendedNegotiation(got) != r {
		t.Errorf("retrieve Encode = %v", got)
	}
}

// TestTheAnswerIsNoLongerThanTheProposal: an acceptor offered one byte
// answers one byte (PS3.4 C.5.1.1: older requestors expect no more), and one
// offered several answers as many as it was offered, up to the fields it
// knows.
func TestTheAnswerIsNoLongerThanTheProposal(t *testing.T) {
	answer := AnswerQueryRetrieveNegotiation(
		QueryExtendedNegotiation{RelationalQueries: true, CombinedDateTime: true, FuzzyNames: true},
		RetrieveExtendedNegotiation{RelationalRetrieval: true})
	for _, c := range []struct {
		class    string
		proposed []byte
		want     []byte
	}{
		{StudyRootQueryRetrieveFind, []byte{1}, []byte{1}},
		{StudyRootQueryRetrieveFind, []byte{0, 1, 1, 1}, []byte{0, 1, 1, 0}},
		{StudyRootQueryRetrieveFind, []byte{1, 1, 1, 1, 1, 1, 1}, []byte{1, 1, 1, 0, 0, 0, 0}},
		{StudyRootQueryRetrieveFind, []byte{1, 1, 1, 1, 1, 1, 1, 1, 1}, []byte{1, 1, 1, 0, 0, 0, 0}},
		{StudyRootQueryRetrieveFind, nil, []byte{0}},
		{StudyRootQueryRetrieveMove, []byte{1}, []byte{1}},
		{StudyRootQueryRetrieveMove, []byte{1, 1}, []byte{1, 0}},
	} {
		got, ok := answer(c.class, c.proposed)
		if !ok || !bytes.Equal(got, c.want) {
			t.Errorf("%s proposed %v: answered %v (%v), want %v", c.class, c.proposed, got, ok, c.want)
		}
	}
}

// TestMatchingOptionsFollowWhatWasAgreed: each matching behavior agreed is
// set in the options, and nothing else is.
func TestMatchingOptionsFollowWhatWasAgreed(t *testing.T) {
	if got := (QueryExtendedNegotiation{}).MatchingOptions(); got.CombinedDateTime || got.FuzzyNames ||
		got.TimezoneAdjustment || got.MultipleValueMatching || got.Phonetic != nil {
		t.Errorf("nothing agreed gave %+v", got)
	}
	all := QueryExtendedNegotiation{RelationalQueries: true, CombinedDateTime: true, FuzzyNames: true,
		TimezoneAdjustment: true, EnhancedConversion: true, EmptyValueMatching: true, MultipleValueMatching: true}
	got := all.MatchingOptions()
	if !got.CombinedDateTime || !got.FuzzyNames || !got.TimezoneAdjustment || !got.MultipleValueMatching {
		t.Errorf("everything agreed gave %+v", got)
	}
	if got.Skip != nil || got.Literal != nil || got.CombineDateTime != nil || got.AnswerCharacterSet != nil {
		t.Error("MatchingOptions set a field negotiation does not decide")
	}
}

// negotiationRecorder records the agreed negotiation each C-FIND brings.
type negotiationRecorder struct {
	BaseHandler
	agreed chan []byte
}

func (h *negotiationRecorder) HandleCFind(_ context.Context, req *CFindRequest) ([]*CFindResponse, error) {
	h.agreed <- req.ExtendedNegotiation
	return nil, nil
}

// TestQueryNegotiationIsAgreedAndReachesTheHandler: an SCU proposes four
// C-FIND behaviors; the SCP supports two of them, of which one was proposed,
// and agrees to that one alone. Both sides see the same answer, and the
// handler gets it in the request.
func TestQueryNegotiationIsAgreedAndReachesTheHandler(t *testing.T) {
	cases := []struct {
		name   string
		answer func(string, []byte) ([]byte, bool)
		want   []byte // nil: not answered
	}{
		{"answered", AnswerQueryRetrieveNegotiation(
			QueryExtendedNegotiation{EmptyValueMatching: true, FuzzyNames: true}, RetrieveExtendedNegotiation{}),
			QueryExtendedNegotiation{EmptyValueMatching: true}.Encode()},
		{"not answered", nil, nil},
		{"answer panics", func(string, []byte) ([]byte, bool) { panic("boom") }, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			handler := &negotiationRecorder{agreed: make(chan []byte, 1)}
			server, err := StartServer(ctx, SCPConfig{AETitle: "NEG_SCP", Port: 0, BindAddress: "127.0.0.1",
				AnswerSOPClassExtended: c.answer}, handler)
			if err != nil {
				t.Fatalf("StartServer: %v", err)
			}
			defer server.Stop()

			proposed := QueryExtendedNegotiation{RelationalQueries: true, CombinedDateTime: true,
				EmptyValueMatching: true, MultipleValueMatching: true}
			scu := NewSCU(SCUConfig{CallingAE: "NEG_SCU", CalledAE: "NEG_SCP", Address: server.Addr(),
				ExtendedNegotiation: &ExtendedNegotiation{SOPClassExtended: []SOPClassExtendedNegotiation{
					{SOPClassUID: StudyRootQueryRetrieveFind, ServiceData: proposed.Encode()},
				}}})
			if err := scu.Associate(ctx, []PresentationContextItem{{ID: 1, AbstractSyntax: StudyRootQueryRetrieveFind,
				TransferSyntaxes: []string{ExplicitVRLittleEndianUID}}}); err != nil {
				t.Fatalf("Associate: %v", err)
			}
			defer func() { _ = scu.Release(ctx) }()

			got, ok := scu.Association().AgreedSOPClassExtended(StudyRootQueryRetrieveFind)
			if ok != (c.want != nil) || !bytes.Equal(got, c.want) {
				t.Errorf("the SCU sees %v (%v), want %v", got, ok, c.want)
			}
			if _, err := scu.FindEach(ctx, StudyRootQueryRetrieveFind, dataset.NewDataset(), FindOptions{},
				func(FindMatch) error { return nil }); err != nil {
				t.Fatalf("Find: %v", err)
			}
			if inRequest := <-handler.agreed; !bytes.Equal(inRequest, c.want) {
				t.Errorf("the handler got %v, want %v", inRequest, c.want)
			}
		})
	}
}
