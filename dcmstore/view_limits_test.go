package dcmstore_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/dcmstore"
	"github.com/amrshadid/go-dicom/internal/testseries"
	"github.com/amrshadid/go-dicom/multiframe"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/tag"
)

var tagPatientIDKey = tag.New(0x0010, 0x0020)

// patientsStore holds n patients, each a Classic CT series of three slices
// of size by size pixels, and the slices of each.
func patientsStore(t *testing.T, n, size int) (*dcmstore.Store, [][]*dataset.Dataset) {
	t.Helper()
	store, err := dcmstore.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	var all [][]*dataset.Dataset
	for p := 0; p < n; p++ {
		slices := testseries.Build(t, testseries.Spec{Modality: "CT", PatientID: fmt.Sprintf("P%03d", p),
			UIDBase: fmt.Sprintf("%s.100.%d", viewBase, p+1), Rows: size, Columns: size, Slices: 3, PixelSpacing: 0.5, Gap: 2})
		for _, ds := range slices {
			if _, err := store.Store(context.Background(), ds); err != nil {
				t.Fatal(err)
			}
		}
		all = append(all, slices)
	}
	return store, all
}

// viewIdentifier is an identifier in the view at the level given, with the
// keys given as tag, value pairs.
func viewIdentifier(t *testing.T, view, level string, keys ...any) *dataset.Dataset {
	t.Helper()
	identifier := dataset.NewDataset()
	testseries.Set(t, identifier, tagQRLevel, dataelem.CS, level)
	testseries.Set(t, identifier, tagQRView, dataelem.CS, view)
	for i := 0; i+1 < len(keys); i += 2 {
		tg := keys[i].(tag.Tag)
		vr := dataelem.UI
		if tg == tagPatientIDKey {
			vr = dataelem.LO
		}
		testseries.Set(t, identifier, tg, vr, keys[i+1])
	}
	return identifier
}

var (
	findAgreed     = network.QueryExtendedNegotiation{EnhancedConversion: true}.Encode()
	retrieveAgreed = network.RetrieveExtendedNegotiation{EnhancedConversion: true}.Encode()
)

// refusedWith fails unless err refuses the request with the status given
// and a comment that says to name a patient or a study.
func refusedWith(t *testing.T, what string, err error, status uint16) {
	t.Helper()
	var refused *network.StatusError
	if !errors.As(err, &refused) || refused.Status != status || refused.Comment == "" || len(refused.Comment) > 64 {
		t.Errorf("%s: %v, want status %04X with a comment", what, err, status)
	}
}

// TestViewRefusedPastItsLimit: a request in a view that would read more
// headers than ViewLimits.Instances is refused, a C-FIND with A700 and a
// C-GET or C-MOVE with A701, Refused: Out of Resources (PS3.4 Tables
// C.4-1, C.4-2, C.4-3), with an Error Comment that says to name a patient
// or a study; one naming a patient is answered.
func TestViewRefusedPastItsLimit(t *testing.T) {
	store, _ := patientsStore(t, 6, 4)
	store.SetViewLimits(dcmstore.ViewLimits{Instances: 10})
	handler := dcmstore.NewHandler(store)
	ctx := context.Background()

	_, err := handler.HandleCFind(ctx, &network.CFindRequest{AffectedSOPClass: network.StudyRootQueryRetrieveFind,
		DataSet: viewIdentifier(t, "ENHANCED", "SERIES", tagSeriesUIDKey, ""), ExtendedNegotiation: findAgreed})
	refusedWith(t, "C-FIND naming nobody", err, network.StatusQRRefusedOutOfResourcesFind)
	_, err = handler.HandleCGet(ctx, &network.CGetRequest{AffectedSOPClass: network.StudyRootQueryRetrieveGet,
		DataSet: viewIdentifier(t, "ENHANCED", "STUDY", tagStudyUID, ""), ExtendedNegotiation: retrieveAgreed})
	refusedWith(t, "C-GET naming nobody", err, network.StatusQRRefusedOutOfResourcesMove)
	_, err = handler.PlanCMove(ctx, &network.CMoveRequest{AffectedSOPClass: network.StudyRootQueryRetrieveMove,
		DataSet: viewIdentifier(t, "ENHANCED", "STUDY", tagStudyUID, ""), ExtendedNegotiation: retrieveAgreed})
	refusedWith(t, "C-MOVE naming nobody", err, network.StatusQRRefusedOutOfResourcesMove)

	responses, err := handler.HandleCFind(ctx, &network.CFindRequest{AffectedSOPClass: network.StudyRootQueryRetrieveFind,
		DataSet:             viewIdentifier(t, "ENHANCED", "SERIES", tagPatientIDKey, "P001", tagSeriesUIDKey, ""),
		ExtendedNegotiation: findAgreed})
	if err != nil || len(responses) != 1 || responses[0].Status != network.StatusPending {
		t.Errorf("a C-FIND naming one patient: %v, %d responses", err, len(responses))
	}
	// Without the view nothing is read, and nothing is refused.
	responses, err = handler.HandleCFind(ctx, &network.CFindRequest{AffectedSOPClass: network.StudyRootQueryRetrieveFind,
		DataSet: viewIdentifier(t, "", "SERIES", tagSeriesUIDKey, ""), ExtendedNegotiation: findAgreed})
	if err != nil || len(responses) != 6 {
		t.Errorf("a C-FIND in the default view: %v, %d responses", err, len(responses))
	}
}

// TestViewRefusalOverARealAssociation: the refusal reaches the peer as the
// status and Error Comment (0000,0902) of the final response.
func TestViewRefusalOverARealAssociation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	store, _ := patientsStore(t, 4, 4)
	store.SetViewLimits(dcmstore.ViewLimits{Instances: 5})
	scp := network.NewSCP(network.SCPConfig{AETitle: "ARCHIVE", BindAddress: "127.0.0.1", Port: freePort(t),
		AnswerSOPClassExtended: network.AnswerQueryRetrieveNegotiation(dcmstore.QueryNegotiation(),
			dcmstore.RetrieveNegotiation())})
	scp.SetHandler(dcmstore.NewHandler(store))
	scp.SetSupportedAbstractSyntaxes(dcmstore.SupportedSOPClasses())
	addr := serve(ctx, t, scp)

	scu := network.NewSCU(network.SCUConfig{CallingAE: "WORKSTATION", CalledAE: "ARCHIVE", Address: addr,
		ExtendedNegotiation: &network.ExtendedNegotiation{SOPClassExtended: []network.SOPClassExtendedNegotiation{
			{SOPClassUID: network.StudyRootQueryRetrieveFind, ServiceData: findAgreed},
			{SOPClassUID: network.StudyRootQueryRetrieveGet, ServiceData: retrieveAgreed},
		}}})
	if err := scu.Associate(ctx, append(queryContexts(), retrieveContexts()...)); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = scu.Release(ctx) }()

	found, err := scu.FindEach(ctx, network.StudyRootQueryRetrieveFind,
		viewIdentifier(t, "ENHANCED", "SERIES", tagSeriesUIDKey, ""), network.FindOptions{},
		func(network.FindMatch) error { return nil })
	if found == nil || found.Status != network.StatusQRRefusedOutOfResourcesFind || found.ErrorComment == "" {
		t.Errorf("C-FIND: %+v, %v", found, err)
	}
	got, err := scu.GetWithSOPClass(ctx, network.StudyRootQueryRetrieveGet,
		viewIdentifier(t, "ENHANCED", "STUDY", tagStudyUID, ""), network.RetrieveOptions{})
	if got == nil || got.Status != network.StatusQRRefusedOutOfResourcesMove || got.ErrorComment == "" {
		t.Errorf("C-GET: %+v, %v", got, err)
	}
}

// pixelData is a data set's Pixel Data.
func pixelData(t *testing.T, ds *dataset.Dataset) []byte {
	t.Helper()
	elem, ok := ds.Get(tag.New(0x7FE0, 0x0010))
	if !ok {
		t.Fatalf("%s has no Pixel Data", ds.TextOrEmpty(tagSOPInstanceKey))
	}
	b, ok := elem.Bytes()
	if !ok {
		t.Fatalf("Pixel Data is not bytes")
	}
	return b
}

// TestViewMakesPixelsWhenSent: a view is made from headers, and the pixels
// of what it made are made when a C-GET sends it, the same as converting
// the files: the frames of the slices for the ENHANCED view, and each
// frame alone for the CLASSIC view of an enhanced image.
func TestViewMakesPixelsWhenSent(t *testing.T) {
	store, patients := patientsStore(t, 2, 8)
	handler := dcmstore.NewHandler(store)
	ctx := context.Background()
	slices := patients[1]

	want, err := multiframe.ToEnhanced(slices, multiframe.Options{})
	if err != nil {
		t.Fatal(err)
	}
	response, err := handler.HandleCGet(ctx, &network.CGetRequest{AffectedSOPClass: network.StudyRootQueryRetrieveGet,
		DataSet:             viewIdentifier(t, "ENHANCED", "STUDY", tagStudyUID, slices[0].TextOrEmpty(tagStudyUID)),
		ExtendedNegotiation: retrieveAgreed})
	if err != nil || len(response.Instances) != 1 {
		t.Fatalf("C-GET: %v, %+v", err, response)
	}
	if !bytes.Equal(pixelData(t, response.Instances[0]), pixelData(t, want)) {
		t.Errorf("the enhanced image sent does not hold the slices' frames")
	}
	if a, b := response.Instances[0].TextOrEmpty(tagSOPInstanceKey), want.TextOrEmpty(tagSOPInstanceKey); a != b {
		t.Errorf("the enhanced image sent is %s, converting the files gives %s", a, b)
	}

	// The CLASSIC view of the enhanced image: each slice again.
	other, err := dcmstore.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = other.Close() })
	if _, err := other.Store(ctx, want); err != nil {
		t.Fatal(err)
	}
	identifier := viewIdentifier(t, "CLASSIC", "STUDY", tagStudyUID, slices[0].TextOrEmpty(tagStudyUID))
	response, err = dcmstore.NewHandler(other).HandleCGet(ctx, &network.CGetRequest{
		AffectedSOPClass: network.StudyRootQueryRetrieveGet, DataSet: identifier, ExtendedNegotiation: retrieveAgreed})
	if err != nil || len(response.Instances) != len(slices) {
		t.Fatalf("C-GET in the CLASSIC view: %v, %+v", err, response)
	}
	frames := map[string]bool{}
	for _, ds := range slices {
		frames[string(pixelData(t, ds))] = true
	}
	for _, ds := range response.Instances {
		if !frames[string(pixelData(t, ds))] {
			t.Errorf("%s sent pixels that are none of the slices'", ds.TextOrEmpty(tagSOPInstanceKey))
		}
	}
	// The bytes path makes the same.
	out := make(chan network.RetrieveItem, len(slices))
	if err := dcmstore.NewHandler(other).SendCGet(ctx, &network.CGetRequest{
		AffectedSOPClass: network.StudyRootQueryRetrieveGet, DataSet: identifier, ExtendedNegotiation: retrieveAgreed,
	}, out); err != nil {
		t.Fatal(err)
	}
	close(out)
	sent := 0
	for item := range out {
		body, err := item.Open(ctx)
		if err != nil {
			t.Fatal(err)
		}
		_ = body.Close()
		sent++
	}
	if sent != len(slices) {
		t.Errorf("SendCGet sent %d instances", sent)
	}
}

// viewFindCost is what a C-FIND in the ENHANCED view naming nobody
// allocates, and what the heap holds more after it, over a store of 30
// patients of three slices of size by size pixels; and the bytes of Pixel
// Data the store holds.
func viewFindCost(t *testing.T, size int) (allocated, kept, pixels int64) {
	t.Helper()
	store, patients := patientsStore(t, 30, size)
	for _, slices := range patients {
		for _, ds := range slices {
			pixels += int64(len(pixelData(t, ds)))
		}
	}
	handler := dcmstore.NewHandler(store)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	responses, err := handler.HandleCFind(context.Background(), &network.CFindRequest{
		AffectedSOPClass: network.StudyRootQueryRetrieveFind,
		DataSet:          viewIdentifier(t, "ENHANCED", "SERIES", tagSeriesUIDKey, ""), ExtendedNegotiation: findAgreed})
	runtime.GC()
	runtime.ReadMemStats(&after)
	if err != nil || len(responses) != 30 {
		t.Fatalf("C-FIND: %v, %d responses", err, len(responses))
	}
	if cached := dcmstore.ViewCacheBytes(store); cached <= 0 || cached > dcmstore.DefaultViewCacheBytes {
		t.Errorf("the view cache holds %d bytes", cached)
	}
	runtime.KeepAlive(store)
	return int64(after.TotalAlloc - before.TotalAlloc), int64(after.HeapAlloc) - int64(before.HeapAlloc), pixels
}

// TestViewReadsNoPixels: a C-FIND in a view naming nobody reads the
// headers of every patient and none of their pixels. With 576 times the
// Pixel Data (384 by 384 slices against 16 by 16) it allocates no more
// than an eighth of that Pixel Data more, and the heap it leaves holds no
// more than a sixteenth of it: the cost is the headers', whatever the
// images weigh.
func TestViewReadsNoPixels(t *testing.T) {
	smallAllocated, _, _ := viewFindCost(t, 16)
	allocated, kept, pixels := viewFindCost(t, 384)
	if allocated-smallAllocated > pixels/8 {
		t.Errorf("the C-FIND allocated %d bytes, %d with small images, against %d bytes of Pixel Data held",
			allocated, smallAllocated, pixels)
	}
	if kept > pixels/16 {
		t.Errorf("the heap holds %d bytes more after the C-FIND, against %d bytes of Pixel Data held", kept, pixels)
	}
}

// TestViewCacheStaysWithinItsBound: whatever is asked, the views kept
// never cost more than ViewLimits.CacheBytes; the oldest are dropped. A
// patient whose view is larger than the bound is refused.
func TestViewCacheStaysWithinItsBound(t *testing.T) {
	store, patients := patientsStore(t, 6, 4)
	handler := dcmstore.NewHandler(store)
	ctx := context.Background()
	findPatient := func(p int) ([]*network.CFindResponse, error) {
		return handler.HandleCFind(ctx, &network.CFindRequest{AffectedSOPClass: network.StudyRootQueryRetrieveFind,
			DataSet: viewIdentifier(t, "ENHANCED", "SERIES", tagPatientIDKey, fmt.Sprintf("P%03d", p),
				tagSeriesUIDKey, ""), ExtendedNegotiation: findAgreed})
	}
	if _, err := findPatient(0); err != nil {
		t.Fatal(err)
	}
	one := dcmstore.ViewCacheBytes(store)
	if one <= 0 {
		t.Fatalf("the view of a patient cost %d bytes", one)
	}
	bound := one * 5 / 2
	store.SetViewLimits(dcmstore.ViewLimits{CacheBytes: bound})
	for round := 0; round < 2; round++ {
		for p := range patients {
			if r, err := findPatient(p); err != nil || len(r) != 1 {
				t.Fatalf("patient %d: %v, %d responses", p, err, len(r))
			}
			if got := dcmstore.ViewCacheBytes(store); got > bound || got < one {
				t.Errorf("after patient %d the cache holds %d bytes, bound %d", p, got, bound)
			}
		}
	}
	store.SetViewLimits(dcmstore.ViewLimits{CacheBytes: one / 2})
	if got := dcmstore.ViewCacheBytes(store); got > one/2 {
		t.Errorf("a smaller bound left %d bytes in the cache", got)
	}
	_, err := findPatient(3)
	refusedWith(t, "a patient larger than the bound", err, network.StatusQRRefusedOutOfResourcesFind)
}

// The views are made from the files the store holds, so a file removed
// under the store is in the view as the index has it.
func TestViewOfAnUnreadableInstance(t *testing.T) {
	store, patients := patientsStore(t, 1, 4)
	inst, ok := store.Instance(patients[0][1].TextOrEmpty(tagSOPInstanceKey))
	if !ok {
		t.Fatal("the slice is not indexed")
	}
	if err := os.Remove(filepath.Join(store.Root(), filepath.FromSlash(inst.Path))); err != nil {
		t.Fatal(err)
	}
	responses, err := dcmstore.NewHandler(store).HandleCFind(context.Background(), &network.CFindRequest{
		AffectedSOPClass: network.StudyRootQueryRetrieveFind,
		DataSet:          viewIdentifier(t, "ENHANCED", "IMAGE", tagSOPInstanceKey, ""), ExtendedNegotiation: findAgreed})
	if err != nil || len(responses) != 2 {
		t.Errorf("C-FIND: %v, %d responses, want the enhanced image of two slices and the unreadable one", err, len(responses))
	}
}
