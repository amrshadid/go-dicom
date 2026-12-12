package cli

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/amrshadid/go-dicom/network"
)

// The commands that read and write files stop on Ctrl-C through a context
// rather than by being killed where they stand. Killed in the middle of a
// write, a command left a partial file at its output path, which passes for
// a whole one to whatever reads it next; canceled, the write returns, the
// command removes what it wrote, and the program then ends by the interrupt
// as it always did, with the same exit status and nothing more printed.
//
// The network commands handle the interrupt otherwise, through
// scpShutdownContext, to let their associations finish, and never ask for
// this context, so nothing of it is set up for them.

var (
	interruptOnce sync.Once
	interruptCtx  context.Context
	interrupted   atomic.Bool
)

// interruptGrace is how long a command has, after Ctrl-C, to notice: one
// busy in a step that does not look at the context is ended by the
// interrupt once it passes, as it would have been at once before.
const interruptGrace = time.Second

// fileContext is the context Ctrl-C cancels, for a command's reads and
// writes. The interrupt is taken from the default handler the first time
// it is asked for.
func fileContext() context.Context {
	interruptOnce.Do(func() {
		ctx, cancel := context.WithCancel(context.Background())
		interruptCtx = ctx
		signals := make(chan os.Signal, 1)
		signal.Notify(signals, os.Interrupt)
		go func() {
			<-signals
			interrupted.Store(true)
			cancel()
			time.Sleep(interruptGrace)
			endByInterrupt()
		}()
	})
	return interruptCtx
}

// afterCommand ends the program by the interrupt when Ctrl-C canceled the
// command that just returned: what it had to clean up is cleaned up, and
// the program ends as an interrupted one does, not with an error about a
// canceled context.
func afterCommand() {
	if interrupted.Load() {
		endByInterrupt()
	}
}

// endByInterrupt gives the interrupt back to the default handler and sends
// it again, which ends the program as Ctrl-C does. Where a process cannot
// send itself one, it exits with 130, the status a shell gives a program
// ended by SIGINT.
func endByInterrupt() {
	signal.Reset(os.Interrupt)
	if self, err := os.FindProcess(os.Getpid()); err == nil && self.Signal(os.Interrupt) == nil {
		time.Sleep(interruptGrace)
	}
	os.Exit(130)
}

// scpShutdownContext is the context a network command serves under (echoscp,
// storescp, qrscp, wlmscp). At the first SIGINT or SIGTERM it prints
// "Shutting down..." and drains scp (network.SCP.Shutdown): no new
// association is taken, and an operation in progress, a C-STORE arriving,
// finishes and is answered before its association is ended, within
// scpDrainTimeout. A second signal ends everything at once.
func scpShutdownContext(scp *network.SCP) (context.Context, context.CancelFunc) {
	return scpShutdownContextAfter(scp, nil)
}

// scpDrainTimeout bounds the drain a signal starts: an operation still
// running past it is aborted (network.ShutdownError).
var scpDrainTimeout = 30 * time.Second

// scpShutdownContextAfter is scpShutdownContext with a step run after
// "Shutting down..." and before scp is drained, while it can still reach its
// peers: upsscp sends its SCP Status Change Event there (PS3.4 CC.2.4.3).
func scpShutdownContextAfter(scp *network.SCP, before func()) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.Background())
	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		select {
		case <-sigCh:
		case <-ctx.Done():
			signal.Stop(sigCh)
			return
		}
		fmt.Println("\nShutting down...")
		if before != nil {
			before()
		}
		drainCtx, stopDrain := context.WithTimeout(context.Background(), scpDrainTimeout)
		go func() {
			select {
			case <-sigCh:
				stopDrain() // a second signal: abort what is left now
			case <-drainCtx.Done():
			}
		}()
		if err := scp.Shutdown(drainCtx); err != nil {
			fmt.Fprintf(os.Stderr, "Shutdown: %v\n", err)
		}
		stopDrain()
		signal.Stop(sigCh)
		cancel()
	}()
	return ctx, cancel
}
