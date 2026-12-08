# matching

Decides whether a C-FIND query identifier matches a data set, and builds the
answer a match is sent as, by the rules of PS3.4 C.2.2.2.

`import "github.com/amrshadid/go-dicom/matching"` · [pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/matching)

## When to use it

- You write a C-FIND SCP (Query/Retrieve or Modality Worklist) over your own
  records and want them matched as the standard says.
- You filter data sets in memory by DICOM query rules: wildcards, date
  ranges, UID lists, sequence keys.

The archive in [dcmstore](dcmstore.md) uses this package against its index,
so a query is answered the same way by both.

## Key types and functions

| Name | What it is for |
|---|---|
| [`Compile`](https://pkg.go.dev/github.com/amrshadid/go-dicom/matching#Compile), [`Identifier`](https://pkg.go.dev/github.com/amrshadid/go-dicom/matching#Identifier) | Read a query once; the result is safe for concurrent use. |
| [`Identifier.MatchDataset`](https://pkg.go.dev/github.com/amrshadid/go-dicom/matching#Identifier.MatchDataset) | Match against a data set. |
| [`Identifier.Match`](https://pkg.go.dev/github.com/amrshadid/go-dicom/matching#Identifier.Match), [`Attributes`](https://pkg.go.dev/github.com/amrshadid/go-dicom/matching#Attributes) | Match against anything that can give values by tag, such as an index row. |
| [`Response`](https://pkg.go.dev/github.com/amrshadid/go-dicom/matching#Response) | The answer for a match: the query's keys, filled from the candidate. |
| [`Options`](https://pkg.go.dev/github.com/amrshadid/go-dicom/matching#Options) | Keys to skip, keys matched literally, the answer's character set, and the matching Extended Negotiation agrees: combined date and time, timezone adjustment, fuzzy names, multiple values. |
| [`PhoneticEncoder`](https://pkg.go.dev/github.com/amrshadid/go-dicom/matching#PhoneticEncoder), [`Soundex`](https://pkg.go.dev/github.com/amrshadid/go-dicom/matching#Soundex), [`ColognePhonetic`](https://pkg.go.dev/github.com/amrshadid/go-dicom/matching#ColognePhonetic) | Phonetic codes of name components, for fuzzy name matching. |
| [`MatchValue`](https://pkg.go.dev/github.com/amrshadid/go-dicom/matching#MatchValue) | Match one value against one key value of a VR. |
| [`QueryLevel`](https://pkg.go.dev/github.com/amrshadid/go-dicom/matching#QueryLevel), [`Level`](https://pkg.go.dev/github.com/amrshadid/go-dicom/matching#Level) | Read Query/Retrieve Level. |
| [`CheckHierarchy`](https://pkg.go.dev/github.com/amrshadid/go-dicom/matching#CheckHierarchy), [`Model`](https://pkg.go.dev/github.com/amrshadid/go-dicom/matching#Model), [`Operation`](https://pkg.go.dev/github.com/amrshadid/go-dicom/matching#Operation) | Check that an identifier fits the model's hierarchy for a C-FIND, C-MOVE or C-GET. |
| [`Plan`](https://pkg.go.dev/github.com/amrshadid/go-dicom/matching#Plan), [`QueryModel`](https://pkg.go.dev/github.com/amrshadid/go-dicom/matching#QueryModel), [`ModelOf`](https://pkg.go.dev/github.com/amrshadid/go-dicom/matching#ModelOf) | Read an identifier under the model of its SOP class, relationally when that was agreed: keys of any level, no unique key above, SOP Instance UID alone for a retrieval. |
| [`Key`](https://pkg.go.dev/github.com/amrshadid/go-dicom/matching#Key), [`KeyKind`](https://pkg.go.dev/github.com/amrshadid/go-dicom/matching#KeyKind) | The keys of a compiled query and how each is matched. |
| [`WorklistDateTime`](https://pkg.go.dev/github.com/amrshadid/go-dicom/matching#WorklistDateTime) | The date and time pair Modality Worklist matches as one range. |
| [`StatusIdentifierDoesNotMatchSOPClass`](https://pkg.go.dev/github.com/amrshadid/go-dicom/matching#StatusIdentifierDoesNotMatchSOPClass), [`StatusUnableToProcess`](https://pkg.go.dev/github.com/amrshadid/go-dicom/matching#StatusUnableToProcess) | Statuses to answer with when a query is refused. |

## Example

```go
// Match a C-FIND identifier against a data set and build the answer.
package main

import (
	"fmt"
	"log"
	"os"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/matching"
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
	candidate := df.GetDataset()

	query := dataset.NewDataset()
	keys := []struct {
		keyword string
		vr      dataelem.VR
		value   string
	}{
		{"PatientName", dataelem.PN, "compressed*"}, // wildcard; a PN matches in any case
		{"StudyDate", dataelem.DA, "2004-"},         // a range open at the end
		{"StudyInstanceUID", dataelem.UI, ""},       // universal: matches, and is returned
	}
	for _, k := range keys {
		if err := query.AddByKeyword(k.keyword, k.vr, k.value); err != nil {
			log.Fatal(err)
		}
	}

	id, err := matching.Compile(query, matching.Options{})
	if err != nil {
		log.Fatal(err)
	}
	if !id.MatchDataset(candidate) {
		fmt.Println("no match")
		return
	}
	answer, err := matching.Response(query, candidate, matching.Options{})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(answer.GetStringByKeyword("PatientName"), answer.GetStringByKeyword("StudyDate"))
	fmt.Println(answer.GetStringByKeyword("StudyInstanceUID"))
}
```

On `CT_small.dcm` it prints `CompressedSamples^CT1 20040119` and the study's
UID.

## Notes

- Universal, single value, UID list, wildcard, range, sequence, empty value
  (`""`) and multiple value matching are all applied. A person name matches
  whatever its case; other VRs match as written.
- What Extended Negotiation of C-FIND changes (PS3.4 C.5.1.1.1) is off
  unless set in `Options`: `CombinedDateTime`, `TimezoneAdjustment`
  (dates and times compared in UTC), `FuzzyNames` (case, accents, name order,
  component groups and prefixes; with `Phonetic`, Soundex or the Kölner
  Phonetik too) and `MultipleValueMatching` (every value of the key, not any
  one). The fuzzy rules are listed in the package documentation for a
  conformance statement to cite.
- The query and the candidate are each read in their own Specific Character
  Set. The answer is UTF-8 unless `Options.AnswerCharacterSet` names another.
- A candidate without the attribute matches only universal, `*` and empty
  value keys. A range does not match a study with no date.
- How the archive matches, and what it does not index, is in
  [CONFORMANCE.md §2.7](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#27-matching-in-the-archive).

> [!TIP]
> Build queries with `Dataset.AddByKeyword` and an explicit VR.
> `SetStringByKeyword` on an attribute the data set does not hold creates it
> with VR OB, and such a key matches nothing.

## See also

[dcmstore](dcmstore.md) · [network](network.md) · [dataset](dataset.md) ·
[Query and retrieve](../guides/query-retrieve.md) ·
[Workflow services](../guides/workflow-services.md)
