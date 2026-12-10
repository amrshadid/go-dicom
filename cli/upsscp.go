package cli

import (
	"context"
	"flag"
	"fmt"
	"maps"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/amrshadid/go-dicom/dicomweb"
	"github.com/amrshadid/go-dicom/network"
)

// UPSSCPCommand implements the upsscp CLI command: a worklist of Unified
// Procedure Steps (PS3.4 Annex CC) served to a DIMSE peer as UPS Push,
// Pull, Watch and Query, and with -web to an HTTP client as the Worklist
// Service, UPS-RS (PS3.18 11), over the same steps and subscriptions: a step
// created over one is claimed over the other, and a subscriber hears of it
// over its WebSocket when it holds one open and by N-EVENT-REPORT when not.
//
// The steps are held in memory and end with the command. Each start is
// announced by an SCP Status Change Event, RESTARTED with both lists COLD
// START, and the stop by one GOING DOWN, to the -subscriber AEs (the
// fallback list) and to every AE subscribed (PS3.4 CC.2.4.3).
type UPSSCPCommand struct {
	tls         tlsFlags
	events      eventsFlag
	allow       allowFlag
	web         webServeFlags
	aeTitles    aeTitlesFlag
	port        int
	bind        string
	subscribers string
	origins     string
}

func (c *UPSSCPCommand) Name() string { return "upsscp" }

func (c *UPSSCPCommand) Description() string {
	return "Unified Procedure Step SCP (UPS Push, Pull, Watch, Query; UPS-RS with -web)"
}

func (c *UPSSCPCommand) AddFlags(fs *flag.FlagSet) {
	addServerTLSFlags(fs, &c.tls)
	c.events.add(fs)
	c.allow.add(fs)
	c.web.add(fs)
	c.aeTitles = newAETitles("UPSSCP")
	c.aeTitles.add(fs)
	fs.IntVar(&c.port, "port", 11112, "Listen port")
	addBindFlag(fs, &c.bind)
	fs.StringVar(&c.subscribers, "subscriber", "",
		"Where DIMSE subscribers are sent event reports, as AETITLE=host:port, comma separated")
	fs.StringVar(&c.origins, "web-origin", "",
		"With -web: the Origins (scheme://host:port) whose pages may open a notification WebSocket, comma separated; "+
			"a request with no Origin, or of the server's own host, is always allowed")
}

// originAllowed is -web-origin's check: no Origin (a program, not a
// browser), the host asked, or one listed.
func originAllowed(list string) func(origin string, r *http.Request) bool {
	allowed := map[string]bool{}
	for _, o := range strings.Split(list, ",") {
		if o = strings.TrimRight(strings.TrimSpace(o), "/"); o != "" {
			allowed[strings.ToLower(o)] = true
		}
	}
	return func(origin string, r *http.Request) bool {
		if origin == "" || allowed[strings.ToLower(strings.TrimRight(origin, "/"))] {
			return true
		}
		host := strings.ToLower(r.Host)
		origin = strings.ToLower(origin)
		return origin == "http://"+host || origin == "https://"+host
	}
}

func (c *UPSSCPCommand) Execute(args []string) error {
	fs := flag.NewFlagSet("upsscp", flag.ExitOnError)
	c.AddFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	tlsCfg, err := c.tls.config()
	if err != nil {
		return err
	}
	events, closeEvents, err := c.events.open()
	if err != nil {
		return err
	}
	defer closeEvents()
	subscribers, err := parseMoveDestinations(c.subscribers)
	if err != nil {
		return fmt.Errorf("-subscriber: %w", err)
	}
	if c.origins != "" && c.web.address == "" {
		return fmt.Errorf("-web-origin was given without -web")
	}

	svc := &network.UPSService{
		Store:         network.NewUPSMemoryStore(),
		Subscriptions: network.NewUPSMemorySubscriptions(),
		OnStateChange: func(_ context.Context, step *network.UPSStep, from, to network.UPSState) {
			fmt.Printf("  Step %s: %s -> %s\n", step.SOPInstanceUID, from, to)
		},
		OnEventReportError: func(_ context.Context, sub *network.UPSSubscription, event *network.UPSEvent, err error) {
			fmt.Printf("  Event %d of %s to %s not delivered: %v\n", event.EventTypeID, event.SOPInstanceUID, sub.ReceivingAE, err)
		},
		FallbackAEs: slices.Sorted(maps.Keys(subscribers)),
	}
	scp := network.NewSCP(network.SCPConfig{
		TLS:                  tlsCfg,
		Events:               events,
		AETitle:              c.aeTitles.primary(),
		AETitles:             c.aeTitles.others(),
		Port:                 c.port,
		BindAddress:          bindHost(c.bind),
		Admit:                c.allow.admission(printRefusal),
		CommitmentRequestors: subscribers,
	})
	scp.SetHandler(&network.UPSHandler{Service: svc})
	// UPS Event too: a subscriber may associate on it to hear events on
	// its own association; this SCP sends them on one it opens.
	scp.SetSupportedAbstractSyntaxes([]string{network.VerificationSOPClassUID,
		network.UnifiedProcedureStepPushUID, network.UnifiedProcedureStepPullUID,
		network.UnifiedProcedureStepWatchUID, network.UnifiedProcedureStepQueryUID,
		network.UnifiedProcedureStepEventUID})
	svc.Notifier = scp

	webURL, webNote := "", ""
	if c.web.address != "" {
		address, token, err := c.web.resolve()
		if err != nil {
			return err
		}
		worklist := dicomweb.NewWorklist(svc, dicomweb.WorklistOptions{OriginAllowed: originAllowed(c.origins)})
		// A subscriber with a notification connection open hears over it;
		// any other by N-EVENT-REPORT (PS3.4 CC.2.4.3).
		svc.Notifier = network.UPSNotifiers{worklist, scp}
		url, stopWeb, err := serveHandler(address, guardedWeb(worklist, nil, token, func(line string) { fmt.Println(line) }), tlsCfg)
		if err != nil {
			return err
		}
		defer stopWeb()
		// Before the server stops: it does not close a connection it has
		// handed to a WebSocket.
		defer func() { _ = worklist.Close() }()
		webURL = url
		if token != "" {
			webNote = " (bearer token required)"
		}
	} else if c.web.token != "" {
		return fmt.Errorf("-web-token was given without -web")
	}

	// The SCP Status Change Events of PS3.4 CC.2.4.3: RESTARTED is owed at
	// each start ("shall"), GOING DOWN allowed before a stop ("may"). Both
	// lists are held in memory, so a start has preserved neither.
	announce := func(status string) {
		actx, acancel := context.WithTimeout(context.Background(), scpStatusTimeout)
		defer acancel()
		if err := svc.ReportSCPStatus(actx, network.UPSSCPStatusChange{
			SCPStatus:              status,
			SubscriptionListStatus: network.UPSListColdStart,
			UPSListStatus:          network.UPSListColdStart,
		}); err != nil {
			fmt.Printf("  SCP Status Change %s not sent: %v\n", status, err)
		}
	}
	ctx, cancel := scpShutdownContextAfter(scp, func() { announce(network.UPSSCPGoingDown) })
	defer cancel()
	ln, err := net.Listen("tcp", net.JoinHostPort(strings.Trim(bindHost(c.bind), "[]"), strconv.Itoa(c.port)))
	if err != nil {
		return err
	}
	fmt.Printf("Starting DICOM UPS SCP\n")
	fmt.Printf("  AE Title:  %s\n", c.aeTitles.describe())
	fmt.Printf("  Port:      %d\n", c.port)
	printBind("Address:   ", c.bind)
	if allowed := c.allow.describe(); allowed != "" {
		fmt.Printf("  Allow:     %s\n", allowed)
	}
	fmt.Printf("  Services:  Verification, UPS Push, Pull, Watch, Query\n")
	if webURL != "" {
		fmt.Printf("  UPS-RS:    %s/workitems, events at %s/subscribers/{AE}%s\n", webURL, webURL, webNote)
	}
	fmt.Println("Listening for associations... (Ctrl+C to stop)")
	go announce(network.UPSSCPRestarted)
	if err := scp.Serve(ctx, ln); err != nil && ctx.Err() == nil {
		return err
	}
	return nil
}

// scpStatusTimeout bounds the sending of one SCP Status Change Event to all
// its receivers, so that an unreachable AE neither holds a stop nor
// outlasts it.
const scpStatusTimeout = 10 * time.Second
