package network

import (
	"context"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// TestDefaultTransferSyntaxesCoverTheUncompressedFamily verifies all four
// uncompressed syntaxes are negotiated, not two.
//
// The data set codec handles each of them, including the byte swap for big
// endian and the deflate stream. Only Implicit and Explicit VR Little Endian
// were listed, so a peer offering deflated or big endian data had no context to
// send it on even though this library reads both from disk.
func TestDefaultTransferSyntaxesCoverTheUncompressedFamily(t *testing.T) {
	got := make(map[string]bool)
	for _, ts := range DefaultTransferSyntaxes() {
		got[ts] = true
	}

	for _, want := range []string{
		ImplicitVRLittleEndianUID,
		ExplicitVRLittleEndianUID,
		DeflatedExplicitVRLittleEndianUID,
		ExplicitVRBigEndianUID,
	} {
		if !got[want] {
			t.Errorf("%s is not negotiated by default, though the codec supports it", want)
		}
	}

	// Compressed syntaxes stay opt-in, so a default association request does
	// not carry every combination of SOP class and transfer syntax.
	if got[RLELosslessUID] {
		t.Error("a compressed syntax is in the default set; that belongs in AllTransferSyntaxes")
	}
}

// TestAllTransferSyntaxesPrefersUncompressed verifies the order, which decides
// what a peer offering both forms is met with.
func TestAllTransferSyntaxesPrefersUncompressed(t *testing.T) {
	all := AllTransferSyntaxes()
	if len(all) < 30 {
		t.Fatalf("AllTransferSyntaxes returned %d syntaxes, far fewer than the standard defines", len(all))
	}

	// The four uncompressed ones come first, so a peer that offers an
	// uncompressed alternative is met with the one this library can decode.
	for i, want := range DefaultTransferSyntaxes() {
		if all[i] != want {
			t.Errorf("position %d is %s, want %s — uncompressed syntaxes must be preferred",
				i, all[i], want)
		}
	}

	seen := make(map[string]bool, len(all))
	for _, ts := range all {
		if seen[ts] {
			t.Errorf("%s appears twice; a duplicated transfer syntax in a context is malformed", ts)
		}
		seen[ts] = true
	}
}

// TestCompressedInstanceCanBeStored is the point of the change: an SCP that opts
// in can receive an instance in a syntax it cannot decode.
//
// Storing and forwarding does not require decoding — an archive keeps the pixel
// data as bytes and hands it back later. Declining these contexts made go-dicom
// unable to receive most real-world imaging, since almost everything a modality
// produces is compressed.
func TestCompressedInstanceCanBeStored(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	var storedSyntax string
	var storedBytes int
	server, err := StartServer(ctx, SCPConfig{
		AETitle: "COMP_SCP", Port: 0, BindAddress: "127.0.0.1",
	}, &StorageHandler{
		OnStore: func(_ context.Context, _, _ string, ds *dataset.Dataset) uint16 {
			storedSyntax = ds.TransferSyntaxUID()
			if elem, ok := ds.Get(tag.New(0x7FE0, 0x0010)); ok {
				if b, ok := elem.GetValue().([]byte); ok {
					storedBytes = len(b)
				}
			}
			return StatusSuccess
		},
	})
	if err != nil {
		t.Fatalf("StartServer: %v", err)
	}
	defer server.Stop()

	// Opt in to the full set, as an archive would.
	server.SetSupportedTransferSyntaxes(AllTransferSyntaxes())

	scu := NewSCU(SCUConfig{
		CallingAE: "COMP_SCU", CalledAE: "COMP_SCP", Address: server.Addr(),
	})

	// Propose CT storage over RLE only, so the association can only succeed if
	// the compressed syntax is genuinely negotiated.
	if err := scu.Associate(ctx, []PresentationContextItem{{
		ID:               1,
		AbstractSyntax:   CTImageStorageUID,
		TransferSyntaxes: []string{RLELosslessUID},
	}}); err != nil {
		t.Fatalf("Associate over a compressed syntax: %v", err)
	}
	defer func() { _ = scu.Release(ctx) }()

	pcID, ok := FindPresentationContextID(scu.Association().AcceptedContexts(), CTImageStorageUID)
	if !ok {
		t.Fatal("the CT storage context was not accepted over RLE")
	}
	if got := scu.Association().TransferSyntaxFor(pcID); got != RLELosslessUID {
		t.Fatalf("negotiated %s, want RLE Lossless", got)
	}

	ds := dataset.NewDataset()
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0016), dataelem.UI, []byte(CTImageStorageUID)))
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0018), dataelem.UI, []byte("1.2.3.4.5\x00")))
	// Opaque fragments: the SCP never decodes them, which is the point. They are
	// framed as items, as encapsulated pixel data always is (PS3.5 A.4).
	pixels := encapsulated([]byte{0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08})
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x7FE0, 0x0010), dataelem.OB, pixels))

	if err := scu.Store(ctx, ds); err != nil {
		t.Fatalf("Store over a compressed syntax: %v", err)
	}

	if storedBytes != len(pixels) {
		t.Errorf("the SCP received %d pixel bytes, want %d", storedBytes, len(pixels))
	}
	_ = storedSyntax
}

// TestDeflatedImageFrameCompressionIsNegotiated: the syntax is offered where
// every other compressed one is, and a send can be transcoded to it, since
// this library writes it.
func TestDeflatedImageFrameCompressionIsNegotiated(t *testing.T) {
	if DeflatedImageFrameCompressionUID != "1.2.840.10008.1.2.8.1" {
		t.Fatalf("the constant is %s", DeflatedImageFrameCompressionUID)
	}
	for name, list := range map[string][]string{
		"AllTransferSyntaxes": AllTransferSyntaxes(), "AllTransferSyntaxUIDs": AllTransferSyntaxUIDs(),
	} {
		found := false
		for _, ts := range list {
			found = found || ts == DeflatedImageFrameCompressionUID
		}
		if !found {
			t.Errorf("%s does not list it", name)
		}
	}
	for _, ts := range DefaultTransferSyntaxes() {
		if ts == DeflatedImageFrameCompressionUID {
			t.Error("it is in the default set; compressed syntaxes are opt-in")
		}
	}
	if _, ok := dataset.PixelEncoderFor(DeflatedImageFrameCompressionUID); !ok {
		t.Error("there is no coder to transcode a send to it")
	}
}

// TestAllTransferSyntaxesNegotiatesEveryEncapsulatedSyntax: the list a store
// opts into holds every syntax of AllTransferSyntaxUIDs but the SMPTE ST 2110
// ones, which are for DICOM-RTV (PS3.5 8.2.13). It fell behind twice: MPEG-2
// Main Profile Fragmentable and the three JPEG XL syntaxes were left out, so a
// store built on it refused instances in them.
func TestAllTransferSyntaxesNegotiatesEveryEncapsulatedSyntax(t *testing.T) {
	negotiated := make(map[string]bool)
	for _, ts := range AllTransferSyntaxes() {
		if negotiated[ts] {
			t.Errorf("%s is listed twice", ts)
		}
		negotiated[ts] = true
	}
	rtv := map[string]bool{
		SMPTEST2110UncompressedProgressiveUID: true,
		SMPTEST2110UncompressedInterlacedUID:  true,
		SMPTEST2110PCMDigitalAudioUID:         true,
	}
	for _, ts := range AllTransferSyntaxUIDs() {
		if rtv[ts] {
			if negotiated[ts] {
				t.Errorf("%s is for DICOM-RTV and is not sent in a C-STORE", ts)
			}
			continue
		}
		if !negotiated[ts] {
			t.Errorf("%s is not negotiated, so a store built on AllTransferSyntaxes refuses it", ts)
		}
	}
}
