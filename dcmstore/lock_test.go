package dcmstore

import (
	"bufio"
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"testing"
)

// A second Open of a directory a Store holds is refused with a *LockedError
// matching ErrLocked; Close releases it, and the directory opens again.
func TestASecondOpenIsRefusedUntilClose(t *testing.T) {
	if runtime.GOOS == "plan9" || runtime.GOOS == "js" || runtime.GOOS == "wasip1" {
		t.Skip("no file lock on this platform")
	}
	dir := t.TempDir()
	first, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Open(dir)
	var locked *LockedError
	if err == nil || !errors.Is(err, ErrLocked) || !errors.As(err, &locked) || locked.Dir != dir {
		if second != nil {
			_ = second.Close()
		}
		t.Fatalf("the second Open: %v, want a *LockedError for %s", err, dir)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := first.Close(); err != nil {
		t.Errorf("a second Close: %v", err)
	}
	third, err := Open(dir)
	if err != nil {
		t.Fatalf("Open after Close: %v", err)
	}
	_ = third.Close()
}

// After Close a Store refuses changes with ErrClosed and still answers
// from what it holds.
func TestAClosedStoreRefusesChanges(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := store.Store(ctx, generated(1)); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Store(ctx, generated(2)); !errors.Is(err, ErrClosed) {
		t.Errorf("Store after Close: %v, want ErrClosed", err)
	}
	if err := store.Remove(uidOf(1)); !errors.Is(err, ErrClosed) {
		t.Errorf("Remove after Close: %v, want ErrClosed", err)
	}
	if err := store.Rebuild(ctx); !errors.Is(err, ErrClosed) {
		t.Errorf("Rebuild after Close: %v, want ErrClosed", err)
	}
	if _, ok := store.Instance(uidOf(1)); !ok {
		t.Error("a closed store no longer answers for what it holds")
	}
}

// The lock holds across processes, and a process that ends without closing
// its Store, as a crash does, leaves no stale lock: the system releases it.
func TestTheLockHoldsAcrossProcessesAndDiesWithThem(t *testing.T) {
	if runtime.GOOS == "plan9" || runtime.GOOS == "js" || runtime.GOOS == "wasip1" {
		t.Skip("no file lock on this platform")
	}
	if os.Getenv("GODICOM_DCMSTORE_LOCK_HOLDER") != "" {
		return
	}
	dir := t.TempDir()
	child := exec.Command(os.Args[0], "-test.run=^TestLockHolderProcess$")
	child.Env = append(os.Environ(), "GODICOM_DCMSTORE_LOCK_HOLDER="+dir)
	stdout, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = child.Process.Kill(); _ = child.Wait() }()
	lines := bufio.NewScanner(stdout)
	ready := false
	for lines.Scan() {
		if lines.Text() == "locked" {
			ready = true
			break
		}
	}
	if !ready {
		t.Fatal("the child process did not open the store")
	}

	if store, err := Open(dir); !errors.Is(err, ErrLocked) {
		if store != nil {
			_ = store.Close()
		}
		t.Fatalf("Open while another process holds the store: %v, want ErrLocked", err)
	}

	// Killed, not closed: the lock goes with the process.
	_ = child.Process.Kill()
	_ = child.Wait()
	store, err := Open(dir)
	if err != nil {
		t.Fatalf("Open after the holder was killed: %v", err)
	}
	_ = store.Close()
}

// TestLockHolderProcess is the child of the test above: it opens the store
// it is given, says so, and waits to be killed.
func TestLockHolderProcess(t *testing.T) {
	dir := os.Getenv("GODICOM_DCMSTORE_LOCK_HOLDER")
	if dir == "" {
		t.Skip("run by TestTheLockHoldsAcrossProcessesAndDiesWithThem")
	}
	if _, err := Open(dir); err != nil {
		t.Fatal(err)
	}
	_, _ = os.Stdout.WriteString("locked\n")
	select {}
}
