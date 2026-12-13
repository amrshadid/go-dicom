package h264

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

// TestPartitionMissing: a slice whose partition C is lost, while its
// partition A says it has inter residual, is an error, not a picture
// decoded without it; one whose partitions B and C are all there decodes
// (TestDecodeExtended).
func TestPartitionMissing(t *testing.T) {
	data := readTestdata(t, "extended-dp.264")
	var stream []byte
	dropped := 0
	for _, n := range nalUnits(data) {
		if n[0]&31 == avcNALPartitionC {
			dropped++
			continue
		}
		stream = append(append(stream, 0, 0, 0, 1), n...)
	}
	if dropped == 0 {
		t.Fatal("no partition C")
	}
	err := Decode(context.Background(), bytes.NewReader(stream), int64(len(stream)), func(*Frame) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "partition C") {
		t.Fatalf("%v", err)
	}
}
