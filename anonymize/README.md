# Anonymize Module

DICOM de-identification (anonymization) per DICOM PS3.15 Annex E. Supports multiple profiles, custom per-tag actions, reusable templates, and consistent UID remapping.

## Overview

The anonymize module removes or replaces Protected Health Information (PHI) from DICOM datasets according to standardized de-identification profiles. It provides:

1. **Standard Profiles** - Pre-defined de-identification profiles from DICOM PS3.15 Annex E
2. **Custom Actions** - Per-tag action overrides for fine-grained control
3. **Templates** - Reusable, composable anonymization configurations
4. **UID Remapping** - Consistent UID replacement across a session
5. **Thread Safety** - All operations safe for concurrent use

## Quick Start

```go
package main

import (
    "github.com/amrshadid/go-dicom/anonymize"
    "github.com/amrshadid/go-dicom/dataset"
)

func main() {
    ds := dataset.NewDataset()
    // ... load dataset ...

    // Basic anonymization
    anon := anonymize.NewAnonymizer(anonymize.BasicProfile)
    anon.Anonymize(ds)
}
```

## Options and profiles

The options of PS3.15 Table E.1-1 combine, each applied from its whole
column of the table:

```go
anon, err := anonymize.New(anonymize.Config{Options: anonymize.Options{
    RetainUIDs:           true,
    RetainDeviceIdentity: true,
    Dates:                anonymize.DatesFull,
}})
```

The fields are `RetainSafePrivate`, `RetainUIDs`, `RetainDeviceIdentity`,
`RetainInstitutionIdentity`, `RetainPatientCharacteristics`, `Dates`
(`DatesBasic`, `DatesFull`, `DatesModified`), `CleanDescriptors`,
`CleanStructuredContent` and `CleanGraphics`. A custom action wins over the
options, the options over `SetRetainPatientName` / `SetRetainPatientID`, and
those over the Basic Profile; an attribute the table does not list is kept.
`Explain(tag)` reports the code applied, the column it came from and the
action. Modified Dates needs a date shifter, which cannot be given yet:
`Anonymize` returns `ErrNoDateShifter` for it.

A `Profile` is the Basic Profile with at most one option, and
`NewAnonymizer(p)` is `New(Config{Options: p.Options()})`:

| Profile | Option |
|---------|--------|
| `BasicProfile` | none |
| `CleanDescriptorsProfile` | Clean Descriptors |
| `CleanGraphicsProfile` | Clean Graphics |
| `CleanStructuredContentProfile` | Clean Structured Content |
| `RetainLongFullDatesProfile` | Retain Longitudinal Temporal Information with Full Dates |
| `RetainLongModifiedDatesProfile` | Retain Longitudinal Temporal Information with Modified Dates |
| `RetainPatientCharsProfile` | Retain Patient Characteristics |
| `RetainDeviceIdentProfile` | Retain Device Identity |
| `RetainInstitutionIdentityProfile` | Retain Institution Identity |
| `RetainUIDsProfile` | Retain UIDs |
| `RetainSafePrivateProfile` | Retain Safe Private |

## Actions

| Action | Description |
|--------|-------------|
| `ActionRemove` | Delete the element entirely |
| `ActionEmpty` | Replace with zero-length value |
| `ActionReplace` | Replace with dummy value |
| `ActionKeep` | Keep unchanged |
| `ActionClean` | Clean by the value's VR: text through the `TextCleaner`, AE to a dummy or pseudonym, UI replaced, other values a dummy |
| `ActionUID` | Replace UID with remapped UID |
| `ActionDummy` | Replace with a non-empty value of the VR (`DummyValue`); a UID gets its new UID |

## UIDs

UIDs are replaced consistently within one Anonymizer, each value of a
multi-valued attribute on its own. `Config.UIDs` takes the `UIDMapper`:
a `UIDMap` (the default: random `2.25` UIDs kept in memory, which can be
shared between Anonymizers, seeded, loaded and saved as JSON) or
`NewKeyedUIDs(key)`, which derives each UID from the original with
HMAC-SHA256 under a key of at least 16 bytes, the same in every process.
The map, and the key, link the output back to the originals.

## Private attributes

Every private element is removed unless Retain Safe Private keeps it (PS3.15
Table E.3.10-1, looked up by creator) or the caller keeps it:
`SetPrivateAction(group, creator, element, action)` names it by creator, in
whichever block the file put it; `SetCustomAction` on a private tag names one
block.

## Templates

Templates allow creating reusable, composable anonymization configurations:

```go
// Create a custom template
tmpl := anonymize.NewTemplate("research", "Research study template")
tmpl.SetAction(tag.New(0x0010, 0x0010), anonymize.ActionReplace) // PatientName
tmpl.SetAction(tag.New(0x0008, 0x0020), anonymize.ActionKeep)    // StudyDate

// Use pre-built templates
basic := anonymize.BasicProfileTemplate()
dates := anonymize.RetainDatesTemplate()

// Merge templates (later template overrides earlier)
basic.Merge(dates)

// Apply to anonymizer
anon := anonymize.NewAnonymizer(anonymize.BasicProfile)
anon.ApplyTemplate(tmpl)
anon.Anonymize(ds)
```

### Pre-built Templates

- `BasicProfileTemplate()` - every attribute of PS3.15 Table E.1-1, with the action the Basic Profile applies
- `CleanDescriptorsTemplate()` - the Clean Descriptors column of Table E.1-1
- `RetainDatesTemplate()` - the Retain Longitudinal Temporal Information with Full Dates column
- `RetainDeviceTemplate()` - the Retain Device Identity column

## The Standard's Table as Data

A program that builds its own de-identification profiles can read PS3.15
Table E.1-1 itself: `ProfileTable()` returns every attribute with its name, its
code in the Basic Profile column and its code in each option column, as the
standard writes them (`X/Z/D`, `X/D`, `Z/D`, `X/Z` and `X/Z/U*` are not
resolved). `ProfileEntries()` yields the same rows one at a time,
`LookupProfileEntry(tag)` finds one, and `ProfileTableEdition` names the
edition of the standard the table was generated from (`scripts/gen/ps315-table.py`
regenerates it). What comes back is a copy; changing it does not change the
library.

```go
e, _ := anonymize.LookupProfileEntry(tag.New(0x0010, 0x0040)) // Patient's Sex
fmt.Println(e.Name, e.Basic(), e.Code(anonymize.ColumnRetainPatientCharacteristics))
// Patient's Sex Z K
```

The private attributes that `RetainSafePrivateProfile` keeps are PS3.15
Table E.3.10-1, readable the same way: `LookupSafePrivate(group, creator,
element)` says whether the table lists an attribute as safe and returns its
value representation, `SafePrivateEntries()` iterates the 479 rows, and
`SafePrivateEdition` names the edition (`scripts/gen/safe-private-table.py`
regenerates it).

## Recording the Method

`RecordDeidentificationMethod(ds, codes, record)` writes Patient Identity
Removed, De-identification Method, De-identification Method Code Sequence,
and, as `MethodRecord` says, Burned In Annotation and Longitudinal Temporal
Information Modified. The codes are PS3.16 CID 7050, the `MethodCodeValue`
constants (`MethodBasicProfile`, `MethodCleanPixelData`, `MethodRetainUIDs` and
the rest); `Code()` gives the code with its scheme (`DCM`) and meaning.
`Anonymize` and `CleanPixelData` record through the same function.

```go
err := anonymize.RecordDeidentificationMethod(ds,
    []anonymize.MethodCode{anonymize.MethodBasicProfile.Code(), anonymize.MethodCleanPixelData.Code()},
    anonymize.MethodRecord{IdentityRemoved: true, BurnedInAnnotation: "NO"})
```

## Text Inside the JPEG Stream

A comment (COM) or application (APPn) segment of an encapsulated JPEG frame is
not an attribute and not a pixel, and travels with the image: an Exif block, an
XMP packet, a note a program left. `JPEGSegmentText(ds)` lists those segments
of every frame of Baseline, Extended, Lossless and JPEG-LS data with the text
they hold, and the bytes after a frame's end-of-image marker.
`RemoveJPEGText(ds)` removes them without decoding the image, so the samples
are exactly the same afterwards; the JFIF and Adobe headers and the JPEG-LS
`mrfx` extension stay, because they decide how the samples are read.
`Anonymizer.SetRemoveJPEGText(true)` does it inside `Anonymize`. JPEG 2000 is
not searched and returns `ErrJPEGSegmentsNotSearched`.

```go
segments, _ := anonymize.JPEGSegmentText(ds)
for _, s := range segments {
    fmt.Printf("frame %d %s: %q\n", s.Frame, s.Name(), s.Text)
}
```

## Custom Per-Tag Actions

```go
anon := anonymize.NewAnonymizer(anonymize.BasicProfile)

// Override specific tags
anon.SetCustomAction(tag.New(0x0010, 0x0010), anonymize.ActionKeep)

// Retain patient name and ID
anon.SetRetainPatientName(true)
anon.SetRetainPatientID(true)
```

## UID Remapping

UIDs are consistently remapped within a session:

```go
anon := anonymize.NewAnonymizer(anonymize.BasicProfile)

// Same original UID always maps to same new UID
anon.Anonymize(ds1)
anon.Anonymize(ds2)

// Get the mapping table
mapping := anon.GetUIDMapping()

// Reset for new patient
anon.ResetUIDMapping()
```

## Testing

```bash
go test -v .
```

## Module Structure

```
anonymize/
    anonymize.go          # Core implementation
    anonymize_test.go     # Test suite
    doc.go                # Package documentation
    README.md             # This file
```

## References

- [DICOM PS3.15 Annex E](https://dicom.nema.org/medical/dicom/current/output/html/part15.html#sect_E.1) - Attribute Confidentiality Profiles
- [HIPAA De-identification](https://www.hhs.gov/hipaa/for-professionals/privacy/special-topics/de-identification/index.html)
