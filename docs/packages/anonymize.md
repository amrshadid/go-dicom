# anonymize

Removes identifying information from data sets by the Basic Application Level
Confidentiality Profile of PS3.15 Annex E and its options, remaps UIDs
consistently, and finds and fills text burned into the pixels.

`import "github.com/amrshadid/go-dicom/anonymize"` · [pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/anonymize)

## When to use it

Before data leaves the place it was made: for research, teaching, a bug report
or a vendor. The command line's `anonymize` and `share` are built on it.

## How it fits together

```mermaid
flowchart LR
    P["Profile (BasicProfile, RetainLongFullDatesProfile, ...)"] --> A[Anonymizer]
    T["Template (ApplyTemplate, SetTemplate)"] --> A
    C["SetCustomAction(tag, Action)"] --> A
    A -- "Anonymize(ds)" --> DS["dataset.Dataset, changed in place"]
    A -- "AnonymizeFileMeta" --> FM["filereader.FileMetaInfo"]
    A --- U["UID map: GetUIDMapping, RemapUID"]
    D["TextDetector (NewTextDetector)"] -- "RedactDetectedText" --> A
    DS -- "CleanPixelData(regions)" --> PX["Pixel Data filled, method recorded"]
```

The profile chooses the action for each attribute in Table E.1-1. A template
holds actions and replacement values; custom actions override single tags.
The UID map lives in the `Anonymizer`, so every file of a study gets the same
new UIDs.

## Key types and functions

| Name | What it is for |
|---|---|
| [`New`](https://pkg.go.dev/github.com/amrshadid/go-dicom/anonymize#New), [`Options`](https://pkg.go.dev/github.com/amrshadid/go-dicom/anonymize#Options), [`Anonymizer`](https://pkg.go.dev/github.com/amrshadid/go-dicom/anonymize#Anonymizer) | One per study: the options, overrides and UID map. |
| [`Anonymizer.Explain`](https://pkg.go.dev/github.com/amrshadid/go-dicom/anonymize#Anonymizer.Explain) | The code, column and action decided for a tag. |
| [`Anonymizer.Anonymize`](https://pkg.go.dev/github.com/amrshadid/go-dicom/anonymize#Anonymizer.Anonymize) | De-identify a data set in place and record the method in (0012,0062)–(0012,0064). |
| [`Anonymizer.AnonymizeFileMeta`](https://pkg.go.dev/github.com/amrshadid/go-dicom/anonymize#Anonymizer.AnonymizeFileMeta) | Give the file meta the same remapped SOP Instance UID. |
| [`Profile`](https://pkg.go.dev/github.com/amrshadid/go-dicom/anonymize#Profile), [`BasicProfile`](https://pkg.go.dev/github.com/amrshadid/go-dicom/anonymize#BasicProfile) | The basic profile or one option on top of it; `NewAnonymizer(p)` is `New` with `p.Options()`. |
| [`Action`](https://pkg.go.dev/github.com/amrshadid/go-dicom/anonymize#Action), [`Anonymizer.SetCustomAction`](https://pkg.go.dev/github.com/amrshadid/go-dicom/anonymize#Anonymizer.SetCustomAction) | Remove, empty, replace, keep, clean, remap or dummy one tag. |
| [`Template`](https://pkg.go.dev/github.com/amrshadid/go-dicom/anonymize#Template), [`RetainDatesTemplate`](https://pkg.go.dev/github.com/amrshadid/go-dicom/anonymize#RetainDatesTemplate), [`Anonymizer.ApplyTemplate`](https://pkg.go.dev/github.com/amrshadid/go-dicom/anonymize#Anonymizer.ApplyTemplate) | Actions and replacement values as data. |
| [`Anonymizer.GetUIDMapping`](https://pkg.go.dev/github.com/amrshadid/go-dicom/anonymize#Anonymizer.GetUIDMapping), [`Anonymizer.RemapUID`](https://pkg.go.dev/github.com/amrshadid/go-dicom/anonymize#Anonymizer.RemapUID) | The map from old UIDs to new; one UID remapped by hand. |
| [`BurnedInRisk`](https://pkg.go.dev/github.com/amrshadid/go-dicom/anonymize#BurnedInRisk) | Whether an image is of a kind that often carries burned-in text, and why. |
| [`NewTextDetector`](https://pkg.go.dev/github.com/amrshadid/go-dicom/anonymize#NewTextDetector), [`TextDetector`](https://pkg.go.dev/github.com/amrshadid/go-dicom/anonymize#TextDetector) | Find lettering in a picture; supply your own detector through the interface. |
| [`Anonymizer.RedactDetectedText`](https://pkg.go.dev/github.com/amrshadid/go-dicom/anonymize#Anonymizer.RedactDetectedText), [`Anonymizer.CleanPixelData`](https://pkg.go.dev/github.com/amrshadid/go-dicom/anonymize#Anonymizer.CleanPixelData) | Fill what was found, or the regions you name. |
| [`RemoveJPEGText`](https://pkg.go.dev/github.com/amrshadid/go-dicom/anonymize#RemoveJPEGText), [`Anonymizer.SetRemoveJPEGText`](https://pkg.go.dev/github.com/amrshadid/go-dicom/anonymize#Anonymizer.SetRemoveJPEGText) | Remove COM and APPn text from JPEG, COM from JPEG 2000 and HTJ2K, and metadata boxes from JPEG XL, without re-coding. |
| [`ProfileTable`](https://pkg.go.dev/github.com/amrshadid/go-dicom/anonymize#ProfileTable), [`LookupSafePrivate`](https://pkg.go.dev/github.com/amrshadid/go-dicom/anonymize#LookupSafePrivate), [`ContentItemTable`](https://pkg.go.dev/github.com/amrshadid/go-dicom/anonymize#ContentItemTable) | PS3.15 Tables E.1-1, E.3.10-1 and E.3.4-1 as data. |
| [`Reidentify`](https://pkg.go.dev/github.com/amrshadid/go-dicom/anonymize#Reidentify), [`Config.Recipients`](https://pkg.go.dev/github.com/amrshadid/go-dicom/anonymize#Config) | Keep the originals encrypted for recipients (Encrypted Attributes Sequence), and restore them with a private key. |
| [`RecordDeidentificationMethod`](https://pkg.go.dev/github.com/amrshadid/go-dicom/anonymize#RecordDeidentificationMethod) | Record the method for de-identification done by your own rules. |

## Example

```go
// De-identify a file by the basic profile, keep one attribute by site policy,
// and give the file meta the same new UID.
package main

import (
	"fmt"
	"log"
	"os"

	"github.com/amrshadid/go-dicom/anonymize"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/tag"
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
	before := ds.GetStringByKeyword("SOPInstanceUID")

	a := anonymize.NewAnonymizer(anonymize.BasicProfile)             // one per study: it holds the UID map
	a.SetCustomAction(tag.New(0x0008, 0x0060), anonymize.ActionKeep) // Modality
	if err := a.Anonymize(ds); err != nil {
		log.Fatal(err)
	}
	a.AnonymizeFileMeta(df.FileMetaInfo)

	fmt.Printf("name %q, modality %q\n", ds.GetStringByKeyword("PatientName"), ds.GetStringByKeyword("Modality"))
	fmt.Println("identity removed:", ds.GetStringByKeyword("PatientIdentityRemoved"))
	fmt.Println("UID remapped:", a.GetUIDMapping()[before] == df.FileMetaInfo.MediaStorageSOPInstanceUID)

	if risk, reason := anonymize.BurnedInRisk(ds); risk {
		fmt.Println("check the pixels:", reason)
	}
}
```

On `CT_small.dcm` it prints an empty name, `modality "CT"` (kept by the
custom action), `identity removed: YES` and `UID remapped: true`.

## Notes

- `Anonymize` changes the data set. Clone it first if you still need the
  original.
- A `Profile` is one value: the basic profile, or the basic profile with one
  option. To combine options, start from a template and override tags.
- Use one `Anonymizer` for every file of a study. A new one per file gives
  each file new, unrelated UIDs and breaks the study apart.
- Pixel redaction works a frame at a time, so a data set read with
  `filereader.ReadOptions{SkipBulkData: true}` is redacted as `filewriter`
  copies it.
- What validation checks of a de-identified file is in
  [CONFORMANCE.md §8.7](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#87-validation-against-the-iod).

> [!IMPORTANT]
> `GetUIDMapping` is the link back to the original identities. Store it apart
> from the de-identified data, or throw it away.

> [!WARNING]
> Attribute rules do not reach text burned into the pixels. The detector can
> miss faint, small or handwritten text, and an automatic redaction is
> recorded as unverified, with Burned In Annotation not set to NO. Look at the
> images before they leave you. Private tags kept on purpose, and free text in
> reports, may still carry identity.

## See also

[dataset](dataset.md) · [filewriter](filewriter.md) · [validate](validate.md) ·
[De-identification](../guides/deidentification.md) ·
[Examples](../examples.md) · [Coming from pydicom](../coming-from-pydicom.md)
