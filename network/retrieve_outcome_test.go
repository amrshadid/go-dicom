package network

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/tag"
)

// Tests of RetrieveItem.Done, the outcome of each instance of a retrieval
// from stored bytes, and of RetrievePlan.Transcode, which sends an instance
// in a syntax the peer accepted when it accepted none of the instance's own.

// outcomes records the outcome Done is given for each instance.
type outcomes struct {
	mu  sync.Mutex
	got map[string][]RetrieveOutcome
}

func (o *outcomes) done(uid string) func(RetrieveOutcome) {
	return func(r RetrieveOutcome) {
		o.mu.Lock()
		defer o.mu.Unlock()
		if o.got == nil {
			o.got = map[string][]RetrieveOutcome{}
		}
		o.got[uid] = append(o.got[uid], r)
	}
}

// only is the one outcome of uid, failing the test when there is not
// exactly one.
func (o *outcomes) only(t *testing.T, uid string) RetrieveOutcome {
	t.Helper()
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.got[uid]) != 1 {
		t.Fatalf("%s: Done was called %d times, want once", uid, len(o.got[uid]))
	}
	return o.got[uid][0]
}

// reportingArchive is a storedArchive whose items report to o, and which
// may re-encode.
type reportingArchive struct {
	storedArchive
	o         *outcomes
	transcode bool
	// afterFirst, when set, is waited on after the first item, and every
	// later item is emitted whatever the context says.
	afterFirst func(ctx context.Context)
}

func (a *reportingArchive) plan() (*RetrievePlan, error) {
	plan, err := a.storedArchive.plan()
	if plan != nil {
		plan.Transcode = a.transcode
	}
	return plan, err
}

func (a *reportingArchive) emit(ctx context.Context, out chan<- RetrieveItem) error {
	for n, i := range a.instances {
		item := i.item(&a.opened, &a.closed, &a.mu)
		item.Done = a.o.done(i.uid)
		if n > 0 && a.afterFirst != nil {
			out <- item
			continue
		}
		select {
		case out <- item:
		case <-ctx.Done():
			return ctx.Err()
		}
		if n == 0 && a.afterFirst != nil {
			a.afterFirst(ctx)
		}
	}
	return nil
}

func (a *reportingArchive) PlanCMove(context.Context, *CMoveRequest) (*RetrievePlan, error) {
	return a.plan()
}
func (a *reportingArchive) SendCMove(ctx context.Context, _ *CMoveRequest, out chan<- RetrieveItem) error {
	return a.emit(ctx, out)
}
func (a *reportingArchive) PlanCGet(context.Context, *CGetRequest) (*RetrievePlan, error) {
	return a.plan()
}
func (a *reportingArchive) SendCGet(ctx context.Context, _ *CGetRequest, out chan<- RetrieveItem) error {
	return a.emit(ctx, out)
}

func outcomeStudy() []storedInstance {
	return []storedInstance{
		{class: CTImageStorageUID, uid: "1.5.1", syntax: ExplicitVRLittleEndianUID, data: []byte("one")},
		{class: CTImageStorageUID, uid: "1.5.2", syntax: ExplicitVRLittleEndianUID, data: []byte("two")},
		{class: CTImageStorageUID, uid: "1.5.3", syntax: ExplicitVRLittleEndianUID, data: []byte("three")},
		{class: CTImageStorageUID, uid: "1.5.4", syntax: RLELosslessUID, data: []byte("not offered")},
		{class: CTImageStorageUID, uid: "1.5.5", syntax: ExplicitVRLittleEndianUID, openErr: errors.New("gone from disk")},
	}
}

// TestRetrieveItemDoneReportsEachInstance: Done is called once for every
// item, before the final response, with the peer's status for those it
// answered and the reason for those not sent: a context the peer did not
// accept, or bytes that could not be opened. Both for C-MOVE, where the
// destination answers, and for C-GET, where the requestor does.
func TestRetrieveItemDoneReportsEachInstance(t *testing.T) {
	refuse := map[string]uint16{"1.5.2": StatusOutOfResources}
	check := func(t *testing.T, o *outcomes, result final) {
		t.Helper()
		if result.completed != 2 || result.failed != 3 {
			t.Errorf("final response: %+v", result)
		}
		for _, uid := range []string{"1.5.1", "1.5.3"} {
			if r := o.only(t, uid); r.Err != nil || r.Status != StatusSuccess || r.TransferSyntaxUID != ExplicitVRLittleEndianUID {
				t.Errorf("%s: %+v, want success in Explicit VR Little Endian", uid, r)
			}
		}
		if r := o.only(t, "1.5.2"); r.Err != nil || r.Status != StatusOutOfResources {
			t.Errorf("1.5.2: %+v, want the peer's A700", r)
		}
		if r := o.only(t, "1.5.4"); !errors.Is(r.Err, ErrRetrieveNoContext) || r.TransferSyntaxUID != "" {
			t.Errorf("1.5.4: %+v, want ErrRetrieveNoContext and nothing sent", r)
		}
		if r := o.only(t, "1.5.5"); r.Err == nil || errors.Is(r.Err, ErrRetrieveNoContext) {
			t.Errorf("1.5.5: %+v, want the error of opening it", r)
		}
	}

	t.Run("C-MOVE", func(t *testing.T) {
		ctx, cancel := timeout(t)
		defer cancel()
		d := &destination{status: refuse}
		dest, err := StartServer(ctx, SCPConfig{AETitle: "DEST", Port: 0, BindAddress: "127.0.0.1",
			AbstractSyntaxes: StorageAndVerificationSyntaxes()}, d)
		if err != nil {
			t.Fatal(err)
		}
		defer dest.Stop()
		// The destination takes Explicit VR Little Endian only, so RLE has
		// no context there.
		dest.SetSupportedTransferSyntaxes([]string{ExplicitVRLittleEndianUID})
		o := &outcomes{}
		archive := &reportingArchive{storedArchive: storedArchive{instances: outcomeStudy()}, o: o}
		server, _ := startArchive(t, ctx, archive, SCPConfig{MoveDestinations: map[string]string{"DEST": dest.Addr()}})
		check(t, o, retrieveRaw(t, ctx, requestor(t, ctx, server.Addr(), nil, nil), false, "DEST", nil))
	})

	t.Run("C-GET", func(t *testing.T) {
		ctx, cancel := timeout(t)
		defer cancel()
		o := &outcomes{}
		archive := &reportingArchive{storedArchive: storedArchive{instances: outcomeStudy()}, o: o}
		server, _ := startArchive(t, ctx, archive, SCPConfig{})
		scu := requestor(t, ctx, server.Addr(), []PresentationContextItem{
			{ID: 1, AbstractSyntax: PatientRootQueryRetrieveGet, TransferSyntaxes: []string{ExplicitVRLittleEndianUID}},
			{ID: 3, AbstractSyntax: CTImageStorageUID, TransferSyntaxes: []string{ExplicitVRLittleEndianUID}},
		}, nil)
		check(t, o, retrieveRaw(t, ctx, scu, true, "", func(uid string) uint16 { return refuse[uid] }))
	})

	t.Run("unreachable destination", func(t *testing.T) {
		ctx, cancel := timeout(t)
		defer cancel()
		o := &outcomes{}
		archive := &reportingArchive{storedArchive: storedArchive{instances: outcomeStudy()[:2]}, o: o}
		server, _ := startArchive(t, ctx, archive, SCPConfig{MoveDestinations: map[string]string{"DEST": "127.0.0.1:1"}})
		retrieveRaw(t, ctx, requestor(t, ctx, server.Addr(), nil, nil), false, "DEST", nil)
		for _, uid := range []string{"1.5.1", "1.5.2"} {
			if r := o.only(t, uid); !errors.Is(r.Err, ErrRetrieveDestinationUnavailable) {
				t.Errorf("%s: %+v, want ErrRetrieveDestinationUnavailable", uid, r)
			}
		}
	})
}

// TestRetrieveItemDoneAfterACancel: the items emitted after a C-CANCEL are
// not sent, and Done says canceled for each.
func TestRetrieveItemDoneAfterACancel(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	dest := startDestination(t, ctx, &destination{})
	o := &outcomes{}
	archive := &reportingArchive{storedArchive: storedArchive{instances: outcomeStudy()[:3]}, o: o,
		afterFirst: func(ctx context.Context) { <-ctx.Done() }}
	server, _ := startArchive(t, ctx, archive, SCPConfig{MoveDestinations: map[string]string{"DEST": dest.Addr()}})
	scu := requestor(t, ctx, server.Addr(), nil, nil)
	assoc := scu.Association()
	pcID, _ := FindPresentationContextID(assoc.AcceptedContexts(), PatientRootQueryRetrieveMove)
	cmd, _ := EncodeCommandDataset(BuildCMoveRQ(9, PatientRootQueryRetrieveMove, "DEST", PriorityMedium))
	query, _ := EncodeDataset(dataset.NewDataset(), assoc.TransferSyntaxFor(pcID))
	if err := assoc.SendPData(ctx, pcID, cmd, true); err != nil {
		t.Fatal(err)
	}
	if err := assoc.SendPData(ctx, pcID, query, false); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := assoc.ReceivePData(ctx); err != nil { // the first pending response
		t.Fatal(err)
	}
	cancelRQ, _ := EncodeCommandDataset(BuildCCancelRQ(9))
	if err := assoc.SendPData(ctx, pcID, cancelRQ, true); err != nil {
		t.Fatal(err)
	}
	for {
		_, data, isCmd, err := assoc.ReceivePData(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !isCmd {
			continue
		}
		decoded, _ := decodeCommandDataset(ctx, data)
		if _, _, status, _ := ParseCommandDataset(decoded); !IsPending(status) {
			if status != StatusQRCancelMatchingTerminated {
				t.Errorf("final status %04X, want FE00", status)
			}
			if HasDataSet(decoded) {
				_, _, _, _ = assoc.ReceivePData(ctx)
			}
			break
		}
	}
	if r := o.only(t, "1.5.1"); r.Err != nil || r.Status != StatusSuccess {
		t.Errorf("1.5.1: %+v, want sent", r)
	}
	for _, uid := range []string{"1.5.2", "1.5.3"} {
		if r := o.only(t, uid); !errors.Is(r.Err, ErrRetrieveCanceled) {
			t.Errorf("%s: %+v, want ErrRetrieveCanceled", uid, r)
		}
	}
}

// nativeCT is a 16-bit monochrome CT image of 64 by 48 pixels in Explicit
// VR Little Endian, with pixels that vary enough to exercise a coder.
func nativeCT(uid string) (*dataset.Dataset, []byte) {
	const rows, columns = 48, 64
	pixels := make([]byte, rows*columns*2)
	for i := 0; i < rows*columns; i++ {
		v := uint16((i*37)%4096 + (i/columns)*11)
		pixels[2*i], pixels[2*i+1] = byte(v), byte(v>>8)
	}
	ds := dataset.NewDataset()
	add := func(g, e uint16, vr dataelem.VR, v any) { _ = ds.Add(dataelem.NewDataElement(tag.New(g, e), vr, v)) }
	add(0x0008, 0x0016, dataelem.UI, CTImageStorageUID)
	add(0x0008, 0x0018, dataelem.UI, uid)
	add(0x0028, 0x0002, dataelem.US, []byte{1, 0})
	add(0x0028, 0x0004, dataelem.CS, "MONOCHROME2")
	add(0x0028, 0x0010, dataelem.US, []byte{rows, 0})
	add(0x0028, 0x0011, dataelem.US, []byte{columns, 0})
	add(0x0028, 0x0100, dataelem.US, []byte{16, 0})
	add(0x0028, 0x0101, dataelem.US, []byte{12, 0})
	add(0x0028, 0x0102, dataelem.US, []byte{11, 0})
	add(0x0028, 0x0103, dataelem.US, []byte{0, 0})
	add(0x7FE0, 0x0010, dataelem.OW, append([]byte(nil), pixels...))
	ds.SetTransferSyntaxUID(ExplicitVRLittleEndianUID)
	return ds, pixels
}

// storedIn is the stored bytes of ds in syntax, coded by this library's own
// lossless coder for it.
func storedIn(t *testing.T, ds *dataset.Dataset, syntax string) []byte {
	t.Helper()
	ds = ds.Clone()
	if encoder, ok := dataset.PixelEncoderFor(syntax); ok {
		if err := encoder.EncodeInPlace(ds, dataset.EncoderParams{}); err != nil {
			t.Fatalf("coding in %s: %v", syntax, err)
		}
	}
	data, err := EncodeDataset(ds, syntax)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// TestTranscodeDecodesForAPeerThatTakesOnlyUncompressed: a C-GET whose
// requestor offers Explicit VR Little Endian alone, as Horos and 3D Slicer
// often do, receives instances stored in RLE, JPEG Lossless and JPEG 2000
// Lossless decoded, pixel for pixel what was coded, and one stored in
// Implicit VR Little Endian re-encoded. An instance in JPEG 2000 Part 2
// Multi-component, which this library does not decode, fails with
// ErrUndecodedSyntax. Without
// Transcode, each instance not in Explicit VR Little Endian fails as before.
func TestTranscodeDecodesForAPeerThatTakesOnlyUncompressed(t *testing.T) {
	syntaxes := map[string]string{
		"1.6.1": RLELosslessUID,
		"1.6.2": JPEGLosslessSV1UID,
		"1.6.3": JPEG2000LosslessUID,
		"1.6.4": ImplicitVRLittleEndianUID,
		"1.6.5": ExplicitVRLittleEndianUID,
	}
	var instances []storedInstance
	var want []byte
	for _, uid := range []string{"1.6.1", "1.6.2", "1.6.3", "1.6.4", "1.6.5"} {
		ds, pixels := nativeCT(uid)
		want = pixels
		instances = append(instances, storedInstance{class: CTImageStorageUID, uid: uid,
			syntax: syntaxes[uid], data: storedIn(t, ds, syntaxes[uid])})
	}
	// A JPEG XL instance whose frame holds floating point samples, which
	// integer Pixel Data cannot hold, so it is not decoded.
	frame, err := os.ReadFile(filepath.Join("..", "compress", "jpegxl", "testdata", "float_gray.jxl"))
	if err != nil {
		t.Fatal(err)
	}
	if len(frame)%2 == 1 {
		frame = append(frame, 0) // fragments are of even length (PS3.5 A.4)
	}
	jxl := dataset.NewDataset()
	add := func(g, e uint16, vr dataelem.VR, v any) { _ = jxl.Add(dataelem.NewDataElement(tag.New(g, e), vr, v)) }
	add(0x0008, 0x0016, dataelem.UI, CTImageStorageUID)
	add(0x0008, 0x0018, dataelem.UI, "1.6.6")
	add(0x0028, 0x0002, dataelem.US, []byte{1, 0})
	add(0x0028, 0x0004, dataelem.CS, "MONOCHROME2")
	add(0x0028, 0x0010, dataelem.US, []byte{16, 0})
	add(0x0028, 0x0011, dataelem.US, []byte{16, 0})
	add(0x0028, 0x0100, dataelem.US, []byte{8, 0})
	add(0x0028, 0x0101, dataelem.US, []byte{8, 0})
	add(0x0028, 0x0102, dataelem.US, []byte{7, 0})
	add(0x0028, 0x0103, dataelem.US, []byte{0, 0})
	pixels := []byte{0xFE, 0xFF, 0x00, 0xE0, 0x00, 0x00, 0x00, 0x00, // empty Basic Offset Table
		0xFE, 0xFF, 0x00, 0xE0, byte(len(frame)), byte(len(frame) >> 8), 0x00, 0x00}
	pixels = append(append(pixels, frame...), 0xFE, 0xFF, 0xDD, 0xE0, 0x00, 0x00, 0x00, 0x00)
	add(0x7FE0, 0x0010, dataelem.OB, pixels)
	jxl.SetTransferSyntaxUID(JPEGXLUID)
	jxlData, err := EncodeDataset(jxl, JPEGXLUID)
	if err != nil {
		t.Fatal(err)
	}
	instances = append(instances, storedInstance{class: CTImageStorageUID, uid: "1.6.6",
		syntax: JPEGXLUID, data: jxlData})

	for _, transcode := range []bool{true, false} {
		name := map[bool]string{true: "Transcode", false: "as stored"}[transcode]
		t.Run(name, func(t *testing.T) {
			ctx, cancel := timeout(t)
			defer cancel()
			o := &outcomes{}
			archive := &reportingArchive{storedArchive: storedArchive{instances: instances}, o: o, transcode: transcode}
			server, _ := startArchive(t, ctx, archive, SCPConfig{})

			var mu sync.Mutex
			got := map[string]*dataset.Dataset{}
			scu := NewSCU(SCUConfig{CallingAE: "REQUESTOR", CalledAE: "ARCHIVE", Address: server.Addr(),
				OnCStore: func(_ context.Context, _, uid string, ds *dataset.Dataset) uint16 {
					mu.Lock()
					got[uid] = ds
					mu.Unlock()
					return StatusSuccess
				}})
			if err := scu.Associate(ctx, []PresentationContextItem{
				{ID: 1, AbstractSyntax: PatientRootQueryRetrieveGet, TransferSyntaxes: []string{ExplicitVRLittleEndianUID}},
				{ID: 3, AbstractSyntax: CTImageStorageUID, TransferSyntaxes: []string{ExplicitVRLittleEndianUID}},
			}); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = scu.Release(ctx) }()
			if _, err := scu.GetWithSOPClass(ctx, PatientRootQueryRetrieveGet, dataset.NewDataset(),
				RetrieveOptions{}); err != nil {
				t.Logf("C-GET: %v", err)
			}

			mu.Lock()
			defer mu.Unlock()
			sent := []string{"1.6.5"}
			if transcode {
				sent = []string{"1.6.1", "1.6.2", "1.6.3", "1.6.4", "1.6.5"}
			}
			for _, uid := range sent {
				ds, ok := got[uid]
				if !ok {
					t.Errorf("%s (%s) did not arrive", uid, syntaxes[uid])
					continue
				}
				elem, _ := ds.Get(tag.New(0x7FE0, 0x0010))
				value, _ := elem.GetValue().([]byte)
				if !bytes.Equal(value, want) {
					t.Errorf("%s (%s): the pixels that arrived differ from those coded", uid, syntaxes[uid])
				}
				if r := o.only(t, uid); r.Err != nil || r.TransferSyntaxUID != ExplicitVRLittleEndianUID {
					t.Errorf("%s: %+v", uid, r)
				}
			}
			if len(got) != len(sent) {
				t.Errorf("%d instances arrived, want %d", len(got), len(sent))
			}
			r := o.only(t, "1.6.6")
			if transcode && !errors.Is(r.Err, dataset.ErrUndecodedSyntax) {
				t.Errorf("JPEG XL of floating point samples: %+v, want dataset.ErrUndecodedSyntax", r)
			}
			if !transcode {
				for _, uid := range []string{"1.6.1", "1.6.2", "1.6.3", "1.6.4", "1.6.6"} {
					if r := o.only(t, uid); !errors.Is(r.Err, ErrRetrieveNoContext) {
						t.Errorf("%s: %+v, want ErrRetrieveNoContext", uid, r)
					}
				}
			}
		})
	}
}

// TestTranscodeProposesUncompressedToAMoveDestination: under Transcode a
// C-MOVE also proposes Explicit and Implicit VR Little Endian for each
// class, so a destination that takes only those receives an RLE instance
// decoded.
func TestTranscodeProposesUncompressedToAMoveDestination(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	native, want := nativeCT("1.6.7")
	var mu sync.Mutex
	var got []byte
	dest, err := StartServer(ctx, SCPConfig{AETitle: "DEST", Port: 0, BindAddress: "127.0.0.1",
		AbstractSyntaxes: StorageAndVerificationSyntaxes()}, &StorageHandler{
		OnStore: func(_ context.Context, _, _ string, ds *dataset.Dataset) uint16 {
			elem, _ := ds.Get(tag.New(0x7FE0, 0x0010))
			mu.Lock()
			got, _ = elem.GetValue().([]byte)
			mu.Unlock()
			return StatusSuccess
		}})
	if err != nil {
		t.Fatal(err)
	}
	defer dest.Stop()
	dest.SetSupportedTransferSyntaxes([]string{ImplicitVRLittleEndianUID})

	o := &outcomes{}
	archive := &reportingArchive{storedArchive: storedArchive{instances: []storedInstance{{class: CTImageStorageUID,
		uid: "1.6.7", syntax: RLELosslessUID, data: storedIn(t, native, RLELosslessUID)}}}, o: o, transcode: true}
	server, _ := startArchive(t, ctx, archive, SCPConfig{MoveDestinations: map[string]string{"DEST": dest.Addr()}})
	result := retrieveRaw(t, ctx, requestor(t, ctx, server.Addr(), nil, nil), false, "DEST", nil)
	if result.status != StatusSuccess || result.completed != 1 {
		t.Errorf("final response: %+v", result)
	}
	if r := o.only(t, "1.6.7"); r.Err != nil || r.TransferSyntaxUID != ImplicitVRLittleEndianUID {
		t.Errorf("outcome %+v, want sent in Implicit VR Little Endian", r)
	}
	mu.Lock()
	defer mu.Unlock()
	if !bytes.Equal(got, want) {
		t.Error("the pixels that arrived differ from those coded")
	}
}

// TestTranscodeCorpusInstances: the compressed instances of pydicom's
// corpus, stored as they are and retrieved by a C-GET that offers Explicit
// VR Little Endian alone, arrive decoded, pixel for pixel what this
// library's decoder makes of them. The codec tests hold that to pydicom's:
// byte for byte for the lossless syntaxes, here the first three, and within
// a tolerance for lossy JPEG 2000.
func TestTranscodeCorpusInstances(t *testing.T) {
	dir := os.Getenv("GODICOM_PYDICOM_DATA")
	if dir == "" {
		t.Skip("GODICOM_PYDICOM_DATA is not set; skipping the corpus-backed check")
	}
	names := []string{"MR_small_RLE.dcm", "MR_small_jp2klossless.dcm", "MR_small_jpeg_ls_lossless.dcm", "JPEG2000.dcm"}
	var instances []storedInstance
	want := map[string][]byte{}
	for _, name := range names {
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		df, err := filereader.ReadDICOMFile(filebase.NewFileReader(f))
		_ = f.Close()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		ds := df.GetDataset()
		pixels, err := ds.DecodedPixelData()
		if err != nil {
			t.Fatalf("%s: decoding locally: %v", name, err)
		}
		uid := "1.8." + strconv.Itoa(len(instances)+1)
		_ = ds.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0018), dataelem.UI, uid))
		class, _ := ds.GetTextValue(tag.New(0x0008, 0x0016))
		data, err := EncodeDataset(ds, ds.TransferSyntaxUID())
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		instances = append(instances, storedInstance{class: strings.TrimRight(class, " \x00"), uid: uid,
			syntax: ds.TransferSyntaxUID(), data: data})
		want[uid] = pixels
	}

	ctx, cancel := timeout(t)
	defer cancel()
	o := &outcomes{}
	archive := &reportingArchive{storedArchive: storedArchive{instances: instances}, o: o, transcode: true}
	server, _ := startArchive(t, ctx, archive, SCPConfig{})
	var mu sync.Mutex
	got := map[string][]byte{}
	contexts := []PresentationContextItem{
		{ID: 1, AbstractSyntax: PatientRootQueryRetrieveGet, TransferSyntaxes: []string{ExplicitVRLittleEndianUID}},
	}
	seen := map[string]bool{}
	for _, i := range instances {
		if !seen[i.class] {
			seen[i.class] = true
			contexts = append(contexts, PresentationContextItem{ID: byte(2*len(contexts) + 1), AbstractSyntax: i.class,
				TransferSyntaxes: []string{ExplicitVRLittleEndianUID}})
		}
	}
	scu := NewSCU(SCUConfig{CallingAE: "REQUESTOR", CalledAE: "ARCHIVE", Address: server.Addr(),
		OnCStore: func(_ context.Context, _, uid string, ds *dataset.Dataset) uint16 {
			elem, _ := ds.Get(tag.New(0x7FE0, 0x0010))
			value, _ := elem.GetValue().([]byte)
			mu.Lock()
			got[uid] = value
			mu.Unlock()
			return StatusSuccess
		}})
	if err := scu.Associate(ctx, contexts); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = scu.Release(ctx) }()
	if _, err := scu.GetWithSOPClass(ctx, PatientRootQueryRetrieveGet, dataset.NewDataset(), RetrieveOptions{}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	for i, name := range names {
		uid := instances[i].uid
		value := got[uid]
		if len(value) == len(want[uid])+1 {
			value = value[:len(want[uid])]
		}
		if !bytes.Equal(value, want[uid]) {
			t.Errorf("%s (%s): %d bytes arrived, not the %d decoded", name, instances[i].syntax, len(got[uid]), len(want[uid]))
		}
		sum := sha256.Sum256(value)
		t.Logf("%s: sha256 of the pixels that arrived %x", name, sum)
		if r := o.only(t, uid); r.Err != nil || r.TransferSyntaxUID != ExplicitVRLittleEndianUID {
			t.Errorf("%s: %+v", name, r)
		}
	}
}

// TestCGetToARequestorWithoutRoleSelection replays the negotiation of a
// Horos C-GET: one storage context per class, each with ten transfer
// syntaxes, and no SCP/SCU Role Selection item. This SCP sends its C-STORE
// sub-operations on such contexts; it does not hold the requestor to the
// SCU role PS3.7 D.3.3.4 would give it. The context of each class is
// accepted in the requestor's first syntax this SCP supports, so an
// instance stored in another of the ten arrives only under Transcode.
func TestCGetToARequestorWithoutRoleSelection(t *testing.T) {
	ten := []string{ExplicitVRLittleEndianUID, ImplicitVRLittleEndianUID, ExplicitVRBigEndianUID,
		JPEGLosslessSV1UID, JPEGBaselineUID, JPEG2000LosslessUID, JPEG2000UID, RLELosslessUID,
		JPEGLSLosslessUID, DeflatedExplicitVRLittleEndianUID}
	ct, _ := nativeCT("1.4.1")
	mr, wantMR := nativeCT("1.4.2")
	_ = mr.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0016), dataelem.UI, MRImageStorageUID))
	instances := []storedInstance{
		{class: CTImageStorageUID, uid: "1.4.1", syntax: ExplicitVRLittleEndianUID, data: storedIn(t, ct, ExplicitVRLittleEndianUID)},
		{class: MRImageStorageUID, uid: "1.4.2", syntax: RLELosslessUID, data: storedIn(t, mr, RLELosslessUID)},
	}
	for _, transcode := range []bool{false, true} {
		t.Run(map[bool]string{false: "as stored", true: "Transcode"}[transcode], func(t *testing.T) {
			ctx, cancel := timeout(t)
			defer cancel()
			o := &outcomes{}
			archive := &reportingArchive{storedArchive: storedArchive{instances: instances}, o: o, transcode: transcode}
			server, _ := startArchive(t, ctx, archive, SCPConfig{})
			var mu sync.Mutex
			got := map[string][]byte{}
			scu := NewSCU(SCUConfig{CallingAE: "HOROS", CalledAE: "ARCHIVE", Address: server.Addr(),
				OnCStore: func(_ context.Context, _, uid string, ds *dataset.Dataset) uint16 {
					elem, _ := ds.Get(tag.New(0x7FE0, 0x0010))
					value, _ := elem.GetValue().([]byte)
					mu.Lock()
					got[uid] = value
					mu.Unlock()
					return StatusSuccess
				}})
			if err := scu.Associate(ctx, []PresentationContextItem{
				{ID: 1, AbstractSyntax: StudyRootQueryRetrieveGet, TransferSyntaxes: []string{ExplicitVRLittleEndianUID}},
				{ID: 3, AbstractSyntax: CTImageStorageUID, TransferSyntaxes: ten},
				{ID: 5, AbstractSyntax: MRImageStorageUID, TransferSyntaxes: ten},
			}); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = scu.Release(ctx) }()
			if len(scu.Association().peerUserInfo.RoleSelections) != 0 {
				t.Fatal("the association negotiated role selection")
			}
			if _, err := scu.GetWithSOPClass(ctx, StudyRootQueryRetrieveGet, dataset.NewDataset(), RetrieveOptions{}); err != nil {
				t.Logf("C-GET: %v", err)
			}
			mu.Lock()
			defer mu.Unlock()
			if _, ok := got["1.4.1"]; !ok {
				t.Error("the CT instance, stored in the accepted syntax, did not arrive")
			}
			if r := o.only(t, "1.4.1"); r.Err != nil || r.Status != StatusSuccess {
				t.Errorf("1.4.1: %+v", r)
			}
			r := o.only(t, "1.4.2")
			if transcode {
				if !bytes.Equal(got["1.4.2"], wantMR) || r.Err != nil || r.TransferSyntaxUID != ExplicitVRLittleEndianUID {
					t.Errorf("1.4.2: %+v, %d bytes arrived; want it decoded", r, len(got["1.4.2"]))
				}
			} else if !errors.Is(r.Err, ErrRetrieveNoContext) {
				t.Errorf("1.4.2: %+v, want ErrRetrieveNoContext", r)
			}
		})
	}
}
