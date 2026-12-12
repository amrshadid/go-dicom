# element

Element values as bytes and back, by VR and byte order: numbers and strings,
padding to even length, the backslash split, and checks of IS, DS, DA, TM and
PN text.

`import "github.com/amrshadid/go-dicom/element"` · [pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/element)

> [!WARNING]
> **Legacy.** This package is deprecated: nothing else in the module uses
> it, and new code should not. The reader and writer encode values
> themselves. For bytes to Go values and back by VR use
> [values](values.md) (`ConvertValue`, `EncodeValue`, `DecodeNumbers`); to
> parse and check DA, TM, DS, IS and PN, [valuerep](valuerep.md)
> (`ParseDate`, `ParseTime`, `ParseDecimalString`, `ParseIntegerString`,
> `ParsePersonName`); for an element's value in a data set, the accessors of
> [dataset](dataset.md) and [dataelem](dataelem.md). It stays so that programs
> using it still build.

## Key types and functions

| Name | What it is for |
|---|---|
| [`ValueEncoder`](https://pkg.go.dev/github.com/amrshadid/go-dicom/element#ValueEncoder), [`NewValueEncoder`](https://pkg.go.dev/github.com/amrshadid/go-dicom/element#NewValueEncoder) | 16- and 32-bit integers, floats and strings to bytes in a byte order, and back; `\`-separated values. |
| [`ValueParser`](https://pkg.go.dev/github.com/amrshadid/go-dicom/element#ValueParser) | IS and DS text as numbers; a DA checked to be eight digits and a TM at least six characters; a PN split on `^` into five components. |
| [`ValuePadder`](https://pkg.go.dev/github.com/amrshadid/go-dicom/element#ValuePadder) | The pad byte of a VR (space or NUL), padding to even length and removing it, and the number of values. |
| [`ValueConverter`](https://pkg.go.dev/github.com/amrshadid/go-dicom/element#ValueConverter), [`NewValueConverter`](https://pkg.go.dev/github.com/amrshadid/go-dicom/element#NewValueConverter) | The three together: a Go value to the bytes or the text of a VR. |
| [`ValidateLength`](https://pkg.go.dev/github.com/amrshadid/go-dicom/element#ValidateLength) | An odd length (outside OB and OW), and a 256-byte cap on AE, AS, CS, DA and DS: not the maxima of PS3.5, which [valuerep](valuerep.md) checks. |

## Notes

- The `Execute…Hook` functions return maps describing an operation; nothing in
  the library calls them.
- Text is not decoded from its Specific Character Set; see
  [charset](charset.md).

## See also

[values](values.md) · [valuerep](valuerep.md) · [dataelem](dataelem.md) ·
[dataset](dataset.md)
