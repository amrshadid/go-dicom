package network

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/dataset"
)

// TestACommandInPlaceOfAnAnnouncedDataSetAborts: a request that announces a
// data set and is followed by a command is a message out of order (PS3.7
// 6.3.1); the SCP aborts at once, provider, unexpected-PDU-parameter (PS3.8
// 9.3.5). It dropped both messages and hung until the DIMSE timeout, 60 s
// by default, aborted the association with reason 0 (R4 review).
func TestACommandInPlaceOfAnAnnouncedDataSetAborts(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	server := startAccessServer(t, nil, &accessHandler{})
	for _, c := range []struct {
		name    string
		context string
		build   func() []byte
	}{
		{"C-FIND", StudyRootQueryRetrieveFind, func() []byte {
			cmd, _ := EncodeCommandDataset(BuildCFindRQ(1, StudyRootQueryRetrieveFind, 0))
			return cmd
		}},
		{"C-STORE", CTImageStorageUID, func() []byte {
			cmd, _ := EncodeCommandDataset(BuildCStoreRQ(1, CTImageStorageUID, "1.2.3.4", 0))
			return cmd
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			scu, err := associateWith(ctx, t, server, "PROBE", "ARCHIVE", accessContexts(c.context), nil)
			if err != nil {
				t.Fatal(err)
			}
			assoc := scu.Association()
			if err := assoc.SendPData(ctx, 1, c.build(), true); err != nil {
				t.Fatal(err)
			}
			echo, _ := EncodeCommandDataset(BuildCEchoRQ(2))
			if err := assoc.SendPData(ctx, 1, echo, true); err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			_, _, _, err = assoc.ReceivePData(ctx)
			var aborted *AssociationError
			if err == nil || !errors.As(err, &aborted) {
				t.Fatalf("answered %v, want an A-ABORT", err)
			}
			if want := "source=2, reason=5"; !strings.Contains(err.Error(), want) {
				t.Errorf("aborted with %v, want %s", err, want)
			}
			if waited := time.Since(start); waited > 5*time.Second {
				t.Errorf("the abort came after %v", waited)
			}
		})
	}
}

// TestARequestNamingNoSOPClassIsRefused: a request without its Affected SOP
// Class UID, which every request must carry (PS3.7 Table 9.3-2 for
// C-FIND), names no class this SCP supports and is refused 0122H; the
// handler is never asked. It was answered as if it named its context's
// class (R4 review).
func TestARequestNamingNoSOPClassIsRefused(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	handler := &accessHandler{}
	server := startAccessServer(t, nil, handler)
	for _, c := range []struct {
		name    string
		context string
		command func() *dataset.Dataset
	}{
		{"C-FIND", StudyRootQueryRetrieveFind, func() *dataset.Dataset { return BuildCFindRQ(1, StudyRootQueryRetrieveFind, 0) }},
		{"C-ECHO", VerificationSOPClassUID, func() *dataset.Dataset { return BuildCEchoRQ(1) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			scu, err := associateWith(ctx, t, server, "PROBE", "ARCHIVE", accessContexts(c.context), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = scu.Release(ctx) }()
			command := c.command()
			command.Remove(tagAffectedSOPClassUID)
			if status := request(ctx, t, scu, 1, command); status != StatusRefusedSOPClassNotSupported {
				t.Errorf("status 0x%04X, want 0122H", status)
			}
		})
	}
	if n := handler.calls.Load(); n != 0 {
		t.Errorf("the handler was asked %d times", n)
	}
}
