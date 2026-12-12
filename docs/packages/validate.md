# validate

Checks a data set against the IOD its SOP class requires, with module and
attribute tables generated from PS3.3 and PS3.4, and beyond the tables: the
form of every value, codes against their context groups, rules between
attributes, retired attributes and private data elements.

`import "github.com/amrshadid/go-dicom/validate"` · [pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/validate)

## When to use it

- Before sending or archiving instances you created or changed, to catch
  missing Type 1 and 2 attributes, values outside the enumerated ones, values
  that break their VR, and a file meta that does not match the data set.
- To check what a device sends you.

The command line's [`validate`](../cli/validate.md) is built on it.

## Key types and functions

| Name | What it is for |
|---|---|
| [`Dataset`](https://pkg.go.dev/github.com/amrshadid/go-dicom/validate#Dataset) | Check a data set against the IOD of its SOP Class UID. |
| [`DatasetAs`](https://pkg.go.dev/github.com/amrshadid/go-dicom/validate#DatasetAs) | Check against the IOD of a SOP class you name. |
| [`DatasetWithOptions`](https://pkg.go.dev/github.com/amrshadid/go-dicom/validate#DatasetWithOptions), [`Options`](https://pkg.go.dev/github.com/amrshadid/go-dicom/validate#Options) | Choose the checks beyond the tables (`SkipVR`, `SkipContextGroups`, `SkipConsistency`, `SkipVideo`, `SkipRetired`, `SkipPrivate`, `NotInIOD`), and give the file meta (`FileMeta`) and the file (`Values`) for the rules that need them. The zero value makes every check that is on by default. |
| [`FileMeta`](https://pkg.go.dev/github.com/amrshadid/go-dicom/validate#FileMeta), [`FileMetaElement`](https://pkg.go.dev/github.com/amrshadid/go-dicom/validate#FileMetaElement) | The File Meta Information to compare with the data set (PS3.10 7.1) and to check against PS3.10 Table 7.1-1. |
| [`RuleVR`](https://pkg.go.dev/github.com/amrshadid/go-dicom/validate#RuleVR), `RuleContextGroup`, `RuleConsistency`, `RuleVideo`, `RuleRetired`, `RulePrivate`, `RuleNotInIOD` | The `Finding.Rule` of each check beyond the tables. |
| [`Video`](https://pkg.go.dev/github.com/amrshadid/go-dicom/validate#Video) | A video instance (MPEG-2, H.264, H.265) against its transfer syntax and the stream [video](video.md) probed: Rows, Columns, Number of Frames, Frame Time and Cine Rate against the stream, profile, level, chroma, bit depth and container against the syntax (PS3.5 8.2.5 to 8.2.11). Each finding has a `Code` such as `video-rows-mismatch`. `DatasetWithOptions` makes the same checks by itself. |
| [`Coverage`](https://pkg.go.dev/github.com/amrshadid/go-dicom/validate#Coverage), [`ConditionCoverage`](https://pkg.go.dev/github.com/amrshadid/go-dicom/validate#ConditionCoverage) | How many of PS3.3's conditions are evaluated, of how many; what `go-dicom validate -coverage` prints. |
| [`Report`](https://pkg.go.dev/github.com/amrshadid/go-dicom/validate#Report) | The IOD, its PS3.3 section, the edition, and the findings. |
| [`Report.Count`](https://pkg.go.dev/github.com/amrshadid/go-dicom/validate#Report.Count), [`Report.Worst`](https://pkg.go.dev/github.com/amrshadid/go-dicom/validate#Report.Worst), [`Report.Sort`](https://pkg.go.dev/github.com/amrshadid/go-dicom/validate#Report.Sort) | Summarize and order the findings. |
| [`Finding`](https://pkg.go.dev/github.com/amrshadid/go-dicom/validate#Finding) | One finding: severity, tag, path through sequences, name, module, reference, rule, message, and for the video rules a code. |
| [`Severity`](https://pkg.go.dev/github.com/amrshadid/go-dicom/validate#Severity), [`NotChecked`](https://pkg.go.dev/github.com/amrshadid/go-dicom/validate#NotChecked) | Error, Warning, and rules that could not be applied. |
| [`Edition`](https://pkg.go.dev/github.com/amrshadid/go-dicom/validate#Edition) | The edition of PS3.3 the tables come from. |
| [`IODForSOPClass`](https://pkg.go.dev/github.com/amrshadid/go-dicom/validate#IODForSOPClass), [`IOD`](https://pkg.go.dev/github.com/amrshadid/go-dicom/validate#IOD) | The modules and their usage for a SOP class. |
| [`LookupTable`](https://pkg.go.dev/github.com/amrshadid/go-dicom/validate#LookupTable), [`Table`](https://pkg.go.dev/github.com/amrshadid/go-dicom/validate#Table), [`Row`](https://pkg.go.dev/github.com/amrshadid/go-dicom/validate#Row) | A module or macro table by label. |
| [`ModuleAttributes`](https://pkg.go.dev/github.com/amrshadid/go-dicom/validate#ModuleAttributes), [`ModuleAttribute`](https://pkg.go.dev/github.com/amrshadid/go-dicom/validate#ModuleAttribute) | The attributes a module table names at the top level, macros expanded, with their Types: what [derive](derive.md) carries between objects. |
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
`errors: 0 warnings: 0 not checked: 22`. On pydicom's `waveform_ecg.dcm` it
prints `12-Lead ECG (A.34.3), PS3.3 2026d`, `errors: 3 warnings: 2 not
checked: 40`, and three errors of the form
`error (7001,1131) Private - Private Data Elements - a private data element
without its Private Creator (7001,0011)`.

## Notes

- No bulk value's bytes are needed, so a data set read with
  `filereader.ReadOptions{SkipBulkData: true}` can be checked.
- `NotChecked` findings are conditions PS3.3 states in prose. They say nothing
  about the instance; they are listed so nothing passes silently.
- `Dataset` and `DatasetAs` make every check that is on by default; use
  `DatasetWithOptions` to leave one out, or to pass the file meta so that the
  rules between it and the data set are checked. Attributes the IOD does not
  name are reported only with `Options.NotInIOD`.
- What is checked, what is not, how much of the conditions, and how the
  findings compare with dciodvfy's is in
  [CONFORMANCE.md §8.7](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#87-validation-against-the-iod).

> [!IMPORTANT]
> `Dataset` returns an error, not a report, when the data set has no SOP
> Class UID or one this package has no tables for. Use `DatasetAs` with the
> file's Media Storage SOP Class UID when the data set's own is missing.

## See also

[dataset](dataset.md) · [valuerep](valuerep.md) · [anonymize](anonymize.md) ·
[Validation](../guides/validation.md)
