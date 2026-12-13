package network

import (
	"context"
	"testing"
	"time"
)

// TestRequestInAnotherProtocolIsRejected: an A-ASSOCIATE-RQ whose
// Protocol-version lacks bit 0 is rejected protocol-version-not-supported
// by the ACSE provider (PS3.8 9.3.2), and one naming an application context
// other than DICOM's application-context-name-not-supported by the service
// user (PS3.8 Table 9-21). Both were accepted (R4 review). A name padded with
// a NUL, as some old implementations send it, is still DICOM's.
func TestRequestInAnotherProtocolIsRejected(t *testing.T) {
	addr, _ := admitServer(t, SCPConfig{})
	version := AssociationRejection{RJResultRejectedPermanent, RJSourceServiceProviderACSE, RJReasonProtocolVersionUnsupported}
	appContext := AssociationRejection{RJResultRejectedPermanent, RJSourceServiceUser, RJReasonApplicationContextName}
	cases := []struct {
		name    string
		change  func(*AssociateRQ)
		refused *AssociationRejection
	}{
		{"version 1", func(*AssociateRQ) {}, nil},
		{"version 3, bit 0 set", func(rq *AssociateRQ) { rq.ProtocolVersion = 3 }, nil},
		{"version 0", func(rq *AssociateRQ) { rq.ProtocolVersion = 0 }, &version},
		{"version 2", func(rq *AssociateRQ) { rq.ProtocolVersion = 2 }, &version},
		{"another context", func(rq *AssociateRQ) { rq.ApplicationContextUID = "1.2.3" }, &appContext},
		{"an empty context", func(rq *AssociateRQ) { rq.ApplicationContextUID = "" }, &appContext},
		{"DICOM's padded with a NUL", func(rq *AssociateRQ) { rq.ApplicationContextUID = DefaultApplicationContextUID + "\x00" }, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			transport, err := Dial(ctx, addr, time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer transport.Close()
			rq := associateRQ("PROBE", "ARCHIVE")
			c.change(rq)
			if err := transport.WritePDU(ctx, rq); err != nil {
				t.Fatal(err)
			}
			pdu, err := transport.ReadPDU(ctx)
			if err != nil {
				t.Fatal(err)
			}
			switch got := pdu.(type) {
			case *AssociateAC:
				if c.refused != nil {
					t.Errorf("accepted, want rejected with %s", *c.refused)
				}
			case *AssociateRJ:
				if r := (AssociationRejection{got.Result, got.Source, got.Reason}); c.refused == nil || r != *c.refused {
					t.Errorf("rejected with %s, want %v", r, c.refused)
				}
			default:
				t.Errorf("answered %T", pdu)
			}
		})
	}
}

// TestPresentationContextIDsAreOddAndOwnTheirContext: a context proposed
// under an even ID is refused provider-rejection, no-reason, while the
// rest are negotiated (PS3.8 9.3.2.2), and a request proposing two
// contexts under one ID is aborted, invalid-PDU-parameter: the
// A-ASSOCIATE-AC answers by ID alone, and the second context took the
// first's place in the map of accepted contexts (R4 review).
func TestPresentationContextIDsAreOddAndOwnTheirContext(t *testing.T) {
	addr, _ := admitServer(t, SCPConfig{})
	send := func(t *testing.T, ids ...byte) PDU {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		transport, err := Dial(ctx, addr, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = transport.Close() })
		rq := associateRQ("PROBE", "ARCHIVE")
		rq.PresentationContexts = nil
		for _, id := range ids {
			rq.PresentationContexts = append(rq.PresentationContexts, PresentationContextItem{
				ID: id, AbstractSyntax: VerificationSOPClassUID, TransferSyntaxes: []string{ImplicitVRLittleEndianUID}})
		}
		if err := transport.WritePDU(ctx, rq); err != nil {
			t.Fatal(err)
		}
		pdu, err := transport.ReadPDU(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return pdu
	}
	t.Run("an even ID", func(t *testing.T) {
		ac, ok := send(t, 1, 2).(*AssociateAC)
		if !ok {
			t.Fatal("not accepted")
		}
		results := map[byte]byte{}
		for _, r := range ac.PresentationContexts {
			results[r.ID] = r.Result
		}
		if results[1] != PCResultAcceptance || results[2] != PCResultNoReason || len(results) != 2 {
			t.Errorf("results %v, want 1 accepted and 2 refused no-reason", results)
		}
	})
	t.Run("an ID twice", func(t *testing.T) {
		abort, ok := send(t, 1, 3, 1).(*AbortPDU)
		if !ok || abort.Source != AbortSourceServiceProvider || abort.Reason != abortInvalidPDUParameter {
			t.Errorf("answered %+v, want an A-ABORT from the provider, invalid-PDU-parameter", abort)
		}
	})
}
