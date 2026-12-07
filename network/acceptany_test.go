package network

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/uid"
)

// TestEveryRetiredStorageClassIsListed: every storage SOP class the UID
// registry holds as retired is in RetiredStorageSOPClassUIDs, once, and
// nothing else is. Old modalities still send Ultrasound Image Storage
// (Retired) and its kin, and a default SCP refused all of them.
func TestEveryRetiredStorageClassIsListed(t *testing.T) {
	listed := map[string]int{}
	for _, class := range RetiredStorageSOPClassUIDs() {
		listed[class]++
		info := uid.GetUIDInfo(class)
		if info == nil || info.Type != "SOPClass" || !info.IsRetired {
			t.Errorf("%s is listed as a retired storage class: %+v", class, info)
		}
	}
	for class, n := range listed {
		if n > 1 {
			t.Errorf("%s is listed %d times", class, n)
		}
	}
	retired := 0
	for _, u := range uid.AllUIDs() {
		info := u.Info()
		if info == nil || info.Type != "SOPClass" || !info.IsRetired || !storageClassName(info.Name) {
			continue
		}
		retired++
		if listed[info.UID] == 0 {
			t.Errorf("%s %s is a retired storage class and is not listed", info.UID, info.Name)
		}
	}
	// PS3.6 2026d: nineteen retired classes named "... Storage", "... Storage
	// - Trial" or "... Storage SOP Class", and Stored Print Storage SOP Class.
	if retired != 20 || len(listed) != 20 {
		t.Errorf("%d retired storage classes in the registry, %d listed, want 20", retired, len(listed))
	}
	for _, class := range []string{
		"1.2.840.10008.5.1.4.1.1.6",    // Ultrasound Image Storage (Retired)
		"1.2.840.10008.5.1.4.1.1.3",    // Ultrasound Multi-frame Image Storage (Retired)
		"1.2.840.10008.5.1.4.1.1.5",    // Nuclear Medicine Image Storage (Retired)
		"1.2.840.10008.5.1.4.1.1.12.3", // X-Ray Angiographic Bi-Plane Image Storage
		"1.2.840.10008.5.1.4.1.1.88.1", // Text SR Storage - Trial
		"1.2.840.10008.5.1.4.1.1.8",    // Standalone Overlay Storage
	} {
		if listed[class] == 0 {
			t.Errorf("%s is not listed", class)
		}
	}
}

// TestADefaultSCPAcceptsRetiredStorageClasses: a default SCP accepts the
// retired storage classes as it does the current ones.
func TestADefaultSCPAcceptsRetiredStorageClasses(t *testing.T) {
	supported := defaultSupportedAbstractSyntaxes()
	for _, class := range RetiredStorageSOPClassUIDs() {
		if !supported[class] {
			t.Errorf("a default SCP refuses %s", class)
		}
	}
}

// TestAcceptStorageLikeTellsStorageFromServices pins each rule of
// AcceptStorageLike.
func TestAcceptStorageLikeTellsStorageFromServices(t *testing.T) {
	for _, c := range []struct {
		uid  string
		want AbstractSyntaxDecision
		why  string
	}{
		{CTImageStorageSOP, AcceptAsStorage, "a current storage class"},
		{"1.2.840.10008.5.1.4.1.1.6", AcceptAsStorage, "a retired storage class"},
		{"1.2.840.10008.5.1.4.34.7", AcceptAsStorage, "a storage class outside the storage arc"},
		{"1.2.840.10008.5.1.4.1.1.200.4", Refuse, "a FIND model under the storage arc"},
		{"1.2.840.10008.5.1.4.1.1.201.2", Refuse, "Inventory - FIND under the storage arc"},
		{"1.2.840.10008.5.1.4.1.1.201.1.1", Refuse, "a well-known instance under the storage arc"},
		{StudyRootQueryRetrieveFind, Refuse, "a query model"},
		{ModalityWorklistInformationModelFindUID, Refuse, "a worklist model"},
		{StorageCommitmentPushModelUID, Refuse, "storage commitment"},
		{"1.2.840.10008.1.3.10", Refuse, "Media Storage Directory Storage"},
		{ExplicitVRLittleEndianUID, Refuse, "a transfer syntax"},
		{VerificationSOPClassUID, Refuse, "verification"},
		{"1.2.840.10008.5.1.4.1.1.999.1", AcceptAsStorage, "an unknown UID under the storage arc"},
		{"1.2.840.10008.5.1.4.99.1", Refuse, "an unknown UID under another standard arc"},
		{"1.2.840.10008.99", Refuse, "an unknown standard UID"},
		{"1.3.12.2.1107.5.9.1", AcceptAsStorage, "Siemens CSA Non-Image Storage"},
		{"1.2.840.113619.4.27", AcceptAsStorage, "a GE private class"},
		{"", Refuse, "nothing"},
		{"not.a.uid", Refuse, "not a UID"},
	} {
		if got := AcceptStorageLike(c.uid, RoleProposal{}); got != c.want {
			t.Errorf("%s (%s): %v, want %v", c.uid, c.why, got, c.want)
		}
	}
}

// TestIsKnownNonStorageSOPClass: what the registry holds and is not a storage
// class, and nothing the registry does not hold.
func TestIsKnownNonStorageSOPClass(t *testing.T) {
	for uid, want := range map[string]bool{
		StudyRootQueryRetrieveFind:      true,
		"1.2.840.10008.5.1.4.1.1.200.4": true,
		ExplicitVRLittleEndianUID:       true,
		CTImageStorageSOP:               false,
		"1.2.840.10008.5.1.4.1.1.6":     false,
		"1.3.12.2.1107.5.9.1":           false,
		"1.2.840.10008.5.1.4.99.1":      false,
	} {
		if got := IsKnownNonStorageSOPClass(uid); got != want {
			t.Errorf("IsKnownNonStorageSOPClass(%s) = %v, want %v", uid, got, want)
		}
	}
}

// Classes and syntaxes the tests below propose that no registry knows.
const (
	siemensCSANonImage  = "1.3.12.2.1107.5.9.1"
	geImplicitBigEndian = "1.2.840.113619.5.2"
)

// acceptServer starts an SCP with the default abstract syntaxes and cfg's
// hooks, serving h, and returns an SCU associated with it on contexts.
func acceptServer(t *testing.T, cfg SCPConfig, h Handler, contexts []PresentationContextItem) (*SCU, context.Context) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	cfg.AETitle, cfg.Port, cfg.BindAddress = "ACCEPT", 0, "127.0.0.1"
	server, err := StartServer(context.Background(), cfg, h)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Stop)
	scu := NewSCU(SCUConfig{CallingAE: "SCU", CalledAE: "ACCEPT", Address: server.Addr()})
	if err := scu.Associate(ctx, contexts); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = scu.Release(ctx) })
	return scu, ctx
}

// acceptedSyntax is the transfer syntax the SCP accepted for contextID, or ""
// when it refused the context.
func acceptedSyntax(scu *SCU, contextID byte) string {
	if pc, ok := scu.Association().AcceptedContexts()[contextID]; ok {
		return pc.TransferSyntax
	}
	return ""
}

// TestAnUnknownClassIsRefusedByDefault: with no AcceptAbstractSyntax, a
// private class is refused at negotiation, as before.
func TestAnUnknownClassIsRefusedByDefault(t *testing.T) {
	scu, _ := acceptServer(t, SCPConfig{}, &sinkHandler{}, []PresentationContextItem{
		{ID: 1, AbstractSyntax: siemensCSANonImage, TransferSyntaxes: []string{ExplicitVRLittleEndianUID}},
		{ID: 3, AbstractSyntax: VerificationSOPClassUID, TransferSyntaxes: []string{ImplicitVRLittleEndianUID}},
	})
	if ts := acceptedSyntax(scu, 1); ts != "" {
		t.Errorf("a private class was accepted with %s", ts)
	}
}

// TestAContextAcceptedAsStorageTakesOnlyCStore: a private class accepted by
// AcceptStorageLike takes a C-STORE, and a C-FIND sent on its context is
// answered 0211H, Unrecognized Operation, without reaching the handler; the
// association then serves the next request.
func TestAContextAcceptedAsStorageTakesOnlyCStore(t *testing.T) {
	sink := &sinkHandler{}
	scu, ctx := acceptServer(t, SCPConfig{AcceptAbstractSyntax: AcceptStorageLike}, sink, []PresentationContextItem{
		{ID: 1, AbstractSyntax: siemensCSANonImage, TransferSyntaxes: []string{ExplicitVRLittleEndianUID}},
		{ID: 3, AbstractSyntax: StudyRootQueryRetrieveFind, TransferSyntaxes: []string{ImplicitVRLittleEndianUID}},
	})
	if ts := acceptedSyntax(scu, 1); ts != ExplicitVRLittleEndianUID {
		t.Fatalf("the private class was not accepted: %q", ts)
	}
	data := []byte{0x08, 0x00, 0x16, 0x00, 'U', 'I', 0x02, 0x00, '1', 0}
	if status := sendRaw(ctx, t, scu, 1, BuildCStoreRQ(1, siemensCSANonImage, "1.2.3.4", 0), data); status != StatusSuccess {
		t.Fatalf("C-STORE of a private class: status 0x%04X", status)
	}
	if status := sendRaw(ctx, t, scu, 1, BuildCFindRQ(2, siemensCSANonImage, 0), data); status != StatusUnrecognizedOperation {
		t.Errorf("C-FIND on a storage-only context: status 0x%04X, want 0211", status)
	}
	if status := sendRaw(ctx, t, scu, 1, BuildCStoreRQ(3, siemensCSANonImage, "1.2.3.5", 0), data); status != StatusSuccess {
		t.Fatalf("the C-STORE after the refusal: status 0x%04X", status)
	}
	if n := sink.calls.Load(); n != 2 {
		t.Errorf("the handler was called %d times, want 2", n)
	}
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if !bytes.Equal(sink.data[0], data) {
		t.Errorf("the handler was given % x, want % x", sink.data[0], data)
	}
}

// TestAcceptAbstractSyntaxIsAskedOnlyAboutWhatTheSCPLacks: a class the SCP
// supports is never put to the hook, a refusal by it leaves the context
// refused, and a panic in it refuses the context rather than the
// association.
func TestAcceptAbstractSyntaxIsAskedOnlyAboutWhatTheSCPLacks(t *testing.T) {
	var asked []string
	var mu sync.Mutex
	decide := func(uid string, _ RoleProposal) AbstractSyntaxDecision {
		mu.Lock()
		asked = append(asked, uid)
		mu.Unlock()
		switch uid {
		case "1.2.826.0.1.3680043.2.1":
			panic("decided nothing")
		case "1.2.826.0.1.3680043.2.2":
			return Refuse
		}
		return AcceptAsStorage
	}
	scu, _ := acceptServer(t, SCPConfig{AcceptAbstractSyntax: decide}, &sinkHandler{}, []PresentationContextItem{
		{ID: 1, AbstractSyntax: CTImageStorageUID, TransferSyntaxes: []string{ExplicitVRLittleEndianUID}},
		{ID: 3, AbstractSyntax: "1.2.826.0.1.3680043.2.1", TransferSyntaxes: []string{ExplicitVRLittleEndianUID}},
		{ID: 5, AbstractSyntax: "1.2.826.0.1.3680043.2.2", TransferSyntaxes: []string{ExplicitVRLittleEndianUID}},
		{ID: 7, AbstractSyntax: "1.2.826.0.1.3680043.2.3", TransferSyntaxes: []string{ExplicitVRLittleEndianUID}},
		{ID: 9, AbstractSyntax: "1.2.826.0.1.3680043.2.3", TransferSyntaxes: []string{ImplicitVRLittleEndianUID}},
	})
	for id, want := range map[byte]bool{1: true, 3: false, 5: false, 7: true, 9: true} {
		if got := acceptedSyntax(scu, id) != ""; got != want {
			t.Errorf("context %d accepted %v, want %v", id, got, want)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(asked, " ") != "1.2.826.0.1.3680043.2.1 1.2.826.0.1.3680043.2.2 1.2.826.0.1.3680043.2.3" {
		t.Errorf("the hook was asked about %q", asked)
	}
}

// TestAnUnknownTransferSyntaxIsAcceptedOnlyForAStreamingStore: a private
// transfer syntax AcceptTransferSyntax allows is accepted on a storage
// context of a handler that takes C-STOREs as a stream, whose bytes the SCP
// never decodes; it is refused for a query context and for a handler that is
// given decoded data sets, and a syntax the SCP supports is preferred to it.
func TestAnUnknownTransferSyntaxIsAcceptedOnlyForAStreamingStore(t *testing.T) {
	allow := func(_, ts string) bool { return ts == geImplicitBigEndian }
	contexts := []PresentationContextItem{
		{ID: 1, AbstractSyntax: CTImageStorageUID, TransferSyntaxes: []string{geImplicitBigEndian}},
		{ID: 3, AbstractSyntax: StudyRootQueryRetrieveFind, TransferSyntaxes: []string{geImplicitBigEndian}},
		{ID: 5, AbstractSyntax: MRImageStorageSOP, TransferSyntaxes: []string{geImplicitBigEndian, ExplicitVRLittleEndianUID}},
		{ID: 7, AbstractSyntax: siemensCSANonImage, TransferSyntaxes: []string{geImplicitBigEndian}},
		{ID: 9, AbstractSyntax: "1.2.840.10008.5.1.4.1.1.6", TransferSyntaxes: []string{geImplicitBigEndian}},
	}
	cfg := SCPConfig{AcceptAbstractSyntax: AcceptStorageLike, AcceptTransferSyntax: allow}

	sink := &sinkHandler{}
	scu, ctx := acceptServer(t, cfg, sink, contexts)
	for id, want := range map[byte]string{1: geImplicitBigEndian, 3: "", 5: ExplicitVRLittleEndianUID,
		7: geImplicitBigEndian, 9: geImplicitBigEndian} {
		if got := acceptedSyntax(scu, id); got != want {
			t.Errorf("streaming handler, context %d: accepted %q, want %q", id, got, want)
		}
	}
	data := []byte{0x00, 0x08, 0x00, 0x16, 0x00, 0x00, 0x00, 0x02, '1', 0}
	if status := sendRaw(ctx, t, scu, 1, BuildCStoreRQ(1, CTImageStorageUID, "1.2.3.4", 0), data); status != StatusSuccess {
		t.Fatalf("C-STORE in a private syntax: status 0x%04X", status)
	}
	sink.mu.Lock()
	if len(sink.ts) != 1 || sink.ts[0] != geImplicitBigEndian || !bytes.Equal(sink.data[0], data) {
		t.Errorf("the handler was given %q, % x", sink.ts, sink.data)
	}
	sink.mu.Unlock()

	scu, _ = acceptServer(t, cfg, &countingStore{}, contexts)
	for id, want := range map[byte]string{1: "", 3: "", 5: ExplicitVRLittleEndianUID, 7: "", 9: ""} {
		if got := acceptedSyntax(scu, id); got != want {
			t.Errorf("decoding handler, context %d: accepted %q, want %q", id, got, want)
		}
	}

	scu, _ = acceptServer(t, SCPConfig{AcceptAbstractSyntax: AcceptStorageLike}, &sinkHandler{}, contexts)
	if got := acceptedSyntax(scu, 1); got != "" {
		t.Errorf("without AcceptTransferSyntax a private syntax was accepted: %q", got)
	}
}
