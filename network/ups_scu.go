package network

import (
	"context"
	"errors"
	"fmt"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// The SCU side of Unified Procedure Step (PS3.4 Annex CC).
//
// Each N-ACTION of UPS is an N-ACTION with a few fixed attributes, sent on
// the SOP class that defines it. The helpers here build those attributes and
// pick the class, so a caller cannot send a change of state without its
// Transaction UID, or a subscription on the Push class an SCP refuses it on.
//
// The other half of Watch is the event reports. An SCP may send them on an
// association of its own, which an SCP's Handler serves in
// HandleNEventReport, or on the association the subscriber opened;
// ReceiveUPSEvent and
// ServeUPSEvents read them there and answer each with an N-EVENT-REPORT-RSP.

// UPSEventFunc handles one UPS N-EVENT-REPORT received on an SCU's
// association. The status it returns is sent in the N-EVENT-REPORT-RSP;
// StatusSuccess acknowledges the report.
type UPSEventFunc func(ctx context.Context, event *UPSEvent) uint16

// upsClasses are the SOP classes a UPS N-EVENT-REPORT may come on. The
// Event class is the one PS3.4 CC.3.4 gives them; the others are accepted
// because an SCP reporting on the association a subscription came on has
// only the classes that association negotiated.
var upsClasses = map[string]bool{
	UnifiedProcedureStepPushUID:  true,
	UnifiedProcedureStepWatchUID: true,
	UnifiedProcedureStepPullUID:  true,
	UnifiedProcedureStepEventUID: true,
	UnifiedProcedureStepQueryUID: true,
}

// upsActionClass returns the first of candidates the association accepted.
func (s *SCU) upsActionClass(action string, candidates ...string) (string, error) {
	assoc := s.getAssociation()
	if assoc == nil {
		return "", NewAssociationError("NOT_ASSOCIATED", "not associated")
	}
	for _, class := range candidates {
		if _, ok := FindPresentationContextID(assoc.AcceptedContexts(), class); ok {
			return class, nil
		}
	}
	return "", NewAssociationError("NO_CONTEXT",
		fmt.Sprintf("UPS %s: no accepted context for %v", action, candidates))
}

// addUPSText adds a text attribute, padded to even length with a space, or
// with NUL for a UI.
func addUPSText(ds *dataset.Dataset, t tag.Tag, vr dataelem.VR, value string) {
	if len(value)%2 == 1 {
		if vr == dataelem.UI {
			value += "\x00"
		} else {
			value += " "
		}
	}
	ds.Remove(t)
	_ = ds.Add(dataelem.NewDataElement(t, vr, []byte(value)))
}

// ChangeUPSState sends the N-ACTION that changes a step's Procedure Step
// State (Action Type 1, PS3.4 CC.2.1), on the UPS Pull SOP class.
//
// state is IN PROGRESS, to claim a SCHEDULED step, or COMPLETED or CANCELED,
// to end one IN PROGRESS. transactionUID is the lock: the one a claim
// presents, typically a fresh GenerateUID, is the one every later change
// must present. Both are checked here, before a request is sent.
func (s *SCU) ChangeUPSState(ctx context.Context, sopInstanceUID string, state UPSState,
	transactionUID string) (*NActionResponse, error) {

	switch state {
	case UPSInProgress, UPSCompleted, UPSCanceled:
	default:
		return nil, fmt.Errorf("UPS change state: %q is not a state a step is changed to "+
			"(IN PROGRESS, COMPLETED or CANCELED)", state)
	}
	if sopInstanceUID == "" {
		return nil, fmt.Errorf("UPS change state: the step's SOP Instance UID is required")
	}
	if transactionUID == "" {
		return nil, fmt.Errorf("UPS change state: a Transaction UID is required (PS3.4 CC.1.1)")
	}
	class, err := s.upsActionClass("change state", UnifiedProcedureStepPullUID)
	if err != nil {
		return nil, err
	}
	ds := dataset.NewDataset()
	addUPSText(ds, tagProcedureStepState, dataelem.CS, string(state))
	addUPSText(ds, tagTransactionUID, dataelem.UI, transactionUID)
	return s.NAction(ctx, class, sopInstanceUID, UPSActionChangeState, ds)
}

// RequestUPSCancel sends the N-ACTION that asks a step's performer to cancel
// it (Action Type 2, PS3.4 CC.2.2), on the UPS Push SOP class, or on Watch
// when only that was accepted. ds may carry Reason For Cancellation
// (0074,1238) and the other attributes of Table CC.2.2-1; nil sends none.
//
// Success means the request was delivered, not that the step was canceled:
// its performer decides.
func (s *SCU) RequestUPSCancel(ctx context.Context, sopInstanceUID string, ds *dataset.Dataset) (*NActionResponse, error) {
	if sopInstanceUID == "" {
		return nil, fmt.Errorf("UPS request cancel: the step's SOP Instance UID is required")
	}
	class, err := s.upsActionClass("request cancel", UnifiedProcedureStepPushUID, UnifiedProcedureStepWatchUID)
	if err != nil {
		return nil, err
	}
	return s.NAction(ctx, class, sopInstanceUID, UPSActionRequestCancel, ds)
}

// subscriptionDataSet is the Receiving AE Title, which is this SCU's calling
// AE, and for a subscription the Deletion Lock.
func (s *SCU) subscriptionDataSet(subscribe, deletionLock bool) *dataset.Dataset {
	ds := dataset.NewDataset()
	addUPSText(ds, tagReceivingAE, dataelem.AE, s.config.CallingAE)
	if subscribe {
		lock := "FALSE"
		if deletionLock {
			lock = "TRUE"
		}
		addUPSText(ds, tagDeletionLock, dataelem.LO, lock)
	}
	return ds
}

// SubscribeUPS subscribes this AE to a step's events (Action Type 3, PS3.4
// CC.2.3), on the UPS Watch SOP class. An empty sopInstanceUID subscribes to
// the well-known Global Subscription instance, which covers every step the
// SCP has and every one it creates later. deletionLock asks the SCP to keep a
// finished step until this AE unsubscribes.
//
// The Receiving AE Title sent is SCUConfig.CallingAE: the events go to this
// AE. To name another, send the N-ACTION with NAction.
func (s *SCU) SubscribeUPS(ctx context.Context, sopInstanceUID string, deletionLock bool) (*NActionResponse, error) {
	if sopInstanceUID == "" {
		sopInstanceUID = UPSGlobalSubscriptionInstanceUID
	}
	class, err := s.upsActionClass("subscribe", UnifiedProcedureStepWatchUID)
	if err != nil {
		return nil, err
	}
	return s.NAction(ctx, class, sopInstanceUID, UPSActionSubscribe, s.subscriptionDataSet(true, deletionLock))
}

// SubscribeUPSFiltered subscribes this AE to the events of every step that
// matches matchKeys, now or later: a subscription to the well-known Filtered
// Global Subscription instance (PS3.4 CC.2.3.1). matchKeys are attributes
// with the values a step must have, such as Scheduled Procedure Step
// Priority (0074,1200) HIGH.
func (s *SCU) SubscribeUPSFiltered(ctx context.Context, matchKeys *dataset.Dataset, deletionLock bool) (*NActionResponse, error) {
	class, err := s.upsActionClass("subscribe", UnifiedProcedureStepWatchUID)
	if err != nil {
		return nil, err
	}
	ds := s.subscriptionDataSet(true, deletionLock)
	if matchKeys != nil {
		for _, elem := range matchKeys.Clone().GetAll() {
			t, ok := elem.Tag()
			if !ok || t == tagReceivingAE || t == tagDeletionLock {
				continue
			}
			ds.Remove(t)
			if err := ds.Add(elem); err != nil {
				return nil, fmt.Errorf("UPS subscribe: matching key %s: %w", t, err)
			}
		}
	}
	return s.NAction(ctx, class, UPSFilteredGlobalSubscriptionInstanceUID, UPSActionSubscribe, ds)
}

// UnsubscribeUPS ends this AE's subscription to a step (Action Type 4), or
// to the Global Subscription instance when sopInstanceUID is empty. Pass
// UPSFilteredGlobalSubscriptionInstanceUID to end a filtered one.
// Subscriptions to single steps made through a global subscription stay; see
// SuspendGlobalUPSSubscription.
func (s *SCU) UnsubscribeUPS(ctx context.Context, sopInstanceUID string) (*NActionResponse, error) {
	if sopInstanceUID == "" {
		sopInstanceUID = UPSGlobalSubscriptionInstanceUID
	}
	class, err := s.upsActionClass("unsubscribe", UnifiedProcedureStepWatchUID)
	if err != nil {
		return nil, err
	}
	return s.NAction(ctx, class, sopInstanceUID, UPSActionUnsubscribe, s.subscriptionDataSet(false, false))
}

// SuspendGlobalUPSSubscription stops this AE's global subscription from
// covering steps created from now on, keeping its subscriptions to the steps
// it already covers (Action Type 5, PS3.4 CC.2.3.3).
func (s *SCU) SuspendGlobalUPSSubscription(ctx context.Context) (*NActionResponse, error) {
	class, err := s.upsActionClass("suspend global subscription", UnifiedProcedureStepWatchUID)
	if err != nil {
		return nil, err
	}
	return s.NAction(ctx, class, UPSGlobalSubscriptionInstanceUID, UPSActionSuspendGlobal,
		s.subscriptionDataSet(false, false))
}

// ReceiveUPSEvent waits for the next UPS N-EVENT-REPORT the peer sends on
// this association, answers it with an N-EVENT-REPORT-RSP, and returns it.
// The answer's status is what SCUConfig.OnUPSEvent returns for the event, or
// StatusSuccess when it is nil.
//
// The wait is bounded by ctx alone, not by the network timeout: a step may
// change hours after the subscription. Canceling ctx while nothing is
// arriving leaves the association usable, so a watcher can unsubscribe and
// release after it. Requests other than a UPS N-EVENT-REPORT are refused with
// 0122H and the wait goes on.
//
// It must not run alongside a C-MOVE or C-GET on the same SCU, which waits
// for it, and must have returned before Release or Abort is called. Other
// operations may run alongside it.
func (s *SCU) ReceiveUPSEvent(ctx context.Context) (*UPSEvent, error) {
	s.gate.RLock()
	defer s.gate.RUnlock()

	assoc := s.getAssociation()
	if assoc == nil {
		return nil, NewAssociationError("NOT_ASSOCIATED", "not associated")
	}
	for {
		msg, err := receivePeerRequest(ctx, assoc)
		if err != nil {
			return nil, err
		}
		cmdDS, err := decodeCommandDataset(assoc.logContext(ctx), msg.command)
		if err != nil {
			return nil, fmt.Errorf("decoding a request from the peer: %w", err)
		}
		sopClass, _ := GetAffectedSOPClassUID(cmdDS)
		if msg.commandField != CommandNEventReportRQ || !upsClasses[sopClass] {
			if rsp := offContextResponse(msg.commandField, msg.messageID, sopClass, cmdDS, StatusRefusedSOPClassNotSupported); rsp != nil {
				if encoded, err := EncodeCommandDataset(rsp); err == nil {
					if err := s.sendMessage(ctx, assoc, msg.contextID, encoded, nil, false); err != nil {
						return nil, err
					}
				}
			}
			continue
		}

		affected, _ := GetAffectedSOPInstanceUID(cmdDS)
		eventTypeID, _ := getUSValue(cmdDS, tagEventTypeID)
		event := &UPSEvent{SOPInstanceUID: affected, EventTypeID: eventTypeID}
		var decodeErr error
		if msg.hasDataSet {
			event.Attributes, decodeErr = decodeDataset(assoc.logContext(ctx), msg.dataSet,
				assoc.TransferSyntaxFor(msg.contextID))
		}

		status := StatusSuccess
		switch {
		case decodeErr != nil:
			status = StatusProcessingFailure
		case s.config.OnUPSEvent != nil:
			status = s.config.OnUPSEvent(ctx, event)
		}
		rsp := BuildNEventReportRSP(msg.messageID, sopClass, affected, eventTypeID, status)
		encoded, err := EncodeCommandDataset(rsp)
		if err != nil {
			return nil, err
		}
		if err := s.sendMessage(ctx, assoc, msg.contextID, encoded, nil, false); err != nil {
			return nil, err
		}
		if decodeErr != nil {
			return nil, fmt.Errorf("decoding the data set of a UPS event report: %w", decodeErr)
		}
		return event, nil
	}
}

// ServeUPSEvents receives UPS N-EVENT-REPORTs on this association, each
// handled by SCUConfig.OnUPSEvent and answered, until ctx is done, when it
// returns nil, or the association fails, when it returns why. What
// ReceiveUPSEvent says of running alongside other operations holds here.
func (s *SCU) ServeUPSEvents(ctx context.Context) error {
	for {
		if _, err := s.ReceiveUPSEvent(ctx); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
	}
}

// receivePeerRequest returns the next request the peer originated on assoc,
// reading for it, while responses to other operations are routed to them.
//
// It is Association.ReceiveRequest with one difference: a ctx canceled while
// the connection is idle stops the wait without failing the association.
// ReceiveRequest is used where a request is due; this waits for one that may
// never come, so it has to be stoppable.
func receivePeerRequest(ctx context.Context, assoc *Association) (*dimseMessage, error) {
	router := assoc.router()
	for {
		arrived := router.arrivals()
		if msg, err := router.takeUnsolicited(); msg != nil || err != nil {
			return msg, err
		}
		select {
		case router.reading <- struct{}{}:
		case <-arrived:
			continue
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		if msg, err := router.takeUnsolicited(); msg != nil || err != nil {
			<-router.reading
			return msg, err
		}

		msg, stopped, err := readIdleMessage(ctx, assoc)
		if stopped {
			<-router.reading
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			// Stopped by ctx's deadline a moment before ctx says so.
			return nil, context.DeadlineExceeded
		}
		if err != nil {
			router.fail(err)
			<-router.reading
			return nil, err
		}
		router.route(msg)
		<-router.reading
	}
}

// readIdleMessage reads one DIMSE message, as Association.readMessage does,
// but with no read timeout until it begins, and with ctx able to stop it only
// before it begins. stopped reports that it was stopped so, with nothing
// read.
func readIdleMessage(ctx context.Context, assoc *Association) (msg *dimseMessage, stopped bool, err error) {
	idle := withIdleInterrupt(withoutReadTimeout(ctx))
	contextID, commandBytes, isCommand, err := assoc.ReceivePData(idle)
	if err != nil {
		// The read reports ctx's deadline as soon as it passes, which may be
		// before ctx says so itself.
		if ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) {
			return nil, true, nil
		}
		return nil, false, err
	}
	if !isCommand {
		return nil, false, NewDIMSEError("UNEXPECTED", "received a data set with no command before it", 0)
	}
	commandDS, err := decodeCommandDataset(assoc.logContext(ctx), commandBytes)
	if err != nil {
		return nil, false, fmt.Errorf("decoding a command: %w", err)
	}
	commandField, messageID, _, err := ParseCommandDataset(commandDS)
	if err != nil {
		return nil, false, err
	}
	msg = &dimseMessage{
		contextID:    contextID,
		command:      commandBytes,
		commandField: commandField,
		messageID:    messageID,
	}
	if dataSetType, err := getUSValue(commandDS, tagCommandDataSetType); err != nil || dataSetType == CommandDataSetTypeNull {
		return msg, false, nil
	}
	// The command is in, so its data set is read whole whatever ctx does:
	// stopping between the two would leave the data set for the next reader.
	_, dataBytes, isData, err := assoc.ReceivePData(wholeMessage(ctx))
	if err != nil {
		return nil, false, fmt.Errorf("reading the data set of a message: %w", err)
	}
	if isData {
		return nil, false, NewDIMSEError("UNEXPECTED",
			"expected a data set after a command that said one follows, got another command", 0)
	}
	msg.dataSet = dataBytes
	msg.hasDataSet = true
	return msg, false, nil
}
