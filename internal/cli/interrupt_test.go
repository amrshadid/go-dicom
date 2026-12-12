//go:build !windows

package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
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

// TestCtrlCDuringAWriteLeavesNoFile interrupts modify while it writes.
// Killed where it stood, a command left part of the file behind, which
// passes for a whole one. The write now stops on the interrupt, nothing is
// left at the output path and the temporary file is removed; the program
// then ends by SIGINT as before, printing nothing.
//
// The output goes to a temporary file renamed into place at the end
// (filewriter.WriteFile), so the interrupt is sent once that file holds
// something. The test waited for the output path itself, which appears only
// after the write, and so never ran; a write that finishes before the signal
// lands is tried again, and the test fails if none of the tries is caught.
func TestCtrlCDuringAWriteLeavesNoFile(t *testing.T) {
	if testing.Short() {
		t.Skip("writes 1 GB")
	}
	binary := buildCLI(t)
	dir := t.TempDir()
	in := filepath.Join(dir, "in.dcm")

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

	for try := range 5 {
		out := filepath.Join(dir, fmt.Sprintf("out%d.dcm", try))
		if interruptWrite(t, binary, in, out) {
			return
		}
	}
	t.Fatal("every write finished before the interrupt reached it")
}

// interruptWrite runs modify from in to out, interrupts it once its
// temporary file holds something and checks what it leaves. It reports
// false when the write was done before the interrupt came.
func interruptWrite(t *testing.T, binary, in, out string) bool {
	t.Helper()
	var stdout, stderr bytes.Buffer
	cmd := exec.Command(binary, "modify", "-new-uid", in, out)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()

	temporary := filepath.Join(filepath.Dir(out), "."+filepath.Base(out)+".*.tmp")
	deadline := time.Now().Add(30 * time.Second)
	for writing := false; !writing; {
		select {
		case err := <-exited:
			if err == nil {
				return false
			}
			t.Fatalf("modify failed: %v\n%s", err, stderr.String())
		default:
		}
		if names, _ := filepath.Glob(temporary); len(names) == 1 {
			if info, err := os.Stat(names[0]); err == nil && info.Size() > 0 {
				writing = true
			}
		}
		if time.Now().After(deadline) {
			_ = cmd.Process.Kill()
			t.Fatal("no temporary output appeared within 30s")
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
	if cmd.ProcessState.Success() {
		_ = os.Remove(out)
		return false
	}

	status, _ := cmd.ProcessState.Sys().(syscall.WaitStatus)
	if !status.Signaled() || status.Signal() != syscall.SIGINT {
		t.Errorf("modify ended with %v, want ended by SIGINT", cmd.ProcessState)
	}
	if _, err := os.Stat(out); err == nil {
		t.Error("a file was left at the output path")
	}
	if names, _ := filepath.Glob(temporary); len(names) != 0 {
		t.Errorf("the temporary output was left: %v", names)
	}
	if stdout.Len() != 0 || stderr.Len() != 0 {
		t.Errorf("printed %q, %q; want nothing", stdout.String(), stderr.String())
	}
	return true
}
