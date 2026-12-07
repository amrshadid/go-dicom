# validate

Checks a data set against the IOD of its SOP class: the modules PS3.3 Annex A
gives the IOD, and in each module the attributes Annex C lists, with their
Type, value multiplicity, Enumerated Values and Defined Terms, and the number
of items a sequence holds.

The rules are generated from the standard (`scripts/iod-tables.py`, from the
DocBook XML of PS3.3 and PS3.4), not written by hand. `Edition()` names the
edition: 161 IODs, 29 Functional Group Macros tables of enhanced IODs, and
636 module and macro tables, for 173 Storage SOP classes.

## Quick Start

```go
report, err := validate.Dataset(ds) // by the data set's SOP Class UID
if err != nil {
    // no SOP Class UID, or one with no IOD here
}
for _, f := range report.Findings {
    fmt.Println(f.Severity, f.Path, f.Name, f.Rule, f.Message, f.Reference)
}
```

A data set read with `filereader.ReadOptions{SkipBulkData: true}` and
`GetDatasetWithValuesInFile` is checked the same as one read whole: the
checker needs a bulk value's length, never its bytes. `go-dicom validate`
reads that way, so memory follows the metadata and not the image.

From the command line:

```
$ go-dicom validate broken_ct.dcm
broken_ct.dcm: 1.2.840.10008.5.1.4.1.1.2, checked as the CT Image IOD (PS3.3 A.3, 2026d)
  error       (0008,0060) Modality: Type 1: absent; a Type 1 attribute is required [General Series; PS3.3 C.7.3.1 (General Series Module Attributes)]
  error       (0010,0020) Patient ID: Type 2: absent; a Type 2 attribute is required [Patient; PS3.3 C.7.1.1 (Patient Module Attributes)]
  ...
  error       (0028,0101) Bits Stored: Enumerated Values: the value is "99"; the Enumerated Values are 12, 13, 14, 15, 16 [CT Image; PS3.3 C.8.2.1.1.5]
  error       (0028,0101) Bits Stored: Consistency: Bits Stored is 99, more than Bits Allocated (0028,0100), 16 [Consistency; PS3.5 8.1.1]
  error       (0028,0102) High Bit: Consistency: High Bit is 15 and Bits Stored (0028,0101) 99; High Bit is one less than Bits Stored [Consistency; PS3.5 8.1.1]
  error       (0028,1053) Rescale Slope: Type 1: absent; a Type 1 attribute is required [CT Image; PS3.3 C.8.2.1 (CT Image Module Attributes)]
  not checked Single-Frame CT Series: Usage C: absent; whether it is required was not checked: Required if the SOP Class UID of this instance is 1.2.840.10008.5.1.4.1.1.2.3 (CT Image Storage - For Processing). May be present otherwise. [...]
  not checked (0008,0053) Query/Retrieve View: Type 1C: absent; whether it is required was not checked: Required if the Instance has ever been converted from its source form as the result of a C-MOVE operation with a specific view. [...]
  ...
10 error(s), 0 warning(s), 24 not checked
```

## Conditions

A condition PS3.3 states in one of a few fixed sentence forms, naming
attributes by their tags, is generated as data (`Condition`) and evaluated:

| Form | Example (PS3.3 2026d) |
|---|---|
| `IsPresent` | Required if Extended Offset Table (7FE0,0001) is present. |
| `IsAbsent` | Required if Pixel Data Provider URL (0028,7FE0) is not present. |
| `HasValue` | Required if Multi-energy CT Acquisition (0018,9361) is YES. / Image Type (0008,0008) Value 1 is ORIGINAL or MIXED. |
| `IsPresentWithValue` | Required if Partial View (0028,1350) is present with a Value of YES. |
| `IsNotValue` | ... is not TILED_FULL. |
| `HasValueOtherThan` | ... equals other than NONE. |
| `IsGreaterThan` | Required if Number of Frames is greater than 1. / ... is present and has a non-zero value. |
| `IsNotEmpty` | ... is present and has a Value. |
| `IncludesValue` | Frame Increment Pointer (0028,0009) points to Frame Time (0018,1063). |
| `ContainsCode` | ... contains an Item with the value (392012008, SCT, "Optical Coherence Tomography Scanner"). |
| `IsFirstItem` | Required for first Item of Control Point Sequence, or if ... changes. |
| `IsPairedStructure` | Laterality: the body part examined is a paired structure (PS3.16 Tables L-1, L-5). |
| `RecordedOnlyHere` | Required if cardiac synchronization was applied. |

Clauses join with "and" (`And`) or "or" (`Or`), one may be about an
attribute "of this Frame" (`InFrame`), and each condition may be followed by
"May be present otherwise." (`Otherwise`). An attribute or module whose
condition holds and that is absent is an error, and so is one present where
its condition does not hold and PS3.3 does not say it may be present
otherwise (PS3.5 7.4.2, 7.4.4; PS3.3 A.1.3.2). The last two forms are read
by hand, each with its section, in `conditions_manual.go`; a
`RecordedOnlyHere` condition holds when what it is for is there, so its
presence and its absence are both right.

The generator reads a condition so only when the whole of what the
description says about presence is in these forms; the rest is prose, and
reported as not checked. The numbers, from PS3.3 2026d
(`go-dicom validate -coverage` prints them):

| | Conditions | Read as data | of them `RecordedOnlyHere` | Prose |
|---|---|---|---|---|
| Type 1C and 2C attributes | 1891 | 1423 (75%) | 160 | 468 |
| Conditional modules | 323 | 232 (72%) | 188 | 91 |
| Conditional Functional Group Macros | 171 | 108 (63%) | 32 | 63 |

`scripts/iod-tables.py` prints them by form on standard error, with why each
prose condition was not read.

A Conditional or User Option module is present when an attribute of it that
no Mandatory module of the IOD names is in the data set. A row saying "This
type definition shall override the definition in the" other module
(`OverridesType`, SC Equipment's Modality, PS3.3 C.8.6.1) sets the
attribute's Type in that IOD.

## Beyond the module tables

`DatasetWithOptions` also checks, unless `Options` leaves them out: value
representations (PS3.5 6.2), codes against the context group PS3.3 names
(PS3.16), rules between attributes (Bits Allocated, Bits Stored and High
Bit; Samples per Pixel for the Photometric Interpretation; the length of
native Pixel Data; the Basic Offset Table; the File Meta Information against
the data set, and each of its elements against PS3.10 Table 7.1-1 when
`FileMeta.Elements` holds them; one UID for two things; SR evidence; LUT
Data against its LUT Descriptor, PS3.3 C.11; a Referenced Frame Number of an
instance whose IOD has no frames), retired attributes, and private data
elements and their Private Creators (`RulePrivate`, PS3.5 7.8.1).
`Options.NotInIOD` reports attributes no module of the IOD names.

## API Reference

```go
func Dataset(ds *dataset.Dataset) (*Report, error)
func DatasetAs(ds *dataset.Dataset, sopClassUID string) (*Report, error)

type Report struct {
    SOPClassUID, IOD, IODSection, Edition string
    Findings []Finding
}
func (r *Report) Count(s Severity) int
func (r *Report) Worst() Severity
func (r *Report) Sort()

type Finding struct {
    Severity                 Severity // Error, Warning, NotChecked
    Tag, Path, Name          string   // Path: "(0008,1140)[1] (0008,1155)"
    Module, Reference, Rule  string
    Message                  string
}

// The checks beyond the module tables.
func DatasetWithOptions(ds *dataset.Dataset, sopClassUID string, opts Options) (*Report, error)
type Options struct {
    SkipVR, SkipContextGroups, SkipConsistency, SkipRetired, SkipPrivate, NotInIOD bool
    FileMeta *FileMeta
    Values   io.ReaderAt
}
type FileMeta struct {
    MediaStorageSOPClassUID, MediaStorageSOPInstanceUID, TransferSyntaxUID string
    Elements []FileMetaElement // group 0002 as the file holds it; nil leaves it unchecked
}
type FileMetaElement struct { Tag uint32; VR string; Value []byte }
const RuleVR, RuleContextGroup, RuleConsistency, RuleRetired, RuleNotInIOD, RulePrivate

// The rules themselves.
func Edition() string
func IODForSOPClass(sopClassUID string) (*IOD, bool)
func LookupTable(label string) (*Table, bool)
type IOD struct { Name, Section, Table string; Modules []ModuleUsage; FunctionalGroupsTable string; FunctionalGroups []FunctionalGroup }
type FunctionalGroup struct { Macro, Table string; Usage Usage; Condition string; When *Condition; Placement Placement }
type ModuleUsage struct { Module, Table string; Usage Usage; Condition string; When *Condition }
type Table struct { Name, Section string; Rows []Row }
type Row struct { Depth int; Include string; Tag, Mask uint32; Name string; Type AttributeType; Condition string; When *Condition; ... }
type Condition struct { Test ConditionTest; Tag uint32; InFrame bool; Value int; Values []string; Otherwise bool; And, Or []Condition }
```

## What is not checked

A condition in prose is not evaluated: a Conditional module and an absent
Type 1C or 2C attribute whose condition is prose, and a macro included under
a condition, are each reported as `NotChecked`, with the condition, never
passed. So is a condition in a sequence item that names an attribute outside
the item. Also reported as not checked: the functional groups of Enhanced MR
Color Image, whose Functional Group Macros table is another IOD's, and SR
content nested deeper than twelve levels. Not checked at all: the instances
a reference names, and whether the root of a UID is an allocated arc.

## Functional groups

An enhanced multi-frame IOD's Functional Group Macros table (29 of them, A.38-2
for Enhanced CT) is generated with each macro's usage, condition and where it
may be (`SharedOrPerFrame`, `SharedOnly`, `PerFrameOnly`, from "May not be used
as a Shared Functional Group"). The Shared and Per-Frame Functional Groups
Sequences are checked against it:

- a macro the IOD requires is in the shared item or in the item of every frame;
- none is in both (Table C.7.6.16-1), nor where the table says it may not be;
- the Per-Frame sequence holds one item for each frame;
- each macro that is there is checked attribute by attribute, and what is
  wrong in many frames is one finding saying in how many.

```
$ go-dicom validate no_plane_position_f2.dcm
  error       Plane Position (Patient) (functional group): Usage M: absent from 1 of the 2 per-frame items (frame 2 first) and from the shared item; the macro is required [...; PS3.3 A.38.1 Table A.38-2]
```

## Regenerating the tables

```
curl -O https://dicom.nema.org/medical/dicom/current/source/docbook/part03/part03.xml
curl -O https://dicom.nema.org/medical/dicom/current/source/docbook/part04/part04.xml
python3 scripts/iod-tables.py part03.xml part04.xml | gofmt > validate/tables.go
```

## References

- DICOM PS3.3 Annex A (IODs) and Annex C (modules)
- DICOM PS3.4 Table B.5-1 (Storage SOP classes)
- DICOM PS3.5 Section 7.4 (attribute types)
