package cli

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/tag"
)

// upsTagList is upsscu's -attrs: tags or keywords separated by commas,
// repeatable. Besides what -ignore of diff takes, a flat list of groups and
// elements, 0074,1000,0010,0010, is read two numbers to a tag, since that is
// how a list of tags is most often typed.
type upsTagList []tag.Tag

func (l *upsTagList) String() string { return fmt.Sprint(len(*l)) }

func (l *upsTagList) Set(value string) error {
	if parts := strings.Split(value, ","); len(parts) > 2 && len(parts)%2 == 0 && allHex4(parts) {
		for i := 0; i < len(parts); i += 2 {
			t, err := parseTagArgument(parts[i] + parts[i+1])
			if err != nil {
				return err
			}
			*l = append(*l, t)
		}
		return nil
	}
	var tags diffTagList
	if err := tags.Set(value); err != nil {
		return err
	}
	*l = append(*l, tags...)
	return nil
}

// allHex4 reports whether every part is four hexadecimal digits.
func allHex4(parts []string) bool {
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if len(p) != 4 {
			return false
		}
		for _, r := range p {
			if !strings.ContainsRune("0123456789abcdefABCDEF", r) {
				return false
			}
		}
	}
	return true
}

// upsEventNames are the event types of PS3.4 Table CC.2.4-1 this command
// names; any other is printed by its number.
var upsEventNames = map[uint16]string{
	network.UPSEventStateReport:     "UPS State Report",
	network.UPSEventCancelRequested: "UPS Cancel Requested",
	network.UPSEventProgressReport:  "UPS Progress Report",
	network.UPSEventSCPStatusChange: "SCP Status Change",
	network.UPSEventAssigned:        "UPS Assigned",
}

// printEvent prints one event report, and stops -watch once -max-events
// have been printed. It is the SCU's OnUPSEvent and the -port listener's
// handler both, so it is safe to call from either at once.
func (c *UPSSCUCommand) printEvent(_ context.Context, event *network.UPSEvent) uint16 {
	c.watchMu.Lock()
	defer c.watchMu.Unlock()
	if c.maxEvents > 0 && c.watchSeen >= c.maxEvents {
		// One more arrived before the stop took effect; acknowledged, not
		// printed, so the count printed is the count asked for.
		return network.StatusSuccess
	}
	c.watchSeen++
	name := upsEventNames[event.EventTypeID]
	if name == "" {
		name = "event type"
	}
	fmt.Printf("\n--- Event report %d: %s (%d) for procedure step %s ---\n",
		c.watchSeen, name, event.EventTypeID, event.SOPInstanceUID)
	if event.Attributes != nil {
		printDataSet(os.Stdout, event.Attributes, "  ")
	}
	if c.maxEvents > 0 && c.watchSeen >= c.maxEvents && c.watchStop != nil {
		c.watchStop()
	}
	return network.StatusSuccess
}

// upsEventListener is the -port SCP: it takes the N-EVENT-REPORTs an SCP
// sends on an association it opens to the subscriber.
type upsEventListener struct {
	network.BaseHandler
	command *UPSSCUCommand
}

func (h *upsEventListener) HandleNEventReport(ctx context.Context, req *network.NEventReportRequest) (*network.NEventReportResponse, error) {
	status := h.command.printEvent(ctx, &network.UPSEvent{
		SOPInstanceUID: req.AffectedSOPInstance,
		EventTypeID:    req.EventTypeID,
		Attributes:     req.DataSet,
	})
	return &network.NEventReportResponse{
		MessageIDRespondedTo: req.MessageID,
		AffectedSOPClass:     req.AffectedSOPClass,
		AffectedSOPInstance:  req.AffectedSOPInstance,
		EventTypeID:          req.EventTypeID,
		Status:               status,
	}, nil
}

// runWatch subscribes, prints event reports until interrupted or
// -max-events, and unsubscribes.
func (c *UPSSCUCommand) runWatch(scu *network.SCU, address, target string, keys *dataset.Dataset) error {
	timeout := time.Duration(c.timeout) * time.Second
	signals, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()
	watching, stop := context.WithCancel(signals)
	defer stop()
	c.watchMu.Lock()
	c.watchStop = stop
	c.watchMu.Unlock()

	if c.port > 0 {
		server, err := network.StartServer(watching, network.SCPConfig{
			AETitle: c.callingAE, Port: c.port,
			AbstractSyntaxes: []string{
				network.UnifiedProcedureStepEventUID,
				network.UnifiedProcedureStepWatchUID,
				network.UnifiedProcedureStepPushUID,
			},
		}, &upsEventListener{command: c})
		if err != nil {
			return fmt.Errorf("listening for event reports on port %d: %w", c.port, err)
		}
		defer server.Stop()
		fmt.Printf("Receiving event reports for %s on port %d as well\n", c.callingAE, c.port)
	}

	connect, cancelConnect := context.WithTimeout(watching, timeout)
	defer cancelConnect()
	fmt.Printf("Requesting Association with %s (AE: %s)\n", address, c.calledAE)
	// Watch for the N-ACTIONs; Event for the reports an SCP sends on this
	// association, which is the class PS3.4 CC.3.4 gives them.
	if err := scu.Associate(connect, []network.PresentationContextItem{
		{ID: 1, AbstractSyntax: network.UnifiedProcedureStepWatchUID, TransferSyntaxes: network.DefaultTransferSyntaxes()},
		{ID: 3, AbstractSyntax: network.UnifiedProcedureStepEventUID, TransferSyntaxes: network.DefaultTransferSyntaxes()},
	}); err != nil {
		return fmt.Errorf("association failed: %w", err)
	}
	defer func() {
		releasing, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		_ = scu.Release(releasing)
	}()

	instance := target
	var resp *network.NActionResponse
	var err error
	switch {
	case target == "global" && keys != nil:
		instance = network.UPSFilteredGlobalSubscriptionInstanceUID
		if c.verbose {
			fmt.Println("Matching keys:")
			printDataSet(os.Stdout, keys, "  ")
		}
		resp, err = scu.SubscribeUPSFiltered(connect, keys, c.deletionLock)
	case target == "global":
		instance = network.UPSGlobalSubscriptionInstanceUID
		resp, err = scu.SubscribeUPS(connect, instance, c.deletionLock)
	default:
		resp, err = scu.SubscribeUPS(connect, instance, c.deletionLock)
	}
	if err != nil {
		return fmt.Errorf("subscribe failed: %w", err)
	}
	fmt.Printf("N-ACTION subscribe %s (status 0x%04X)\n", network.CategorizeStatus(resp.Status), resp.Status)
	if network.IsFailure(resp.Status) {
		return fmt.Errorf("the SCP refused the subscription: status 0x%04X", resp.Status)
	}
	fmt.Printf("Subscribed to %s; waiting for event reports (interrupt to stop)\n", instance)

	if err := scu.ServeUPSEvents(watching); err != nil {
		return fmt.Errorf("receiving event reports: %w", err)
	}

	unsubscribing, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	c.watchMu.Lock()
	seen := c.watchSeen
	c.watchMu.Unlock()
	if resp, err := scu.UnsubscribeUPS(unsubscribing, instance); err != nil {
		return fmt.Errorf("unsubscribe failed: %w", err)
	} else if network.IsFailure(resp.Status) {
		return fmt.Errorf("the SCP refused to unsubscribe: status 0x%04X", resp.Status)
	}
	fmt.Printf("\nUnsubscribed from %s after %d event report(s)\n", instance, seen)
	return nil
}
