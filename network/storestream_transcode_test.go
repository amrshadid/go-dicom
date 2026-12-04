package network_test

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/tag"
)

// StoreStream sends stored bytes as they are; with Transcode it falls back,
// when the peer accepted no context of their syntax, to the context Store
// would use, re-encoding them as Store would.

// transcodingPeer starts an SCP that keeps what it receives and the syntax
// it arrived in, and an SCU associated with it proposing Secondary Capture
// in each of syntaxes, each alone.
func transcodingPeer(t *testing.T, ctx context.Context, config network.NetworkConfig,
	syntaxes ...string) (*network.SCU, func() (*dataset.Dataset, int)) {
	t.Helper()
	var mu sync.Mutex
	var received *dataset.Dataset
	calls := 0
	server, err := network.StartServer(ctx, network.SCPConfig{
		AETitle: "TC_PEER", Port: 0, BindAddress: "127.0.0.1",
	}, &network.StorageHandler{
		OnStore: func(_ context.Context, _, _ string, got *dataset.Dataset) uint16 {
			mu.Lock()
			defer mu.Unlock()
			received = got
			calls++
			return network.StatusSuccess
		},
	})
	if err != nil {
		t.Fatalf("StartServer: %v", err)
	}
	t.Cleanup(server.Stop)
	server.SetSupportedAbstractSyntaxes([]string{"1.2.840.10008.5.1.4.1.1.7"})
	server.SetSupportedTransferSyntaxes(network.AllTransferSyntaxes())

	scu := network.NewSCU(network.SCUConfig{
		CallingAE: "TC_SCU", CalledAE: "TC_PEER", Address: server.Addr(), Network: config,
	})
	var contexts []network.PresentationContextItem
	for i, syntax := range syntaxes {
		contexts = append(contexts, network.PresentationContextItem{ID: byte(2*i + 1),
			AbstractSyntax: "1.2.840.10008.5.1.4.1.1.7", TransferSyntaxes: []string{syntax}})
	}
	if err := scu.Associate(ctx, contexts); err != nil {
		t.Fatalf("associate: %v", err)
	}
	t.Cleanup(func() { _ = scu.Release(context.Background()) })
	return scu, func() (*dataset.Dataset, int) {
		mu.Lock()
		defer mu.Unlock()
		return received, calls
	}
}

// storedIn is nativeGray's image as stored bytes in syntax, and its pixels.
func storedIn(t *testing.T, syntax string) ([]byte, []byte) {
	t.Helper()
	ds, px := nativeGray(t)
	coded, err := ds.Transcode(syntax, dataset.TranscodeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	data, err := network.EncodeDataset(coded, syntax)
	if err != nil {
		t.Fatal(err)
	}
	return data, px
}

// TestStoreStreamTranscodesWhenAsked: an RLE instance, for a peer that took
// Secondary Capture only uncompressed, fails without Transcode and with it
// arrives decoded on the Explicit VR Little Endian context, which the
// response names.
func TestStoreStreamTranscodesWhenAsked(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	scu, got := transcodingPeer(t, ctx, network.NetworkConfig{},
		network.ImplicitVRLittleEndianUID, network.ExplicitVRLittleEndianUID)
	data, px := storedIn(t, network.RLELosslessUID)
	request := network.StoreStreamRequest{
		SOPClassUID: "1.2.840.10008.5.1.4.1.1.7", SOPInstanceUID: "1.2.826.0.1.3680043.10.511.9.243",
		TransferSyntaxUID: network.RLELosslessUID, DataSet: bytes.NewReader(data),
	}
	if _, err := scu.StoreStream(ctx, request); err == nil {
		t.Fatal("sent without Transcode on a context of another syntax")
	}

	request.Transcode, request.DataSet = true, bytes.NewReader(data)
	response, err := scu.StoreStreamWithResponse(ctx, request)
	if err != nil || response.Status != network.StatusSuccess {
		t.Fatalf("with Transcode: %+v, %v", response, err)
	}
	if response.TransferSyntaxUID != network.ExplicitVRLittleEndianUID {
		t.Errorf("sent in %s, want Explicit VR Little Endian", response.TransferSyntaxUID)
	}
	received, _ := got()
	if received == nil || received.TransferSyntaxUID() != network.ExplicitVRLittleEndianUID {
		t.Fatalf("the peer received %v", received)
	}
	elem, _ := received.Get(tag.New(0x7FE0, 0x0010))
	if raw, _ := elem.GetValue().([]byte); !bytes.Equal(raw, px) {
		t.Error("the pixels received are not the image's")
	}

	// A context of the stored syntax accepted: streamed as stored.
	native, _ := storedIn(t, network.ImplicitVRLittleEndianUID)
	response, err = scu.StoreStreamWithResponse(ctx, network.StoreStreamRequest{
		SOPClassUID: request.SOPClassUID, SOPInstanceUID: request.SOPInstanceUID, Transcode: true, MaxBytes: 1,
		TransferSyntaxUID: network.ImplicitVRLittleEndianUID, DataSet: bytes.NewReader(native),
	})
	if err != nil || response.TransferSyntaxUID != network.ImplicitVRLittleEndianUID {
		t.Errorf("as stored: %+v, %v", response, err)
	}
}

// TestStoreStreamTranscodeRefusals: past MaxBytes, and a lossy coding the
// SCU's NetworkConfig does not allow, nothing is sent; with the quality set,
// it is.
func TestStoreStreamTranscodeRefusals(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	scu, got := transcodingPeer(t, ctx, network.NetworkConfig{}, network.JPEGBaselineUID)
	data, _ := storedIn(t, network.ExplicitVRLittleEndianUID)
	request := func(max int64) network.StoreStreamRequest {
		return network.StoreStreamRequest{
			SOPClassUID: "1.2.840.10008.5.1.4.1.1.7", SOPInstanceUID: "1.2.826.0.1.3680043.10.511.9.243",
			TransferSyntaxUID: network.ExplicitVRLittleEndianUID, DataSet: bytes.NewReader(data),
			Transcode: true, MaxBytes: max,
		}
	}
	if _, err := scu.StoreStream(ctx, request(int64(len(data)-1))); !errors.Is(err, network.ErrStoreStreamTooLarge) {
		t.Errorf("one byte past MaxBytes: %v, want ErrStoreStreamTooLarge", err)
	}
	if _, err := scu.StoreStream(ctx, request(int64(len(data)))); !errors.Is(err, network.ErrLossyNotAllowed) {
		t.Errorf("JPEG Baseline with no quality: %v, want ErrLossyNotAllowed", err)
	}
	if _, calls := got(); calls != 0 {
		t.Fatalf("the peer received %d instances", calls)
	}

	lossy, _ := transcodingPeer(t, ctx, network.NetworkConfig{JPEGQuality: 90}, network.JPEGBaselineUID)
	response, err := lossy.StoreStreamWithResponse(ctx, request(0))
	if err != nil || response.TransferSyntaxUID != network.JPEGBaselineUID {
		t.Errorf("JPEG Baseline at quality 90: %+v, %v", response, err)
	}
}

// TestStoreStreamContexts: a context for each pair of class and syntax,
// alone; with transcoding a context of Explicit and Implicit VR Little Endian
// for each class not already held in Explicit VR Little Endian; never more
// than 128.
func TestStoreStreamContexts(t *testing.T) {
	const ct, mr = network.CTImageStorageUID, network.MRImageStorageUID
	instances := []network.RetrieveContext{
		{SOPClassUID: ct, TransferSyntaxUID: network.JPEG2000LosslessUID},
		{SOPClassUID: ct, TransferSyntaxUID: network.ExplicitVRLittleEndianUID},
		{SOPClassUID: mr, TransferSyntaxUID: network.RLELosslessUID},
		{SOPClassUID: mr, TransferSyntaxUID: network.RLELosslessUID},
	}
	plain := network.StoreStreamContexts(instances, false)
	if len(plain) != 3 {
		t.Fatalf("%d contexts without transcoding, want 3: %+v", len(plain), plain)
	}
	with := network.StoreStreamContexts(instances, true)
	if len(with) != 4 || with[3].AbstractSyntax != mr || len(with[3].TransferSyntaxes) != 2 ||
		with[3].TransferSyntaxes[0] != network.ExplicitVRLittleEndianUID ||
		with[3].TransferSyntaxes[1] != network.ImplicitVRLittleEndianUID {
		t.Fatalf("with transcoding: %+v", with)
	}
	seen := map[byte]bool{}
	for _, c := range with {
		if c.ID%2 == 0 || seen[c.ID] {
			t.Errorf("context ID %d", c.ID)
		}
		seen[c.ID] = true
	}

	var many []network.RetrieveContext
	for i := 0; i < 200; i++ {
		many = append(many, network.RetrieveContext{SOPClassUID: "1.2.3." + string(rune('a'+i%26)) + string(rune('a'+i/26)),
			TransferSyntaxUID: network.RLELosslessUID})
	}
	if n := len(network.StoreStreamContexts(many, true)); n != 128 {
		t.Errorf("%d contexts for 200 classes, want 128", n)
	}
}
