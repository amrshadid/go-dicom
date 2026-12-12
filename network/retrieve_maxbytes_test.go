package network

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// flatCT is a 16-bit CT image of rows by columns pixels, all zero: it codes
// to a few bytes in RLE and decodes to rows x columns x 2.
func flatCT(uid string, rows, columns int) *dataset.Dataset {
	ds := dataset.NewDataset()
	add := func(g, e uint16, vr dataelem.VR, v any) { _ = ds.Add(dataelem.NewDataElement(tag.New(g, e), vr, v)) }
	add(0x0008, 0x0016, dataelem.UI, CTImageStorageUID)
	add(0x0008, 0x0018, dataelem.UI, uid)
	add(0x0028, 0x0002, dataelem.US, []byte{1, 0})
	add(0x0028, 0x0004, dataelem.CS, "MONOCHROME2")
	add(0x0028, 0x0010, dataelem.US, []byte{byte(rows), byte(rows >> 8)})
	add(0x0028, 0x0011, dataelem.US, []byte{byte(columns), byte(columns >> 8)})
	add(0x0028, 0x0100, dataelem.US, []byte{16, 0})
	add(0x0028, 0x0101, dataelem.US, []byte{12, 0})
	add(0x0028, 0x0102, dataelem.US, []byte{11, 0})
	add(0x0028, 0x0103, dataelem.US, []byte{0, 0})
	add(0x7FE0, 0x0010, dataelem.OW, make([]byte, rows*columns*2))
	ds.SetTransferSyntaxUID(ExplicitVRLittleEndianUID)
	return ds
}

// boundedStudy is three RLE instances, each with Request.MaxBytes of 64 KiB:
// two of 64 by 48 pixels, and one of 256 by 256 whose stored bytes are under
// the bound and whose pixels decoded, 128 KiB, are past it.
func boundedStudy(t *testing.T) ([]storedInstance, []byte) {
	t.Helper()
	const bound = 64 << 10
	var instances []storedInstance
	var want []byte
	for _, uid := range []string{"1.7.1", "1.7.3"} {
		ds, pixels := nativeCT(uid)
		want = pixels
		instances = append(instances, storedInstance{class: CTImageStorageUID, uid: uid,
			syntax: RLELosslessUID, data: storedIn(t, ds, RLELosslessUID), maxBytes: bound})
	}
	big := storedInstance{class: CTImageStorageUID, uid: "1.7.2", syntax: RLELosslessUID,
		data: storedIn(t, flatCT("1.7.2", 256, 256), RLELosslessUID), maxBytes: bound}
	if len(big.data) >= bound {
		t.Fatalf("the large instance codes to %d bytes, not under the bound", len(big.data))
	}
	for _, i := range instances {
		if len(i.data) >= bound {
			t.Fatalf("%s codes to %d bytes, not under the bound", i.uid, len(i.data))
		}
	}
	return []storedInstance{instances[0], big, instances[1]}, want
}

// TestMaxBytesFailsOneInstanceOfARetrieval: under Transcode, an instance
// whose pixels decoded are past its Request.MaxBytes is not re-encoded and
// fails that sub-operation alone, with an error errors.Is
// ErrStoreStreamTooLarge, while the rest arrive decoded; the final status is
// B000 with the counts (PS3.4 C.4.2.1.5 and C.4.3.1.5, Tables C.4-2 and
// C.4-3). It holds for a C-MOVE to a destination that takes Explicit VR
// Little Endian alone and for a C-GET whose requestor offers only that.
func TestMaxBytesFailsOneInstanceOfARetrieval(t *testing.T) {
	instances, want := boundedStudy(t)
	check := func(t *testing.T, o *outcomes, result final, got map[string][]byte) {
		t.Helper()
		if result.status != StatusGetWarningPartial || result.completed != 2 || result.failed != 1 {
			t.Errorf("final response %+v, want B000 with 2 completed and 1 failed", result)
		}
		for _, uid := range []string{"1.7.1", "1.7.3"} {
			if got != nil && !bytes.Equal(got[uid], want) {
				t.Errorf("%s did not arrive with its pixels", uid)
			}
			if r := o.only(t, uid); r.Err != nil || r.TransferSyntaxUID != ExplicitVRLittleEndianUID {
				t.Errorf("%s: %+v", uid, r)
			}
		}
		if _, ok := got["1.7.2"]; ok && got != nil {
			t.Error("the instance past the bound was sent")
		}
		if r := o.only(t, "1.7.2"); !errors.Is(r.Err, ErrStoreStreamTooLarge) {
			t.Errorf("1.7.2: %+v, want ErrStoreStreamTooLarge", r)
		}
	}

	t.Run("C-MOVE", func(t *testing.T) {
		ctx, cancel := timeout(t)
		defer cancel()
		var mu sync.Mutex
		got := map[string][]byte{}
		dest, err := StartServer(ctx, SCPConfig{AETitle: "DEST", Port: 0, BindAddress: "127.0.0.1",
			AbstractSyntaxes: StorageAndVerificationSyntaxes()}, &StorageHandler{
			OnStore: func(_ context.Context, _, uid string, ds *dataset.Dataset) uint16 {
				elem, _ := ds.Get(tag.New(0x7FE0, 0x0010))
				mu.Lock()
				got[uid], _ = elem.GetValue().([]byte)
				mu.Unlock()
				return StatusSuccess
			}})
		if err != nil {
			t.Fatal(err)
		}
		defer dest.Stop()
		dest.SetSupportedTransferSyntaxes([]string{ExplicitVRLittleEndianUID})

		o := &outcomes{}
		archive := &reportingArchive{storedArchive: storedArchive{instances: instances}, o: o, transcode: true}
		server, _ := startArchive(t, ctx, archive, SCPConfig{MoveDestinations: map[string]string{"DEST": dest.Addr()}})
		result := retrieveRaw(t, ctx, requestor(t, ctx, server.Addr(), nil, nil), false, "DEST", nil)
		mu.Lock()
		defer mu.Unlock()
		check(t, o, result, got)
	})

	t.Run("C-GET", func(t *testing.T) {
		ctx, cancel := timeout(t)
		defer cancel()
		o := &outcomes{}
		archive := &reportingArchive{storedArchive: storedArchive{instances: instances}, o: o, transcode: true}
		server, _ := startArchive(t, ctx, archive, SCPConfig{})
		scu := requestor(t, ctx, server.Addr(), []PresentationContextItem{
			{ID: 1, AbstractSyntax: PatientRootQueryRetrieveGet, TransferSyntaxes: []string{ExplicitVRLittleEndianUID}},
			{ID: 3, AbstractSyntax: CTImageStorageUID, TransferSyntaxes: []string{ExplicitVRLittleEndianUID}},
		}, nil)
		// retrieveRaw answers the C-STOREs itself; the C-MOVE checks pixels.
		check(t, o, retrieveRaw(t, ctx, scu, true, "", nil), nil)
	})
}

// TestMaxBytesBoundsWhatStoreStreamDecodes: StoreStream's Transcode holds
// to MaxBytes the pixels it decodes, as well as the bytes it reads: an RLE
// instance of few bytes that decodes past the bound is not sent.
func TestMaxBytesBoundsWhatStoreStreamDecodes(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	calls := 0
	var mu sync.Mutex
	server, err := StartServer(ctx, SCPConfig{AETitle: "PEER", Port: 0, BindAddress: "127.0.0.1",
		AbstractSyntaxes: StorageAndVerificationSyntaxes()}, &StorageHandler{
		OnStore: func(context.Context, string, string, *dataset.Dataset) uint16 {
			mu.Lock()
			calls++
			mu.Unlock()
			return StatusSuccess
		}})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Stop()
	server.SetSupportedTransferSyntaxes([]string{ExplicitVRLittleEndianUID})
	scu := NewSCU(SCUConfig{CallingAE: "SENDER", CalledAE: "PEER", Address: server.Addr()})
	if err := scu.Associate(ctx, []PresentationContextItem{
		{ID: 1, AbstractSyntax: CTImageStorageUID, TransferSyntaxes: []string{ExplicitVRLittleEndianUID}},
	}); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = scu.Release(ctx) }()

	data := storedIn(t, flatCT("1.7.9", 256, 256), RLELosslessUID)
	request := StoreStreamRequest{SOPClassUID: CTImageStorageUID, SOPInstanceUID: "1.7.9",
		TransferSyntaxUID: RLELosslessUID, DataSet: bytes.NewReader(data), Transcode: true, MaxBytes: 64 << 10}
	if _, err := scu.StoreStream(ctx, request); !errors.Is(err, ErrStoreStreamTooLarge) {
		t.Errorf("an instance decoding to 128 KiB under a 64 KiB bound: %v, want ErrStoreStreamTooLarge", err)
	}
	request.DataSet, request.MaxBytes = bytes.NewReader(data), 256<<10
	if status, err := scu.StoreStream(ctx, request); err != nil || status != StatusSuccess {
		t.Errorf("under a 256 KiB bound: %#04x, %v", status, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if calls != 1 {
		t.Errorf("the peer received %d instances, want 1", calls)
	}
}
