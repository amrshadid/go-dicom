package cli

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/amrshadid/go-dicom/network"
)

// EchoSCPCommand implements the echoscp CLI command.
type EchoSCPCommand struct {
	tls     tlsFlags
	events  eventsFlag
	aeTitle string
	port    int
	bind    string
}

func (c *EchoSCPCommand) Name() string        { return "echoscp" }
func (c *EchoSCPCommand) Description() string { return "DICOM Echo SCP (verification server)" }

func (c *EchoSCPCommand) AddFlags(fs *flag.FlagSet) {
	addServerTLSFlags(fs, &c.tls)
	c.events.add(fs)
	fs.StringVar(&c.aeTitle, "aet", "ECHOSCP", "AE title")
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

	scp := network.NewSCP(network.SCPConfig{
		TLS:         tlsCfg,
		Events:      events,
		AETitle:     c.aeTitle,
		Port:        c.port,
		BindAddress: bindHost(c.bind),
	})
	scp.SetHandler(&network.EchoHandler{})
	scp.SetSupportedAbstractSyntaxes([]string{network.VerificationSOPClassUID})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigCh
		fmt.Println("\nShutting down...")
		cancel()
		scp.Close()
	}()

	fmt.Printf("Starting DICOM Echo SCP\n")
	fmt.Printf("  AE Title: %s\n", c.aeTitle)
	fmt.Printf("  Port:     %d\n", c.port)
	printBind("Address:  ", c.bind)
	fmt.Println("Listening for verification requests... (Ctrl+C to stop)")

	if err := scp.ListenAndServe(ctx); err != nil && ctx.Err() == nil {
		return err
	}
	return nil
}
