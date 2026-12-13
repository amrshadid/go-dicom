# uid

UIDs: generating new ones, the registry of well-known UIDs (transfer
syntaxes, SOP classes and the rest) with their names and keywords, and a few
questions about transfer syntaxes.

`import "github.com/amrshadid/go-dicom/uid"` · [pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/uid)

## When to use it

- A new SOP Instance, Series or Study Instance UID: `uid.Generate()`; one
  that is the same every time for the same inputs: `uid.Derive`.
- The name of a UID in a file or an association: `uid.GetUIDInfo(s)`.
- What the standard says of a transfer syntax: encapsulated, compressed,
  lossless, multi-frame, video (`GetTransferSyntaxFacts`).
- The UID of a transfer syntax by its keyword, without typing it
  (`MustTransferSyntaxUID("RLELossless")`).
- The library's own Implementation Class UID and Version Name, written in
  every file meta group and association.

Writing a UID as a file name is [fileutil](fileutil.md)'s
`InstanceFilePath`. The network package has its own list of transfer syntax
and SOP class constants for negotiation.

## Key types and functions

| Name | What it is for |
|---|---|
| [`Generate`](https://pkg.go.dev/github.com/amrshadid/go-dicom/uid#Generate) | A new UID under `2.25`, from 128 random bits. |
| [`GenerateUnder`](https://pkg.go.dev/github.com/amrshadid/go-dicom/uid#GenerateUnder) | A new UID under a root you own, as long as the 64 characters allow, up to 39 digits; an error for a root that is not a UID or leaves no room. |
| [`Derive`](https://pkg.go.dev/github.com/amrshadid/go-dicom/uid#Derive) | A UID under `2.25` that is a function of a namespace and parts (a name-based UUID, RFC 9562 version 8): the same inputs give the same UID, as PS3.4 C.3.5 asks of an archive's converted instances. |
| [`UID`](https://pkg.go.dev/github.com/amrshadid/go-dicom/uid#UID), [`New`](https://pkg.go.dev/github.com/amrshadid/go-dicom/uid#New) | A UID value, with `Info`, `IsValid`, `String`. |
| [`GetUIDInfo`](https://pkg.go.dev/github.com/amrshadid/go-dicom/uid#GetUIDInfo), [`UIDInfo`](https://pkg.go.dev/github.com/amrshadid/go-dicom/uid#UIDInfo) | Name, keyword, type and retirement of a registered UID; nil when unknown. |
| [`GetByName`](https://pkg.go.dev/github.com/amrshadid/go-dicom/uid#GetByName), [`GetByType`](https://pkg.go.dev/github.com/amrshadid/go-dicom/uid#GetByType), [`AllUIDInfos`](https://pkg.go.dev/github.com/amrshadid/go-dicom/uid#AllUIDInfos) | Look the registry up the other way, or list it. |
| [`IsTransferSyntax`](https://pkg.go.dev/github.com/amrshadid/go-dicom/uid#IsTransferSyntax), [`IsSOPClass`](https://pkg.go.dev/github.com/amrshadid/go-dicom/uid#IsSOPClass) | What kind of UID it is. |
| [`IsCompressed`](https://pkg.go.dev/github.com/amrshadid/go-dicom/uid#IsCompressed), [`IsLossless`](https://pkg.go.dev/github.com/amrshadid/go-dicom/uid#IsLossless) | Questions about a transfer syntax. |
| [`GetTransferSyntaxFacts`](https://pkg.go.dev/github.com/amrshadid/go-dicom/uid#GetTransferSyntaxFacts), [`TransferSyntaxFacts`](https://pkg.go.dev/github.com/amrshadid/go-dicom/uid#TransferSyntaxFacts), [`AllTransferSyntaxFacts`](https://pkg.go.dev/github.com/amrshadid/go-dicom/uid#AllTransferSyntaxFacts) | The one table of what PS3.5 says of each syntax of PS3.6 Table A-1: `Encapsulated`, `Compressed`, `Lossless`, `MultiFrame`, `Video`, with its keyword and whether it is retired, and `LossyMethod`, the Defined Term of Lossy Image Compression Method (0028,2114) of PS3.3 C.7.6.1.1.5.1 for every syntax that may be lossy. `IsCompressed`, `IsLossless` and the `compress` package answer from it. |
| [`MustTransferSyntaxUID`](https://pkg.go.dev/github.com/amrshadid/go-dicom/uid#MustTransferSyntaxUID), [`TransferSyntaxByKeyword`](https://pkg.go.dev/github.com/amrshadid/go-dicom/uid#TransferSyntaxByKeyword) | A syntax's UID by its PS3.6 keyword: `Must…` for a keyword known when the program is written (it panics on another), `…ByKeyword` for one from outside. |
| [`InTransferSyntaxRoot`](https://pkg.go.dev/github.com/amrshadid/go-dicom/uid#InTransferSyntaxRoot) | Whether a UID is under the transfer syntax root of PS3.6 Annex A, a syntax a later edition adds included. |
| [`ExplicitVRLittleEndian`](https://pkg.go.dev/github.com/amrshadid/go-dicom/uid#ExplicitVRLittleEndian) and the like | A few common UIDs as values. |
| [`ImplementationClassUID`](https://pkg.go.dev/github.com/amrshadid/go-dicom/uid#ImplementationClassUID), [`ImplementationVersionName`](https://pkg.go.dev/github.com/amrshadid/go-dicom/uid#ImplementationVersionName) | What this library calls itself. |

## Example

```go
// Generate a UID, check one, and name a transfer syntax.
package main

import (
	"fmt"

	"github.com/amrshadid/go-dicom/uid"
)

func main() {
	fmt.Println("new:", uid.Generate())

	ts := uid.New("1.2.840.10008.1.2.4.90")
	if info := ts.Info(); info != nil {
		fmt.Println(info.Name, "|", info.Keyword, "|", info.Type)
	}
	fmt.Println("valid:", ts.IsValid(), "transfer syntax:", uid.IsTransferSyntax(ts.String()),
		"compressed:", uid.IsCompressed(ts), "lossless:", uid.IsLossless(ts))
}
```

It prints a new `2.25.` UID, `JPEG 2000 Image Compression (Lossless Only) |
JPEG2000Lossless | TransferSyntax`, and `valid: true transfer syntax: true
compressed: true lossless: true`.

## Notes

- `GetTransferSyntaxFacts("1.2.840.10008.1.2.4.201")` is `HTJ2KLossless`,
  lossless, compressed, encapsulated and multi-frame, and not video; the
  facts of `MustTransferSyntaxUID("MPEG4HP41")` say video and not lossless.
  A UID that is not a transfer syntax of the registry returns false.
- A UID under `2.25` is unique but says nothing about who made it. An
  organization with a registered root may prefer UIDs under it.

- `UID.IsValid` checks the syntax of PS3.5 9.1: dotted decimal, at least two
  components, no leading zero in a component, at most 64 characters. It does
  not say whether the root is registered.

## See also

[fileutil](fileutil.md) · [valuerep](valuerep.md) · [network](network.md) ·
[anonymize](anonymize.md)
