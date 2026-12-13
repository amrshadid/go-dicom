# values

Converts raw element bytes to Go values by VR, and Go values back to bytes:
numbers in a byte order, strings split on `\`, padding.

`import "github.com/amrshadid/go-dicom/values"` · [pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/values)

## When to use it

When you have the raw value bytes of an element and its VR, outside a data set,
and want a number or a string from them; or the reverse. Nothing else in the
module uses it: the reader decodes values itself.

For values of a read file, use `GetStringByKeyword` and the element's
`GetValue` and `Bytes` in [dataset](dataset.md) and [dataelem](dataelem.md).

## Key types and functions

| Name | What it is for |
|---|---|
| [`ConvertValue`](https://pkg.go.dev/github.com/amrshadid/go-dicom/values#ConvertValue) | Bytes of a VR to a Go value: `uint64` for US and UL, `float64` for FD and a single DS, a string for text. |
| [`EncodeValue`](https://pkg.go.dev/github.com/amrshadid/go-dicom/values#EncodeValue) | A Go value to the bytes of a VR. |
| [`ConvertTag`](https://pkg.go.dev/github.com/amrshadid/go-dicom/values#ConvertTag) | Four bytes to group and element. |
| [`DecodeNumbers`](https://pkg.go.dev/github.com/amrshadid/go-dicom/values#DecodeNumbers), [`Numbers`](https://pkg.go.dev/github.com/amrshadid/go-dicom/values#Numbers) | The numbers of a value of any numeric VR (DS, IS, SS, US, SL, UL, SV, UV, FL, FD, OF, OD, OL, OV) in the Go type that holds them exactly, in the byte order of the transfer syntax. The one decoder `ConvertValue`, `Dataset.Floats` and `Ints` use. |
| [`MultiStringFloat`](https://pkg.go.dev/github.com/amrshadid/go-dicom/values#MultiStringFloat), [`MultiStringInt`](https://pkg.go.dev/github.com/amrshadid/go-dicom/values#MultiStringInt) | `0.5\0.25` as `[]float64`; IS values as `[]int64`. |
| [`MultiString`](https://pkg.go.dev/github.com/amrshadid/go-dicom/values#MultiString) | Split on `\` with your own converter. |
| [`PadString`](https://pkg.go.dev/github.com/amrshadid/go-dicom/values#PadString), [`SanitizeString`](https://pkg.go.dev/github.com/amrshadid/go-dicom/values#SanitizeString) | Pad to a length; strip control characters. |
| [`ValidateNumericString`](https://pkg.go.dev/github.com/amrshadid/go-dicom/values#ValidateNumericString) | Check DS and IS text. |
| [`ParsedValue`](https://pkg.go.dev/github.com/amrshadid/go-dicom/values#ParsedValue), [`RawDataElement`](https://pkg.go.dev/github.com/amrshadid/go-dicom/values#RawDataElement) | A raw element and what it converted to. |

## Example

```go
// Convert value bytes to Go values by VR, and back.
package main

import (
	"fmt"
	"log"

	"github.com/amrshadid/go-dicom/values"
)

func main() {
	v, err := values.ConvertValue("US", []byte{0x00, 0x02}, true) // little endian
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("US: %v (%T)\n", v, v)

	ds, err := values.ConvertValue("DS", []byte("0.661468 "), true)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("DS: %v (%T)\n", ds, ds)

	fmt.Println("spacing:", values.MultiStringFloat(`0.5\0.25`))

	b, err := values.EncodeValue("IS", int64(789), true)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("IS bytes: %q\n", b)
}
```

It prints `US: 512 (uint64)`, `DS: 0.661468 (float64)`,
`spacing: [0.5 0.25]` and `IS bytes: "789"`.

## Notes

- `ConvertValue` returns only the first value of a binary number: four bytes
  of US give one `uint64`, not two. A DS or IS with several values comes back
  as one string; split it with `MultiStringFloat` or `MultiStringInt`.
- Text is not decoded from its Specific Character Set; see
  [charset](charset.md).

> [!NOTE]
> This is a standalone helper with no users inside the module. Prefer the
> [dataset](dataset.md) and [dataelem](dataelem.md) accessors for values of a
> file.

## See also

[dataelem](dataelem.md) · [valuerep](valuerep.md) · [multival](multival.md) ·
[charset](charset.md)
