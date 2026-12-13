package cli

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/network"
)

// TestAETitlesFlagReadsAList: -aet takes a comma-separated list, is
// repeatable, replaces the default once given, trims the insignificant
// spaces, and refuses what is not an AE title.
func TestAETitlesFlagReadsAList(t *testing.T) {
	f := newAETitles("STORESCP")
	if f.primary() != "STORESCP" || len(f.others()) != 0 {
		t.Fatalf("default: %q %v", f.primary(), f.others())
	}
	for _, v := range []string{"ARCHIVE, ARCHIVE_QR", "DEPT_B"} {
		if err := f.Set(v); err != nil {
			t.Fatal(err)
		}
	}
	if f.primary() != "ARCHIVE" || strings.Join(f.others(), ",") != "ARCHIVE_QR,DEPT_B" {
		t.Errorf("read %q and %v", f.primary(), f.others())
	}
	for _, bad := range []string{"", "A,,B", strings.Repeat("X", 17), "A\\B"} {
		g := newAETitles("X")
		if err := g.Set(bad); err == nil {
			t.Errorf("-aet %q was accepted", bad)
		}
	}
}

// TestServersAnswerToEveryTitleOfAet: storescp and qrscp started with two
// titles answer to both, print both, and refuse a third
// called-AE-title-not-recognized (PS3.8 Table 9-21).
func TestServersAnswerToEveryTitleOfAet(t *testing.T) {
	binary := buildCLI(t)
	for _, command := range []string{"storescp", "qrscp"} {
		t.Run(command, func(t *testing.T) {
			address, output := startAllowServer(t, binary, command, "-aet", "ARCH,ARCH_QR", "-bind", "127.0.0.1")
			for _, called := range []string{"ARCH", "ARCH_QR"} {
				if err := echoCalling(address, called); err != nil {
					t.Errorf("calling %s: %v", called, err)
				}
			}
			assertRefusal(t, echoCalling(address, "OTHER"), network.RJReasonCalledAETitleNotRecognized)
			if !strings.Contains(output.String(), "ARCH, ARCH_QR") {
				t.Errorf("%s did not print both titles:\n%s", command, output.String())
			}
		})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, binary, "storescp", "-aet", "A\\B").CombinedOutput()
	if err == nil || !strings.Contains(string(out), "-aet") {
		t.Errorf("storescp started with a title that is not one: %v\n%s", err, out)
	}
}

// echoCalling associates calling calledAE and sends a C-ECHO.
func echoCalling(address, calledAE string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	scu := network.NewSCU(network.SCUConfig{CallingAE: "CALLER", CalledAE: calledAE, Address: address})
	if err := scu.Associate(ctx, network.DefaultVerificationContexts()); err != nil {
		return err
	}
	defer func() { _ = scu.Release(ctx) }()
	return scu.Echo(ctx)
}
