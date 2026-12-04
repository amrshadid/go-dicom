package network

import (
	"context"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/dataset"
)

// Tests of the bounds on what a request may hold an SCP to before its
// handler runs: MaxNonStoreDataSetSize for requests that are not a C-STORE,
// and a request whose SOP class is not its context's, refused before its
// data set is read.

// boundsHandler counts the requests that reached it.
type boundsHandler struct {
	BaseHandler
	finds atomic.Int32
}

func (h *boundsHandler) HandleCFind(context.Context, *CFindRequest) ([]*CFindResponse, error) {
	h.finds.Add(1)
	return nil, nil
}

func (h *boundsHandler) HandleCEcho(context.Context, *CEchoRequest) (*CEchoResponse, error) {
	return &CEchoResponse{Status: StatusSuccess}, nil
}

// boundsServer starts an SCP with cfg and returns an SCU associated with it
// on the given contexts.
func boundsServer(t *testing.T, cfg NetworkConfig, h Handler, contexts []PresentationContextItem) (*SCU, context.Context) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	server, err := StartServer(context.Background(), SCPConfig{
		AETitle: "BOUNDS", Port: 0, BindAddress: "127.0.0.1", Network: cfg,
	}, h)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Stop)
	server.SetSupportedAbstractSyntaxes([]string{VerificationSOPClassUID, StudyRootQueryRetrieveFind, CTImageStorageUID})
	scu := NewSCU(SCUConfig{CallingAE: "SCU", CalledAE: "BOUNDS", Address: server.Addr()})
	if err := scu.Associate(ctx, contexts); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = scu.Association().transport.Close() })
	return scu, ctx
}

// sendRawDataSet writes size bytes of data set on contextID straight to the
// connection, from one buffer of PDUs built once, so that the sender's own
// allocations do not count against the server's. Write errors end it.
func sendRawDataSet(scu *SCU, contextID byte, size int) {
	const chunk = 16000
	pdu := func(last bool) []byte {
		b, _ := (&PDataTF{PDVItems: []PDVItem{{PresentationContextID: contextID, IsLast: last,
			Data: make([]byte, chunk)}}}).Encode()
		return b
	}
	middle, end := pdu(false), pdu(true)
	conn := scu.Association().transport.conn
	for sent := chunk; sent < size; sent += chunk {
		if _, err := conn.Write(middle); err != nil {
			return
		}
	}
	_, _ = conn.Write(end)
}

// sendCommand writes a command set as one P-DATA-TF.
func sendCommand(t *testing.T, ctx context.Context, scu *SCU, contextID byte, cmd []byte) {
	t.Helper()
	if err := scu.Association().transport.WritePDU(ctx, &PDataTF{PDVItems: []PDVItem{
		{PresentationContextID: contextID, IsCommand: true, IsLast: true, Data: cmd}}}); err != nil {
		t.Fatal(err)
	}
}

// heapPeak samples the heap in use while it runs, until the returned stop is
// called, and stop returns the highest it saw above where it began. Each PDU
// read is a buffer of its own, so what the process allocates in all is the
// size of everything received; what it holds at once is the measure of a
// data set kept or thrown away.
func heapPeak() (stop func() uint64) {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	base := m.HeapAlloc
	var peak atomic.Uint64
	done := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		for {
			var m runtime.MemStats
			runtime.ReadMemStats(&m)
			if m.HeapAlloc > base && m.HeapAlloc-base > peak.Load() {
				peak.Store(m.HeapAlloc - base)
			}
			select {
			case <-done:
				return
			case <-time.After(2 * time.Millisecond):
			}
		}
	}()
	return func() uint64 {
		close(done)
		<-finished
		return peak.Load()
	}
}

// TestNonStoreBoundRefusesALargeQuery: with MaxDataSetSize high enough for
// large images, a C-FIND carrying a 64 MiB identifier is aborted once the
// 1 MiB MaxNonStoreDataSetSize has arrived, the handler is never called, and
// the server allocates nowhere near the identifier's size.
func TestNonStoreBoundRefusesALargeQuery(t *testing.T) {
	h := &boundsHandler{}
	scu, ctx := boundsServer(t, NetworkConfig{MaxDataSetSize: 1 << 30, MaxNonStoreDataSetSize: 1 << 20}, h,
		[]PresentationContextItem{{ID: 1, AbstractSyntax: StudyRootQueryRetrieveFind,
			TransferSyntaxes: []string{ImplicitVRLittleEndianUID}}})

	cmd, err := EncodeCommandDataset(BuildCFindRQ(1, StudyRootQueryRetrieveFind, 0))
	if err != nil {
		t.Fatal(err)
	}
	stop := heapPeak()
	sendCommand(t, ctx, scu, 1, cmd)
	go sendRawDataSet(scu, 1, 64<<20)
	expectAbort(ctx, t, scu, "a 64 MiB identifier against a 1 MiB bound")
	if peak := stop(); peak > 24<<20 {
		t.Errorf("the heap grew by %d MiB for a query refused at 1 MiB", peak>>20)
	}
	if n := h.finds.Load(); n != 0 {
		t.Errorf("the C-FIND handler was called %d times", n)
	}
}

// TestNonStoreBoundLeavesStoresAlone: the bound is not applied to a C-STORE,
// which MaxDataSetSize alone bounds: a 2 MiB data set against a 1 MiB
// MaxNonStoreDataSetSize is answered, not aborted.
func TestNonStoreBoundLeavesStoresAlone(t *testing.T) {
	scu, ctx := boundsServer(t, NetworkConfig{MaxDataSetSize: 1 << 30, MaxNonStoreDataSetSize: 1 << 20},
		&countingStore{}, []PresentationContextItem{{ID: 1, AbstractSyntax: CTImageStorageUID,
			TransferSyntaxes: []string{ImplicitVRLittleEndianUID}}})

	cmd, err := EncodeCommandDataset(BuildCStoreRQ(1, CTImageStorageUID, "1.2.3.4", 0))
	if err != nil {
		t.Fatal(err)
	}
	sendCommand(t, ctx, scu, 1, cmd)
	go sendRawDataSet(scu, 1, 2<<20)
	rsp := readResponse(ctx, t, scu)
	if field, _, _, _ := ParseCommandDataset(rsp); field != CommandCStoreRSP {
		t.Fatalf("got command 0x%04X, want a C-STORE-RSP", field)
	}
}

// readResponse reads the next message the SCP sent and decodes it as a
// command set, failing on an A-ABORT or anything else.
func readResponse(ctx context.Context, t *testing.T, scu *SCU) *dataset.Dataset {
	t.Helper()
	readCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	_, data, isCmd, err := scu.Association().ReceivePData(readCtx)
	if err != nil {
		t.Fatalf("no response from the SCP: %v", err)
	}
	if !isCmd {
		t.Fatal("the SCP sent a data set, want a response command")
	}
	ds, err := decodeCommandDataset(ctx, data)
	if err != nil {
		t.Fatal(err)
	}
	return ds
}

// TestOffContextRequestIsRefusedWithoutReadingIt: a C-FIND sent on a context
// accepted only for Verification is answered 0122, SOP Class not supported,
// with no data set bound set at all; its 64 MiB identifier is read past
// without being held, the handler is never called, and the association
// serves the next request.
func TestOffContextRequestIsRefusedWithoutReadingIt(t *testing.T) {
	h := &boundsHandler{}
	scu, ctx := boundsServer(t, NetworkConfig{}, h, []PresentationContextItem{{ID: 1,
		AbstractSyntax: VerificationSOPClassUID, TransferSyntaxes: []string{ImplicitVRLittleEndianUID}}})

	cmd, err := EncodeCommandDataset(BuildCFindRQ(7, StudyRootQueryRetrieveFind, 0))
	if err != nil {
		t.Fatal(err)
	}
	stop := heapPeak()
	sendCommand(t, ctx, scu, 1, cmd)
	go sendRawDataSet(scu, 1, 64<<20)
	rsp := readResponse(ctx, t, scu)
	peak := stop()
	field, messageID, status, _ := ParseCommandDataset(rsp)
	if field != CommandCFindRSP || messageID != 7 || status != StatusRefusedSOPClassNotSupported {
		t.Errorf("got command 0x%04X for message %d with status 0x%04X, want a C-FIND-RSP for 7 with 0x0122",
			field, messageID, status)
	}
	if peak > 24<<20 {
		t.Errorf("the heap grew by %d MiB reading past a refused 64 MiB identifier", peak>>20)
	}
	if n := h.finds.Load(); n != 0 {
		t.Errorf("the C-FIND handler was called %d times", n)
	}
	if err := scu.Echo(ctx); err != nil {
		t.Errorf("the association did not serve the next request: %v", err)
	}
}

// TestOffContextBoundStillApplies: the data set read past is held to the
// bound too, so a refused request cannot keep the SCP reading for ever.
func TestOffContextBoundStillApplies(t *testing.T) {
	scu, ctx := boundsServer(t, NetworkConfig{MaxNonStoreDataSetSize: 1 << 20}, &boundsHandler{},
		[]PresentationContextItem{{ID: 1, AbstractSyntax: VerificationSOPClassUID,
			TransferSyntaxes: []string{ImplicitVRLittleEndianUID}}})
	cmd, err := EncodeCommandDataset(BuildCFindRQ(1, StudyRootQueryRetrieveFind, 0))
	if err != nil {
		t.Fatal(err)
	}
	sendCommand(t, ctx, scu, 1, cmd)
	go sendRawDataSet(scu, 1, 8<<20)
	expectAbort(ctx, t, scu, "8 MiB read past against a 1 MiB bound")
}

// TestClassFitsContext: the families whose members share contexts.
func TestClassFitsContext(t *testing.T) {
	cases := []struct {
		class, context string
		fits           bool
	}{
		{CTImageStorageUID, CTImageStorageUID, true},
		{StudyRootQueryRetrieveFind, VerificationSOPClassUID, false},
		{CTImageStorageUID, MRImageStorageUID, false},
		{"1.2.840.10008.5.1.1.1", "1.2.840.10008.5.1.1.9", true}, // Film Session on Grayscale Print Meta
		{UnifiedProcedureStepPushUID, UnifiedProcedureStepWatchUID, true},
		{UnifiedProcedureStepPushUID, CTImageStorageUID, false},
	}
	for _, c := range cases {
		if got := classFitsContext(c.class, c.context); got != c.fits {
			t.Errorf("classFitsContext(%s, %s) = %v, want %v", c.class, c.context, got, c.fits)
		}
	}
}
