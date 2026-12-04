package network

import (
	"encoding/binary"
	"testing"
)

func TestBuildAndParseCEchoRQ(t *testing.T) {
	ds := BuildCEchoRQ(1)

	cmdField, msgID, _, err := ParseCommandDataset(ds)
	if err != nil {
		t.Fatalf("ParseCommandDataset failed: %v", err)
	}

	if cmdField != CommandCEchoRQ {
		t.Errorf("expected command field 0x%04X, got 0x%04X", CommandCEchoRQ, cmdField)
	}
	if msgID != 1 {
		t.Errorf("expected message ID 1, got %d", msgID)
	}

	if HasDataSet(ds) {
		t.Error("C-ECHO-RQ should not have a dataset")
	}

	sopClass, err := GetAffectedSOPClassUID(ds)
	if err != nil {
		t.Fatalf("GetAffectedSOPClassUID failed: %v", err)
	}
	if sopClass != VerificationSOPClassUID {
		t.Errorf("expected SOP class %s, got %s", VerificationSOPClassUID, sopClass)
	}
}

func TestBuildAndParseCEchoRSP(t *testing.T) {
	ds := BuildCEchoRSP(42, StatusSuccess)

	cmdField, msgID, status, err := ParseCommandDataset(ds)
	if err != nil {
		t.Fatalf("ParseCommandDataset failed: %v", err)
	}

	if cmdField != CommandCEchoRSP {
		t.Errorf("expected command field 0x%04X, got 0x%04X", CommandCEchoRSP, cmdField)
	}
	if msgID != 42 {
		t.Errorf("expected message ID 42, got %d", msgID)
	}
	if status != StatusSuccess {
		t.Errorf("expected status 0x%04X, got 0x%04X", StatusSuccess, status)
	}
}

func TestBuildCStoreRQ(t *testing.T) {
	ds := BuildCStoreRQ(5, CTImageStorageUID, "1.2.3.4.5", PriorityHigh)

	cmdField, msgID, _, err := ParseCommandDataset(ds)
	if err != nil {
		t.Fatalf("ParseCommandDataset failed: %v", err)
	}

	if cmdField != CommandCStoreRQ {
		t.Errorf("expected command field 0x%04X, got 0x%04X", CommandCStoreRQ, cmdField)
	}
	if msgID != 5 {
		t.Errorf("expected message ID 5, got %d", msgID)
	}

	if !HasDataSet(ds) {
		t.Error("C-STORE-RQ should indicate dataset present")
	}

	sopClass, _ := GetAffectedSOPClassUID(ds)
	if sopClass != CTImageStorageUID {
		t.Errorf("expected SOP class %s, got %s", CTImageStorageUID, sopClass)
	}

	sopInstance, _ := GetAffectedSOPInstanceUID(ds)
	if sopInstance != "1.2.3.4.5" {
		t.Errorf("expected SOP instance '1.2.3.4.5', got '%s'", sopInstance)
	}
}

func TestBuildCFindRQ(t *testing.T) {
	ds := BuildCFindRQ(10, PatientRootQueryRetrieveFind, PriorityMedium)

	cmdField, msgID, _, err := ParseCommandDataset(ds)
	if err != nil {
		t.Fatalf("ParseCommandDataset failed: %v", err)
	}

	if cmdField != CommandCFindRQ {
		t.Errorf("expected command field 0x%04X, got 0x%04X", CommandCFindRQ, cmdField)
	}
	if msgID != 10 {
		t.Errorf("expected message ID 10, got %d", msgID)
	}
}

func TestBuildCMoveRQ(t *testing.T) {
	ds := BuildCMoveRQ(20, PatientRootQueryRetrieveMove, "DEST_AE", PriorityLow)

	cmdField, _, _, err := ParseCommandDataset(ds)
	if err != nil {
		t.Fatalf("ParseCommandDataset failed: %v", err)
	}
	if cmdField != CommandCMoveRQ {
		t.Errorf("expected command field 0x%04X, got 0x%04X", CommandCMoveRQ, cmdField)
	}
}

func TestBuildCGetRQ(t *testing.T) {
	ds := BuildCGetRQ(30, PatientRootQueryRetrieveGet, PriorityMedium)

	cmdField, _, _, err := ParseCommandDataset(ds)
	if err != nil {
		t.Fatalf("ParseCommandDataset failed: %v", err)
	}
	if cmdField != CommandCGetRQ {
		t.Errorf("expected command field 0x%04X, got 0x%04X", CommandCGetRQ, cmdField)
	}
}

func TestCommandDatasetEncodeDecode(t *testing.T) {
	original := BuildCEchoRQ(99)

	encoded, err := EncodeCommandDataset(original)
	if err != nil {
		t.Fatalf("EncodeCommandDataset failed: %v", err)
	}

	decoded, err := DecodeCommandDataset(encoded)
	if err != nil {
		t.Fatalf("DecodeCommandDataset failed: %v", err)
	}

	cmdField, msgID, _, err := ParseCommandDataset(decoded)
	if err != nil {
		t.Fatalf("ParseCommandDataset failed: %v", err)
	}

	if cmdField != CommandCEchoRQ {
		t.Errorf("expected command field 0x%04X, got 0x%04X", CommandCEchoRQ, cmdField)
	}
	if msgID != 99 {
		t.Errorf("expected message ID 99, got %d", msgID)
	}
}

func TestIsPending(t *testing.T) {
	tests := []struct {
		status   uint16
		expected bool
	}{
		{StatusPending, true},
		{StatusPendingWarning, true},
		{StatusSuccess, false},
		{StatusCancel, false},
		{StatusUnableToProcess, false},
	}

	for _, tt := range tests {
		result := IsPending(tt.status)
		if result != tt.expected {
			t.Errorf("IsPending(0x%04X) = %v, want %v", tt.status, result, tt.expected)
		}
	}
}

func TestBuildCMoveRSP(t *testing.T) {
	ds := BuildCMoveRSP(15, PatientRootQueryRetrieveMove, StatusSuccess, 0, 5, 1, 2)

	cmdField, _, status, err := ParseCommandDataset(ds)
	if err != nil {
		t.Fatalf("ParseCommandDataset failed: %v", err)
	}

	if cmdField != CommandCMoveRSP {
		t.Errorf("expected command field 0x%04X, got 0x%04X", CommandCMoveRSP, cmdField)
	}
	if status != StatusSuccess {
		t.Errorf("expected status 0x%04X, got 0x%04X", StatusSuccess, status)
	}
}

func TestBuildCFindRSP(t *testing.T) {
	ds := BuildCFindRSP(25, StudyRootQueryRetrieveFind, StatusPending, true)

	if !HasDataSet(ds) {
		t.Error("C-FIND-RSP with data should have dataset present")
	}

	ds2 := BuildCFindRSP(25, StudyRootQueryRetrieveFind, StatusSuccess, false)
	if HasDataSet(ds2) {
		t.Error("Final C-FIND-RSP should not have dataset")
	}
}

// TestCommandElementsAreEncodedInTagOrder covers an element added after the
// builder: an Error Comment (0000,0902) added to a C-MOVE failure response
// after its sub-operation counts (0000,1021-1023). PS3.5 7.1 and PS3.7 6.3.1
// want ascending order, and dcmtk's movescu warns when it is not.
func TestCommandElementsAreEncodedInTagOrder(t *testing.T) {
	rsp := BuildCMoveRSP(1, StudyRootQueryRetrieveMove, 0xA801, 0, 0, 0, 0)
	addErrorComment(rsp, "move destination unknown")

	encoded, err := EncodeCommandDataset(rsp)
	if err != nil {
		t.Fatal(err)
	}
	var tags []uint32
	for pos := 0; pos+8 <= len(encoded); {
		group := binary.LittleEndian.Uint16(encoded[pos:])
		element := binary.LittleEndian.Uint16(encoded[pos+2:])
		length := int(binary.LittleEndian.Uint32(encoded[pos+4:]))
		tags = append(tags, uint32(group)<<16|uint32(element))
		pos += 8 + length
	}
	if len(tags) == 0 || tags[0] != 0 {
		t.Fatalf("the first element is not Command Group Length: %08X", tags)
	}
	for i := 1; i < len(tags); i++ {
		if tags[i] <= tags[i-1] {
			t.Fatalf("(%04X,%04X) follows (%04X,%04X): %08X",
				tags[i]>>16, tags[i]&0xFFFF, tags[i-1]>>16, tags[i-1]&0xFFFF, tags)
		}
	}
	found := false
	for _, tg := range tags {
		found = found || tg == 0x00000902
	}
	if !found {
		t.Fatalf("no Error Comment in %08X", tags)
	}
}
