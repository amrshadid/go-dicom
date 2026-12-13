// Package errors holds a family of error types that carry a code and details
// besides their message, each satisfying [DicomError] (Error, ErrorCode,
// Details).
//
// Two of them are returned by the library: [DicomUnicodeDecodeError], by
// charset, for a character set it does not know or text it cannot decode or
// encode, and [EncapsulationError], by encaps, for encapsulated pixel data it
// cannot parse or split. Test for them with the standard library's errors.As.
// The others ([DicomException], [InvalidDicomError], [InvalidVRError],
// [InvalidValueError], [DicomKeyError], [DicomRepresentationError],
// [DicomBytesLengthError], [DicomInvalidTagError], [CompressionError]) have
// constructors and are returned by nothing in the library. The Execute...Hook
// functions return maps that describe an error, and nothing calls them.
//
// The package name shadows the standard library's errors; import it under
// another name, such as dicomerrors.
//
// # Legacy
//
// Nothing new is added here, and new code should not use it for its own
// errors. Each package of the library exports the errors it returns: sentinel
// values and types tested with the standard errors.Is and errors.As
// (filereader.ErrTruncated and *filereader.ReadError, network.StatusError,
// dicomweb.StatusError and so on); new code defines its own the same way.
// Every type and function here that nothing returns or calls is marked
// Deprecated. The package itself is not, because charset and encaps still
// return the two types above: test for those as before.
package errors
