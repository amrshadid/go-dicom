package cli

import (
	"context"
	"flag"
	"fmt"
	"time"

	"github.com/amrshadid/go-dicom/network"
)

// EchoSCUCommand implements the echoscu CLI command.
type EchoSCUCommand struct {
	tls       tlsFlags
	identity  identityFlags
	events    eventsFlag
	callingAE string
	calledAE  string
	timeout   int
}

func (c *EchoSCUCommand) Name() string        { return "echoscu" }
func (c *EchoSCUCommand) Description() string { return "DICOM Echo SCU (verification)" }

func (c *EchoSCUCommand) AddFlags(fs *flag.FlagSet) {
	addClientTLSFlags(fs, &c.tls)
	c.identity.add(fs)
	c.events.add(fs)
	fs.StringVar(&c.callingAE, "aet", "ECHOSCU", "Calling AE title")
	fs.StringVar(&c.calledAE, "aec", "ANY-SCP", "Called AE title: the peer's own AE title. "+
		"Many servers, go-dicom's among them, refuse any other, ANY-SCP included")
	fs.IntVar(&c.timeout, "timeout", 30, "Connection timeout in seconds")
}

func (c *EchoSCUCommand) Execute(args []string) error {
	fs := flag.NewFlagSet("echoscu", flag.ExitOnError)
	c.AddFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	tlsCfg, err := c.tls.config()
	if err != nil {
		return err
	}
	userIdentity, err := c.identity.negotiation()
	if err != nil {
		return err
	}
	events, closeEvents, err := c.events.open()
	if err != nil {
		return err
	}
	defer closeEvents()

	if fs.NArg() < 1 {
		return fmt.Errorf("usage: echoscu [options] host:port")
	}

	address := fs.Arg(0)

	scu := network.NewSCU(network.SCUConfig{
		ExtendedNegotiation: extendedNegotiation(userIdentity),
		TLS:                 tlsCfg,
		Events:              events,
		CallingAE:           c.callingAE,
		CalledAE:            c.calledAE,
		Address:             address,
		Network: network.NetworkConfig{
			NetworkTimeout: time.Duration(c.timeout) * time.Second,
		},
	})

	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(c.timeout)*time.Second)
	defer cancel()

	fmt.Printf("Requesting Association with %s (AE: %s)\n", address, c.calledAE)

	if err := scu.Associate(ctx, network.DefaultVerificationContexts()); err != nil {
		return fmt.Errorf("association failed: %w", err)
	}
	if err := checkIdentityResponse(userIdentity, scu); err != nil {
		_ = scu.Abort(ctx)
		return err
	}
	defer func() { _ = scu.Release(ctx) }()

	fmt.Println("Association accepted")
	fmt.Println("Sending C-ECHO...")

	if err := scu.Echo(ctx); err != nil {
		return fmt.Errorf("C-ECHO failed: %w", err)
	}

	fmt.Println("C-ECHO response: Success (0x0000)")
	fmt.Println("Releasing Association")

	return nil
}
