package cli

import (
	"context"
	"flag"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/amrshadid/go-dicom/dcmstore"
	"github.com/amrshadid/go-dicom/network"
)

// QRSCPCommand implements the qrscp CLI command — a combined Verification,
// Storage, and Query/Retrieve SCP. Equivalent to pynetdicom's qrscp.
type QRSCPCommand struct {
	tls       tlsFlags
	events    eventsFlag
	access    accessFlags
	accept    acceptUnknownFlags
	web       webServeFlags
	aeTitles  aeTitlesFlag
	port      int
	bind      string
	outputDir string
	moveDests string
	// tlsOutbound puts the associations qrscp opens itself on TLS too.
	tlsOutbound bool
	// maxOps is how many operations of one association run at once.
	maxOps int
	// viewInstances and viewCacheBytes are the store's ViewLimits: zero
	// keeps dcmstore's defaults, -1 removes the bound.
	viewInstances  int
	viewCacheBytes int64
}

func (c *QRSCPCommand) Name() string        { return "qrscp" }
func (c *QRSCPCommand) Description() string { return "DICOM Query/Retrieve SCP (store + find + move)" }

func (c *QRSCPCommand) AddFlags(fs *flag.FlagSet) {
	addServerTLSFlags(fs, &c.tls)
	c.events.add(fs)
	c.access.add(fs)
	c.accept.add(fs)
	c.web.add(fs)
	c.aeTitles = newAETitles("QRSCP")
	c.aeTitles.add(fs)
	fs.IntVar(&c.port, "port", 11112, "Listen port")
	addBindFlag(fs, &c.bind)
	fs.StringVar(&c.outputDir, "output", "./received", "Storage directory for received instances")
	fs.StringVar(&c.moveDests, "move-dest", "",
		"C-MOVE destinations as AETITLE=host:port, comma separated (e.g. DEST=127.0.0.1:11113)")
	fs.IntVar(&c.maxOps, "max-ops", 1,
		"Operations of one association performed at once (C-FIND, C-MOVE, C-ECHO concurrently; C-GET alone); "+
			"the window agreed with a requestor is lowered to it")
	fs.IntVar(&c.viewInstances, "view-instances", 0,
		fmt.Sprintf("Instance headers one C-FIND, C-MOVE or C-GET in the Enhanced or Classic view may read; "+
			"past it the request is refused Out of Resources, asking for a patient or a study (0: %d, -1: no limit)",
			dcmstore.DefaultViewInstances))
	fs.Int64Var(&c.viewCacheBytes, "view-cache-bytes", 0,
		fmt.Sprintf("Bytes of headers the views kept, and one request, may hold (0: %d, 256 MiB; -1: no limit)",
			dcmstore.DefaultViewCacheBytes))
	fs.BoolVar(&c.tlsOutbound, "tls-outbound", false,
		"Open C-MOVE and storage commitment associations over TLS too, presenting -tls-cert "+
			"(which must then allow client authentication) and verifying against -tls-ca")
}

// openStore opens the store at -output with the view limits of the flags.
func (c *QRSCPCommand) openStore() (*dcmstore.Store, error) {
	store, err := dcmstore.Open(c.outputDir)
	if err != nil {
		return nil, fmt.Errorf("opening the store at %s: %w", c.outputDir, err)
	}
	store.SetViewLimits(dcmstore.ViewLimits{Instances: c.viewInstances, CacheBytes: c.viewCacheBytes})
	return store, nil
}

// parseMoveDestinations turns the -move-dest flag into an AE title to address
// map. A C-MOVE names its destination only by AE title, so without this there
// is nowhere to send the instances.
func parseMoveDestinations(spec string) (map[string]string, error) {
	dests := make(map[string]string)
	if spec == "" {
		return dests, nil
	}
	for _, entry := range strings.Split(spec, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		aeTitle, address, found := strings.Cut(entry, "=")
		if !found || aeTitle == "" || address == "" {
			return nil, fmt.Errorf("invalid -move-dest entry %q, want AETITLE=host:port", entry)
		}
		dests[strings.TrimSpace(aeTitle)] = strings.TrimSpace(address)
	}
	return dests, nil
}

func (c *QRSCPCommand) Execute(args []string) error {
	fs := flag.NewFlagSet("qrscp", flag.ExitOnError)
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
	// The peers qrscp calls are verified against the same CA its clients are,
	// and see the same certificate.
	var outboundTLS *network.TLSConfig
	if c.tlsOutbound {
		if tlsCfg == nil {
			return fmt.Errorf("-tls-outbound needs -tls")
		}
		outboundTLS = &network.TLSConfig{CertFile: tlsCfg.CertFile, KeyFile: tlsCfg.KeyFile, CAFile: tlsCfg.CAFile}
	}

	// The store writes the instances, indexes them, and answers the queries.
	//
	// This used to be an in-memory map with a C-FIND that returned one empty
	// identifier per stored instance and a C-GET that returned every instance it
	// held whatever was asked for — so a request for one study retrieved the whole
	// store. The instances were never written to disk at all: -output created a
	// directory and nothing was put in it.
	store, err := c.openStore()
	if err != nil {
		return err
	}
	// The store holds a lock on the directory until it is closed: a qrscp
	// run again in this process on the same -output was refused
	// (dcmstore.ErrLocked) while nothing served it.
	defer func() { _ = store.Close() }()

	moveDests, err := parseMoveDestinations(c.moveDests)
	if err != nil {
		return err
	}

	// The same store over HTTP, when asked. Started before the DIMSE side
	// so that an address that cannot be listened on stops the command.
	webURL, wadoURL := "", ""
	if c.web.address != "" {
		address, token, err := c.web.resolve()
		if err != nil {
			return err
		}
		url, stopWeb, err := serveWeb(address, token, store, tlsCfg, func(line string) { fmt.Println(line) })
		if err != nil {
			return err
		}
		defer stopWeb()
		webURL = url
		wadoURL = strings.TrimSuffix(url, webPrefix) + wadoPath
		if token != "" {
			webURL += " (bearer token required)"
			wadoURL += " (bearer token required)"
		}
	} else if c.web.token != "" {
		return fmt.Errorf("-web-token was given without -web")
	}

	cfg := network.SCPConfig{
		TLS:              tlsCfg,
		Events:           events,
		OutboundTLS:      outboundTLS,
		AETitle:          c.aeTitles.primary(),
		AETitles:         c.aeTitles.others(),
		Port:             c.port,
		BindAddress:      bindHost(c.bind),
		MoveDestinations: moveDests,
		// What the archive's matching and retrieval do, agreed to when
		// asked: see dcmstore.QueryNegotiation and RetrieveNegotiation.
		AnswerSOPClassExtended: network.AnswerQueryRetrieveNegotiation(dcmstore.QueryNegotiation(),
			dcmstore.RetrieveNegotiation()),
		MaxOperationsPerformed: c.maxOps,
	}
	c.accept.apply(&cfg)
	if err := c.access.apply(&cfg); err != nil {
		return err
	}
	scp := network.NewSCP(cfg)

	handler := dcmstore.NewHandler(store)
	handler.OnStored = func(ctx context.Context, inst *dcmstore.Instance) error {
		fmt.Printf("  Stored: %s -> %s\n", inst.SOPInstanceUID, inst.Path)
		// The path is the store's own, made from a UID it has already checked.
		kept := filepath.Join(c.outputDir, inst.Path)
		c.events.stored(ctx, inst.SOPClassUID, inst.SOPInstanceUID, kept)
		return nil
	}
	scp.SetHandler(handler)

	// Verification, every storage class, the query/retrieve models and Storage
	// Commitment, which the store answers. Worklist
	// is added on top, since the store does not serve it but a caller may have
	// their own handler for it on the same port.
	abstractSyntaxes := dcmstore.SupportedSOPClasses()
	abstractSyntaxes = append(abstractSyntaxes, network.AllWorklistSOPClassUIDs()...)
	scp.SetSupportedAbstractSyntaxes(abstractSyntaxes)

	// Compressed pixel data included: the store keeps an instance as it arrives and
	// serves it back unchanged, so it does not need to decode one to hold it.
	scp.SetSupportedTransferSyntaxes(dcmstore.SupportedTransferSyntaxes())

	ctx, cancel := scpShutdownContext(scp)
	defer cancel()

	fmt.Printf("Starting DICOM Query/Retrieve SCP\n")
	fmt.Printf("  AE Title:  %s\n", c.aeTitles.describe())
	fmt.Printf("  Port:      %d\n", c.port)
	printBind("Address:   ", c.bind)
	fmt.Printf("  Storage:   %s\n", c.outputDir)
	c.access.print(11)
	if accepted := c.accept.describe(); accepted != "" {
		fmt.Printf("  Accept:    %s\n", accepted)
	}
	fmt.Printf("  Indexed:   %d instance(s) already present\n", store.Count())
	fmt.Printf("  Services:  Verification, Storage, Query/Retrieve, Storage Commitment\n")
	fmt.Printf("  SOP Classes: %d\n", len(abstractSyntaxes))
	if webURL != "" {
		fmt.Printf("  DICOMweb:  %s\n", webURL)
		fmt.Printf("  WADO-URI:  %s\n", wadoURL)
	}
	fmt.Println("Listening for associations... (Ctrl+C to stop)")

	if err := scp.ListenAndServe(ctx); err != nil && ctx.Err() == nil {
		return err
	}

	fmt.Printf("Stored %d instance(s)\n", store.Count())
	return nil
}
