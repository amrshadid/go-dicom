package network

import (
	"io"
	"log/slog"
	"sync"
	"testing"

	"github.com/amrshadid/go-dicom/config"
)

// TestDefaultLoggerReadsTheGlobalLoggerSafely proves the package logger reads
// config's logger through its lock. It read the variable directly, so a
// program calling config.SetLogger while the network layer logged was a data
// race; under -race this test reported it.
func TestDefaultLoggerReadsTheGlobalLoggerSafely(t *testing.T) {
	previous := config.GetLogger()
	t.Cleanup(func() { config.SetLogger(previous) })

	logger := NewLogger(LogLevelDebug, nil)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			config.SetLogger(slog.New(slog.NewTextHandler(io.Discard, nil)))
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			logger.Warn("message %d", i)
		}
	}()
	wg.Wait()
}
