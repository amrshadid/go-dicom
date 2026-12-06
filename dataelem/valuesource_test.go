package dataelem

import (
	"bytes"
	"io"
	"strings"
	"testing"
)

// TestValueInFileBoundToItsFile: a ValueInFile names a place in a file, and
// In binds it to the file, giving a ValueSource of exactly its bytes, as
// often as it is opened. ValueBytes refuses a ValueSource rather than
// reading it whole or treating it as empty.
func TestValueInFileBoundToItsFile(t *testing.T) {
	file := bytes.NewReader([]byte("headerVALUEtrailer"))
	source := ValueInFile{Offset: 6, Length: 5}.In(file)
	if source.Len() != 5 {
		t.Fatalf("Len %d", source.Len())
	}
	for range 2 {
		r, err := source.Open()
		if err != nil {
			t.Fatal(err)
		}
		got, _ := io.ReadAll(r)
		_ = r.Close()
		if string(got) != "VALUE" {
			t.Fatalf("read %q", got)
		}
	}
	if _, err := ValueBytes(OB, source); err == nil || !strings.Contains(err.Error(), "not in memory") {
		t.Errorf("ValueBytes of a ValueSource: %v", err)
	}
	if _, err := (ValueInFile{Offset: 0, Length: 1}).In(nil).Open(); err == nil {
		t.Error("a value bound to no file opened")
	}
}
