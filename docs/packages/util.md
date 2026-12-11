# util

Debugging helpers: hex dumps, a printed data set, a small summary of common
attributes, and a fix for values that use the wrong separator.

`import "github.com/amrshadid/go-dicom/util"` · [pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/util)

> [!WARNING]
> **Legacy.** This package is deprecated: nothing else in the module uses
> it, and new code should not. Use `encoding/hex` for hex dumps,
> `Dataset.String` or the command line's `show` to print a data set,
> `Dataset.GetStringByKeyword` and `GetPixelDataInfo` for its attributes, and
> `Dataset.ForEach` and `SetValue` to repair a value. It stays so that
> programs using it still build.

## When to use it

When you are looking at bytes or a data set by hand: a hex dump of the start
of a file, or a quick print of patient, modality and image size.

For a full listing of a file, the command line's `show` is more complete. For
image attributes in code, use `dataset.Dataset.GetPixelDataInfo`.

## Key types and functions

| Name | What it is for |
|---|---|
| [`HexDump`](https://pkg.go.dev/github.com/amrshadid/go-dicom/util#HexDump), [`HexDumpReader`](https://pkg.go.dev/github.com/amrshadid/go-dicom/util#HexDumpReader) | Offset, hex and ASCII columns, from bytes or a reader. |
| [`Bytes2Hex`](https://pkg.go.dev/github.com/amrshadid/go-dicom/util#Bytes2Hex), [`Hex2Bytes`](https://pkg.go.dev/github.com/amrshadid/go-dicom/util#Hex2Bytes) | Bytes as hex text and back. |
| [`GetDatasetInfo`](https://pkg.go.dev/github.com/amrshadid/go-dicom/util#GetDatasetInfo), [`DatasetInfo`](https://pkg.go.dev/github.com/amrshadid/go-dicom/util#DatasetInfo) | Patient, study date, modality, numbers, rows, columns, bits and UIDs. |
| [`PrintDatasetInfo`](https://pkg.go.dev/github.com/amrshadid/go-dicom/util#PrintDatasetInfo) | Print that summary. |
| [`DumpDataset`](https://pkg.go.dev/github.com/amrshadid/go-dicom/util#DumpDataset), [`PrettyPrint`](https://pkg.go.dev/github.com/amrshadid/go-dicom/util#PrettyPrint) | A data set as text. |
| [`FixSeparator`](https://pkg.go.dev/github.com/amrshadid/go-dicom/util#FixSeparator), [`FixSeparatorConfig`](https://pkg.go.dev/github.com/amrshadid/go-dicom/util#FixSeparatorConfig) | Replace a wrong separator with a backslash in a copy of a data set. |

## Example

```go
// Dump the first bytes of a file the way hexdump -C does, and print a summary.
package main

import (
	"bytes"
	"fmt"
	"log"
	"os"

	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/util"
)

func main() {
	raw, err := os.ReadFile(os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(util.HexDump(raw[128:176], 128, 0)) // after the preamble

	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(raw)))
	if err != nil {
		log.Fatal(err)
	}
	info, err := util.GetDatasetInfo(df.GetDataset())
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(info.Modality, info.Rows, "x", info.Columns)
}
```

On `CT_small.dcm` it prints three lines of hex starting
`00000080  44 49 43 4D` (`DICM`) and then `CT 128 x 128`.

## Notes

- `GetDatasetInfo` returns values without trimming their padding: a PN may
  end in a space and a UI in a NUL. Use `strings.TrimRight` before comparing.
- No other package in the module uses `util`.

> [!NOTE]
> This is a thin helper package. Prefer `GetStringByKeyword` and
> `GetPixelDataInfo` on the [dataset](dataset.md) for values you act on.

## See also

[dataset](dataset.md) · [filebase](filebase.md) ·
[Reading and writing](../guides/reading-and-writing.md)
