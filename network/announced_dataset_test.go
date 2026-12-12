package network

import (
	"errors"
	"strings"
	"testing"
	"time"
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
