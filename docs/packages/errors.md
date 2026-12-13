# errors

A small family of error types with a code and details, returned by
[charset](charset.md) and [encaps](encaps.md). Most errors you will handle are
not these: each package exports its own sentinel errors and types, tested with
the standard `errors.Is` and `errors.As`.

`import "github.com/amrshadid/go-dicom/errors"` · [pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/errors)

> [!WARNING]
> **Legacy.** Nothing new is added here, and new code should not use it for
> its own errors: define them in your own package, as each package of the
> library does. Every type and function that nothing in the library returns
> or calls is deprecated. `DicomUnicodeDecodeError` and `EncapsulationError`
> are not: charset and encaps return them.

## When to use it

- Tell a character set failure from charset (`*DicomUnicodeDecodeError`) or an
  encapsulation failure from encaps (`*EncapsulationError`) apart from other
  errors, and read its code.

For everything else, test the error the package that returned it documents.
The common ones:

| Package | Errors |
|---|---|
| [filereader](filereader.md) | `ErrValueTooLong`, `ErrHeaderTooLarge`, `ErrTruncated`, `*ReadError` and `ErrorKind` |
| [dataset](dataset.md) | `ErrUndecodedSyntax`, `ErrNoEncoder`, `ErrLossyNotAllowed`, `ErrPixelSizeOverflow`, `*ICCProfileError` |
| [compress](compress.md) | `ErrFrameMismatch`, `ErrJPEGXLNotDecoded` |
| [network](network.md) | `*StatusError`, `*AssociationError`, `*TimeoutError`, `IsCanceled` |
| [dicomweb](dicomweb.md) | `*StatusError`, `ErrResponseTooLarge`, `ErrPartTooLarge` |
| [volume](volume.md) | `*Error` with a `Kind` |
| [fileset](fileset.md) | `ErrNotDICOM`, `ErrNoFileMeta`, `ErrInvalidFileID`, `ErrTooManyRecords` |

Two names appear in two packages each, for different things:
`network.StatusError` is a DIMSE status a handler answers with, and
`dicomweb.StatusError` an HTTP response a client did not want;
`pmap.MappingError` and `seg.MappingError` are each writer's refusal of a
plane, the second with a `Kind`. They are not merged.

## Key types and functions

| Name | What it is for |
|---|---|
| [`DicomError`](https://pkg.go.dev/github.com/amrshadid/go-dicom/errors#DicomError) | The interface every type here satisfies: `Error`, `ErrorCode`, `Details`. |
| [`DicomUnicodeDecodeError`](https://pkg.go.dev/github.com/amrshadid/go-dicom/errors#DicomUnicodeDecodeError) | A character set that is unknown, or text that cannot be decoded or encoded. |
| [`EncapsulationError`](https://pkg.go.dev/github.com/amrshadid/go-dicom/errors#EncapsulationError) | Encapsulated pixel data that cannot be parsed or split. |
| [`InvalidDicomError`](https://pkg.go.dev/github.com/amrshadid/go-dicom/errors#InvalidDicomError), [`InvalidVRError`](https://pkg.go.dev/github.com/amrshadid/go-dicom/errors#InvalidVRError), [`InvalidValueError`](https://pkg.go.dev/github.com/amrshadid/go-dicom/errors#InvalidValueError) | Other types with constructors, for code of your own. |
| [`DicomKeyError`](https://pkg.go.dev/github.com/amrshadid/go-dicom/errors#DicomKeyError), [`DicomInvalidTagError`](https://pkg.go.dev/github.com/amrshadid/go-dicom/errors#DicomInvalidTagError), [`DicomBytesLengthError`](https://pkg.go.dev/github.com/amrshadid/go-dicom/errors#DicomBytesLengthError) | The same. |

## Example

```go
// Tell an encoding failure apart from other errors, and read its code.
package main

import (
	"context"
	stderrors "errors"
	"fmt"

	"github.com/amrshadid/go-dicom/charset"
	"github.com/amrshadid/go-dicom/config"
	dicomerrors "github.com/amrshadid/go-dicom/errors"
)

func main() {
	ctx := config.StrictReading(context.Background())
	_, err := charset.ConvertEncodingsWithContext(ctx, []string{"ISO_IR 999"})

	var decodeErr *dicomerrors.DicomUnicodeDecodeError
	if stderrors.As(err, &decodeErr) {
		fmt.Println("encoding:", decodeErr.Encoding)
		fmt.Println("code:", decodeErr.ErrorCode())
	}

	// Every type here satisfies DicomError.
	var de dicomerrors.DicomError
	if stderrors.As(err, &de) {
		fmt.Println("details:", de.Details())
	}
}
```

It prints `encoding: ISO_IR 999`, `code: UNICODE_DECODE_ERROR` and the
details. The package is imported under another name so that the standard
`errors` stays available.

## Notes

- The package name is `errors`, which shadows the standard library's. Import
  it as `dicomerrors` or similar.
- The `Execute…Hook` functions return maps describing an error; nothing in the
  library calls them.

> [!NOTE]
> Of the types here, only `DicomUnicodeDecodeError` and `EncapsulationError`
> are returned by the library itself. The others exist for callers who want the
> same shape for their own errors.

## See also

[charset](charset.md) · [encaps](encaps.md) · [config](config.md) ·
[Configuration and errors](../guides/configuration-and-errors.md)
