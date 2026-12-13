# sr

Structured Reports: read the content tree of an SR document, change it and
write it back, and read Key Object Selection documents (TID 2010) and
Waveform Annotation SR documents (TID 3750).

`import "github.com/amrshadid/go-dicom/sr"` · [pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/sr)

## When to use it

- Read the findings, measurements and codes of an SR as a tree:
  `ReadContentTree`, and check it against its IOD: `Validate`.
- Write a Key Object Selection, or an IOCM rejection note: `ToDataset`,
  `NewRejectionNote`.
- Write a content tree into a data set: `WriteContentTree`.
- Find which images a Key Object Selection points at, and whether it is a
  rejection note: `ReadKeyObjectSelection`, `IsRejection`.
- Read what a Waveform Annotation SR (PS3.3 A.35.23) marks on a waveform, by
  channel and time: `ReadWaveformAnnotations`, `ResolveWaveformAnnotations`.

The command line's `sr` prints a content tree, and
[`waveform -annotations`](../cli/waveform.md#with-the-annotations-of-an-sr)
lists a Waveform Annotation SR against the waveform it refers to.

## Key types and functions

| Name | What it is for |
|---|---|
| [`ReadContentTree`](https://pkg.go.dev/github.com/amrshadid/go-dicom/sr#ReadContentTree) | The document's root item, with every child below it. |
| [`ContentItem`](https://pkg.go.dev/github.com/amrshadid/go-dicom/sr#ContentItem) | One item: value type, relationship, concept name, value, children, and the data set it came from. |
| [`ContentItem.Walk`](https://pkg.go.dev/github.com/amrshadid/go-dicom/sr#ContentItem.Walk), [`ContentItem.Count`](https://pkg.go.dev/github.com/amrshadid/go-dicom/sr#ContentItem.Count) | Visit every item; count them. |
| [`WriteContentTree`](https://pkg.go.dev/github.com/amrshadid/go-dicom/sr#WriteContentTree) | Write a tree into a data set: the root's attributes at the top, the children as Content Sequence. |
| [`Code`](https://pkg.go.dev/github.com/amrshadid/go-dicom/sr#Code), [`Measurement`](https://pkg.go.dev/github.com/amrshadid/go-dicom/sr#Measurement) | A coded value; a NUM item's value and units. |
| [`ValueTypeText`](https://pkg.go.dev/github.com/amrshadid/go-dicom/sr#ValueTypeText), [`RelationshipContains`](https://pkg.go.dev/github.com/amrshadid/go-dicom/sr#RelationshipContains) and the other constants | Value types and relationship types. |
| [`ReadKeyObjectSelection`](https://pkg.go.dev/github.com/amrshadid/go-dicom/sr#ReadKeyObjectSelection), [`KeyObjectSelection`](https://pkg.go.dev/github.com/amrshadid/go-dicom/sr#KeyObjectSelection) | Title, modifiers, description, references and evidence of a KOS. |
| [`KeyObjectSelectionOptions`](https://pkg.go.dev/github.com/amrshadid/go-dicom/sr#KeyObjectSelectionOptions), [`DefaultMaxKeyObjectReferences`](https://pkg.go.dev/github.com/amrshadid/go-dicom/sr#DefaultMaxKeyObjectReferences) | The bound on references read. |
| [`SpatialCoords`](https://pkg.go.dev/github.com/amrshadid/go-dicom/sr#SpatialCoords), [`SpatialCoords3D`](https://pkg.go.dev/github.com/amrshadid/go-dicom/sr#SpatialCoords3D), [`TemporalCoords`](https://pkg.go.dev/github.com/amrshadid/go-dicom/sr#TemporalCoords) | The typed values of SCOORD, SCOORD3D and TCOORD items (`ContentItem.SCoord`, `SCoord3D`, `TCoord`): graphic type and points, with the point-count rules of each type, the Frame of Reference of a 3D one, and the three forms of temporal range. |
| [`ReferenceDetails`](https://pkg.go.dev/github.com/amrshadid/go-dicom/sr#ReferenceDetails) | What an IMAGE or WAVEFORM item's reference says beyond the instance (`ContentItem.ReferenceDetails`): its frames, segments, channels, presentation state and real world value mappings. `Reference` stays two UIDs, so it can still be compared with `==`. |
| [`ContentItem.Validate`](https://pkg.go.dev/github.com/amrshadid/go-dicom/sr#ContentItem.Validate), [`Issue`](https://pkg.go.dev/github.com/amrshadid/go-dicom/sr#Issue) | Check a tree against the Relationship Content Constraints of its SR IOD (PS3.3 A.35.x, tables generated from the standard) and the rules of the typed values; `ContentItem.Issues` holds what reading an item found. |
| [`KeyObjectSelection.ToDataset`](https://pkg.go.dev/github.com/amrshadid/go-dicom/sr#KeyObjectSelection.ToDataset), [`KeyObjectWriteOptions`](https://pkg.go.dev/github.com/amrshadid/go-dicom/sr#KeyObjectWriteOptions) | Write a Key Object Selection document (TID 2010): title, modifiers, procedure codes, description, references in order, the evidence built from the same references, identical documents and an Image Library. Joins the sources' study, or makes a new one. |
| [`NewRejectionNote`](https://pkg.go.dev/github.com/amrshadid/go-dicom/sr#NewRejectionNote) | The Key Object Selection of an IHE Imaging Object Change Management rejection of a list of instances, with a reason of CID 7011 or a title that needs none. |
| [`IsRejection`](https://pkg.go.dev/github.com/amrshadid/go-dicom/sr#IsRejection), [`IsRejectionWithdrawal`](https://pkg.go.dev/github.com/amrshadid/go-dicom/sr#IsRejectionWithdrawal) | Whether a KOS title rejects instances, or withdraws a rejection. |
| [`ErrNotKeyObjectSelection`](https://pkg.go.dev/github.com/amrshadid/go-dicom/sr#ErrNotKeyObjectSelection) | The document is not a KOS. |
| [`ReadWaveformAnnotations`](https://pkg.go.dev/github.com/amrshadid/go-dicom/sr#ReadWaveformAnnotations), [`WaveformAnnotation`](https://pkg.go.dev/github.com/amrshadid/go-dicom/sr#WaveformAnnotation) | The annotations of a Waveform Annotation SR, in document order: each CODE, NUM or TEXT item of an annotation group as a [waveforms](waveforms.md) `Annotation`, with the waveform instance it refers to. |
| [`ResolveWaveformAnnotations`](https://pkg.go.dev/github.com/amrshadid/go-dicom/sr#ResolveWaveformAnnotations) | The annotations that refer to one waveform instance, looked up in its multiplex groups: the channels by label and the samples and seconds they mark (`waveforms.ResolveAnnotations`). |
| [`RenderText`](https://pkg.go.dev/github.com/amrshadid/go-dicom/sr#RenderText), [`RenderHTML`](https://pkg.go.dev/github.com/amrshadid/go-dicom/sr#RenderHTML), [`RenderOptions`](https://pkg.go.dev/github.com/amrshadid/go-dicom/sr#RenderOptions) | A content tree as indented text or as HTML, for a person to read: every item with its relationship, concept name and value of any type, the children nested, by-reference items resolved to the item they name. HTML is escaped; the stylesheet (`DefaultStylesheet`) is minimal and replaceable. No HTTP code: the caller writes to any `io.Writer`. |
| [`SetEvidence`](https://pkg.go.dev/github.com/amrshadid/go-dicom/sr#SetEvidence), [`ReadEvidence`](https://pkg.go.dev/github.com/amrshadid/go-dicom/sr#ReadEvidence), [`SetContentTemplate`](https://pkg.go.dev/github.com/amrshadid/go-dicom/sr#SetContentTemplate) | The Current Requested Procedure Evidence Sequence arranged by study and series from a list of instances, read back, and the Content Template Sequence of a document. |
| [`sr/tid1500`](sr-tid1500.md) | Build and read an Imaging Measurement Report (TID 1500). |

## Example

```go
// Print the content tree of a Structured Report.
package main

import (
	"fmt"
	"log"
	"os"
	"strings"

	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/sr"
)

func show(item *sr.ContentItem, depth int) {
	line := strings.Repeat("  ", depth) + item.RelationshipType + " " + item.ValueType
	if item.ConceptName != nil {
		line += " " + item.ConceptName.Meaning
	}
	switch item.ValueType {
	case sr.ValueTypeText:
		line += fmt.Sprintf(": %q", item.Text)
	case sr.ValueTypeCode:
		line += ": " + item.Code.Meaning
	case sr.ValueTypeNum:
		line += ": " + item.Measurement.Value
		if item.Measurement.Units != nil {
			line += " " + item.Measurement.Units.Value
		}
	}
	if item.ReferencedContentItem != nil {
		line += fmt.Sprintf(" (by reference to %v)", item.ReferencedContentItem)
	}
	fmt.Println(line)
	for _, c := range item.Children {
		show(c, depth+1)
	}
}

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
	root, err := sr.ReadContentTree(df.GetDataset())
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("items:", root.Count())
	show(root, 0)
}
```

On pydicom's `test-SR.dcm` it prints `items: 29` and the tree:
`CONTAINS NUM Diameter: 3 cm` and the rest.

## Notes

- A tree read and written back keeps every attribute it was read with,
  including those `ContentItem` does not model, and passes dcmtk's dsrdump;
  see [CONFORMANCE.md §8.3](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#83-writing).
- **Typed values are read leniently and written strictly.** An item read with
  a point count its Graphic Type does not allow is read as it is and the
  problem is in `Issues`; writing a changed value that breaks the rule is
  refused. A value left unchanged is written as the elements it was read
  from, so a document read and written back keeps what it held.
- `Validate(sopClass)` applies the constraints of that IOD (Enhanced SR has no
  SCOORD3D and no by-reference relationship; Comprehensive 3D SR allows both);
  with no IOD it checks the typed values only. It reports and never changes
  the tree. The tables cover every SR storage class of the standard that has
  a Relationship Content Constraints table, among them the Rendition Selection
  Document of DICOM-RTV (PS3.3 A.35.21, class `1.2.840.10008.10.4`); only the
  retired Trial Use classes have none (a test keeps this list honest).
- **A Key Object Selection is written with its evidence built from the
  references**, so the two cannot disagree: every instance the content names,
  and the presentation state and value mappings of an image reference, is in
  the Current Requested Procedure Evidence Sequence, arranged by study and
  series. The study and series of an instance come from the `Evidence` already
  in the document, the sources, or `KeyObjectWriteOptions.References`; an
  instance none of them places is refused. Reading a written document gives
  the title, modifiers, procedure codes, description, references and identical
  documents of the original, and an `Evidence` that is those references
  arranged.
- **Rendering.** `RenderText` and `RenderHTML` show every value type. A text
  value that holds markup reaches the page escaped; DCMTK's `dsr2html` and
  `dsrdump` show the same values for pydicom's `test-SR.dcm` and for a TID 1500
  report (a test compares them), though `dsr2html` moves modifiers to footnotes
  where these keep the tree's order. Long point lists are cut at
  `RenderOptions.MaxPoints` (16 unless set). `RenderText` shows a control
  character of the file (an ESC, any other C0 character but tab, DEL, a C1
  character) as `\xNN`, so a report cannot drive a terminal. An item that is
  its own ancestor in a tree built by hand is written once more with
  "(appears inside itself)" and not entered again.
- The writer holds a Key Object Selection to TID 2010: a title, at least one
  reference, exactly one reason for Rejected for Quality Reasons and Quality
  Issue, exactly one scope for Best In Set, and frames only on an image.
  `ReadKeyObjectSelection` also reads the Image Library of a Manifest with
  Description (`ImageLibrary`, as a content tree) and the presentation state
  and value mappings of an image reference.
- What `ReadKeyObjectSelection` reads is in
  [CONFORMANCE.md §8.6](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#86-media-key-object-selection-and-video).

> [!NOTE]
> `StructuredReport`, `Finding`, `Observation`, `SRBuilder`, `SRTemplate`,
> `SRValidator`, `ReadSRFile` and `WriteSRFile` are an older, flat model of a
> report that does not follow the content tree. Use `ReadContentTree` and
> `WriteContentTree` instead.

- An annotation with sources of both kinds (a WAVEFORM item and a TCOORD
  item), or with several, gives one entry for each source. A document with
  no annotation groups gives no annotations, and an SR about another
  instance resolves to none. A reference to a channel the waveform does not
  have is an error wrapping `waveforms.ErrAnnotationReference`.
- The annotation group and its number are found by the concept names TID
  3750 fixes, (130872, DCM, "Waveform Annotation Group") and (130873, DCM,
  "Waveform Annotation Group Number"). They are codes of the standard
  (PS3.16 Annex D), not local ones; a concept a template fixes by EV is in
  no context group, so `codes` does not list them.
- An annotation's classification is not checked against a context group.
  TID 3750 offers seven, but CID 3047 (Waveform Annotation Classification)
  of PS3.16 2026d lists six: (130866, DCM, "ECG Annotation"), row 18 of the
  template, is missing from it. An ECG annotation is read like the others.

## See also

[dataset](dataset.md) · [validate](validate.md) · [waveforms](waveforms.md) ·
[Structured reports](../guides/structured-reports.md)
