package dataelem

import (
	"fmt"
	"io"
)

// ValueSource is a value the caller supplies as a stream, read when the
// element is written: Len bytes, which Open gives from the start each time
// it is called. It is how a value larger than memory, a 4 GB Pixel Data from
// a file or a pipe, is put in a data set: filewriter copies it to the output
// a megabyte at a time and never holds it whole.
//
// The bytes are the value as a data set holds it: little endian, and for
// encapsulated Pixel Data its items, from the first item's tag to the
// Sequence Delimitation Item, which is not included. filewriter reverses
// them for a big endian transfer syntax and pads an odd length, as it does
// for a value in memory. Len must be what Open gives; a source that gives
// another number of bytes fails the write.
//
// The value is a source, not the bytes. Anything else that wants the bytes
// (ValueBytes, and so the network encoder) refuses it rather than treating
// it as empty.
type ValueSource interface {
	// Len is the value's length in bytes, before any padding.
	Len() int64
	// Open returns a reader of the value from its first byte. The writer
	// closes it.
	Open() (io.ReadCloser, error)
}

// Len is the value's length in bytes. With In, it is how a value left in a
// file becomes a ValueSource.
func (v ValueInFile) Len() int64 { return v.Length }

// In is the value as a ValueSource whose bytes are read from src: the file
// the data set was read from, or the source GetDatasetWithValuesIn gives for
// it. A ValueInFile alone names a place in the writer's value source and
// cannot be opened; bound to its file it can be written by any writer, and
// moved into another data set.
func (v ValueInFile) In(src io.ReaderAt) ValueSource {
	return sectionSource{src: src, at: v}
}

// sectionSource is a ValueInFile bound to its file.
type sectionSource struct {
	src io.ReaderAt
	at  ValueInFile
}

func (s sectionSource) Len() int64 { return s.at.Length }

func (s sectionSource) Open() (io.ReadCloser, error) {
	if s.src == nil {
		return nil, fmt.Errorf("%s: there is no file to read it from", s.at)
	}
	if s.at.Offset < 0 || s.at.Length < 0 {
		return nil, fmt.Errorf("%s: not a place in a file", s.at)
	}
	return io.NopCloser(io.NewSectionReader(s.src, s.at.Offset, s.at.Length)), nil
}

// String says where the value is, for logs and errors.
func (s sectionSource) String() string { return s.at.String() }
