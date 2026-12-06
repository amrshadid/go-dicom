package network

import (
	"context"
	"net"
	"testing"
	"time"
)

// nDeletePeer accepts one association, reads one N-DELETE-RQ and answers it
// with whatever reply builds from the request's message ID, then closes.
func nDeletePeer(t *testing.T, conn net.Conn, ctx context.Context, reply func(msgID uint16) []byte) {
	t.Helper()
	transport := NewTransport(conn, DefaultMaxPDUSize)
	defer transport.Close()

	pdu, err := transport.ReadPDU(ctx)
	if err != nil {
		t.Errorf("mock SCP: read RQ: %v", err)
		return
	}
	rq, ok := pdu.(*AssociateRQ)
	if !ok {
		t.Errorf("mock SCP: expected AssociateRQ, got %T", pdu)
		return
	}
	assoc := NewAssociation(transport)
	supportedAS := map[string]bool{ModalityPerformedProcedureStepUID: true}
	supportedTS := map[string]bool{ExplicitVRLittleEndianUID: true, ImplicitVRLittleEndianUID: true}
	if err := assoc.AcceptAssociation(ctx, rq, supportedAS, supportedTS, DefaultMaxPDUSize); err != nil {
		t.Errorf("mock SCP: accept: %v", err)
		return
	}

	pcID, cmdData, _, err := assoc.ReceivePData(ctx)
	if err != nil {
		t.Errorf("mock SCP: receive: %v", err)
		return
	}
	cmdDS, err := DecodeCommandDataset(cmdData)
	if err != nil {
		t.Errorf("mock SCP: decode: %v", err)
		return
	}
	field, msgID, _, _ := ParseCommandDataset(cmdDS)
	if field != CommandNDeleteRQ {
		t.Errorf("mock SCP: got command 0x%04X, want N-DELETE-RQ", field)
		return
	}
	_ = assoc.SendPData(ctx, pcID, reply(msgID), true)
}

// nDeleteAgainst runs one N-DELETE against a peer answering with reply.
func nDeleteAgainst(t *testing.T, reply func(msgID uint16) []byte) (*NDeleteResponse, error) {
	t.Helper()
	server, client := net.Pipe()
	defer server.Close()
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	go nDeletePeer(t, server, ctx, reply)

	scu := NewSCU(SCUConfig{CallingAE: "TEST_SCU", CalledAE: "TEST_SCP"})
	scu.association = NewAssociation(NewTransport(client, DefaultMaxPDUSize))
	contexts := []PresentationContextItem{{ID: 1, AbstractSyntax: ModalityPerformedProcedureStepUID,
		TransferSyntaxes: []string{ExplicitVRLittleEndianUID}}}
	if err := scu.association.RequestAssociation(ctx, "TEST_SCU", "TEST_SCP", contexts, DefaultMaxPDUSize); err != nil {
		t.Fatalf("associate: %v", err)
	}
	rsp, err := scu.NDelete(ctx, ModalityPerformedProcedureStepUID, "1.2.3.4")
	if ctx.Err() != nil {
		t.Fatal("N-DELETE waited out the test's deadline")
	}
	return rsp, err
}

// TestNDeleteReadsItsOwnResponse: NDelete discarded the errors from decoding
// and parsing the response, and never looked at the Message ID Being
// Responded To or the command field, so a response it could not read, or one
// to another request, came back as status 0x0000 Success. It now reads the
// reply as every other N-service does (PS3.7 10.1.6, 9.3.1.2).
func TestNDeleteReadsItsOwnResponse(t *testing.T) {
	encode := func(t *testing.T, field, msgID uint16) []byte {
		t.Helper()
		var cmd = BuildNDeleteRSP(msgID, ModalityPerformedProcedureStepUID, "1.2.3.4", StatusSuccess)
		if field != CommandNDeleteRSP {
			cmd = BuildNSetRSP(msgID, ModalityPerformedProcedureStepUID, "1.2.3.4", StatusSuccess)
		}
		b, err := EncodeCommandDataset(cmd)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}

	t.Run("its own response", func(t *testing.T) {
		rsp, err := nDeleteAgainst(t, func(id uint16) []byte { return encode(t, CommandNDeleteRSP, id) })
		if err != nil {
			t.Fatalf("N-DELETE: %v", err)
		}
		if rsp.Status != StatusSuccess || rsp.MessageIDRespondedTo == 0 {
			t.Errorf("N-DELETE: status 0x%04X, responding to %d", rsp.Status, rsp.MessageIDRespondedTo)
		}
	})

	for _, tc := range []struct {
		name  string
		reply func(t *testing.T, id uint16) []byte
	}{
		{"garbage", func(*testing.T, uint16) []byte { return []byte("this is not a command data set") }},
		{"another message ID", func(t *testing.T, id uint16) []byte { return encode(t, CommandNDeleteRSP, id+1) }},
		{"an N-SET-RSP", func(t *testing.T, id uint16) []byte { return encode(t, CommandNSetRSP, id) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rsp, err := nDeleteAgainst(t, func(id uint16) []byte { return tc.reply(t, id) })
			if err == nil {
				t.Fatalf("N-DELETE answered with %s: no error, status 0x%04X", tc.name, rsp.Status)
			}
		})
	}
}
