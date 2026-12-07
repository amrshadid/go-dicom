# derive

The identity of a new object made from others: its patient, study, frame of
reference, equipment, UIDs and dates. Every writer of a derived object (a
segmentation of a CT series, a report about an image, a presentation state, a
parametric map, a structure set) starts here, so the identity is made one way
and is the same in all of them.

`import "github.com/amrshadid/go-dicom/derive"` · [pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/derive)

## When to use it

You are writing an object that is about, or made from, other instances, and
it must join their patient and study. `derive.New` gives you the data set of
the modules every such object has; you add the attributes of its own IOD and
write it with [filewriter](filewriter.md), which needs no File Meta
Information for it.

## Key types and functions

| Name | What it is for |
|---|---|
| [`New`](https://pkg.go.dev/github.com/amrshadid/go-dicom/derive#New), [`Options`](https://pkg.go.dev/github.com/amrshadid/go-dicom/derive#Options) | The data set of a new object: Patient, General Study and the other study-level modules carried from the sources, General Series, General Equipment and Enhanced General Equipment from the caller, and SOP Common with new UIDs and the dates. |
| [`Equipment`](https://pkg.go.dev/github.com/amrshadid/go-dicom/derive#Equipment) | What made the new object. Manufacturer, model, software versions and serial number are required (Type 1 in Enhanced General Equipment). |
| [`SeriesInfo`](https://pkg.go.dev/github.com/amrshadid/go-dicom/derive#SeriesInfo) | Series number and description, or the UID of a series to append to. |
| [`NewStandalone`](https://pkg.go.dev/github.com/amrshadid/go-dicom/derive#NewStandalone) | `New` for an object with no source: the patient and study attributes the caller gives, or a new study, and the rest made as `New` makes it. Equipment is optional. |
| [`ConflictError`](https://pkg.go.dev/github.com/amrshadid/go-dicom/derive#ConflictError) | Sources that disagree on who the patient is, which study it is or which frame of reference it lies in; names the attribute and both values. |
| [`RefsOf`](https://pkg.go.dev/github.com/amrshadid/go-dicom/derive#RefsOf), [`InstanceRef`](https://pkg.go.dev/github.com/amrshadid/go-dicom/derive#InstanceRef) | A reference to each source: study, series, SOP class and instance, and the frames or segments referred to. |
| [`AddCommonInstanceReference`](https://pkg.go.dev/github.com/amrshadid/go-dicom/derive#AddCommonInstanceReference) | The Referenced Series Sequence and the Studies Containing Other Referenced Instances Sequence (PS3.3 C.12.2). |
| [`SourceImageItem`](https://pkg.go.dev/github.com/amrshadid/go-dicom/derive#SourceImageItem) | An item of a Source Image Sequence or Derivation Image Sequence, with frames, segments and the Purpose of Reference code. |

## Example

```go
// Start a segmentation from the CT series it marks.
package main

import (
	"context"
	"log"
	"os"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
)

func main() {
	var sources []*dataset.Dataset
	for _, path := range os.Args[2:] { // the files of the series, in any order
		f, err := os.Open(path)
		if err != nil {
			log.Fatal(err)
		}
		df, err := filereader.ReadDICOMFileWithOptions(filebase.NewFileReader(f),
			filereader.ReadOptions{SkipBulkData: true})
		f.Close()
		if err != nil {
			log.Fatal(err)
		}
		sources = append(sources, df.GetDataset())
	}

	ds, err := derive.New(sources, derive.Options{
		SOPClassUID:          "1.2.840.10008.5.1.4.1.1.66.4", // Segmentation Storage
		Modality:             "SEG",
		CopyFrameOfReference: true,
		Series:               derive.SeriesInfo{Number: 901, Description: "Lesion"},
		Equipment: derive.Equipment{
			Manufacturer: "Example", ModelName: "Segmenter", SoftwareVersions: "1.0", DeviceSerialNumber: "1",
		},
	})
	if err != nil {
		log.Fatal(err) // a *derive.ConflictError when the sources are of different patients
	}
	// ... add the Segmentation modules, then:
	if err := filewriter.WriteFile(context.Background(), os.Args[1], nil, ds, filewriter.WriteOptions{}); err != nil {
		log.Fatal(err)
	}
}
```

## Notes

- **What is carried is what the standard names.** The attributes come from the
  module tables of PS3.3 (Patient, Clinical Trial Subject, General Study,
  Patient Study, Clinical Trial Study, Clinical Trial Series), taken from
  [validate](validate.md). A private element, Burned In Annotation, the
  series description and instance number of a source stay behind.
- **Type 2 attributes are present.** One that no source had is written empty,
  as the IOD requires (PS3.5 7.4.3).
- **Sources that disagree are refused, not merged.** Two Patient IDs, two
  Study Instance UIDs or two frames of reference give a `*ConflictError`. An
  attribute empty in one source and set in another is not a disagreement.
- **Character sets.** Sources in one Specific Character Set give a new object in
  it, the text copied as bytes. Sources in different sets, or a description the
  set cannot hold, give ISO_IR 192, with the copied text decoded from the set it
  was written in.
- **UIDs** are under `2.25` unless you give `UIDRoot`; see
  [uid](uid.md)'s `GenerateUnder`.
- De-identifying while deriving is [anonymize](anonymize.md)'s job.

## See also

[dataset](dataset.md) · [filewriter](filewriter.md) · [validate](validate.md) ·
[codes](codes.md)
