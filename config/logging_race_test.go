package config_test

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"

	"github.com/amrshadid/go-dicom/config"
)

// TestLoggerSettersAreSafeConcurrently changes the global logger and the
// debug flag while other goroutines read them through the package's
// functions. Run with -race: the setters wrote the package variables with no
// lock, so this was a data race.
func TestLoggerSettersAreSafeConcurrently(t *testing.T) {
	saved, savedDebug := config.GetLogger(), config.IsDebugging()
	t.Cleanup(func() {
		config.SetLogger(saved)
		if savedDebug != config.IsDebugging() {
			config.SetDebug(savedDebug, nil)
		}
	})

	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				config.SetLogger(quiet)
				config.SetDebug(j%2 == 0, io.Discard)
			}
		}()
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				if config.GetLogger() == nil || config.LoggerFromContext(context.Background()) == nil {
					t.Error("nil logger")
					return
				}
				_ = config.IsDebugging()
			}
		}()
	}
	wg.Wait()
}
