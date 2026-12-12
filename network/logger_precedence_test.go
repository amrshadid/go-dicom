package network

import (
	"context"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/config"
)

// echoSeesLogger answers C-ECHO and keeps the logger its context carries.
type echoSeesLogger struct {
	BaseHandler
	seen atomic.Pointer[slog.Logger]
}

func (h *echoSeesLogger) HandleCEcho(ctx context.Context, req *CEchoRequest) (*CEchoResponse, error) {
	h.seen.Store(config.LoggerFromContext(ctx))
	return h.BaseHandler.HandleCEcho(ctx, req)
}

// TestWhichLoggerWins is what the Logging section of the package doc says:
// a server's own SCPConfig.Logger takes every line and is what its handlers
// are given; without one the package's lines go to DefaultLogger, never to a
// logger in the context the server was started with, and the handlers are
// given that context's logger.
func TestWhichLoggerWins(t *testing.T) {
	for _, own := range []bool{false, true} {
		name := "no SCPConfig.Logger"
		if own {
			name = "SCPConfig.Logger"
		}
		t.Run(name, func(t *testing.T) {
			global := logTo(t)
			DefaultLogger.SetLevel(LogLevelDebug)
			fromContext, contextBuf := ownLog()
			cfg := SCPConfig{AETitle: "ARCHIVE", Port: 0, BindAddress: "127.0.0.1"}
			var ownBuf *logBuffer
			if own {
				cfg.Logger, ownBuf = ownLog()
			}
			handler := &echoSeesLogger{}
			server, err := StartServer(config.WithLogger(context.Background(), fromContext), cfg, handler)
			if err != nil {
				t.Fatal(err)
			}
			defer server.Stop()

			scu := NewSCU(SCUConfig{CallingAE: "ECHO", CalledAE: "ARCHIVE", Address: server.Addr()})
			if err := scu.Associate(context.Background(), DefaultVerificationContexts()); err != nil {
				t.Fatal(err)
			}
			if err := scu.Echo(context.Background()); err != nil {
				t.Fatal(err)
			}
			_ = scu.Release(context.Background())

			if own {
				eventually(t, "SCPConfig.Logger", ownBuf, "component=network")
				if handler.seen.Load() != cfg.Logger {
					t.Error("the handler was not given the server's own logger")
				}
				if s := global.String(); s != "" {
					t.Errorf("DefaultLogger was written to although the server has its own logger:\n%s", s)
				}
			} else {
				eventually(t, "DefaultLogger", global, "component=network")
				if handler.seen.Load() != fromContext {
					t.Error("the handler was not given the logger of the server's context")
				}
			}
			time.Sleep(50 * time.Millisecond)
			if s := contextBuf.String(); strings.Contains(s, "component=network") {
				t.Errorf("the package's own lines went to the context's logger:\n%s", s)
			}
		})
	}
}
