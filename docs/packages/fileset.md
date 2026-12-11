# fileset

Reads and writes DICOMDIR files, the directory of a PS3.10 file-set on media,
and keeps an in-memory list of the DICOM files under a directory.

`import "github.com/amrshadid/go-dicom/fileset"` · [pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/fileset)

## When to use it

- Read a DICOMDIR from a CD, DVD or USB file-set and walk its patients,
  studies, series and images: `ReadDICOMDIR`.
- Write a DICOMDIR for files you are putting on media: `Builder`.
- Scan a folder and find files by patient, study, series or modality:
  `FileSet`.

The command line's `dicomdir` is built on it.

## Key types and functions

| Name | What it is for |
|---|---|
| [`ReadDICOMDIR`](https://pkg.go.dev/github.com/amrshadid/go-dicom/fileset#ReadDICOMDIR), [`DICOMDIR`](https://pkg.go.dev/github.com/amrshadid/go-dicom/fileset#DICOMDIR) | The directory records of a read DICOMDIR, as a tree. |
| [`ReadDICOMDIRWithOptions`](https://pkg.go.dev/github.com/amrshadid/go-dicom/fileset#ReadDICOMDIRWithOptions), [`ReadOptions`](https://pkg.go.dev/github.com/amrshadid/go-dicom/fileset#ReadOptions) | The same, with a bound on the number of records. |
| [`Record`](https://pkg.go.dev/github.com/amrshadid/go-dicom/fileset#Record) | One directory record: type, in-use flag, Referenced File ID, its data set and children. |
| [`DICOMDIR.RecordsOfType`](https://pkg.go.dev/github.com/amrshadid/go-dicom/fileset#DICOMDIR.RecordsOfType), [`DICOMDIR.Walk`](https://pkg.go.dev/github.com/amrshadid/go-dicom/fileset#DICOMDIR.Walk) | Find records of one type; visit every record. |
| [`RecordPatient`](https://pkg.go.dev/github.com/amrshadid/go-dicom/fileset#RecordPatient) and the other `Record…` constants | Directory Record Type values. A written instance takes the type PS3.3 F.5 gives its SOP class (a table generated from PS3.3 and PS3.4), `RecordPrivate` for a private class or a standard one F.5 gives no type (the procedure protocols). |
| [`NewBuilder`](https://pkg.go.dev/github.com/amrshadid/go-dicom/fileset#NewBuilder), [`Builder`](https://pkg.go.dev/github.com/amrshadid/go-dicom/fileset#Builder), [`DICOMDIROptions`](https://pkg.go.dev/github.com/amrshadid/go-dicom/fileset#DICOMDIROptions) | Collect each instance's File ID and header, then write the DICOMDIR. Safe for several goroutines. |
| [`ValidFileID`](https://pkg.go.dev/github.com/amrshadid/go-dicom/fileset#ValidFileID) | Whether File ID components meet PS3.10 8.5: one to eight components of one to eight characters from A-Z, 0-9 and underscore. |
| [`NewFileSet`](https://pkg.go.dev/github.com/amrshadid/go-dicom/fileset#NewFileSet), [`FileSet`](https://pkg.go.dev/github.com/amrshadid/go-dicom/fileset#FileSet) | Files under a root directory: scan, find, sort, generate a DICOMDIR. |
| [`FileSet.Scan`](https://pkg.go.dev/github.com/amrshadid/go-dicom/fileset#FileSet.Scan), [`SkippedFile`](https://pkg.go.dev/github.com/amrshadid/go-dicom/fileset#SkippedFile) | Add every DICOM file found, and say which were skipped and why. |
| [`ErrTooManyRecords`](https://pkg.go.dev/github.com/amrshadid/go-dicom/fileset#ErrTooManyRecords), [`ErrInvalidFileID`](https://pkg.go.dev/github.com/amrshadid/go-dicom/fileset#ErrInvalidFileID) | Errors to test for. |

## Example

```go
// List what a DICOMDIR says is on the media, patient by patient.
package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/fileset"
)

func main() {
	f, err := os.Open(os.Args[1]) // the DICOMDIR file
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(f))
	if err != nil {
		log.Fatal(err)
	}
	dir, err := fileset.ReadDICOMDIR(df)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("records:", len(dir.Records), "images:", len(dir.RecordsOfType(fileset.RecordImage)))

	var show func(r *fileset.Record, depth int)
	show = func(r *fileset.Record, depth int) {
		line := strings.Repeat("  ", depth) + r.Type
		if r.Type == fileset.RecordPatient {
			line += " " + r.Dataset.GetStringByKeyword("PatientName")
		}
		if r.HasValidFileID() {
			line += " " + filepath.Join(r.ReferencedFileID...)
		}
		if depth < 3 { // patient, study, series
			fmt.Println(line)
		}
		for _, c := range r.Children {
			show(c, depth+1)
		}
	}
	for _, root := range dir.Roots {
		show(root, 0)
	}
}
```

On pydicom's `dicomdirtests/DICOMDIR` it prints `records: 52 images: 31` and
the patient, study and series tree with each record's file.

## Notes

- A record not in use (a deleted entry) is kept in the tree with
  `InUse` false, so you see what the file claims.
- `MaxRecords` bounds the tree, not the parse: bound the size of a DICOMDIR
  you do not trust before reading it.
- `ConvertFileSetToRawFormat`, `ConvertRawFormatToFileSet` and
  `ExecuteFileSetHook` belong to the [hooks](hooks.md) machinery and are not
  needed to read or write a DICOMDIR.
- What is written and how it is checked is in
  [CONFORMANCE.md §8.6](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#86-media-key-object-selection-and-video).

> [!TIP]
> Join `Record.ReferencedFileID` with `filepath.Join` under the directory the
> DICOMDIR is in. The components are kept apart because the separator belongs
> to the media, not the file-set.

## See also

[filereader](filereader.md) · [filewriter](filewriter.md) ·
[Media and DICOMDIR](../guides/media-and-dicomdir.md)
