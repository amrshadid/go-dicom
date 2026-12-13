package network_test

import (
	"context"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/tag"
)

var tagPriority = tag.New(0x0074, 0x1200)

// upsServer starts a UPS SCP with Watch enabled and one SCHEDULED step, and
// returns an SCU associated with it on every UPS class.
func upsServer(t *testing.T, ctx context.Context) (*network.SCU, *network.UPSMemoryStore, *network.UPSMemorySubscriptions) {
	t.Helper()
	store := network.NewUPSMemoryStore()
	_ = store.CreateUPS(ctx, &network.UPSStep{
		SOPInstanceUID: upsInstance,
		State:          network.UPSScheduled,
		Attributes:     upsAttrs(tagStepState, "SCHEDULED", tagPriority, "HIGH"),
	})
	subs := network.NewUPSMemorySubscriptions()
	var classes []string
	for _, pc := range network.UnifiedProcedureStepPresentationContexts() {
		classes = append(classes, pc.AbstractSyntax)
	}
	server, err := network.StartServer(ctx, network.SCPConfig{
		AETitle: "UPS_SCP", Port: 0, BindAddress: "127.0.0.1", AbstractSyntaxes: classes,
	}, &network.UPSHandler{Store: store, Subscriptions: subs})
	if err != nil {
		t.Fatalf("StartServer: %v", err)
	}
	t.Cleanup(server.Stop)

	scu := network.NewSCU(network.SCUConfig{CallingAE: "WATCHER", CalledAE: "UPS_SCP", Address: server.Addr()})
	if err := scu.Associate(ctx, network.UnifiedProcedureStepPresentationContexts()); err != nil {
		t.Fatalf("Associate: %v", err)
	}
	t.Cleanup(func() { _ = scu.Release(context.Background()) })
	return scu, store, subs
}

// TestUPSChangeStateAndCancelHelpers drives a step through the SCU helpers.
func TestUPSChangeStateAndCancelHelpers(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	scu, store, _ := upsServer(t, ctx)

	if _, err := scu.ChangeUPSState(ctx, upsInstance, network.UPSInProgress, ""); err == nil {
		t.Error("a change of state without a Transaction UID was sent")
	}
	if _, err := scu.ChangeUPSState(ctx, upsInstance, network.UPSScheduled, upsTxn); err == nil {
		t.Error("a change of state to SCHEDULED was sent")
	}
	if rsp, err := scu.ChangeUPSState(ctx, upsInstance, network.UPSInProgress, upsTxn); err != nil || rsp.Status != network.StatusSuccess {
		t.Fatalf("claim: %v, %+v", err, rsp)
	}
	if rsp, err := scu.ChangeUPSState(ctx, upsInstance, network.UPSCompleted, upsOtherTxn); err != nil ||
		rsp.Status != network.StatusUPSTransactionUIDMissing {
		t.Errorf("completing with another Transaction UID: %v, %+v; want 0xC301", err, rsp)
	}
	if rsp, err := scu.RequestUPSCancel(ctx, upsInstance, upsAttrs(tag.New(0x0074, 0x1238), "patient left")); err != nil ||
		rsp.Status != network.StatusSuccess {
		t.Errorf("request cancel: %v, %+v", err, rsp)
	}
	if rsp, err := scu.ChangeUPSState(ctx, upsInstance, network.UPSCompleted, upsTxn); err != nil || rsp.Status != network.StatusSuccess {
		t.Fatalf("complete: %v, %+v", err, rsp)
	}
	step, _, _ := store.FindUPS(ctx, upsInstance)
	if step.State != network.UPSCompleted {
		t.Errorf("step is %q, want COMPLETED", step.State)
	}
}

// TestUPSSubscriptionHelpers subscribes, globally and filtered, and checks
// what the SCP recorded: the Receiving AE, the Deletion Lock and the
// matching keys.
func TestUPSSubscriptionHelpers(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	scu, store, subs := upsServer(t, ctx)

	if rsp, err := scu.SubscribeUPS(ctx, "", true); err != nil || rsp.Status != network.StatusSuccess {
		t.Fatalf("global subscribe: %v, %+v", err, rsp)
	}
	if rsp, err := scu.SubscribeUPSFiltered(ctx, upsAttrs(tagPriority, "LOW"), false); err != nil ||
		rsp.Status != network.StatusSuccess {
		t.Fatalf("filtered subscribe: %v, %+v", err, rsp)
	}

	step, _, _ := store.FindUPS(ctx, upsInstance)
	got, err := subs.SubscribersOfUPS(ctx, step)
	if err != nil {
		t.Fatal(err)
	}
	// The step is HIGH priority: the global subscription covers it and the
	// filtered one, for LOW, does not.
	if len(got) != 1 {
		t.Fatalf("%d subscriptions cover the HIGH step, want 1 (the global one): %+v", len(got), got)
	}
	if got[0].ReceivingAE != "WATCHER" || got[0].SOPInstanceUID != network.UPSGlobalSubscriptionInstanceUID {
		t.Errorf("subscription %+v, want WATCHER on the global instance", got[0])
	}
	if !got[0].DeletionLock {
		t.Error("the Deletion Lock asked for was not recorded")
	}

	if rsp, err := scu.SuspendGlobalUPSSubscription(ctx); err != nil || rsp.Status != network.StatusSuccess {
		t.Errorf("suspend: %v, %+v", err, rsp)
	}
	if rsp, err := scu.SubscribeUPS(ctx, upsInstance, false); err != nil || rsp.Status != network.StatusSuccess {
		t.Fatalf("subscribe to the step: %v, %+v", err, rsp)
	}
	if rsp, err := scu.UnsubscribeUPS(ctx, upsInstance); err != nil || rsp.Status != network.StatusSuccess {
		t.Fatalf("unsubscribe: %v, %+v", err, rsp)
	}
	if got, _ := subs.SubscribersOfUPS(ctx, step); len(got) != 0 {
		t.Errorf("after suspending and unsubscribing, %d subscriptions remain: %+v", len(got), got)
	}
}
