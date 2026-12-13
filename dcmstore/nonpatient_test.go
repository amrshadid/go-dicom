package dcmstore_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/dcmstore"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/tag"
)

var (
	tagHangingProtocolName = tag.New(0x0072, 0x0002)
	tagPaletteLabel        = tag.New(0x0070, 0x0080) // Content Label
	tagPixelData           = tag.New(0x7FE0, 0x0010)
	tagFrameExtraction     = tag.New(0x0008, 0x1164)
	tagSimpleFrameList     = tag.New(0x0008, 0x1161)
)

const multiFrameByteSC = "1.2.840.10008.5.1.4.1.1.7.2"

// nonPatientStore holds two hanging protocols, a color palette, a CT image
// with pixel data, and a four-frame secondary capture whose frame k is all
// k.
func nonPatientStore(t *testing.T) *dcmstore.Store {
	t.Helper()
	store, err := dcmstore.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	put := func(elements ...dataelem.DataElement) {
		t.Helper()
		ds := dataset.NewDataset()
		for i := range elements {
			if err := ds.Add(&elements[i]); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := store.Store(context.Background(), ds); err != nil {
			t.Fatal(err)
		}
	}
	us := func(t tag.Tag, v byte) dataelem.DataElement {
		return *dataelem.NewDataElement(t, dataelem.US, []byte{v, 0})
	}
	put(key(tagSOPClassKey, dataelem.UI, network.HangingProtocolStorageUID), key(tagSOPUIDKey, dataelem.UI, "1.9.7.1"),
		key(tagHangingProtocolName, dataelem.SH, "CHEST PA"))
	put(key(tagSOPClassKey, dataelem.UI, network.HangingProtocolStorageUID), key(tagSOPUIDKey, dataelem.UI, "1.9.7.2"),
		key(tagHangingProtocolName, dataelem.SH, "BRAIN MR"))
	put(key(tagSOPClassKey, dataelem.UI, network.ColorPaletteStorageUID), key(tagSOPUIDKey, dataelem.UI, "1.9.7.3"),
		key(tagPaletteLabel, dataelem.CS, "HOT_IRON"))
	put(key(tagSOPClassKey, dataelem.UI, "1.2.840.10008.5.1.4.1.1.2"), key(tagSOPUIDKey, dataelem.UI, "1.9.7.4"),
		key(tagStudyUID, dataelem.UI, "1.9.7"), key(tagPatientNameKey, dataelem.PN, "DOE^JANE"),
		us(tag.New(0x0028, 0x0010), 2), us(tag.New(0x0028, 0x0011), 2), us(tag.New(0x0028, 0x0002), 1),
		us(tag.New(0x0028, 0x0100), 8), us(tag.New(0x0028, 0x0101), 8), us(tag.New(0x0028, 0x0102), 7),
		us(tag.New(0x0028, 0x0103), 0), key(tag.New(0x0028, 0x0004), dataelem.CS, "MONOCHROME2"),
		*dataelem.NewDataElement(tagPixelData, dataelem.OB, []byte{1, 2, 3, 4}))
	put(key(tagSOPClassKey, dataelem.UI, multiFrameByteSC), key(tagSOPUIDKey, dataelem.UI, "1.9.7.5"),
		key(tagStudyUID, dataelem.UI, "1.9.7"), key(tagPatientNameKey, dataelem.PN, "DOE^JANE"),
		key(tagNumberOfFrames, dataelem.IS, "4"),
		us(tag.New(0x0028, 0x0010), 2), us(tag.New(0x0028, 0x0011), 2), us(tag.New(0x0028, 0x0002), 1),
		us(tag.New(0x0028, 0x0100), 8), us(tag.New(0x0028, 0x0101), 8), us(tag.New(0x0028, 0x0102), 7),
		us(tag.New(0x0028, 0x0103), 0), key(tag.New(0x0028, 0x0004), dataelem.CS, "MONOCHROME2"),
		*dataelem.NewDataElement(tagPixelData, dataelem.OB, []byte{1, 1, 1, 1, 2, 2, 2, 2, 3, 3, 3, 3, 4, 4, 4, 4}))
	return store
}

var tagSOPClassKey = tag.New(0x0008, 0x0016)

// noLevel is an identifier of the keys given and no Query/Retrieve Level,
// as the non-patient models have none (PS3.4 U.4.1).
func noLevel(keys ...dataelem.DataElement) *dataset.Dataset {
	ds := dataset.NewDataset()
	for i := range keys {
		_ = ds.Add(&keys[i])
	}
	return ds
}

// TestNonPatientQuery: a C-FIND on the Hanging Protocol model matches the
// hanging protocols alone, by their attributes, and answers with the keys
// asked for (PS3.4 U.4.1); the Color Palette model finds the palette.
func TestNonPatientQuery(t *testing.T) {
	store := nonPatientStore(t)
	responses := cfind(t, store, network.HangingProtocolInformationModelFindUID, network.QueryExtendedNegotiation{},
		noLevel(key(tagHangingProtocolName, dataelem.SH, "CHEST*"), key(tagSOPUIDKey, dataelem.UI, "")))
	if got := strings.Join(uidsOf(t, responses, tagSOPUIDKey), ","); got != "1.9.7.1" {
		t.Fatalf("hanging protocols found: %q, want 1.9.7.1", got)
	}
	if name, _ := responses[0].DataSet.Get(tagHangingProtocolName); valueOf(name) != "CHEST PA" {
		t.Errorf("Hanging Protocol Name %q", valueOf(name))
	}
	all := cfind(t, store, network.HangingProtocolInformationModelFindUID, network.QueryExtendedNegotiation{},
		noLevel(key(tagSOPUIDKey, dataelem.UI, "")))
	if got := strings.Join(uidsOf(t, all, tagSOPUIDKey), ","); got != "1.9.7.1,1.9.7.2" {
		t.Errorf("every hanging protocol: %q", got)
	}
	palettes := cfind(t, store, network.ColorPaletteInformationModelFindUID, network.QueryExtendedNegotiation{},
		noLevel(key(tagSOPUIDKey, dataelem.UI, ""), key(tagPaletteLabel, dataelem.CS, "")))
	if got := strings.Join(uidsOf(t, palettes, tagSOPUIDKey), ","); got != "1.9.7.3" {
		t.Errorf("palettes: %q", got)
	}
}

// TestNonPatientRetrieveCounts: a C-MOVE or C-GET on a non-patient model
// names its instances by SOP Instance UID, one or a list, and only those of
// the model's storage classes (PS3.4 U.4.2, U.4.3); one without a SOP
// Instance UID is A900.
func TestNonPatientRetrieveCounts(t *testing.T) {
	h := dcmstore.NewHandler(nonPatientStore(t))
	ctx := context.Background()
	for _, c := range []struct {
		class, uids string
		want        int
	}{
		{network.HangingProtocolInformationModelGetUID, "1.9.7.1", 1},
		{network.HangingProtocolInformationModelMoveUID, `1.9.7.1\1.9.7.2\1.9.7.3`, 2},
		{network.ColorPaletteInformationModelGetUID, `1.9.7.3\1.9.7.4`, 1},
	} {
		n, err := h.CountCGetMatches(ctx, &network.CGetRequest{AffectedSOPClass: c.class,
			DataSet: noLevel(key(tagSOPUIDKey, dataelem.UI, c.uids))})
		if err != nil || n != c.want {
			t.Errorf("%s %s: %d, %v; want %d", c.class, c.uids, n, err, c.want)
		}
	}
	_, err := h.CountCGetMatches(ctx, &network.CGetRequest{AffectedSOPClass: network.HangingProtocolInformationModelGetUID,
		DataSet: noLevel(key(tagHangingProtocolName, dataelem.SH, "CHEST PA"))})
	if status, _ := statusOfError(err); status != network.StatusQRIdentifierNotMatch {
		t.Errorf("no SOP Instance UID: %v, want A900", err)
	}
}

// statusOfError is the DIMSE status an error a handler returned chooses.
func statusOfError(err error) (uint16, bool) {
	var se *network.StatusError
	if errors.As(err, &se) {
		return se.Status, true
	}
	var coded interface{ DIMSEStatus() uint16 }
	if errors.As(err, &coded) {
		return coded.DIMSEStatus(), true
	}
	return 0, false
}

// getting is an archive over store and an SCU associated with it for
// sopClass and the storage classes it gets back, which records what arrives.
type getting struct {
	scu      *network.SCU
	mu       sync.Mutex
	received []*dataset.Dataset
}

func getFrom(t *testing.T, ctx context.Context, store *dcmstore.Store, sopClass string, storage ...string) *getting {
	t.Helper()
	scp := network.NewSCP(network.SCPConfig{AETitle: "ARCHIVE", BindAddress: "127.0.0.1", Port: freePort(t)})
	scp.SetHandler(dcmstore.NewHandler(store))
	scp.SetSupportedAbstractSyntaxes(dcmstore.SupportedSOPClasses())
	addr := serve(ctx, t, scp)
	g := &getting{}
	g.scu = network.NewSCU(network.SCUConfig{CallingAE: "VIEWER", CalledAE: "ARCHIVE", Address: addr,
		OnCStore: func(_ context.Context, _, _ string, ds *dataset.Dataset) uint16 {
			g.mu.Lock()
			defer g.mu.Unlock()
			g.received = append(g.received, ds)
			return network.StatusSuccess
		}})
	contexts := []network.PresentationContextItem{{ID: 1, AbstractSyntax: sopClass, TransferSyntaxes: network.DefaultTransferSyntaxes()}}
	for i, class := range storage {
		contexts = append(contexts, network.PresentationContextItem{ID: byte(2*i + 3), AbstractSyntax: class,
			TransferSyntaxes: network.DefaultTransferSyntaxes()})
	}
	if err := g.scu.Associate(ctx, contexts); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = g.scu.Release(context.Background()) })
	return g
}

// TestCompositeInstanceRootRetrieve: IMAGE level gets the instances named;
// FRAME level gets a new instance of the frames the Frame Range Key names,
// with a new SOP Instance UID and the Frame Extraction Sequence (PS3.4
// Y.4.2.3); frames the instance does not have fail the sub-operation; a
// FRAME level identifier with no Frame Range Key, or with two SOP Instance
// UIDs, is A900.
func TestCompositeInstanceRootRetrieve(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	store := nonPatientStore(t)
	g := getFrom(t, ctx, store, network.CompositeInstanceRootRetrieveGetUID, multiFrameByteSC, "1.2.840.10008.5.1.4.1.1.2")

	result, err := g.scu.GetWithSOPClass(ctx, network.CompositeInstanceRootRetrieveGetUID,
		identifierOf("IMAGE", key(tagSOPUIDKey, dataelem.UI, `1.9.7.4\1.9.7.5`)), network.RetrieveOptions{})
	if err != nil || result.Status != network.StatusSuccess || len(g.received) != 2 {
		t.Fatalf("IMAGE level: %+v, %v, %d received", result, err, len(g.received))
	}

	g.received = nil
	frames := identifierOf("FRAME", key(tagSOPUIDKey, dataelem.UI, "1.9.7.5"),
		*dataelem.NewDataElement(tagSimpleFrameList, dataelem.UL, []byte{2, 0, 0, 0, 4, 0, 0, 0}))
	result, err = g.scu.GetWithSOPClass(ctx, network.CompositeInstanceRootRetrieveGetUID, frames, network.RetrieveOptions{})
	if err != nil || result.Status != network.StatusSuccess || len(g.received) != 1 {
		t.Fatalf("FRAME level: %+v, %v, %d received", result, err, len(g.received))
	}
	got := g.received[0]
	if n, _ := got.Get(tagNumberOfFrames); strings.TrimSpace(valueOf(n)) != "2" {
		t.Errorf("Number of Frames %q", valueOf(n))
	}
	if px, _ := got.Get(tagPixelData); px == nil {
		t.Error("no Pixel Data")
	} else if b, _ := px.Bytes(); !bytes.Equal(b, []byte{2, 2, 2, 2, 4, 4, 4, 4}) {
		t.Errorf("Pixel Data % x, want frames 2 and 4", b)
	}
	if u, _ := got.Get(tagSOPUIDKey); valueOf(u) == "1.9.7.5" || valueOf(u) == "" {
		t.Errorf("SOP Instance UID %q, want a new one", valueOf(u))
	}
	if _, ok := got.Get(tagFrameExtraction); !ok {
		t.Error("no Frame Extraction Sequence")
	}

	g.received = nil
	past := identifierOf("FRAME", key(tagSOPUIDKey, dataelem.UI, "1.9.7.5"),
		*dataelem.NewDataElement(tagSimpleFrameList, dataelem.UL, []byte{9, 0, 0, 0}))
	result, err = g.scu.GetWithSOPClass(ctx, network.CompositeInstanceRootRetrieveGetUID, past, network.RetrieveOptions{})
	if err != nil || result.Failed != 1 || len(g.received) != 0 {
		t.Errorf("frame 9 of 4: %+v, %v, %d received; want one failed sub-operation", result, err, len(g.received))
	}

	for name, id := range map[string]*dataset.Dataset{
		"no frame range": identifierOf("FRAME", key(tagSOPUIDKey, dataelem.UI, "1.9.7.5")),
		"two instances": identifierOf("FRAME", key(tagSOPUIDKey, dataelem.UI, `1.9.7.4\1.9.7.5`),
			*dataelem.NewDataElement(tagSimpleFrameList, dataelem.UL, []byte{1, 0, 0, 0})),
		"STUDY level": identifierOf("STUDY", key(tagStudyUID, dataelem.UI, "1.9.7")),
	} {
		result, _ := g.scu.GetWithSOPClass(ctx, network.CompositeInstanceRootRetrieveGetUID, id, network.RetrieveOptions{})
		if result == nil || result.Status != network.StatusQRIdentifierNotMatch {
			t.Errorf("%s: %+v, want A900", name, result)
		}
	}
}

// TestRetrieveWithoutBulkData: a C-GET on Composite Instance Retrieve
// Without Bulk Data sends the instance without its Pixel Data, and the
// rest as stored (PS3.4 Z.4.2.3.1).
func TestRetrieveWithoutBulkData(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	store := nonPatientStore(t)
	g := getFrom(t, ctx, store, network.CompositeInstanceRetrieveWithoutBulkDataUID, "1.2.840.10008.5.1.4.1.1.2")
	result, err := g.scu.GetWithSOPClass(ctx, network.CompositeInstanceRetrieveWithoutBulkDataUID,
		identifierOf("IMAGE", key(tagSOPUIDKey, dataelem.UI, "1.9.7.4")), network.RetrieveOptions{})
	if err != nil || result.Status != network.StatusSuccess || len(g.received) != 1 {
		t.Fatalf("%+v, %v, %d received", result, err, len(g.received))
	}
	got := g.received[0]
	if _, ok := got.Get(tagPixelData); ok {
		t.Error("Pixel Data sent")
	}
	if name, _ := got.Get(tagPatientNameKey); valueOf(name) != "DOE^JANE" {
		t.Errorf("Patient's Name %q", valueOf(name))
	}
	if u, _ := got.Get(tagSOPUIDKey); valueOf(u) != "1.9.7.4" {
		t.Errorf("SOP Instance UID %q", valueOf(u))
	}
}

// TestNonPatientModelsAreSupported: SupportedSOPClasses accepts the models
// the Handler now answers.
func TestNonPatientModelsAreSupported(t *testing.T) {
	supported := map[string]bool{}
	for _, c := range dcmstore.SupportedSOPClasses() {
		supported[c] = true
	}
	for _, c := range []string{network.HangingProtocolStorageUID, network.ColorPaletteStorageUID,
		network.ProtocolApprovalStorageUID, network.HangingProtocolInformationModelFindUID, network.ColorPaletteInformationModelMoveUID,
		network.ProtocolApprovalInformationModelGetUID, network.CompositeInstanceRootRetrieveGetUID,
		network.CompositeInstanceRootRetrieveMoveUID, network.CompositeInstanceRetrieveWithoutBulkDataUID} {
		if !supported[c] {
			t.Errorf("%s is not supported", c)
		}
	}
}
