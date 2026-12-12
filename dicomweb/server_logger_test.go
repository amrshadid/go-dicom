package dicomweb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/config"
	"github.com/amrshadid/go-dicom/dataset"
)

// A 500 told the client that the archive could not answer, which is all a
// client should hear, and told nobody else anything: the cause was dropped,
// and the package logged nothing, so an operator saw failures with no reason
// (F3 of the 1.13 architecture review). The server now logs the cause of
// every 500, and of every refusal the archive caused, to the logger it was
// given; the client's answer is unchanged.

// logLines returns a logger writing JSON lines to a buffer, at every level,
// and a function giving the lines written so far.
func logLines(t *testing.T) (*slog.Logger, func() []map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	return logger, func() []map[string]any {
		var lines []map[string]any
		for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
			if line == "" {
				continue
			}
			var m map[string]any
			if err := json.Unmarshal([]byte(line), &m); err != nil {
				t.Fatalf("log line %q: %v", line, err)
			}
			lines = append(lines, m)
		}
		return lines
	}
}

// atLeast keeps the lines at level or above.
func atLeast(lines []map[string]any, level slog.Level) []map[string]any {
	var out []map[string]any
	for _, line := range lines {
		var l slog.Level
		if err := l.UnmarshalText([]byte(line["level"].(string))); err == nil && l >= level {
			out = append(out, line)
		}
	}
	return out
}

func serveOnce(server http.Handler, request *http.Request) (*http.Response, string) {
	recorded := httptest.NewRecorder()
	server.ServeHTTP(recorded, request)
	response := recorded.Result()
	body, _ := io.ReadAll(response.Body)
	return response, string(body)
}

// The cause of a 500 is logged at error level with the method, the path
// (not the query, which can hold a patient's name), the status and the
// error; the client still hears only that the archive could not answer.
func TestA500IsLoggedWithItsCause(t *testing.T) {
	logger, lines := logLines(t)
	backend := &recorder{err: errors.New("index unreadable at /srv/archive/index.db")}
	server := NewServer(backend, WithLogger(logger))
	response, body := serveOnce(server, httptest.NewRequest(http.MethodGet, "/studies?PatientName=Doe%5EJane", nil))
	if response.StatusCode != http.StatusInternalServerError {
		t.Fatalf("status %d: %s", response.StatusCode, body)
	}
	if strings.Contains(body, "/srv") || strings.Contains(body, "index") {
		t.Errorf("the client was told the cause: %q", body)
	}
	logged := atLeast(lines(), slog.LevelError)
	if len(logged) != 1 {
		t.Fatalf("%d lines at error level, want 1: %v", len(logged), lines())
	}
	line := logged[0]
	if line["err"] != "index unreadable at /srv/archive/index.db" || line["status"] != float64(500) ||
		line["method"] != "GET" || line["path"] != "/studies" {
		t.Errorf("logged %v", line)
	}
	if strings.Contains(strings.Join(fmtValues(line), " "), "Doe") {
		t.Errorf("the query was logged: %v", line)
	}
}

func fmtValues(m map[string]any) []string {
	var out []string
	for _, v := range m {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// An instance the archive does not keep is answered 0110H with nothing of
// why (TestStoreKeepsWhatItCan); why is logged, with the instance.
func TestAnInstanceTheArchiveDidNotKeepIsLogged(t *testing.T) {
	logger, lines := logLines(t)
	backend := &recorder{refuses: map[string]bool{"1.2.3.2": true}}
	server := NewServer(backend, WithLogger(logger))
	status, _, raw := post(t, server, "/studies", part10(t, "1.2.3.1"), part10(t, "1.2.3.2"))
	if status != http.StatusAccepted {
		t.Fatalf("status %d: %s", status, raw)
	}
	logged := atLeast(lines(), slog.LevelError)
	if len(logged) != 1 {
		t.Fatalf("%d lines at error level, want 1: %v", len(logged), lines())
	}
	line := logged[0]
	if line["err"] != "disk full at /srv/archive" || line["sopInstanceUID"] != "1.2.3.2" ||
		line["method"] != "POST" || line["path"] != "/studies" {
		t.Errorf("logged %v", line)
	}
}

// A refusal of the request itself is the client's to fix, not the
// operator's: it is logged at debug level at most.
func TestARequestRefusalIsNotAnError(t *testing.T) {
	logger, lines := logLines(t)
	server := NewServer(&recorder{}, WithLogger(logger))
	response, _ := serveOnce(server, httptest.NewRequest(http.MethodGet, "/studies/not-a-uid", nil))
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("status %d", response.StatusCode)
	}
	if logged := atLeast(lines(), slog.LevelInfo); len(logged) != 0 {
		t.Errorf("a refusal of the request was logged above debug level: %v", logged)
	}
}

// contextBackend records the logger the context it was called with carries.
type contextBackend struct {
	recorder
	logger *slog.Logger
}

func (b *contextBackend) Query(ctx context.Context, identifier *dataset.Dataset) ([]*dataset.Dataset, error) {
	b.logger = config.LoggerFromContext(ctx)
	return b.recorder.Query(ctx, identifier)
}

// The logger travels with the request, as network's does with an
// association: the backend, and the data set code it calls, find it with
// config.LoggerFromContext. A server given none logs to the logger the
// request's context carries, which is config.Logger when it carries none.
func TestTheLoggerTravelsWithTheRequest(t *testing.T) {
	logger, _ := logLines(t)
	backend := &contextBackend{}
	serveOnce(NewServer(backend, WithLogger(logger)), httptest.NewRequest(http.MethodGet, "/studies", nil))
	if backend.logger != logger {
		t.Error("the backend's context does not carry the server's logger")
	}

	carried, lines := logLines(t)
	failing := &recorder{err: errors.New("index unreadable")}
	request := httptest.NewRequest(http.MethodGet, "/studies", nil)
	request = request.WithContext(config.WithLogger(request.Context(), carried))
	if response, _ := serveOnce(NewServer(failing), request); response.StatusCode != http.StatusInternalServerError {
		t.Fatalf("status %d", response.StatusCode)
	}
	if logged := atLeast(lines(), slog.LevelError); len(logged) != 1 {
		t.Errorf("a server given no logger did not log to the request's: %v", lines())
	}
}
