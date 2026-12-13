package cli

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/network"
)

// TestServerCommandsShowTheirLimits: each server command offers the bounds
// a server keeps against its peers, with the library's defaults named.
func TestServerCommandsShowTheirLimits(t *testing.T) {
	binary := buildCLI(t)
	for _, command := range []string{"echoscp", "storescp", "qrscp", "wlmscp", "upsscp"} {
		out, _ := exec.Command(binary, command, "-h").CombinedOutput()
		for _, want := range []string{"-max-associations", "-max-dataset-size", "-write-timeout", "0: 32", "0: 2147483648", "0: 1m0s"} {
			if !strings.Contains(string(out), want) {
				t.Errorf("%s -h does not show %q:\n%s", command, want, out)
			}
		}
	}
}

// TestMaxAssociationsFlagBoundsTheServer: -max-associations 1 has storescp
// refuse a second caller while the first is held, as a full server does.
func TestMaxAssociationsFlagBoundsTheServer(t *testing.T) {
	binary := buildCLI(t)
	address, out := startAllowServer(t, binary, "storescp", "-aet", "ARCHIVE", "-bind", "127.0.0.1", "-max-associations", "1")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	// The probe that found the port listening held the one slot until the
	// server saw it close; the first caller may meet it, and tries again.
	var first *network.SCU
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		first = network.NewSCU(network.SCUConfig{CallingAE: "ONE", CalledAE: "ARCHIVE", Address: address})
		err := first.Associate(ctx, network.DefaultVerificationContexts())
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("first association: %v\n%s", err, out.String())
		}
	}
	defer func() { _ = first.Release(context.Background()) }()
	second := network.NewSCU(network.SCUConfig{CallingAE: "TWO", CalledAE: "ARCHIVE", Address: address})
	err := second.Associate(ctx, network.DefaultVerificationContexts())
	var rj *network.AssociationError
	if !errors.As(err, &rj) || rj.Result != network.RJResultRejectedTransient {
		if err == nil {
			_ = second.Release(ctx)
		}
		t.Errorf("a second caller with -max-associations 1: %v, want rejected-transient", err)
	}
}
