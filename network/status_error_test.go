package network

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/matching"
)

// findResult is what a C-FIND answered: the status of each response, and the
// final one's comment.
type findResult struct {
	statuses []uint16
	comment  string
	hasData  []bool
}

// findRaw sends a C-FIND and reads every response.
func findRaw(t *testing.T, ctx context.Context, scu *SCU) findResult {
	t.Helper()
	assoc := scu.Association()
	pcID, ok := FindPresentationContextID(assoc.AcceptedContexts(), PatientRootQueryRetrieveFind)
	if !ok {
		t.Fatal("no C-FIND context")
	}
	command, _ := EncodeCommandDataset(BuildCFindRQ(5, PatientRootQueryRetrieveFind, PriorityMedium))
	query, err := EncodeDataset(dataset.NewDataset(), assoc.TransferSyntaxFor(pcID))
	if err != nil {
		t.Fatal(err)
	}
	if err := assoc.SendPData(ctx, pcID, command, true); err != nil {
		t.Fatal(err)
	}
	if err := assoc.SendPData(ctx, pcID, query, false); err != nil {
		t.Fatal(err)
	}
	var out findResult
	for {
		_, data, isCmd, err := assoc.ReceivePData(ctx)
		if err != nil {
			t.Fatalf("reading a response: %v", err)
		}
		if !isCmd {
			continue
		}
		cmd, err := decodeCommandDataset(assoc.logContext(ctx), data)
		if err != nil {
			t.Fatal(err)
		}
		_, _, status, _ := ParseCommandDataset(cmd)
		out.statuses = append(out.statuses, status)
		out.hasData = append(out.hasData, HasDataSet(cmd))
		if HasDataSet(cmd) {
			if _, _, isCmd, err := assoc.ReceivePData(ctx); err != nil || isCmd {
				t.Fatalf("the identifier of a response: %v", err)
			}
		}
		if !IsPending(status) {
			if elem, ok := cmd.Get(tagErrorComment); ok {
				out.comment = extractStringValue(elem)
			}
			return out
		}
	}
}

// choosingHandler answers every Q/R request as it was told to.
type choosingHandler struct {
	BaseHandler
	find    []*CFindResponse
	findErr error
	moveErr error
	getErr  error
}

func (h *choosingHandler) HandleCFind(context.Context, *CFindRequest) ([]*CFindResponse, error) {
	return h.find, h.findErr
}
func (h *choosingHandler) HandleCMove(context.Context, *CMoveRequest) (*CMoveResponse, error) {
	return nil, h.moveErr
}
func (h *choosingHandler) HandleCGet(context.Context, *CGetRequest) (*CGetResponse, error) {
	return nil, h.getErr
}

// streamingFinder is choosingHandler's streaming kind of C-FIND handler.
type streamingFinder struct {
	choosingHandler
}

func (h *streamingFinder) StreamCFind(_ context.Context, _ *CFindRequest, out chan<- *CFindResponse) error {
	for _, r := range h.find {
		out <- r
	}
	return h.findErr
}

func qrContexts() []PresentationContextItem {
	var out []PresentationContextItem
	for i, uid := range []string{PatientRootQueryRetrieveFind, PatientRootQueryRetrieveMove, PatientRootQueryRetrieveGet} {
		out = append(out, PresentationContextItem{ID: byte(2*i + 1), AbstractSyntax: uid,
			TransferSyntaxes: []string{ExplicitVRLittleEndianUID}})
	}
	return out
}

func startChoosing(t *testing.T, ctx context.Context, handler Handler) *SCU {
	t.Helper()
	config := SCPConfig{AETitle: "ARCHIVE", Port: 0, BindAddress: "127.0.0.1",
		AbstractSyntaxes: append(StorageAndVerificationSyntaxes(),
			PatientRootQueryRetrieveFind, PatientRootQueryRetrieveMove, PatientRootQueryRetrieveGet)}
	server, err := StartServer(ctx, config, handler)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Stop)
	return requestor(t, ctx, server.Addr(), qrContexts(), nil)
}

// TestStatusErrorChoosesTheStatusOfTheFinalResponse: a handler's error that
// holds a StatusError, or one that has a DIMSEStatus, gives the final response
// of a C-FIND, a C-MOVE or a C-GET that status and an Error Comment of at most
// 64 characters of the default repertoire (PS3.4 C.4.1.1.4, C.4.2.1.5 and
// C.4.3.1.4); a plain error is still C000 with no comment, and so is a status
// that is not a failure.
func TestStatusErrorChoosesTheStatusOfTheFinalResponse(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	long := strings.Repeat("the archive has too many matches, ", 5) + "é\\"
	wrapped := fmt.Errorf("while matching: %w", NewStatusError(StatusOutOfResources, long))
	hierarchy := &matching.HierarchyError{Message: "a SERIES level query needs the STUDY key"}

	cases := []struct {
		name    string
		err     error
		status  uint16
		comment string // a prefix; "" for none
	}{
		{"out of resources, wrapped", wrapped, StatusOutOfResources, "the archive has too many matches"},
		{"a plain error", errors.New("boom"), StatusUnableToProcess, ""},
		{"a status that is not a failure", NewStatusError(StatusSuccess, "fine"), StatusUnableToProcess, ""},
		{"does not match the SOP class", NewStatusError(StatusDataSetNotMatch, "no level"), StatusDataSetNotMatch, "no level"},
		{"unable to process, chosen", NewStatusError(0xC123, "disk"), 0xC123, "disk"},
		{"a hierarchy error is A900", hierarchy, StatusDataSetNotMatch, "a SERIES level query needs the STUDY key"},
		{"sub-operations", NewStatusError(StatusOutOfResourcesSubOperations, ""), StatusOutOfResourcesSubOperations, ""},
		{"no destination", NewStatusError(StatusMoveDestUnknown, "who?"), StatusMoveDestUnknown, "who?"},
		{"no matches counted", NewStatusError(0xA701, "count"), 0xA701, "count"},
	}
	for _, c := range cases {
		handler := &choosingHandler{findErr: c.err, moveErr: c.err, getErr: c.err}
		streaming := &streamingFinder{choosingHandler{findErr: c.err}}
		scu := startChoosing(t, ctx, handler)
		scuStreaming := startChoosing(t, ctx, streaming)

		check := func(service string, status uint16, comment string) {
			if status != c.status || !strings.HasPrefix(comment, c.comment) || (c.comment == "" && comment != "") {
				t.Errorf("%s, %s: status 0x%04X comment %q; want 0x%04X comment %q", c.name, service, status, comment, c.status, c.comment)
			}
			if len(comment) > 64 || strings.ContainsAny(comment, "é\\") {
				t.Errorf("%s, %s: comment %q is not 64 characters of the default repertoire", c.name, service, comment)
			}
		}
		find := findRaw(t, ctx, scu)
		check("C-FIND", find.statuses[len(find.statuses)-1], find.comment)
		streamed := findRaw(t, ctx, scuStreaming)
		check("streamed C-FIND", streamed.statuses[len(streamed.statuses)-1], streamed.comment)
		move := retrieveRaw(t, ctx, scu, false, "DEST", nil)
		check("C-MOVE", move.status, move.comment)
		if move.hasRemaining || move.hasIdentifier {
			t.Errorf("%s: a failed C-MOVE carries Remaining %v or an Identifier %v", c.name, move.hasRemaining, move.hasIdentifier)
		}
		get := retrieveRaw(t, ctx, scu, true, "", nil)
		check("C-GET", get.status, get.comment)
	}
}

// TestStatusErrorFromPlans: the handlers that plan, and the streaming ones, are
// answered the same way, and a comment of 64 characters is sent whole.
func TestStatusErrorFromPlans(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	exact := strings.Repeat("x", 64)
	for _, get := range []bool{false, true} {
		archive := &storedArchive{planErr: NewStatusError(StatusOutOfResources, exact+"yy")}
		server, _ := startArchive(t, ctx, archive, SCPConfig{})
		scu := requestor(t, ctx, server.Addr(), qrContexts(), nil)
		result := retrieveRaw(t, ctx, scu, get, "DEST", nil)
		if result.status != StatusOutOfResources || result.comment != exact {
			t.Errorf("get=%v: 0x%04X %q; want A700 and the comment cut at 64", get, result.status, result.comment)
		}
	}
}

// TestFindPendingStatusIsTheHandlers: a match the handler marks FF01, Matches
// are continuing - Warning that one or more Optional Keys were not supported
// (PS3.4 C.4.1.1.4), is sent as FF01; any other value is FF00, as it was.
func TestFindPendingStatusIsTheHandlers(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	match := func(status uint16) *CFindResponse {
		ds := dataset.NewDataset()
		return &CFindResponse{Status: status, DataSet: ds}
	}
	responses := []*CFindResponse{match(StatusPendingWarning), match(0), match(StatusPending), match(0x1234), match(StatusPendingWarning)}
	want := []uint16{StatusPendingWarning, StatusPending, StatusPending, StatusPending, StatusPendingWarning, StatusSuccess}
	for name, handler := range map[string]Handler{
		"slice":    &choosingHandler{find: responses},
		"streamed": &streamingFinder{choosingHandler{find: responses}},
	} {
		scu := startChoosing(t, ctx, handler)
		got := findRaw(t, ctx, scu).statuses
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s: statuses %x, want %x", name, got, want)
		}
	}
}
