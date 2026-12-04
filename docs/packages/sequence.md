# sequence

An ordered, locked list of items. It is the value of every SQ element in a
[`dataset.Dataset`](dataset.md): each item is a `*dataset.Dataset`.

`import "github.com/amrshadid/go-dicom/sequence"` · [pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/sequence)

## When to use it

- Walk the items of a sequence you got from `ds.GetSequence(t)`.
- Build a sequence in code and attach it with `ds.AddSequence(t, seq)`.

The data set methods do most of the work: `GetSequence`, `AddSequence`,
`AppendToSequence`, `GetSequenceDataset`, `SequenceLength`. Use this package
for the container itself.

## Key types and functions

| Name | What it is for |
|---|---|
| [`Sequence`](https://pkg.go.dev/github.com/amrshadid/go-dicom/sequence#Sequence) | The list. Items are `Item` (`interface{}`); in a data set, `*dataset.Dataset`. |
| [`New`](https://pkg.go.dev/github.com/amrshadid/go-dicom/sequence#New), [`NewFromItems`](https://pkg.go.dev/github.com/amrshadid/go-dicom/sequence#NewFromItems) | An empty sequence, or one with items. |
| [`Sequence.Append`](https://pkg.go.dev/github.com/amrshadid/go-dicom/sequence#Sequence.Append), [`Insert`](https://pkg.go.dev/github.com/amrshadid/go-dicom/sequence#Sequence.Insert) | Add an item; nil is refused. |
| [`Sequence.Get`](https://pkg.go.dev/github.com/amrshadid/go-dicom/sequence#Sequence.Get), [`Length`](https://pkg.go.dev/github.com/amrshadid/go-dicom/sequence#Sequence.Length) | An item by index, and how many there are. |
| [`Sequence.ForEach`](https://pkg.go.dev/github.com/amrshadid/go-dicom/sequence#Sequence.ForEach), [`Items`](https://pkg.go.dev/github.com/amrshadid/go-dicom/sequence#Sequence.Items) | Visit every item, or take a copy of the list. |
| [`Sequence.Remove`](https://pkg.go.dev/github.com/amrshadid/go-dicom/sequence#Sequence.Remove), [`Set`](https://pkg.go.dev/github.com/amrshadid/go-dicom/sequence#Sequence.Set) | Change the list. |
| [`Sequence.Clone`](https://pkg.go.dev/github.com/amrshadid/go-dicom/sequence#Sequence.Clone) | A shallow copy: the items are shared. |

## Example

```go
// Build a data set with a sequence of two items, then read it back.
package main

import (
	"fmt"
	"log"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/sequence"
)

func item(code, meaning string) *dataset.Dataset {
	ds := dataset.NewDataset()
	_ = ds.AddByKeyword("CodeValue", dataelem.SH, code)
	_ = ds.AddByKeyword("CodingSchemeDesignator", dataelem.SH, "DCM")
	_ = ds.AddByKeyword("CodeMeaning", dataelem.LO, meaning)
	return ds
}

func main() {
	seq := sequence.New()
	if err := seq.Append(item("121311", "Localizer")); err != nil {
		log.Fatal(err)
	}
	if err := seq.Append(item("113691", "IHE Profile")); err != nil {
		log.Fatal(err)
	}

	ds := dataset.NewDataset()
	t := ds.KeywordToTag("ProcedureCodeSequence")
	if err := ds.AddSequence(t, seq); err != nil {
		log.Fatal(err)
	}

	got, err := ds.GetSequence(t)
	if err != nil {
		log.Fatal(err)
	}
	err = got.ForEach(func(it sequence.Item) error {
		fmt.Println(it.(*dataset.Dataset).GetStringByKeyword("CodeMeaning"))
		return nil
	})
	if err != nil {
		log.Fatal(err)
	}
}
```

It prints `Localizer` and `IHE Profile`.

## Notes

- The list is guarded by a lock. The items are not: two goroutines changing
  the same item data set rely on that data set's own locking.
- An item must be a `*dataset.Dataset` for [filewriter](filewriter.md) to write
  it; `ElementsFromDataset` descends into those.

> [!NOTE]
> `ItemSequence` and `NestedSequence` are not used by the reader, the writer or
> the data set. A sequence read from a file is a plain `Sequence`.

## See also

[dataset](dataset.md) · [dataelem](dataelem.md) ·
[Reading and writing](../guides/reading-and-writing.md)
