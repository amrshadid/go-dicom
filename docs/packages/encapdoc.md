# encapdoc

Encapsulated documents: put a PDF, a CDA, an STL, an OBJ or an MTL in a DICOM
object, and take it out again, byte for byte.

`import "github.com/amrshadid/go-dicom/encapdoc"` · [pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/encapdoc)

## When to use it

- Wrap a report PDF, a clinical document or a 3D-printing model in DICOM:
  `New`.
- Get the document back from a file, however old: `Extract`.
- Tell what a pile of bytes is before wrapping it: `Detect`.

The command line's [`create`](../cli/create.md) wraps a document and
[`extract`](../cli/extract.md) unwraps one, with this package.

## Key types and functions

| Name | What it is for |
|---|---|
| [`New`](https://pkg.go.dev/github.com/amrshadid/go-dicom/encapdoc#New), [`Options`](https://pkg.go.dev/github.com/amrshadid/go-dicom/encapdoc#Options) | The data set of a document of a kind: title, Burned In Annotation, frame of reference, units, references, derived from sources or from nothing. |
| [`Extract`](https://pkg.go.dev/github.com/amrshadid/go-dicom/encapdoc#Extract), [`Info`](https://pkg.go.dev/github.com/amrshadid/go-dicom/encapdoc#Info) | The document bytes, and the kind, MIME type, title, HL7 Instance Identifier, frame of reference, references, sources and whether the length is known. |
| [`Detect`](https://pkg.go.dev/github.com/amrshadid/go-dicom/encapdoc#Detect) | The kind of a document, by what is in it. |
| [`Kind`](https://pkg.go.dev/github.com/amrshadid/go-dicom/encapdoc#Kind): `PDF`, `CDA`, `STL`, `OBJ`, `MTL` | With `SOPClassUID`, `MIMEType` and `Extension`; `KindOf` and `ParseKind` go the other way. |

## Example

```go
// Wrap a PDF in the study of an image, and take it out again.
package main

import (
	"context"
	"log"
	"os"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/encapdoc"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
)

func main() {
	f, err := os.Open(os.Args[1]) // the image the report is about
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	df, err := filereader.ReadDICOMFileWithOptions(filebase.NewFileReader(f), filereader.ReadOptions{SkipBulkData: true})
	if err != nil {
		log.Fatal(err)
	}
	pdf, err := os.ReadFile(os.Args[2])
	if err != nil {
		log.Fatal(err)
	}
	opts := encapdoc.Options{Title: "Report", BurnedInAnnotation: "YES"}
	opts.Equipment = derive.Equipment{Manufacturer: "Example", ModelName: "Reporter", SoftwareVersions: "1", DeviceSerialNumber: "1"}
	ds, err := encapdoc.New(encapdoc.PDF, pdf, []*dataset.Dataset{df.GetDataset()}, opts)
	if err != nil {
		log.Fatal(err)
	}
	if err := filewriter.WriteFile(context.Background(), os.Args[3], nil, ds, filewriter.WriteOptions{}); err != nil {
		log.Fatal(err)
	}
	doc, info, err := encapdoc.Extract(ds)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("%s of %d bytes, length known: %v", info.Kind, len(doc), info.LengthKnown)
}
```

## Notes

- **The document is held to its kind.** A PDF has `%PDF-`; a CDA is
  well-formed XML rooted at `ClinicalDocument` in `urn:hl7-org:v3` (it is
  not validated against the HL7 schema); an STL is binary, since the IOD holds
  a binary STL byte stream, and an ASCII STL is refused; an OBJ and an MTL are
  ASCII.
- **Models lie in a frame of reference.** An STL and an OBJ need
  `FrameOfReferenceUID`, or `CopyFrameOfReference` with a source that has
  one. The writer never invents one. An MTL has none.
- **Models need equipment.** Enhanced General Equipment is Type 1 in their
  IODs, so `Equipment` is required for STL, OBJ and MTL. Measurement Units are
  UCUM `mm` unless `MeasurementUnits` says otherwise (dcmtk's `dcmencap`
  writes `um`).
- **Burned In Annotation has no default.** `YES` or `NO` is required.
- **Length.** The document is written with its length in Encapsulated
  Document Length and padded with a NUL to an even length. `Extract` cuts to
  the length. Without the length it removes one trailing pad byte only where
  the format shows where the document ends, and otherwise returns the value as
  stored with `Info.LengthKnown` false. A trailing space after `%%EOF` of a
  file with no length is taken for a pad; a file that has the length is exact.
- **References.** An OBJ's MTL, and the MTL's textures, are instances of
  their own; give them in `Options.References` and they are listed in Common
  Instance Reference, and come back in `Info.References`. A model derived
  from sources lists them there too, as the IOD requires.
- The value is held in memory; a document is limited to 4 GiB less two bytes
  by the length of an element.

## See also

[derive](derive.md) · [capture](capture.md) · [filewriter](filewriter.md) ·
[`create`](../cli/create.md) · [`extract`](../cli/extract.md)
