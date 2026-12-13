# codes

Coded concepts and the context groups of PS3.16: one `Code` type for every
package that reads or writes a Code Sequence item, the context groups (CIDs)
an attribute takes its values from, and the coding schemes.

`import "github.com/amrshadid/go-dicom/codes"` · [pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/codes)

## When to use it

- Whether a code is one a context group allows: `ContextGroup(7050)` and
  `Contains("DCM", "113100")`.
- The Anatomic Region Sequence item for a Body Part Examined term
  (`BodyPart("KNEE")`), and whether that structure is paired, one of a left
  and a right (`Paired`).
- What a Coding Scheme Designator stands for, and whether PS3.16 says it is
  deprecated (`Scheme("SRT")`).
- The scheme go-dicom writes its own codes in, where no standard concept
  fits: `LocalScheme`, `99GODICOM` (PS3.16 8.2 reserves the prefix 99 for
  private schemes).

The tables are generated from the standard's DocBook XML by
`scripts/gen/ps316-cids.py`, not written by hand; `Edition` says which edition.
[validate](validate.md) checks a coded attribute against its context group
with them, and `sr.Code` and `waveforms.Code` are this package's `Code` under
their own names.

## Key types and functions

| Name | What it is for |
|---|---|
| [`Code`](https://pkg.go.dev/github.com/amrshadid/go-dicom/codes#Code) | The four attributes of a Code Sequence item (PS3.3 Table 8.8-1): value, scheme designator, scheme version and meaning. |
| [`ContextGroup`](https://pkg.go.dev/github.com/amrshadid/go-dicom/codes#ContextGroup), [`CID`](https://pkg.go.dev/github.com/amrshadid/go-dicom/codes#CID) | A context group of PS3.16 Annex B by number: name, keyword, UID, version, whether it is extensible, and its codes, those of the groups it includes among them. |
| [`CID.Contains`](https://pkg.go.dev/github.com/amrshadid/go-dicom/codes#CID.Contains) | Whether a scheme and value are in the group. |
| [`ContextGroupNumbers`](https://pkg.go.dev/github.com/amrshadid/go-dicom/codes#ContextGroupNumbers) | Every group number the tables hold. |
| [`BodyPart`](https://pkg.go.dev/github.com/amrshadid/go-dicom/codes#BodyPart) | The SNOMED CT code PS3.16 Table L-1 gives a Body Part Examined (0018,0015) term. |
| [`Paired`](https://pkg.go.dev/github.com/amrshadid/go-dicom/codes#Paired) | Whether a SNOMED CT anatomic code is a paired structure (PS3.16 Table L-5), and whether the table knows it. |
| [`Scheme`](https://pkg.go.dev/github.com/amrshadid/go-dicom/codes#Scheme), [`CodingScheme`](https://pkg.go.dev/github.com/amrshadid/go-dicom/codes#CodingScheme) | A coding scheme of PS3.16 Table 8-1 by designator: UID, name, deprecated, listed. |
| [`LocalScheme`](https://pkg.go.dev/github.com/amrshadid/go-dicom/codes#LocalScheme) | `99GODICOM`, the designator of the library's own codes. |
| [`Edition`](https://pkg.go.dev/github.com/amrshadid/go-dicom/codes#Edition) | The edition of PS3.16 the tables come from. |

## Example

```go
// Look up a context group, a body part and a coding scheme.
package main

import (
	"fmt"

	"github.com/amrshadid/go-dicom/codes"
)

func main() {
	g, ok := codes.ContextGroup(7050)
	if !ok {
		return
	}
	fmt.Printf("CID %d %s: %d codes, extensible %v\n", g.Number, g.Name, len(g.Codes), g.Extensible)
	fmt.Println("113100 in it:", g.Contains("DCM", "113100"))

	knee, _ := codes.BodyPart("KNEE")
	paired, known := codes.Paired(knee)
	fmt.Printf("%s paired: %v %v\n", knee.String(), paired, known)

	if s, ok := codes.Scheme("SRT"); ok {
		fmt.Println(s.Designator, s.Name, "deprecated:", s.Deprecated)
	}
	fmt.Println("context groups:", len(codes.ContextGroupNumbers()), "edition", codes.Edition())
}
```

It prints:

```
CID 7050 De-identification Method: 13 codes, extensible true
113100 in it: true
(72696002, SCT, "Knee") paired: true true
SRT SNOMED CT deprecated: true
context groups: 1467 edition 2026d
```

## Notes

- An extensible group (PS3.16 5.3) lets an application add codes, so a code
  that is not in it is not wrong; [validate](validate.md) reports a code
  outside a non-extensible group as an error and outside an extensible one as
  a warning, and warns of a deprecated scheme designator such as SRT.
- `Contains` compares the scheme designator and the value; the meaning is
  free text and is not compared. A code of the deprecated SRT (or SNM3)
  designator is in a group when its value is the SNOMED-RT ID PS3.16 gives
  beside one of the group's SNOMED CT codes.
- `Paired`'s `known` is false for a code of another scheme or one Table L-5
  does not list; do not read `paired == false` alone as "not paired".

## See also

[validate](validate.md) · [sr](sr.md) · [waveforms](waveforms.md) ·
[anonymize](anonymize.md)
