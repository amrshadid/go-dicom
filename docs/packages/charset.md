# charset

Text in the character sets of DICOM (PS3.5 6.1, PS3.3 C.12.1.1.2): turning
Specific Character Set (0008,0005) into encodings, decoding bytes to UTF-8 and
encoding UTF-8 back, with ISO 2022 escape sequences, and person names with
their three component groups.

`import "github.com/amrshadid/go-dicom/charset"` · [pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/charset)

## When to use it

Usually indirectly: `GetDataset` in [filereader](filereader.md) decodes every
text value to UTF-8 by these rules, and [matching](matching.md) and
[dcmstore](dcmstore.md) compare text through them. Call it directly to:

- decode raw element bytes yourself (or use `attributes.DecodeText`);
- write text in a character set other than UTF-8;
- take a person name apart into its alphabetic, ideographic and phonetic
  groups and their components.

## Key types and functions

| Name | What it is for |
|---|---|
| [`ConvertEncodings`](https://pkg.go.dev/github.com/amrshadid/go-dicom/charset#ConvertEncodings) | The values of (0008,0005) as encodings the other calls take. |
| [`DecodeBytes`](https://pkg.go.dev/github.com/amrshadid/go-dicom/charset#DecodeBytes) | Bytes to UTF-8, following escape sequences, reset at the delimiters given. |
| [`EncodeString`](https://pkg.go.dev/github.com/amrshadid/go-dicom/charset#EncodeString) | UTF-8 to bytes, with the escape sequences the encodings need. |
| [`DefaultTextDelimiters`](https://pkg.go.dev/github.com/amrshadid/go-dicom/charset#DefaultTextDelimiters), [`PersonNameDelimiters`](https://pkg.go.dev/github.com/amrshadid/go-dicom/charset#PersonNameDelimiters) | Where ISO 2022 switches back to the default set. |
| [`PersonName`](https://pkg.go.dev/github.com/amrshadid/go-dicom/charset#PersonName), [`NewPersonName`](https://pkg.go.dev/github.com/amrshadid/go-dicom/charset#NewPersonName) | A PN value: `Alphabetic`, `Ideographic`, `Phonetic`, and `FamilyName`, `GivenName`… |
| [`DecodePersonName`](https://pkg.go.dev/github.com/amrshadid/go-dicom/charset#DecodePersonName), [`EncodePersonName`](https://pkg.go.dev/github.com/amrshadid/go-dicom/charset#EncodePersonName) | A PN value from bytes and back. |
| [`CharacterSet`](https://pkg.go.dev/github.com/amrshadid/go-dicom/charset#CharacterSet), [`NewCharacterSet`](https://pkg.go.dev/github.com/amrshadid/go-dicom/charset#NewCharacterSet) | The encodings of one data set, as the data set and element methods take them. |
| [`ConvertEncodingsWithContext`](https://pkg.go.dev/github.com/amrshadid/go-dicom/charset#ConvertEncodingsWithContext), [`DecodeBytesWithContext`](https://pkg.go.dev/github.com/amrshadid/go-dicom/charset#DecodeBytesWithContext) | The same, with the validation mode and logger of a context. |
| [`Terms`](https://pkg.go.dev/github.com/amrshadid/go-dicom/charset#Terms), [`TermInfo`](https://pkg.go.dev/github.com/amrshadid/go-dicom/charset#TermInfo) | Every defined term of Specific Character Set in PS3.3 C.12.1.1.2, with its table, description and code elements. |
| [`CanEncode`](https://pkg.go.dev/github.com/amrshadid/go-dicom/charset#CanEncode) | Whether text fits the sets a declaration names, and the byte offset of the first character that does not. No declaration is ASCII. |
| [`GetSupportedEncodings`](https://pkg.go.dev/github.com/amrshadid/go-dicom/charset#GetSupportedEncodings) | The defined terms understood. |

## Example

```go
// Encode text in a declared character set and decode it back.
package main

import (
	"fmt"
	"log"

	"github.com/amrshadid/go-dicom/charset"
)

func main() {
	// The values of Specific Character Set (0008,0005), as a file declares them.
	encodings, err := charset.ConvertEncodings([]string{"ISO_IR 144"}) // Cyrillic
	if err != nil {
		log.Fatal(err)
	}
	raw, err := charset.EncodeString("Люксембург", encodings)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("% X\n", raw)

	text, err := charset.DecodeBytes(raw, encodings, charset.DefaultTextDelimiters)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(text)

	// A person name with an ideographic group, in ISO 2022 Japanese.
	jp, err := charset.ConvertEncodings([]string{"", "ISO 2022 IR 87"})
	if err != nil {
		log.Fatal(err)
	}
	pnBytes, err := charset.EncodePersonName(charset.NewPersonName("Yamada^Tarou", "山田^太郎", ""), jp)
	if err != nil {
		log.Fatal(err)
	}
	pn, err := charset.DecodePersonName(pnBytes, jp)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(pn.Alphabetic, "|", pn.Ideographic)
}
```

It prints `BB EE DA E1 D5 DC D1 E3 E0 D3`, `Люксембург` and
`Yamada^Tarou | 山田^太郎`.

## Notes

- An unknown or empty defined term is, by default, logged and read as the
  default repertoire. Under `config.RAISE` (`config.WithReadingValidationMode`)
  it is an error, a `*errors.DicomUnicodeDecodeError`.
- `EncodeString` writes `?` for a character the set cannot hold under WARN
  (with a warning that does not include the text) and IGNORE, as pydicom does,
  and returns an error under RAISE. `ISO_IR 203`, `ISO 2022 IR 203` and
  `ISO 2022 IR 159` can be written; `ISO_IR 13` writes JIS X 0201 only,
  `ISO 2022 IR 149` KS X 1001 only, and `ISO 2022 IR 58` GB2312 as EUC-CN.
- The functions keep no shared state except an optional cache
  (`EnableCache`); they are safe for concurrent use.
- What is supported, and how text that cannot be encoded is handled, is in
  [CONFORMANCE.md §6](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#6-support-of-character-sets).

> [!TIP]
> To change the text of an element, prefer the data set: `GetDataset` has
> already decoded it to UTF-8 and declared `ISO_IR 192`. Encode to another set
> only when a receiver needs it.

## See also

[filereader](filereader.md) · [filereader/attributes](filereader-attributes.md) ·
[config](config.md) · [errors](errors.md) · [Character sets](../guides/character-sets.md)
