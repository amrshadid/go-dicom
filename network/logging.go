package network

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"sync"

	"github.com/amrshadid/go-dicom/config"
)

// LogLevel controls the verbosity of network logging.
type LogLevel int

const (
	LogLevelSilent LogLevel = iota // No logging
	LogLevelError                  // Errors only
	LogLevelWarn                   // Errors + warnings
	LogLevelInfo                   // Errors + warnings + info
	LogLevelDebug                  // Everything including PDU/DIMSE details
)

// String returns the level's name, so that a logging configuration reads as
// something other than an integer when printed.
func (l LogLevel) String() string {
	switch l {
	case LogLevelSilent:
		return "silent"
	case LogLevelError:
		return "error"
	case LogLevelWarn:
		return "warn"
	case LogLevelInfo:
		return "info"
	case LogLevelDebug:
		return "debug"
	default:
		return "unknown"
	}
}

// slogLevel maps a network log level onto the slog level a message is emitted at.
func (l LogLevel) slogLevel() slog.Level {
	switch l {
	case LogLevelError:
		return slog.LevelError
	case LogLevelWarn:
		return slog.LevelWarn
	case LogLevelInfo:
		return slog.LevelInfo
	default:
		return slog.LevelDebug
	}
}

// Logger reports what the network layer is doing.
//
// Messages go to [config.Logger] unless an output is set explicitly, so a single
// config.SetLogger call controls everything this library emits — the network
// layer included. Two filters apply in order: this Logger's LogLevel, then the
// level of the slog handler underneath.
//
// This used to wrap a *log.Logger of its own, and the 49 places in this package
// that reported anything did not use it — they called log.Printf directly, onto
// the standard logger. A program embedding an SCP therefore got association
// errors on its stderr with no way to redirect or silence them: DefaultLogger
// was already silent, and setting its level changed nothing because nothing
// consulted it.
type Logger struct {
	mu    sync.RWMutex
	level LogLevel

	// own is non-nil only when the caller named an output. Otherwise messages go
	// to config.Logger, read at call time so that a later config.SetLogger is
	// picked up rather than captured here at construction.
	own *slog.Logger
}

// DefaultLogger is an adapter over [config.Logger]: a level filter for this
// package's lines, which it then writes to config.Logger, read at each line.
// It is not a second logging system. Leave it alone and configure
// config.Logger (config.SetLogger) to redirect or silence the network layer
// along with the rest of the library; [SetDefaultLogLevel] narrows or widens
// only this package. It reports warnings and errors by default, matching
// config.Logger's own default.
//
// Which logger a line goes to, first match wins:
//
//  1. SCPConfig.Logger or SCUConfig.Logger, when set: every line of that
//     server or client, at every level, and DefaultLogger sees none of them.
//     Its handlers are given it in their context (config.LoggerFromContext).
//  2. Otherwise DefaultLogger, which applies its level and writes to
//     config.Logger, or to the output SetOutput or [DebugLogger] gave it. A logger in the context a server is started or served
//     with (config.WithLogger) does not take the package's own lines; it is
//     only passed on to the handlers, in their context.
var DefaultLogger = NewLogger(LogLevelWarn, nil)

// NewLogger returns a Logger emitting at level and above.
//
// A nil output means config.Logger, which is what the package-level DefaultLogger
// uses and what most callers want: one place configures the whole library. Pass a
// writer to send this logger's messages somewhere else instead.
func NewLogger(level LogLevel, output io.Writer) *Logger {
	l := &Logger{level: level}
	if output != nil {
		l.own = newTextLogger(output)
	}
	return l
}

// newTextLogger builds a logger writing to w at debug level, leaving the level
// filtering to Logger.level so that SetLevel works without rebuilding a handler.
func newTextLogger(w io.Writer) *slog.Logger {
	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

// loggerFor is the Logger of a server or client given its own slog.Logger:
// every line, at every level, goes to it, and its handler decides what to
// keep. Nil for nil, meaning DefaultLogger.
func loggerFor(l *slog.Logger) *Logger {
	if l == nil {
		return nil
	}
	return &Logger{level: LogLevelDebug, own: l}
}

// carriedBy returns ctx carrying, for config.LoggerFromContext, the slog.Logger
// of the server or client l belongs to. A nil l, which is a server or client
// given no logger, leaves ctx as it is, so what is logged under it goes to
// config.Logger, as it always did.
//
// It is how the lines that are not this package's own reach that logger:
// the validation warnings dataset.AddWithContext raises while the codec builds
// a data set it received. Those went to config.Logger whatever logger the
// server had been given, one line for each retired or VR-mismatched element
// of every instance (#503). The logger travels the way a file read's does
// (#481), in the context, and no global is changed.
func (l *Logger) carriedBy(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if l == nil {
		return ctx
	}
	l.mu.RLock()
	own := l.own
	l.mu.RUnlock()
	return config.WithLogger(ctx, own)
}

// orDefault is l, or DefaultLogger when l is nil, read at call time so that
// replacing DefaultLogger takes effect.
func (l *Logger) orDefault() *Logger {
	if l == nil {
		return DefaultLogger
	}
	return l
}

// SetLevel changes the log level.
func (l *Logger) SetLevel(level LogLevel) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.level = level
}

// SetOutput sends this logger's messages to w instead of config.Logger.
//
// Passing nil restores the default of writing through config.Logger.
func (l *Logger) SetOutput(w io.Writer) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if w == nil {
		l.own = nil
		return
	}
	l.own = newTextLogger(w)
}

// log emits at the given level if this Logger admits it.
//
// The message keeps its printf shape rather than becoming slog key-value pairs:
// the call sites read as sentences, and rewriting 49 of them into attributes is
// how a transcription error gets introduced into the reporting of failures. The
// component attribute is there so a consumer can filter the network layer out.
func (l *Logger) log(level LogLevel, format string, args ...interface{}) {
	l.mu.RLock()
	target := l.own
	enabled := l.level >= level
	l.mu.RUnlock()

	if !enabled {
		return
	}

	if target == nil {
		// Read config.Logger at call time, not at construction: a caller that
		// replaces it later expects the change to take effect.
		target = config.GetLogger()
		if target == nil {
			return
		}
	}

	target.LogAttrs(context.Background(), level.slogLevel(),
		fmt.Sprintf(format, args...), slog.String("component", "network"))
}

// writesLike reports whether a message l logs at level is written, and to the
// same place as other's messages: other is l, or both write to the same
// slog.Logger, config.Logger for one with no output of its own. That is how
// a server's Logger and its SCP's, two Loggers over the server's
// SCPConfig.Logger, are found to share a log. Both filters are asked, this
// Logger's level and the slog handler's.
func (l *Logger) writesLike(other *Logger, level LogLevel) bool {
	l.mu.RLock()
	target, enabled := l.own, l.level >= level
	l.mu.RUnlock()
	if !enabled {
		return false
	}
	if target == nil {
		target = config.GetLogger()
	}
	if other != l {
		other.mu.RLock()
		otherTarget := other.own
		other.mu.RUnlock()
		if otherTarget == nil {
			otherTarget = config.GetLogger()
		}
		if target != otherTarget {
			return false
		}
	}
	return target != nil && target.Enabled(context.Background(), level.slogLevel())
}

// Error logs an error message.
func (l *Logger) Error(format string, args ...interface{}) {
	l.log(LogLevelError, format, args...)
}

// Warn logs a warning message.
func (l *Logger) Warn(format string, args ...interface{}) {
	l.log(LogLevelWarn, format, args...)
}

// Info logs an informational message.
func (l *Logger) Info(format string, args ...interface{}) {
	l.log(LogLevelInfo, format, args...)
}

// Debug logs a debug message.
func (l *Logger) Debug(format string, args ...interface{}) {
	l.log(LogLevelDebug, format, args...)
}

// SetDefaultLogLevel sets the level of [DefaultLogger], the filter in front
// of config.Logger for this package's lines. The handler of config.Logger
// filters again after it, so a line must pass both.
//
// Pass LogLevelSilent to stop the network layer reporting anything through
// DefaultLogger. A server or client given its own Logger is not affected:
// that logger's handler is its only filter.
func SetDefaultLogLevel(level LogLevel) {
	DefaultLogger.SetLevel(level)
}

// DebugLogger enables debug-level logging to stderr.
// This is the equivalent of pynetdicom's debug_logger().
//
// It writes to stderr directly rather than through config.Logger, since
// config.Logger's own level would otherwise discard the debug messages this is
// being called to see.
func DebugLogger() {
	DefaultLogger.SetLevel(LogLevelDebug)
	DefaultLogger.SetOutput(os.Stderr)
}

// LoggingEventHandlers returns event handlers that log association lifecycle events.
// Attach these to an SCP's EventManager for operational visibility.
//
// A refusal an SCP sends is logged by the SCP itself, to the server's logger
// (SCPConfig.Logger, or DefaultLogger when it has none); the
// EVTAssocRejected handler leaves it out when that line went to the same log
// as logger, so each refusal is there once, in the server's log and in
// logger's.
func LoggingEventHandlers(logger *Logger) map[EventType]EventHandler {
	return map[EventType]EventHandler{
		EVTConnOpen: func(e *Event) {
			logger.Info("Connection opened: %s", e.RemoteAddr)
		},
		EVTConnClose: func(e *Event) {
			logger.Info("Connection closed: %s", e.RemoteAddr)
		},
		EVTAssocRequested: func(e *Event) {
			logger.Info("Association requested: %s -> %s from %s", e.CallingAE, e.CalledAE, e.RemoteAddr)
		},
		EVTAssocAccepted: func(e *Event) {
			logger.Info("Association accepted: %s -> %s", e.CallingAE, e.CalledAE)
		},
		// An SCP logs each refusal it sends where it decides it, at the info
		// level, with the caller's address and the cause, whether or not
		// anyone handles its events. A server with these handlers on the same
		// log then had every refusal in it twice. The SCP cannot be the one
		// to give way: it cannot tell whether a logger is listening, since a
		// Server always has an EventManager, and an earlier attempt that
		// logged only without one silenced the line for everyone. So this
		// line gives way, and only where the SCP's line reached the same log:
		// at the default warning level the SCP's line is not written, and
		// this one is the only report of the refusal. The SCP's line is the
		// one the event carries, written to the server's logger: asking
		// DefaultLogger instead, as this did, was right only for a server
		// with no logger of its own.
		EVTAssocRejected: func(e *Event) {
			if e.Role == "SCP" && e.refusal != nil && e.refusal.log.writesLike(logger, e.refusal.level) {
				return
			}
			logger.Warn("Association rejected: %s -> %s: %s", e.CallingAE, e.CalledAE, e.Description)
		},
		EVTAssocReleased: func(e *Event) {
			logger.Info("Association released: %s", e.CallingAE)
		},
		EVTAssocAborted: func(e *Event) {
			logger.Warn("Association aborted: %s: %s", e.CallingAE, e.Description)
		},
		EVTDIMSERecv: func(e *Event) {
			logger.Debug("DIMSE received: command=0x%04X from %s", e.CommandType, e.CallingAE)
		},
		EVTDIMSESent: func(e *Event) {
			logger.Debug("DIMSE sent: command=0x%04X to %s", e.CommandType, e.CalledAE)
		},
		EVTPDURecv: func(e *Event) {
			logger.Debug("PDU received: type=%s from %s", PDUTypeString(e.PDUType), e.RemoteAddr)
		},
		EVTPDUSent: func(e *Event) {
			logger.Debug("PDU sent: type=%s to %s", PDUTypeString(e.PDUType), e.RemoteAddr)
		},
	}
}

// FormatStatus returns a human-readable string for a DIMSE status code.
func FormatStatus(status uint16) string {
	category := CategorizeStatus(status)
	return fmt.Sprintf("0x%04X (%s)", status, category)
}
