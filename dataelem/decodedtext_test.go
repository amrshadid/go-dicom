package dataelem

import (
	"context"
	"testing"

	"github.com/amrshadid/go-dicom/charset"
	"github.com/amrshadid/go-dicom/tag"
)

// TestDecodedText: a character string element is read under the character set,
// its padding trimmed, a PN with its delimiters kept, and a value held as Go
// text taken as it is.
func TestDecodedText(t *testing.T) {
	latin1, err := charset.NewCharacterSet([]string{"ISO_IR 100"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	lo := NewDataElement(tag.New(0x0008, 0x0070), LO, []byte("M\xfcller "))
	if s, err := lo.DecodedText(ctx, latin1); err != nil || s != "Müller" {
		t.Errorf("LO: %q %v", s, err)
	}
	pn := NewDataElement(tag.New(0x0010, 0x0010), PN, []byte("M\xfcller^Hans=\x00"))
	if s, err := pn.DecodedText(ctx, latin1); err != nil || s != "Müller^Hans=" {
		t.Errorf("PN: %q %v", s, err)
	}
	held := NewDataElement(tag.New(0x0008, 0x0070), LO, "Müller")
	if s, err := held.DecodedText(ctx, latin1); err != nil || s != "Müller" {
		t.Errorf("Go text: %q %v", s, err)
	}
	if s, err := lo.DecodedText(ctx, nil); err != nil || s == "" {
		t.Errorf("no character set: %q %v", s, err)
	}
	var none *DataElement
	if _, err := none.DecodedText(ctx, nil); err == nil {
		t.Error("a nil element was decoded")
	}
}
