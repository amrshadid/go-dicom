package filereader

import (
	"errors"
	"io"
	"strings"
)

// ReadErrorKind says what went wrong with a read, as one of a fixed set, so
// that a program can decide what to do, and log what happened, without the
// text of an error that was built from a file it does not trust.
type ReadErrorKind int

// The kinds of read failure.
const (
	// ReadErrorUnclassified is an error that is not one of the kinds below,
	// including one that is not from a read at all.
	ReadErrorUnclassified ReadErrorKind = iota
	// ReadErrorTruncated is a file or stream that ends before what it
	// declares.
	ReadErrorTruncated
	// ReadErrorBadPreamble is a file that does not begin as Part 10 does.
	ReadErrorBadPreamble
	// ReadErrorBadFileMeta is a File Meta group that cannot be read.
	ReadErrorBadFileMeta
	// ReadErrorMalformedElement is a data element, item or sequence whose
	// bytes do not mean what the encoding says.
	ReadErrorMalformedElement
	// ReadErrorNestingTooDeep is sequences nested past MaxSequenceDepth.
	ReadErrorNestingTooDeep
	// ReadErrorBadDeflate is a Deflated data set that does not inflate, or
	// that expands past what is allowed.
	ReadErrorBadDeflate
	// ReadErrorValueTooLong is a value refused by ReadOptions.MaxValueLength.
	ReadErrorValueTooLong
	// ReadErrorHeaderTooLarge is a tree refused by ReadOptions.MaxHeaderBytes.
	ReadErrorHeaderTooLarge
)

// String is a fixed phrase for the kind. It holds nothing from any file.
func (k ReadErrorKind) String() string {
	switch k {
	case ReadErrorTruncated:
		return "the file is truncated"
	case ReadErrorBadPreamble:
		return "the file does not begin as a DICOM file does"
	case ReadErrorBadFileMeta:
		return "the file meta information cannot be read"
	case ReadErrorMalformedElement:
		return "a data element is malformed"
	case ReadErrorNestingTooDeep:
		return "sequences are nested too deeply"
	case ReadErrorBadDeflate:
		return "the deflated data set cannot be inflated"
	case ReadErrorValueTooLong:
		return "a value is longer than the read allows"
	case ReadErrorHeaderTooLarge:
		return "the header is larger than the read allows"
	}
	return "unclassified error"
}

// The sentinels that errors.Is finds in a read's error, one for each kind
// that has no sentinel already (ErrValueTooLong and ErrHeaderTooLarge are the
// other two).
var (
	ErrTruncated        = errors.New("the file is truncated")
	ErrBadPreamble      = errors.New("the file does not begin as a DICOM file does")
	ErrBadFileMeta      = errors.New("the file meta information cannot be read")
	ErrMalformedElement = errors.New("a data element is malformed")
	ErrNestingTooDeep   = errors.New("sequences are nested too deeply")
	ErrBadDeflate       = errors.New("the deflated data set cannot be inflated")
)

// ReadError is a read's error with its kind. Error is the message the read
// has always given, which can quote what the file held; the kind and its
// String are what is safe to show.
type ReadError struct {
	Kind ReadErrorKind
	err  error
}

// Error is the underlying error's message, unchanged.
func (e *ReadError) Error() string { return e.err.Error() }

// Unwrap gives the underlying error.
func (e *ReadError) Unwrap() error { return e.err }

// Is matches the kind's sentinel.
func (e *ReadError) Is(target error) bool {
	switch e.Kind {
	case ReadErrorTruncated:
		return target == ErrTruncated
	case ReadErrorBadPreamble:
		return target == ErrBadPreamble
	case ReadErrorBadFileMeta:
		return target == ErrBadFileMeta
	case ReadErrorMalformedElement:
		return target == ErrMalformedElement
	case ReadErrorNestingTooDeep:
		return target == ErrNestingTooDeep
	case ReadErrorBadDeflate:
		return target == ErrBadDeflate
	}
	return false
}

// ErrorKind says what kind of failure err is: that of the first ReadError in
// its chain, or ReadErrorValueTooLong or ReadErrorHeaderTooLarge for the
// refusals of the read's limits, or ReadErrorUnclassified.
func ErrorKind(err error) ReadErrorKind {
	var re *ReadError
	switch {
	case err == nil:
		return ReadErrorUnclassified
	case errors.As(err, &re):
		return re.Kind
	case errors.Is(err, ErrValueTooLong):
		return ReadErrorValueTooLong
	case errors.Is(err, ErrHeaderTooLarge):
		return ReadErrorHeaderTooLarge
	}
	return ReadErrorUnclassified
}

// kindErr gives err a kind, unless it has one already, or is a refusal of
// a limit. A failure that is the file ending early is a truncation whatever
// the caller expected to find; fallback is the kind for any other.
func kindErr(fallback ReadErrorKind, err error) error {
	if err == nil {
		return nil
	}
	var re *ReadError
	if errors.As(err, &re) || errors.Is(err, ErrValueTooLong) || errors.Is(err, ErrHeaderTooLarge) {
		return err
	}
	kind := fallback
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, errTruncatedValue) ||
		strings.Contains(err.Error(), "reached end of file") {
		kind = ReadErrorTruncated
	}
	return &ReadError{Kind: kind, err: err}
}
