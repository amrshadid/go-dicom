# multival

Lists of values with a constructor that coerces each element: the shape of a
multi-valued attribute (VM > 1) such as `ORIGINAL\PRIMARY\AXIAL`.

`import "github.com/amrshadid/go-dicom/multival"` · [pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/multival)

> [!WARNING]
> **Legacy.** This package is deprecated: nothing else in the module uses
> it, and new code should not. Split `Dataset.GetStringByKeyword` on `\`, or
> use `values.MultiString`, `MultiStringInt`, `MultiStringFloat` and
> `DecodeNumbers` ([values](values.md)). It stays so that programs using it
> still build.

## When to use it

When you want a backslash-separated value as a list that keeps coercing what
you append to it, for example upper-casing CS values. Nothing else in the
module uses it; data elements hold their values as strings, byte slices or
numbers.

For the values of an element, use `GetStringByKeyword` and `strings.Split` on
`\`, or the typed accessors of [dataelem](dataelem.md) and [values](values.md).

## Key types and functions

| Name | What it is for |
|---|---|
| [`ConstrainedList`](https://pkg.go.dev/github.com/amrshadid/go-dicom/multival#ConstrainedList), [`New`](https://pkg.go.dev/github.com/amrshadid/go-dicom/multival#New) | A list that passes each value through a constructor. |
| [`ParseDICOMString`](https://pkg.go.dev/github.com/amrshadid/go-dicom/multival#ParseDICOMString) | Split a `\`-separated value into a list. |
| [`MultiValueToString`](https://pkg.go.dev/github.com/amrshadid/go-dicom/multival#MultiValueToString) | Join a list back with a separator. |
| [`GetConstructorForVR`](https://pkg.go.dev/github.com/amrshadid/go-dicom/multival#GetConstructorForVR) | The constructor for a VR name: CS, DS, IS, LO, SH, ST, or plain strings. |
| [`CSConstructor`](https://pkg.go.dev/github.com/amrshadid/go-dicom/multival#CSConstructor), [`DSConstructor`](https://pkg.go.dev/github.com/amrshadid/go-dicom/multival#DSConstructor), [`ISConstructor`](https://pkg.go.dev/github.com/amrshadid/go-dicom/multival#ISConstructor) | Single constructors. |
| [`NewCSList`](https://pkg.go.dev/github.com/amrshadid/go-dicom/multival#NewCSList), [`NewDSList`](https://pkg.go.dev/github.com/amrshadid/go-dicom/multival#NewDSList), [`NewISList`](https://pkg.go.dev/github.com/amrshadid/go-dicom/multival#NewISList) | Lists with a constructor set. |
| [`StringList`](https://pkg.go.dev/github.com/amrshadid/go-dicom/multival#StringList), [`IntList`](https://pkg.go.dev/github.com/amrshadid/go-dicom/multival#IntList), [`FloatList`](https://pkg.go.dev/github.com/amrshadid/go-dicom/multival#FloatList) | Typed lists without a constructor. |
| [`DatasetMultiValue`](https://pkg.go.dev/github.com/amrshadid/go-dicom/multival#DatasetMultiValue) | A list labelled with a tag and VR. |

## Example

```go
// Split a backslash-separated value, normalized by VR, and join it again.
package main

import (
	"fmt"
	"log"

	"github.com/amrshadid/go-dicom/multival"
)

func main() {
	list, err := multival.ParseDICOMString(`ORIGINAL\PRIMARY\AXIAL`, multival.GetConstructorForVR("CS"))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("values:", list.Length(), list.Items())
	if err := list.Append("helical"); err != nil {
		log.Fatal(err)
	}
	fmt.Println(multival.MultiValueToString(list, `\`))
}
```

It prints `values: 3 [ORIGINAL PRIMARY AXIAL]` and then
`ORIGINAL\PRIMARY\AXIAL\HELICAL`: the CS constructor upper-cased the appended
value.

## Notes

- The constructors coerce; they do not validate. For VR rules use
  `valuerep.ValidateValue` ([valuerep](valuerep.md)).
- A `ConstrainedList` holds `interface{}` values; read them back with type
  assertions.

> [!NOTE]
> This is a standalone helper. Values read from a file come from
> [dataset](dataset.md) and [dataelem](dataelem.md), not from this package.

## See also

[dataelem](dataelem.md) · [values](values.md) · [valuerep](valuerep.md)
