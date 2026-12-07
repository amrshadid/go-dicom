# dataelem

The data element: a tag, a VR and a value, and the VR constants. A
[`dataset.Dataset`](dataset.md) is a set of these.

`import "github.com/amrshadid/go-dicom/dataelem"` · [pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataelem)

## When to use it

- Build an element to add to a data set: `NewDataElement(tag, vr, value)`,
  where the value may be bytes, a string, a Go number or a slice of numbers.
- Read the bytes of an element whatever Go type it holds (`Bytes`), or encode a
  Go value for a VR (`ValueBytes`).
- Name a VR: `dataelem.PN`, `dataelem.US` and the rest.

To get and set attributes by keyword, use the methods of
[dataset](dataset.md). Tags and the dictionary are in [tag](tag.md).

## Key types and functions

| Name | What it is for |
|---|---|
| [`DataElement`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataelem#DataElement) | One element: `VR`, `Value`, `Keyword`, and the tag behind `Tag()`. |
| [`NewDataElement`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataelem#NewDataElement) | Make one. The tag may be a `tag.Tag` or a `uint32`. |
| [`DataElement.Bytes`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataelem#DataElement.Bytes) | The bytes the writer would write, whatever the value is held as. |
| [`ValueBytes`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataelem#ValueBytes) | Encode a Go value for a VR; a value that does not fit is an error. |
| [`DataElement.MustTag`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataelem#DataElement.MustTag), [`Tag`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataelem#DataElement.Tag) | The element's tag. |
| [`DataElement.GetVR`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataelem#DataElement.GetVR), [`GetValue`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataelem#DataElement.GetValue), [`SetValue`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataelem#DataElement.SetValue) | Read and change the VR and value. |
| [`DataElement.GetTextValue`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataelem#DataElement.GetTextValue), [`GetPersonNameValue`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataelem#DataElement.GetPersonNameValue) | Decode text under a character set. |
| [`DataElement.DecodedText`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataelem#DataElement.DecodedText) | The value of any character string element (a PN included, with its delimiters) decoded under a character set, padding trimmed; a value held as Go text is taken as is. |
| [`VR`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataelem#VR), [`AllVRs`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataelem#AllVRs), [`GetVRInfo`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataelem#GetVRInfo) | The VR constants and what each is. |
| [`ValueInFile`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dataelem#ValueInFile) | A value left in the file it was read from: offset and length. |

## Example

```go
// Build elements from Go values and read back the bytes a writer would write.
package main

import (
	"fmt"
	"log"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

func main() {
	rows := dataelem.NewDataElement(tag.New(0x0028, 0x0010), dataelem.US, uint16(512))
	spacing := dataelem.NewDataElement(tag.New(0x0028, 0x0030), dataelem.DS, []float64{0.5, 0.5})
	name := dataelem.NewDataElement(tag.New(0x0010, 0x0010), dataelem.PN, "Doe^Jane")

	for _, e := range []*dataelem.DataElement{rows, spacing, name} {
		b, ok := e.Bytes()
		fmt.Printf("%s %s %q %v\n", e.MustTag(), e.GetVR(), b, ok)
	}

	// A value its VR cannot hold is refused when it is encoded.
	if _, err := dataelem.ValueBytes(dataelem.US, int32(-1)); err != nil {
		fmt.Println("refused:", err)
	}

	ds := dataset.NewDataset()
	for _, e := range []*dataelem.DataElement{rows, spacing, name} {
		if err := ds.Add(e); err != nil {
			log.Fatal(err)
		}
	}
	fmt.Println("Elements:", ds.Length())
}
```

It prints `(0028,0010) US "\x00\x02" true`, `(0028,0030) DS "0.5\\0.5" true`,
`(0010,0010) PN "Doe^Jane" true`, the refusal of `-1` for US, and
`Elements: 3`.

## Notes

- A file read holds `[]byte`; a data set built in code may hold any form
  `ValueBytes` accepts. Asserting `GetValue().([]byte)` reads every other form
  as absent, which is why `Bytes` exists.
- A sequence's value is a `*sequence.Sequence` of `*dataset.Dataset`; `Bytes`
  reports false for it, as for a `ValueInFile`.
- Element methods take a lock for each call.

> [!NOTE]
> Besides the element, the package holds older helpers that nothing in the
> reading or writing path needs: `BatchOperation`, `BufferedDataElement`,
> `CacheableDataElement`, `ValueCache`, `RawDataElement`, `SequenceItem`. Its
> `ParsePersonName` goes through [valuerep](valuerep.md), which splits names
> wrongly; use `GetPersonNameValue` instead.

## See also

[dataset](dataset.md) · [tag](tag.md) · [valuerep](valuerep.md) · [charset](charset.md)
