//go:build !windows

package cli

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/tag"
)

// zeroSource is a ValueSource of n zero bytes.
type zeroSource int64

func (z zeroSource) Len() int64 { return int64(z) }
func (z zeroSource) Open() (io.ReadCloser, error) {
	return io.NopCloser(io.LimitReader(zeroReader{}, int64(z))), nil
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

// TestCtrlCDuringAWriteLeavesNoFile interrupts modify while it writes an
// image of 512 MiB. Killed where it stood, as it was, it left part of the
// file at the output path, which passes for a whole one. The write now
// stops on the interrupt and the partial file is removed; the program then
// ends by SIGINT as before, printing nothing.
func TestCtrlCDuringAWriteLeavesNoFile(t *testing.T) {
	if testing.Short() {
		t.Skip("writes 1 GB")
	}
	binary := buildCLI(t)
	dir := t.TempDir()
	in, out := filepath.Join(dir, "in.dcm"), filepath.Join(dir, "out.dcm")

	ds := dataset.NewDataset()
	for _, e := range []*dataelem.DataElement{
		dataelem.NewDataElement(tag.New(0x0008, 0x0016), dataelem.UI, []byte("1.2.840.10008.5.1.4.1.1.7\x00")),
		dataelem.NewDataElement(tag.New(0x0008, 0x0018), dataelem.UI, []byte("1.2.3.4\x00")),
		dataelem.NewDataElement(tag.New(0x7FE0, 0x0010), dataelem.OB, zeroSource(512<<20)),
	} {
		if err := ds.Add(e); err != nil {
			t.Fatal(err)
		}
	}
	if err := filewriter.WriteFile(context.Background(), in, nil, ds, filewriter.WriteOptions{}); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	cmd := exec.Command(binary, "modify", "-new-uid", in, out)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()

	// Interrupted once the output exists and holds something, so the
	// interrupt falls inside the write.
	deadline := time.Now().Add(30 * time.Second)
	for {
		if info, err := os.Stat(out); err == nil && info.Size() > 0 {
			break
		}
		select {
		case err := <-exited:
			t.Fatalf("modify ended before its output appeared: %v\n%s", err, stderr.String())
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("the output did not appear within 30s")
		}
		time.Sleep(time.Millisecond)
	}
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	select {
	case <-exited:
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("modify did not end within 10s of the interrupt")
	}

	status, _ := cmd.ProcessState.Sys().(syscall.WaitStatus)
	if cmd.ProcessState.Success() {
		t.Skip("the write finished before the interrupt reached it")
	}
	if !status.Signaled() || status.Signal() != syscall.SIGINT {
		t.Errorf("modify ended with %v, want ended by SIGINT", cmd.ProcessState)
	}
	if info, err := os.Stat(out); err == nil {
		// The interrupt may come after the last byte, when the file is
		// whole and staying is right.
		if df, err := filereader.ReadFile(context.Background(), out, filereader.ReadOptions{SkipBulkData: true}); err == nil &&
			!df.Truncated && len(df.DataElements) > 0 && df.DataElements[len(df.DataElements)-1].Length == 512<<20 {
			t.Skip("the interrupt came after the write was done")
		}
		t.Errorf("a partial output was left: %d bytes", info.Size())
	}
	if stdout.Len() != 0 || stderr.Len() != 0 {
		t.Errorf("printed %q, %q; want nothing", stdout.String(), stderr.String())
	}
}
