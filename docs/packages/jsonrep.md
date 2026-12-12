# jsonrep

A JSON form of its own: a fixed struct of about twenty common attributes
(`DicomDataset`), with helpers to serialize, filter and merge it, and a
handler that moves bulk data out to files or URIs.

`import "github.com/amrshadid/go-dicom/jsonrep"` · [pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/jsonrep)

> [!WARNING]
> **Legacy.** This package is deprecated: nothing else in the module uses
> it, and new code should not. For DICOM JSON use
> `dataset.Dataset.ToDICOMJSON` and `FromDICOMJSON`, or `attributes.DICOMJSON`
> ([filereader/attributes](filereader-attributes.md)). It stays so that
> programs using it still build.

## When to use it

Only if you want exactly this flat summary shape. It is not the DICOM JSON
Model of PS3.18 Annex F, and it does not read or write a data set: you copy
the attributes into the struct yourself.

For DICOM JSON, the form DICOMweb and other tools read, use
`dataset.Dataset.ToDICOMJSON` and `FromDICOMJSON`, or
`attributes.DICOMJSON` in [filereader/attributes](filereader-attributes.md)
to write a header without linking the data set.

## Key types and functions

| Name | What it is for |
|---|---|
| [`NewJSONRepresentation`](https://pkg.go.dev/github.com/amrshadid/go-dicom/jsonrep#NewJSONRepresentation), [`JSONRepresentation`](https://pkg.go.dev/github.com/amrshadid/go-dicom/jsonrep#JSONRepresentation) | The serializer. |
| [`DicomDataset`](https://pkg.go.dev/github.com/amrshadid/go-dicom/jsonrep#DicomDataset) | The fixed struct: patient, study, series and instance identifiers, dates, a few numbers, and `CustomAttributes`. |
| [`JSONRepresentation.ToJSON`](https://pkg.go.dev/github.com/amrshadid/go-dicom/jsonrep#JSONRepresentation.ToJSON), [`JSONRepresentation.FromJSON`](https://pkg.go.dev/github.com/amrshadid/go-dicom/jsonrep#JSONRepresentation.FromJSON) | Struct to JSON and back. |
| [`JSONRepresentation.FilterDataset`](https://pkg.go.dev/github.com/amrshadid/go-dicom/jsonrep#JSONRepresentation.FilterDataset), [`JSONRepresentation.MergeDatasets`](https://pkg.go.dev/github.com/amrshadid/go-dicom/jsonrep#JSONRepresentation.MergeDatasets) | Keep some fields; merge two. |
| [`JSONRepresentation.ExtractUIDs`](https://pkg.go.dev/github.com/amrshadid/go-dicom/jsonrep#JSONRepresentation.ExtractUIDs), [`JSONRepresentation.ExtractPatientInfo`](https://pkg.go.dev/github.com/amrshadid/go-dicom/jsonrep#JSONRepresentation.ExtractPatientInfo) | Fields as maps. |
| [`NewBulkDataHandler`](https://pkg.go.dev/github.com/amrshadid/go-dicom/jsonrep#NewBulkDataHandler), [`BulkDataHandler`](https://pkg.go.dev/github.com/amrshadid/go-dicom/jsonrep#BulkDataHandler) | Keep large values in files or memory and refer to them by URI. |
| [`NewJSONEncoderWithBulk`](https://pkg.go.dev/github.com/amrshadid/go-dicom/jsonrep#NewJSONEncoderWithBulk) | Encode with values above a size moved to bulk data. |
| [`DetermineVR`](https://pkg.go.dev/github.com/amrshadid/go-dicom/jsonrep#DetermineVR) | A VR guessed from a field name. |

## Example

```go
// The DICOM JSON Model of a file, by the data set's own writer, which is what
// to use in place of this package.
package main

import (
	"fmt"
	"log"
	"os"

	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/jsonrep"
)

func main() {
	f, err := os.Open(os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(f))
	if err != nil {
		log.Fatal(err)
	}
	ds := df.GetDataset()

	// PS3.18 Annex F: keyed by tag, with vr and Value.
	model, err := ds.ToDICOMJSON()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("DICOM JSON: %d attributes, 00100010 = %+v\n", len(model), model["00100010"])

	// This package's own form: a fixed struct of common attributes.
	jr := jsonrep.NewJSONRepresentation()
	out, err := jr.ToJSON(&jsonrep.DicomDataset{
		PatientName: ds.GetStringByKeyword("PatientName"),
		PatientID:   ds.GetStringByKeyword("PatientID"),
		Modality:    ds.GetStringByKeyword("Modality"),
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("jsonrep:", string(out))
}
```

On `CT_small.dcm` the first line shows the DICOM JSON Model, 258 attributes
with 00100010 as `{VR:PN Value:[map[Alphabetic:CompressedSamples^CT1]] ...}`;
then this package's flat object with three fields.

## Notes

- No other package in the module uses `jsonrep`.
- `DicomDataset` holds no VRs, no sequences beyond `ReferencedSOPSequence`, and
  no pixel data, so it does not round-trip a file.

> [!NOTE]
> Prefer `dataset.Dataset.ToDICOMJSON` / `FromDICOMJSON` for JSON that other
> DICOM software can read.

## See also

[dataset](dataset.md) · [filereader/attributes](filereader-attributes.md) ·
[dicomweb](dicomweb.md) · [Reading and writing](../guides/reading-and-writing.md)
