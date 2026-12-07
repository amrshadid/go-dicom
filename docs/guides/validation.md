# Validation

How go-dicom checks an instance against what its SOP class requires: the IOD
tables it uses, the checks beyond them, what it reports as not checked, and how
it compares with dciodvfy, in Go and with `go-dicom validate`. It is for anyone who makes DICOM files, or receives
them and wants to know whether they are complete.

## Overview

The SOP Class UID names the IOD (PS3.4 Table B.5-1), the IOD names its modules
(PS3.3 Annex A), and each module's table names its attributes (PS3.3 Annex C).
Those tables are generated from the standard's DocBook XML, not written by
hand; `validate.Edition()` says which edition (2026d on this branch).

```mermaid
flowchart LR
  S["SOP Class UID"] --> I["IOD (PS3.3 Annex A)"]
  I --> M["modules: Mandatory, or present"]
  M --> A["attributes (Annex C): Type, VM, values, items"]
  I --> FG["functional group macros, for enhanced IODs"]
  A --> R[Report]
  FG --> R
  B["beyond the tables: VR, context groups, consistency, retired, private"] --> R
```

Every finding has a severity:

| Severity | Meaning |
|---|---|
| `Error` | A rule the instance breaks: a Type 1 attribute absent or empty, a Type 2 attribute absent, a value not among the Enumerated Values, a wrong number of values or items, a conditional attribute absent where its condition holds, a value that breaks its VR, a code outside a non-extensible context group, a rule between attributes, a private element without its creator |
| `Warning` | A value outside the Defined Terms, where PS3.3 allows others; a code outside an extensible context group; a retired attribute |
| `NotChecked` | A rule stated in prose, which was not evaluated. It is reported, never passed in silence |

## Validate a data set

```go
f, err := os.Open("rtdose.dcm")
if err != nil {
	return err
}
defer f.Close()
df, err := filereader.ReadDICOMFileWithOptions(filebase.NewFileReader(f),
	filereader.ReadOptions{SkipBulkData: true})
if err != nil {
	return err
}
ds, err := df.GetDatasetWithValuesInFile() // bulk values keep their length, not their bytes
if err != nil {
	return err
}

report, err := validate.Dataset(ds)
if err != nil {
	return err // no SOP Class UID, or an IOD with no rules
}
fmt.Println(report.IOD, report.IODSection, report.Edition)
for _, finding := range report.Findings {
	if finding.Severity == validate.NotChecked {
		continue
	}
	fmt.Println(finding.Severity, finding.Path, finding.Name, finding.Rule, finding.Message)
}
fmt.Println(report.Count(validate.Error), "errors,", report.Count(validate.NotChecked), "not checked; worst:", report.Worst())
```

On pydicom's `rtdose.dcm`:

```
RT Dose A.18 2026d
error (0008,1070) Operators' Name Type 2 absent; a Type 2 attribute is required
error (0008,0018) SOP Instance UID Value Representation VR UI: value 1: "1.9.999.999.99.9.9999.9999.20030818153516" is not under a root of ISO/IEC 9834-1: the first arc is 0, 1 or 2, below 0 the second is 0 to 5 or 9, and below 1 it is 0 to 3 (PS3.5 9.1, ITU-T X.660 Annex A)
error (300C,0002)[1] (0008,1155) Referenced SOP Instance UID Value Representation VR UI: value 1: "1.2.123.456.78.9.0123.4567.89012345678901" is not in the format of VR UI (PS3.5 Table 6.2-1)
3 errors, 32 not checked; worst: error
```

`go-dicom validate` finds a fourth error in the same file, the SOP Instance
UID of the file meta against the data set's: `validate.Dataset` sees the data
set only. To have the file meta checked, pass it in `validate.Options.FileMeta`
to `validate.DatasetWithOptions`, which also leaves out a check you do not want
(`SkipVR`, `SkipContextGroups`, `SkipConsistency`, `SkipRetired`,
`SkipPrivate`) or adds the warning for attributes the IOD does not name
(`NotInIOD`).

No bulk value's bytes are needed: a data set read with `SkipBulkData` and built
with `GetDatasetWithValuesInFile` is checked as if read whole, the value's
length saying whether it is empty. A plain `GetDataset()` works too.

Each `Finding` has the attribute's `Tag`, its `Path` through the sequences
above it (`(0008,1140)[1] (0008,1155)`), its `Name`, the `Module`, the
`Reference` in the standard, the `Rule` (`Type 1`, `Type 2C`, `Enumerated
Values`, `Defined Terms`, `Value Multiplicity`, `Items`, `Usage C`, or the
name of a check beyond the tables: `Value Representation`, `Context Group`,
`Consistency`, `Retired`, `Private Data Elements`, `Not in IOD`) and a
`Message`. A
finding about a module has no tag or path. `report.Sort()` orders the findings
as the command prints them.

`validate.DatasetAs(ds, sopClass)` checks against another SOP class's IOD, for
a data set whose own SOP Class UID is missing or not trusted (the file meta's
Media Storage SOP Class UID names it too). `validate.IODForSOPClass(uid)` gives
the IOD and its modules, and `validate.LookupTable(label)` a module's table,
for a program that wants the rules themselves.

## What is checked

- **Modules.** Every module the IOD makes Mandatory, and every Conditional or
  User Option module that is present, which is to say one of the attributes
  only it names is in the data set.
- **Types.** A Type 1 attribute is present and has a value, a Type 2 attribute
  is present, and a Type 1C attribute that is present has a value.
- **Value multiplicity**, as the dictionary gives it (PS3.6).
- **Enumerated Values and Defined Terms**, where the table lists them, or the
  section its description names for a specialization: the CT Image module
  allows Bits Stored of 12 to 16.
- **Item counts**, where a sequence's description states them ("Only a single
  Item shall be included", "One or more Items").
- **Sequences at any depth**, each item against the table of its sequence.
- **Overlay groups.** Each even group 6000 to 601E is checked on its own
  against the Overlay Plane module, and what it lacks is reported under its
  own tag: an overlay with no Overlay Rows is an Error for (6002,0010).
  Multi-frame Overlay, Overlay Activation and the US overlay subtype apply to
  the groups that hold one of their attributes. Odd 60xx groups are private.
- **Functional groups.** For the 29 enhanced IODs with a Functional Group
  Macros table: each macro the IOD requires is in the shared item or in every
  frame's, none is in both or where the table forbids it, the per-frame
  sequence has one item per frame, and each macro is checked as a module is.
  What is wrong in many frames is one finding saying in how many.

### Beyond the module tables

Each of these is on unless turned off (`validate.Options`; `-vr=false`,
`-cid=false`, `-consistency=false`, `-retired=false`, `-private=false` on the
command line):

- **Value Representation.** The form of every value at any depth: its
  characters, length, date, time, number and UID syntax, PN groups, padding
  (PS3.5 6.2), and the second arc of a UID under iso or itu-t; the values of
  the File Meta Information too.
- **Context groups.** A code outside the context group PS3.3 names for the
  attribute (PS3.16 Annex B, generated by the [codes](../packages/codes.md)
  package), and a deprecated coding scheme.
- **Consistency.** Bits Allocated, Stored and High Bit; Samples per Pixel for
  the Photometric Interpretation; Pixel Data's length; the Basic Offset
  Table; the File Meta Information against the data set and against PS3.10
  Table 7.1-1; one UID for two things; LUT Data against its descriptor; a
  Referenced Frame Number in a single-frame IOD; a Referenced Series Sequence
  that references no instance.
- **Retired attributes**, a warning.
- **Private data elements** without their Private Creator, or with a creator
  that breaks PS3.5 7.8.1.
- **Not in IOD**, only when asked (`-not-in-iod`, `Options.NotInIOD`): a
  standard attribute no module names, a warning.

### Conditions

PS3.3 states some conditions in fixed sentence forms naming an attribute by
its tag, and those are evaluated:

- "Required if Pixel Data Provider URL (0028,7FE0) is not present", "… is
  present", "… has a Value of YES", "… has a Value other than X", "… is not
  X", "… is greater than 1";
- "Image Type (0008,0008) Value 1 is ORIGINAL or MIXED";
- "… contains an Item with the value (code)", "… points to (tag)",
  "Required for the first Item", an attribute "of this Frame";
- several of these joined by "and" or by "or", each optionally followed by
  "May be present otherwise".

A few are read by hand, each with its section, such as Laterality for a
paired structure (PS3.16 Tables L-1 and L-5) and Pixel Aspect Ratio beside a
pixel spacing.

An attribute or module whose condition holds and that is absent is an Error;
one present where its condition does not hold is an Error too, unless PS3.3
says it may be present otherwise. In 2026d that covers 1426 of the 1891 Type
1C and 2C attributes, 233 of the 323 Conditional modules and 108 of the 171
Conditional functional group macros (`go-dicom validate -coverage`,
`validate.Coverage()`). A condition in a sequence item is
evaluated only when it names an attribute of that item's own table.

## What is not checked

> [!IMPORTANT]
> A clean report means no rule the checker evaluates was broken. It does not
> mean the instance conforms: prose conditions are not evaluated.

- **Conditions in prose** ("Required if contrast media was used"). The module
  or attribute is reported as `NotChecked`, with the condition as PS3.3 states
  it.
- **Whether the instances a reference names exist**, and whether an arc of
  joint-iso-itu-t (2) or a deeper arc of a UID is allocated, which needs the
  OID registry.
- **Rules the standard gives in prose only**, such as the code lists of a
  waveform's Channel Source.
- **SR content trees nested deeper than twelve levels** of one table, and the
  functional groups of Enhanced MR Color Image, whose macros table is not its
  own; both are reported as not checked.

### Compared with dciodvfy

In continuous integration, `go-dicom validate` and dciodvfy (dicom3tools) are
run over the same 169 files, and each Error one reports and the other does not
must be explained in a list of exceptions kept with the tests: dciodvfy wrong
(citing the standard), a difference of policy, a rule validate does not model
yet, or validate wrong. None is validate wrong, and none is left as a rule it
does not model; the table of the comparison is in
[CONFORMANCE.md §8.7](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#87-validation-against-the-iod).

## On the command line

```console
$ go-dicom validate rtdose.dcm
rtdose.dcm: 1.2.840.10008.5.1.4.1.1.481.2, checked as the RT Dose IOD (PS3.3 A.18, 2026d)
  error       (0002,0003) Media Storage SOP Instance UID: Consistency: 1.2.999.999.99.9.9999.9999.20030818153516, and SOP Instance UID (0008,0018) in the data set is 1.9.999.999.99.9.9999.9999.20030818153516 [Consistency; PS3.10 7.1]
  error       (0008,0018) SOP Instance UID: Value Representation: VR UI: value 1: "1.9.999.999.99.9.9999.9999.20030818153516" is not under a root of ISO/IEC 9834-1: the first arc is 0, 1 or 2, below 0 the second is 0 to 5 or 9, and below 1 it is 0 to 3 (PS3.5 9.1, ITU-T X.660 Annex A) [Value Representation; PS3.5 Table 6.2-1]
  error       (0008,1070) Operators' Name: Type 2: absent; a Type 2 attribute is required [RT Series; PS3.3 C.8.8.1 (RT Series Module Attributes)]
  error       (300C,0002)[1] (0008,1155) Referenced SOP Instance UID: Value Representation: VR UI: value 1: "1.2.123.456.78.9.0123.4567.89012345678901" is not in the format of VR UI (PS3.5 Table 6.2-1) [Value Representation; PS3.5 Table 6.2-1]
  not checked General Image: Usage C: absent; whether it is required was not checked: Required if dose data contains grid-based doses. [General Image; PS3.3 A.18 Table A.18.3-1]
  not checked Image Plane: Usage C: present, and checked; whether it is required was not checked: Required if dose data contains grid-based doses. [Image Plane; PS3.3 A.18 Table A.18.3-1]
…
Error: validate: rtdose.dcm: 4 error(s), 0 warning(s)
$ echo $?
3
$ go-dicom validate examples_overlay.dcm
examples_overlay.dcm: 1.2.840.10008.5.1.4.1.1.4, checked as the MR Image IOD (PS3.3 A.4, 2026d)
  warning     (0018,0022) Scan Options: Defined Terms: value 1 is "SAT2"; the Defined Terms are PER, RG, CG, PPG, FC, PFF, PFP, SP, FS [MR Image; PS3.3 C.8.3.1 (MR Image Module Attributes)]
  warning     (0032,4000) Study Comments: Retired: a retired attribute (PS3.6); an instance made now does not use it [Retired; PS3.6]
…
Error: validate: examples_overlay.dcm: 2 warning(s)
$ echo $?
2
```

The exit status says the worst finding:

| Status | Meaning |
|---|---|
| 0 | No error or warning (findings not checked may be listed) |
| 1 | The file could not be checked: not readable, no SOP Class UID, or an IOD with no rules |
| 2 | Warnings, no error |
| 3 | Errors |

`--json` prints the report as JSON (`file`, `sopClassUID`, `iod`,
`iodSection`, `edition` and `findings`, each finding with the fields above in
lower case):

```console
$ go-dicom validate --json examples_overlay.dcm
{
  "file": "examples_overlay.dcm",
  "sopClassUID": "1.2.840.10008.5.1.4.1.1.4",
  "iod": "MR Image",
  "iodSection": "A.4",
  "edition": "2026d",
  "findings": [
    {
      "severity": "warning",
      "tag": "(0018,0022)",
      "path": "(0018,0022)",
      "name": "Scan Options",
      "module": "MR Image",
      "reference": "PS3.3 C.8.3.1 (MR Image Module Attributes)",
      "rule": "Defined Terms",
      "message": "value 1 is \"SAT2\"; the Defined Terms are PER, RG, CG, PPG, FC, PFF, PFP, SP, FS"
    },
…
```

The summary line goes to standard error, so standard output stays JSON.

## Limits and gotchas

- **Not checked is not passed.** Read the `NotChecked` findings, or at least
  count them; for pydicom's `CT_small.dcm` there are 22.
- **A script that gates on the exit status** sees more findings than before
  1.13: the checks beyond the tables are on by default. Leave one out with its
  flag (`-vr=false` and the others) rather than ignoring the status.
- **Only Storage SOP classes with an IOD in the tables** can be checked;
  another SOP class is an error, not an empty report.
- **The report is about the IOD, not the encoding.** A file that is
  truncated or has elements out of order may still validate; those are in the
  reader's `Truncated`, `Overrun` and `TagOrderViolations`
  ([Reading and writing](reading-and-writing.md#truncated-and-damaged-files)).
- **Pixel data is checked for presence and length**, not decoded.

## See also

- [Reading and writing](reading-and-writing.md): reading with `SkipBulkData`
- [Structured reports](structured-reports.md): the SR content tree
- [validate](https://pkg.go.dev/github.com/amrshadid/go-dicom/validate) on pkg.go.dev
- [CONFORMANCE.md §8.7](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#87-validation-against-the-iod)
