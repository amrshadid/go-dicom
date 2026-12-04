# hooks

Callbacks run on data elements: chains of filter, transform and validate
functions at named stages, and raw-element callbacks with keyword arguments.

`import "github.com/amrshadid/go-dicom/hooks"` · [pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/hooks)

## When to use it

Rarely. A chain runs only where a caller runs it: the legacy
`filereader.DCMFileReader.RegisterHook` runs `PostValidation` hooks on each
element it reads, and `filewriter.DCMFileWriter.RegisterHook` runs
`PreSerialization` hooks before writing each element (writing what they
return, and nothing when one returns nil) and `PostSerialization` hooks
after, for the elements of the data set and its sequence items but not
group 0002. `filereader.ReadDICOMFile`, the data set and the
`DICOMFileWriter` do not run hooks.

To change elements, change them on the [dataset](dataset.md) after reading
(`ForEach`, `Remove`, `SetValue`) or before writing.

## Key types and functions

| Name | What it is for |
|---|---|
| [`NewHookChain`](https://pkg.go.dev/github.com/amrshadid/go-dicom/hooks#NewHookChain), [`HookChain`](https://pkg.go.dev/github.com/amrshadid/go-dicom/hooks#HookChain) | Functions registered per stage, run in order. |
| [`HookChain.RegisterHook`](https://pkg.go.dev/github.com/amrshadid/go-dicom/hooks#HookChain.RegisterHook), [`HookChain.ExecuteHooks`](https://pkg.go.dev/github.com/amrshadid/go-dicom/hooks#HookChain.ExecuteHooks) | Add a function to a stage; run a stage on one element. |
| [`HookLevel`](https://pkg.go.dev/github.com/amrshadid/go-dicom/hooks#HookLevel), [`PreValidation`](https://pkg.go.dev/github.com/amrshadid/go-dicom/hooks#PreValidation) | The stages: before and after validation, compression and serialization. |
| [`AdvancedHookFunc`](https://pkg.go.dev/github.com/amrshadid/go-dicom/hooks#AdvancedHookFunc) | The function type a chain holds. |
| [`FilteringHookFunc`](https://pkg.go.dev/github.com/amrshadid/go-dicom/hooks#FilteringHookFunc), [`TransformingHookFunc`](https://pkg.go.dev/github.com/amrshadid/go-dicom/hooks#TransformingHookFunc), [`ValidatingHookFunc`](https://pkg.go.dev/github.com/amrshadid/go-dicom/hooks#ValidatingHookFunc) | Build one from a predicate, a transformer or a validator. |
| [`RegisterGlobalChain`](https://pkg.go.dev/github.com/amrshadid/go-dicom/hooks#RegisterGlobalChain), [`GetGlobalChain`](https://pkg.go.dev/github.com/amrshadid/go-dicom/hooks#GetGlobalChain) | Chains by name, process-wide. |
| [`Hooks`](https://pkg.go.dev/github.com/amrshadid/go-dicom/hooks#Hooks), [`RawDataHook`](https://pkg.go.dev/github.com/amrshadid/go-dicom/hooks#RawDataHook), [`RawDataElement`](https://pkg.go.dev/github.com/amrshadid/go-dicom/hooks#RawDataElement) | Raw-element callbacks with keyword arguments. |
| [`FixSeparatorHook`](https://pkg.go.dev/github.com/amrshadid/go-dicom/hooks#FixSeparatorHook), [`RetryAlternateVRHook`](https://pkg.go.dev/github.com/amrshadid/go-dicom/hooks#RetryAlternateVRHook) | Ready-made raw callbacks. |

## Example

```go
// Run elements through a chain of hooks: drop private tags, upper-case a code.
package main

import (
	"fmt"
	"log"
	"strings"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/hooks"
	"github.com/amrshadid/go-dicom/tag"
)

func main() {
	chain := hooks.NewHookChain()
	err := chain.RegisterHook(hooks.PreSerialization, hooks.FilteringHookFunc(func(e *dataelem.DataElement) bool {
		return !e.IsPrivate() // false drops the element
	}))
	if err != nil {
		log.Fatal(err)
	}
	err = chain.RegisterHook(hooks.PreSerialization, hooks.TransformingHookFunc(func(e *dataelem.DataElement) (*dataelem.DataElement, error) {
		if e.GetVR() == dataelem.CS {
			if s, ok := e.GetValue().(string); ok {
				e.SetValue(strings.ToUpper(s))
			}
		}
		return e, nil
	}))
	if err != nil {
		log.Fatal(err)
	}

	elems := []*dataelem.DataElement{
		dataelem.NewDataElement(tag.New(0x0008, 0x0060), dataelem.CS, "ct"),
		dataelem.NewDataElement(tag.New(0x0029, 0x1010), dataelem.LO, "operator"),
	}
	for _, e := range elems {
		out, err := chain.ExecuteHooks(e, hooks.PreSerialization)
		if err != nil {
			fmt.Println(e.MustTag(), "dropped:", err)
			continue
		}
		fmt.Println(out.MustTag(), out.GetValue())
	}
}
```

It prints `(0008,0060) CT` and reports the private element as dropped.

## Notes

- A filter whose predicate is false returns nil with no error, and
  `ExecuteHooks` then stops with an error naming the nil element; handle it
  as "dropped".
- `GlobalHooks` and the raw-element callbacks are called by nothing in this
  module and are deprecated.
- Global chains and `GlobalHooks` are process-wide state; prefer a
  `HookChain` you own.

> [!NOTE]
> This package is reached only through the legacy `DCMFileReader` and
> `DCMFileWriter`. For new code, work on the [dataset](dataset.md) directly.

## See also

[filereader](filereader.md) · [filewriter](filewriter.md) ·
[dataelem](dataelem.md) · [Reading and writing](../guides/reading-and-writing.md)
