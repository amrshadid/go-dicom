# tag

DICOM tags and the data dictionary: the `Tag` type, parsing and printing it,
and looking up a tag's keyword, name, VR and VM, or a keyword's tag.

`import "github.com/amrshadid/go-dicom/tag"` · [pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/tag)

## When to use it

- Name an attribute by number: `tag.New(0x0010, 0x0010)`.
- Turn a keyword into a tag or a tag into a keyword, name, VR or VM.
- Parse a tag a user typed: `(0010,0010)`, `0x00100010` or `00100010`.
- Ask whether a tag is private, a private creator, retired, or Pixel Data.

[dataset](dataset.md) has keyword shortcuts (`GetStringByKeyword`,
`KeywordToTag`, `TagToKeyword`) that use this dictionary.

## Key types and functions

| Name | What it is for |
|---|---|
| [`Tag`](https://pkg.go.dev/github.com/amrshadid/go-dicom/tag#Tag) | A tag as a `uint32`, group in the high 16 bits. Prints as `(GGGG,EEEE)`. |
| [`New`](https://pkg.go.dev/github.com/amrshadid/go-dicom/tag#New) | A tag from group and element. |
| [`ParseTag`](https://pkg.go.dev/github.com/amrshadid/go-dicom/tag#ParseTag) | A tag from text: `(0010,0010)`, `0x00100010` or `00100010`; `0010,0010` without parentheses is refused. |
| [`Tag.GetKeyword`](https://pkg.go.dev/github.com/amrshadid/go-dicom/tag#Tag.GetKeyword), [`GetName`](https://pkg.go.dev/github.com/amrshadid/go-dicom/tag#Tag.GetName), [`GetVR`](https://pkg.go.dev/github.com/amrshadid/go-dicom/tag#Tag.GetVR), [`GetVM`](https://pkg.go.dev/github.com/amrshadid/go-dicom/tag#Tag.GetVM) | What the dictionary says of a tag. |
| [`Tag.IsPrivate`](https://pkg.go.dev/github.com/amrshadid/go-dicom/tag#Tag.IsPrivate), [`IsPrivateCreator`](https://pkg.go.dev/github.com/amrshadid/go-dicom/tag#Tag.IsPrivateCreator), [`IsRetired`](https://pkg.go.dev/github.com/amrshadid/go-dicom/tag#Tag.IsRetired), [`Exists`](https://pkg.go.dev/github.com/amrshadid/go-dicom/tag#Tag.Exists) | Questions about a tag. |
| [`GlobalDictionary`](https://pkg.go.dev/github.com/amrshadid/go-dicom/tag#GlobalDictionary), [`DicomDictionary`](https://pkg.go.dev/github.com/amrshadid/go-dicom/tag#DicomDictionary) | The standard dictionary; `GetByKeyword` gives a keyword's tag. |
| [`TagInfo`](https://pkg.go.dev/github.com/amrshadid/go-dicom/tag#TagInfo) | One dictionary entry: VR, VM, name, keyword, retired. |
| [`Tag.Hex`](https://pkg.go.dev/github.com/amrshadid/go-dicom/tag#Tag.Hex), [`ToBytes`](https://pkg.go.dev/github.com/amrshadid/go-dicom/tag#Tag.ToBytes), [`FromBytes`](https://pkg.go.dev/github.com/amrshadid/go-dicom/tag#FromBytes) | Other forms of a tag. |
| [`ItemTag`](https://pkg.go.dev/github.com/amrshadid/go-dicom/tag#ItemTag) and the delimiters | The item and delimitation tags of PS3.5 7.5. |
| [`FindPrivateTagVendor`](https://pkg.go.dev/github.com/amrshadid/go-dicom/tag#FindPrivateTagVendor), [`SearchPrivateTags`](https://pkg.go.dev/github.com/amrshadid/go-dicom/tag#SearchPrivateTags) | The private dictionary of vendor tags. |
| [`RegisterPrivate`](https://pkg.go.dev/github.com/amrshadid/go-dicom/tag#RegisterPrivate), [`RegisterPublic`](https://pkg.go.dev/github.com/amrshadid/go-dicom/tag#RegisterPublic), [`OverridePublic`](https://pkg.go.dev/github.com/amrshadid/go-dicom/tag#OverridePublic), [`LoadDictionary`](https://pkg.go.dev/github.com/amrshadid/go-dicom/tag#LoadDictionary) | Add to the dictionary at run time: private attributes, public attributes newer than the built-in edition, or replacements for the standard's. `LoadDictionary` reads DCMTK's `.dic` format (`tag.DCMTKDic`; its `private.dic` loads whole) or JSON (`tag.DictionaryJSON`). |
| [`FindPrivateTagVendors`](https://pkg.go.dev/github.com/amrshadid/go-dicom/tag#FindPrivateTagVendors), [`LookupPrivateVR`](https://pkg.go.dev/github.com/amrshadid/go-dicom/tag#LookupPrivateVR), [`RegisteredPrivate`](https://pkg.go.dev/github.com/amrshadid/go-dicom/tag#RegisteredPrivate) | The creators that define a private tag, the VR the dictionary gives a private attribute, and a registered entry. |
| [`Edition`](https://pkg.go.dev/github.com/amrshadid/go-dicom/tag#Edition), [`PrivateDictionarySource`](https://pkg.go.dev/github.com/amrshadid/go-dicom/tag#PrivateDictionarySource) | The edition of the Standard the tables come from, and where the private dictionary comes from. |

## Example

```go
// Look tags up in the data dictionary, in both directions.
package main

import (
	"fmt"
	"log"

	"github.com/amrshadid/go-dicom/tag"
)

func main() {
	t, err := tag.ParseTag("(0010,0010)")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(t, t.GetKeyword(), t.GetName(), t.GetVR(), t.GetVM())

	dict := tag.GlobalDictionary()
	rows := dict.GetByKeyword("Rows")
	fmt.Println(rows, rows.Hex(), dict.GetVR(rows))

	private := tag.New(0x0029, 0x1010)
	fmt.Println(private, "private:", private.IsPrivate(), "in dictionary:", private.Exists())
}
```

It prints `(0010,0010) PatientName Patient's Name PN 1`, `(0028,0010) 00280010 US`
and `(0029,1010) private: true in dictionary: false`.

## Notes

- The dictionary is built once and shared; lookups are safe from any
  goroutine.
- A registered entry is seen by every lookup that follows, including the VR of
  an implicit private element read afterwards and, for an entry marked `Safe`,
  the anonymizer's Retain Safe Private Option. A data set read before keeps the
  VRs it was given. The command line loads files with `-dict` and
  `GO_DICOM_DICT` ([getting started](../getting-started.md)).
- The repeating groups (50xx), (60xx) and (7Fxx) are the even groups xx00 to
  xx1E (PS3.5 7.6); an odd group in that range is private.
- A private tag's meaning depends on its private creator. `Tag.GetVR` of a
  private element is the standard dictionary's answer, which is usually none;
  the [dataset](dataset.md) methods `PrivateBlock` and `GetPrivateValue` find
  elements by creator.

> [!TIP]
> `GetByKeyword` returns `Tag(0)` for an unknown keyword rather than an
> error. Check for it, or a typo in a keyword silently names no element.

## See also

[dataset](dataset.md) · [dataelem](dataelem.md) · [uid](uid.md)
