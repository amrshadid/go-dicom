package filereader_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
)

// noSeek is a stream that cannot be seeked, as a network or a pipe is.
type noSeek struct{ *bytes.Reader }

func (noSeek) Seek(int64, int) (int64, error) { return 0, errors.New("not seekable") }

func readBytesWith(raw []byte, options filereader.ReadOptions) error {
	_, err := filereader.ReadDICOMFileWithOptions(filebase.NewFileReader(bytes.NewReader(raw)), options)
	return err
}

// TestReadErrorKinds: each of the main ways a read fails has a kind that
// ErrorKind and errors.Is give, with a fixed phrase for it that holds nothing
// of the file; the messages the errors have always had are as they were.
func TestReadErrorKinds(t *testing.T) {
	// A sequence holding a data element where an item should be.
	var stray bytes.Buffer
	_ = binary.Write(&stray, binary.LittleEndian, uint16(0x0008))
	_ = binary.Write(&stray, binary.LittleEndian, uint16(0x1140))
	stray.WriteString("SQ")
	stray.Write([]byte{0, 0})
	_ = binary.Write(&stray, binary.LittleEndian, uint32(0xFFFFFFFF))
	stray.Write(explicitElement(0x0010, 0x0010, "PN", []byte("Doe^John")))

	// A file that stops inside its File Meta group.
	meta := buildFile("1.2.840.10008.1.2.1", nil, false)[:140]

	cases := []struct {
		name     string
		err      error
		kind     filereader.ReadErrorKind
		sentinel error
	}{
		{"stray element in a sequence", readBytesWith(buildFile("1.2.840.10008.1.2.1", stray.Bytes(), false), filereader.ReadOptions{}),
			filereader.ReadErrorMalformedElement, filereader.ErrMalformedElement},
		{"file meta cut short", readBytesWith(meta, filereader.ReadOptions{}),
			filereader.ReadErrorTruncated, filereader.ErrTruncated},
		{"deflated data that does not inflate", readBytesWith(buildFileWithBody("1.2.840.10008.1.2.1.99", []byte("not deflated at all, no")), filereader.ReadOptions{}),
			filereader.ReadErrorBadDeflate, filereader.ErrBadDeflate},
		{"value too long", readBytesWith(manyItems(1), filereader.ReadOptions{MaxValueLength: 2}),
			filereader.ReadErrorValueTooLong, filereader.ErrValueTooLong},
		{"header too large", readBytesWith(manyItems(10), filereader.ReadOptions{MaxHeaderBytes: 100}),
			filereader.ReadErrorHeaderTooLarge, filereader.ErrHeaderTooLarge},
	}
	// A stream that cannot be seeked is taken to be Part 10, and one that is
	// not has a bad prefix.
	_, err := filereader.ReadDICOMFile(filebase.NewFileReader(noSeek{bytes.NewReader(append(make([]byte, 128), []byte("XXXXrest")...))}))
	cases = append(cases, struct {
		name     string
		err      error
		kind     filereader.ReadErrorKind
		sentinel error
	}{"bad prefix on a stream", err, filereader.ReadErrorBadPreamble, filereader.ErrBadPreamble})

	seen := map[filereader.ReadErrorKind]bool{}
	for _, c := range cases {
		if c.err == nil {
			t.Errorf("%s: no error", c.name)
			continue
		}
		if got := filereader.ErrorKind(c.err); got != c.kind {
			t.Errorf("%s: kind %v (%q), want %v; error: %v", c.name, int(got), got, c.kind, c.err)
		}
		if !errors.Is(c.err, c.sentinel) {
			t.Errorf("%s: errors.Is(%v) is false", c.name, c.sentinel)
		}
		phrase := c.kind.String()
		if phrase == "" || phrase == filereader.ReadErrorUnclassified.String() {
			t.Errorf("%s: kind has no phrase of its own", c.name)
		}
		seen[c.kind] = true
	}
	if len(seen) < 5 {
		t.Errorf("only %d kinds were shown", len(seen))
	}

	// The message of the bad prefix still quotes it, as it did; the kind's
	// phrase, which is what a log should carry, does not.
	if !strings.Contains(err.Error(), "invalid DICM prefix") {
		t.Errorf("the message changed: %v", err)
	}
	if strings.Contains(filereader.ErrorKind(err).String(), "XXXX") {
		t.Error("the kind's phrase quotes the file")
	}
	if filereader.ErrorKind(io.EOF) != filereader.ReadErrorUnclassified || filereader.ErrorKind(nil) != filereader.ReadErrorUnclassified {
		t.Error("an error that is not a read's was given a kind")
	}
}

// buildFileWithBody is a Part 10 file in the transfer syntax with body after
// its meta group, as is, whatever the syntax says it should be.
func buildFileWithBody(transferSyntax string, body []byte) []byte {
	return buildFile(transferSyntax, body, false)
}
