package network_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/tag"
)

// upsStores is each store, empty, with a way to open it again.
func upsStores(t *testing.T) map[string]func() network.UPSStore {
	memory := network.NewUPSMemoryStore()
	dir := t.TempDir()
	return map[string]func() network.UPSStore{
		"memory": func() network.UPSStore { return memory },
		"file": func() network.UPSStore {
			store, err := network.NewUPSFileStore(dir)
			if err != nil {
				t.Fatal(err)
			}
			return store
		},
	}
}

// TestUPSStoresKeepSteps: each store creates, finds, updates and lists
// steps; a step taken from it can be changed without changing it; the file
// store gives back, when opened again, what it was given.
func TestUPSStoresKeepSteps(t *testing.T) {
	for name, open := range upsStores(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			svc := &network.UPSService{Store: open()}
			for _, uid := range []string{upsStepB, upsStepA} {
				if status, err := svc.Create(ctx, uid, jsonDataset(t, upsStepJSON("20261202090000", "110005"))); err != nil || status != network.StatusSuccess {
					t.Fatalf("create: 0x%04X, %v", status, err)
				}
			}
			if status, _ := svc.Create(ctx, upsStepA, jsonDataset(t, upsStepJSON("20261202090000", "110005"))); status != network.StatusDuplicateSOPInstance {
				t.Errorf("a second create: 0x%04X", status)
			}
			if status, err := svc.ChangeState(ctx, upsStepA, upsTx, network.UPSInProgress); err != nil || status != network.StatusSuccess {
				t.Fatalf("claim: 0x%04X, %v", status, err)
			}
			update := jsonDataset(t, `{"00741200": {"vr": "CS", "Value": ["HIGH"]}}`)
			if status, err := svc.Update(ctx, upsStepA, upsTx, update); err != nil || status != network.StatusSuccess {
				t.Fatalf("update: 0x%04X, %v", status, err)
			}

			step, found, err := open().FindUPS(ctx, upsStepA)
			if err != nil || !found {
				t.Fatalf("find: %v, %v", found, err)
			}
			if step.State != network.UPSInProgress || step.TransactionUID != upsTx {
				t.Errorf("state %q, transaction %q", step.State, step.TransactionUID)
			}
			if v, _ := step.Attributes.GetTextValue(tag.New(0x0074, 0x1200)); v != "HIGH" {
				t.Errorf("priority %q", v)
			}
			if seq, err := step.Attributes.GetSequence(tag.New(0x0040, 0x4018)); err != nil || seq.Length() != 1 {
				t.Errorf("Scheduled Workitem Code Sequence: %v", err)
			}
			_ = step.Attributes.SetValue(tag.New(0x0074, 0x1200), []byte("LOW "))
			again, _, _ := open().FindUPS(ctx, upsStepA)
			if v, _ := again.Attributes.GetTextValue(tag.New(0x0074, 0x1200)); v != "HIGH" {
				t.Errorf("changing a step taken from the store changed the store: %q", v)
			}

			if _, found, err := open().FindUPS(ctx, "1.2.3.999"); found || err != nil {
				t.Errorf("a step not there: %v, %v", found, err)
			}
			if _, found, err := open().FindUPS(ctx, "../../etc/passwd"); found || err != nil {
				t.Errorf("a UID that is not one: %v, %v", found, err)
			}
			if err := open().UpdateUPS(ctx, &network.UPSStep{SOPInstanceUID: "1.2.3.999"}); err == nil {
				t.Error("updating a step not there succeeded")
			}

			var listed []string
			err = open().(network.UPSQueryStore).EachUPS(ctx, func(s *network.UPSStep) bool {
				listed = append(listed, s.SOPInstanceUID)
				return true
			})
			if err != nil || len(listed) != 2 {
				t.Errorf("listed %v, %v", listed, err)
			}
			if uids, _ := search(t, &network.UPSService{Store: open()},
				jsonDataset(t, `{"00741000": {"vr": "CS", "Value": ["IN PROGRESS"]}, "00080018": {"vr": "UI"}}`)); len(uids) != 1 || uids[0] != upsStepA {
				t.Errorf("searched %v", uids)
			}
		})
	}
}

// TestUPSFileStoreRefusesWhatItCannotName: a step whose SOP Instance UID is
// not one is not written anywhere.
func TestUPSFileStoreRefusesWhatItCannotName(t *testing.T) {
	dir := t.TempDir()
	store, err := network.NewUPSFileStore(filepath.Join(dir, "steps"))
	if err != nil {
		t.Fatal(err)
	}
	for _, uid := range []string{"", "../x", "1.2/3", "1..2", "01.2"} {
		if err := store.CreateUPS(context.Background(), &network.UPSStep{SOPInstanceUID: uid,
			State: network.UPSScheduled, Attributes: dataset.NewDataset()}); err == nil {
			t.Errorf("%q was stored", uid)
		}
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("the directory holds %d entries", len(entries))
	}
}
