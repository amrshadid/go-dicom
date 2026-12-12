package cli

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/tag"
)

var (
	tagPPSStatus            = tag.New(0x0040, 0x0252)
	tagPerformedSeriesSeq   = tag.New(0x0040, 0x0340)
	tagReferencedImageSeq   = tag.New(0x0008, 0x1140)
	tagReferencedSOPInstUID = tag.New(0x0008, 0x1155)
)

// TestMPPSFromDcm4che: dcm4che's mppsscu, given an image, reports the
// procedure that made it as an N-CREATE (IN PROGRESS) and an N-SET
// (COMPLETED) naming the image in the Performed Series Sequence (PS3.4
// F.7.2), and MPPSHandler keeps the step as dcm4che sent it.
func TestMPPSFromDcm4che(t *testing.T) {
	mppsscu := outsidetools.Dcm4che(t, "mppsscu")
	image := filepath.Join(outsidetools.PydicomData(t), "CT_small.dcm")
	store := network.NewMPPSMemoryStore()
	server, err := network.StartServer(context.Background(), network.SCPConfig{
		AETitle: "MPPSSCP", Port: 0, BindAddress: "127.0.0.1",
		AbstractSyntaxes: []string{network.VerificationSOPClassUID, network.ModalityPerformedProcedureStepUID},
	}, &network.MPPSHandler{Store: store})
	if err != nil {
		t.Fatalf("StartServer: %v", err)
	}
	defer server.Stop()

	out, err := exec.Command(mppsscu, "-c", "MPPSSCP@"+server.Addr(), image).CombinedOutput()
	if err != nil {
		t.Fatalf("dcm4che mppsscu: %v\n%s", err, out)
	}
	steps := store.Instances()
	if len(steps) != 1 {
		t.Fatalf("%d steps kept, want 1:\n%s", len(steps), out)
	}
	step := steps[0]
	if step.Status != network.MPPSCompleted || text(step.Attributes, tagPPSStatus) != "COMPLETED" {
		t.Fatalf("the step is %s (%q), want COMPLETED", step.Status, text(step.Attributes, tagPPSStatus))
	}
	want := text(readDataset(t, image), tag.New(0x0008, 0x0018))
	var named []string
	for _, series := range dsItems(step.Attributes, tagPerformedSeriesSeq) {
		for _, img := range dsItems(series, tagReferencedImageSeq) {
			named = append(named, text(img, tagReferencedSOPInstUID))
		}
	}
	if len(named) != 1 || named[0] != want {
		t.Fatalf("the Performed Series Sequence names %v, want [%s]", named, want)
	}
}

// TestMPPSToDcm4che: our mppsscu starts a step at dcm4che's mppsscp and
// completes it with a series and an image; mppsscp validates both requests
// (its default) and keeps the step as a file, which holds what was sent.
func TestMPPSToDcm4che(t *testing.T) {
	mppsscp := outsidetools.Dcm4che(t, "mppsscp")
	binary := buildCLI(t)
	dir := t.TempDir()
	port := freeTCPPort(t)
	scp := exec.Command(mppsscp, "-b", "MPPSSCP:"+port, "--directory", dir)
	scpOut := &syncBuffer{}
	scp.Stdout, scp.Stderr = scpOut, scpOut
	if err := scp.Start(); err != nil {
		t.Fatalf("start mppsscp: %v", err)
	}
	defer func() { _ = scp.Process.Kill(); _ = scp.Wait() }()
	address := "127.0.0.1:" + port
	waitListeningFor(t, address, scpOut, 60*time.Second)

	const step = "1.2.826.0.1.3680043.8.498.6000001"
	const series = "1.2.826.0.1.3680043.8.498.6000002"
	const image = "1.2.826.0.1.3680043.8.498.6000003"
	run := func(args ...string) string {
		t.Helper()
		out, err := exec.Command(binary, append(append([]string{"mppsscu", "-aec", "MPPSSCP"}, args...), address)...).CombinedOutput()
		if err != nil {
			t.Fatalf("mppsscu %v: %v\n%s\nmppsscp:\n%s", args, err, out, scpOut.String())
		}
		return string(out)
	}
	run("-uid", step, "-patient-name", "Roe^Richard", "-patient-id", "PID1001", "-accession", "ACC1001",
		"-modality", "CT", "-scheduled-step-id", "SPS1001", "-requested-procedure-id", "RP1001", "-description", "CT Head")
	if out := run("-complete", step, "-series", series, "-protocol", "Head routine",
		"-instance", network.CTImageStorageUID+":"+image); !strings.Contains(out, "is COMPLETED") {
		t.Fatalf("mppsscu -complete:\n%s", out)
	}

	path := filepath.Join(dir, step)
	if _, err := os.Stat(path); err != nil {
		entries, _ := os.ReadDir(dir)
		t.Fatalf("mppsscp kept no %s (%v); the directory holds %v\n%s", step, err, entries, scpOut.String())
	}
	kept := readDataset(t, path)
	if got := text(kept, tagPPSStatus); got != "COMPLETED" {
		t.Fatalf("mppsscp kept the step %q, want COMPLETED", got)
	}
	var named []string
	for _, s := range dsItems(kept, tagPerformedSeriesSeq) {
		for _, img := range dsItems(s, tagReferencedImageSeq) {
			named = append(named, text(img, tagReferencedSOPInstUID))
		}
	}
	if len(named) != 1 || named[0] != image {
		t.Fatalf("mppsscp kept the images %v, want [%s]", named, image)
	}
}

// waitListeningFor is waitListening with a bound of its own, for a server
// on the JVM, which starts slowly.
func waitListeningFor(t *testing.T, address string, out *syncBuffer, bound time.Duration) {
	t.Helper()
	deadline := time.Now().Add(bound)
	for {
		if conn, err := net.Dial("tcp", address); err == nil {
			_ = conn.Close()
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s never listened:\n%s", address, out.String())
		}
		time.Sleep(100 * time.Millisecond)
	}
}
