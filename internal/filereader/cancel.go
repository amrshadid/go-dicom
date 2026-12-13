package filereader

import (
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/internal/ctxcheck"
)

// cancelReader is the source of a read whose context can be canceled. It
// copies a value in pieces of ctxcheck.Bytes and looks at the context
// between them, and once the context is done every read fails with its
// error, so a caller that took the failure for a truncation and read on
// gets no further. Read has the last word: a read whose context was done
// returns the context's error, whatever was made of the failure inside.
//
// A read with a context that cannot be canceled has no cancelReader, and
// reads its source directly, as it always did.
type cancelReader struct {
	filebase.Reader
	check *ctxcheck.Check
}

func (r *cancelReader) Read(p []byte) (int, error) {
	if err := r.check.Copied(len(p)); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

func (r *cancelReader) ReadByte() (byte, error) {
	if err := r.check.Err(); err != nil {
		return 0, err
	}
	return r.Reader.ReadByte()
}

func (r *cancelReader) ReadUint16() (uint16, error) {
	if err := r.check.Err(); err != nil {
		return 0, err
	}
	return r.Reader.ReadUint16()
}

func (r *cancelReader) ReadUint32() (uint32, error) {
	if err := r.check.Err(); err != nil {
		return 0, err
	}
	return r.Reader.ReadUint32()
}

// ReadBytes fills b a piece at a time, so a value of a gigabyte is not one
// read the context cannot interrupt.
func (r *cancelReader) ReadBytes(b []byte) error {
	for len(b) > 0 {
		n := min(len(b), ctxcheck.Bytes)
		if err := r.check.Copied(n); err != nil {
			return err
		}
		if err := r.Reader.ReadBytes(b[:n]); err != nil {
			return err
		}
		b = b[n:]
	}
	return r.check.Err()
}
