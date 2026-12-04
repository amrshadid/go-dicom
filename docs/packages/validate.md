# validate

Checks a data set against the IOD its SOP class requires, with module and
attribute tables generated from PS3.3 and PS3.4.

`import "github.com/amrshadid/go-dicom/validate"` · [pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/validate)

## When to use it

- Before sending or archiving instances you created or changed, to catch
  missing Type 1 and 2 attributes and values outside the enumerated ones.
- To check what a device sends you.

The command line's `validate` is built on it.

## Key types and functions

| Name | What it is for |
|---|---|
| [`Dataset`](https://pkg.go.dev/github.com/amrshadid/go-dicom/validate#Dataset) | Check a data set against the IOD of its SOP Class UID. |
| [`DatasetAs`](https://pkg.go.dev/github.com/amrshadid/go-dicom/validate#DatasetAs) | Check against the IOD of a SOP class you name. |
| [`Report`](https://pkg.go.dev/github.com/amrshadid/go-dicom/validate#Report) | The IOD, its PS3.3 section, the edition, and the findings. |
| [`Report.Count`](https://pkg.go.dev/github.com/amrshadid/go-dicom/validate#Report.Count), [`Report.Worst`](https://pkg.go.dev/github.com/amrshadid/go-dicom/validate#Report.Worst), [`Report.Sort`](https://pkg.go.dev/github.com/amrshadid/go-dicom/validate#Report.Sort) | Summarize and order the findings. |
| [`Finding`](https://pkg.go.dev/github.com/amrshadid/go-dicom/validate#Finding) | One finding: severity, tag, path through sequences, name, module, reference, rule, message. |
| [`Severity`](https://pkg.go.dev/github.com/amrshadid/go-dicom/validate#Severity), [`NotChecked`](https://pkg.go.dev/github.com/amrshadid/go-dicom/validate#NotChecked) | Error, Warning, and rules that could not be applied. |
| [`Edition`](https://pkg.go.dev/github.com/amrshadid/go-dicom/validate#Edition) | The edition of PS3.3 the tables come from. |
| [`IODForSOPClass`](https://pkg.go.dev/github.com/amrshadid/go-dicom/validate#IODForSOPClass), [`IOD`](https://pkg.go.dev/github.com/amrshadid/go-dicom/validate#IOD) | The modules and their usage for a SOP class. |
| [`LookupTable`](https://pkg.go.dev/github.com/amrshadid/go-dicom/validate#LookupTable), [`Table`](https://pkg.go.dev/github.com/amrshadid/go-dicom/validate#Table), [`Row`](https://pkg.go.dev/github.com/amrshadid/go-dicom/validate#Row) | A module or macro table by label. |
| [`AttributeType`](https://pkg.go.dev/github.com/amrshadid/go-dicom/validate#AttributeType), [`Usage`](https://pkg.go.dev/github.com/amrshadid/go-dicom/validate#Usage) | Type 1, 1C, 2, 2C, 3; Mandatory, Conditional, User Option. |

## Example

```go
// Check a file against the IOD of its SOP class.
package main

import (
	"fmt"
	"log"
	"os"

	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/validate"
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
	report, err := validate.Dataset(df.GetDataset())
	if err != nil {
		log.Fatal(err) // no SOP Class UID, or one without rules here
	}
	report.Sort()
	fmt.Println(report.IOD, "("+report.IODSection+"), PS3.3", report.Edition)
	fmt.Println("errors:", report.Count(validate.Error), "warnings:", report.Count(validate.Warning),
		"not checked:", report.Count(validate.NotChecked))
	for _, f := range report.Findings {
		if f.Severity == validate.Error {
			fmt.Println(f.Severity, f.Path, f.Name, "-", f.Rule, "-", f.Message)
		}
	}
}
```

On `CT_small.dcm` it prints `CT Image (A.3), PS3.3 2026d` and
`errors: 0 warnings: 0 not checked: 34`.

## Notes

- No bulk value's bytes are needed, so a data set read with
  `filereader.ReadOptions{SkipBulkData: true}` can be checked.
- `NotChecked` findings are conditions PS3.3 states in prose. They say nothing
  about the instance; they are listed so nothing passes silently.
- Context groups (PS3.16), rules between attributes, and attributes the IOD
  does not name are not checked. What is checked, and how much of the
  conditions, is in [CONFORMANCE.md §8.7](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#87-validation-against-the-iod).

> [!IMPORTANT]
> `Dataset` returns an error, not a report, when the data set has no SOP
> Class UID or one this package has no tables for. Use `DatasetAs` with the
> file's Media Storage SOP Class UID when the data set's own is missing.

## See also

[dataset](dataset.md) · [valuerep](valuerep.md) · [anonymize](anonymize.md) ·
[Validation](../guides/validation.md)
