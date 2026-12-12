package cli

import (
	"flag"
	"fmt"

	"github.com/amrshadid/go-dicom/network"
)

// EchoSCPCommand implements the echoscp CLI command.
type EchoSCPCommand struct {
	tls      tlsFlags
	events   eventsFlag
	access   accessFlags
	aeTitles aeTitlesFlag
	port     int
	bind     string
}

func (c *EchoSCPCommand) Name() string        { return "echoscp" }
func (c *EchoSCPCommand) Description() string { return "DICOM Echo SCP (verification server)" }

func (c *EchoSCPCommand) AddFlags(fs *flag.FlagSet) {
	addServerTLSFlags(fs, &c.tls)
	c.events.add(fs)
	c.access.add(fs)
	c.aeTitles = newAETitles("ECHOSCP")
	c.aeTitles.add(fs)
	fs.IntVar(&c.port, "port", 11112, "Listen port")
	addBindFlag(fs, &c.bind)
}

func (c *EchoSCPCommand) Execute(args []string) error {
	fs := flag.NewFlagSet("echoscp", flag.ExitOnError)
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

	cfg := network.SCPConfig{
		TLS:         tlsCfg,
		Events:      events,
		AETitle:     c.aeTitles.primary(),
		AETitles:    c.aeTitles.others(),
		Port:        c.port,
		BindAddress: bindHost(c.bind),
	}
	if err := c.access.apply(&cfg); err != nil {
		return err
	}
	scp := network.NewSCP(cfg)
	scp.SetHandler(&network.EchoHandler{})
	scp.SetSupportedAbstractSyntaxes([]string{network.VerificationSOPClassUID})

	ctx, cancel := scpShutdownContext(scp)
	defer cancel()

	fmt.Printf("Starting DICOM Echo SCP\n")
	fmt.Printf("  AE Title: %s\n", c.aeTitles.describe())
	fmt.Printf("  Port:     %d\n", c.port)
	printBind("Address:  ", c.bind)
	c.access.print(10)
	fmt.Println("Listening for verification requests... (Ctrl+C to stop)")

	if err := scp.ListenAndServe(ctx); err != nil && ctx.Err() == nil {
		return err
	}
	return nil
}
