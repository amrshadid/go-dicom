# validate

Checks a DICOM file against what its SOP class requires: the IOD's modules
and their attributes, as PS3.3 lists them, and beyond them the form of every
value, coded values, the rules that tie one attribute to another, retired
attributes and private elements. It prints each finding as an error, a
warning, or "not checked".

## When to use it

Use `validate` on a file you wrote, or one a device sent, to find missing
Type 1 and Type 2 attributes, values outside Enumerated Values or Defined
Terms, a wrong value multiplicity, sequences with the wrong number of items,
and, for enhanced multi-frame images, functional group macros that are
missing or misplaced. Beyond the module tables it finds values that break
their VR (a date written `1997.04.24`, a UID component with a leading zero),
codes outside their context group, Bits Stored above Bits Allocated, a file
meta that disagrees with the data set, LUT Data that does not match its
descriptor, retired attributes, and private elements without their creator.
The rules are generated from the standard; the edition is printed with each
result.

It does not check the bytes of Pixel Data (only its presence and length),
whether the instances a reference names exist, or whether an arc of a UID
under joint-iso-itu-t is allocated. A condition PS3.3 states in prose is reported as "not checked",
never as passed.

dcmtk has no such tool; the closest is `dciodvfy` from dicom3tools, which
this command is compared with in continuous integration (see
[the comparison](#compared-with-dciodvfy) below).

## Examples

### A clean file

```bash
go-dicom validate ct.dcm
```

```
ct.dcm: 1.2.840.10008.5.1.4.1.1.2, checked as the CT Image IOD (PS3.3 A.3, 2026d)
  not checked (0008,0053) Query/Retrieve View: Type 1C: absent; whether it is required was not checked: Required if the Instance has ever been converted from its source form as the result of a C-MOVE operation with a specific view. [SOP Common; PS3.3 C.12.1 (SOP Common Module Attributes)]
  not checked (0010,0035) Patient's Alternative Calendar: Type 1C: absent; whether it is required was not checked: Required if either Patient's Birth Date in Alternative Calendar (0010,0033) or Patient's Alternative Death Date in Calendar (0010,0034) is present. [Patient; PS3.3 C.7.1.1 (Patient Module Attributes)]
  …
0 error(s), 0 warning(s), 22 not checked
```

Exit status 0: no error and no warning. The "not checked" lines are the
conditions a person has to judge. `ct.dcm` is pydicom's `CT_small.dcm`.

### Missing attributes

```bash
go-dicom modify -delete Modality -delete StudyDate ct.dcm broken.dcm
go-dicom validate broken.dcm
```

```
broken.dcm: 1.2.840.10008.5.1.4.1.1.2, checked as the CT Image IOD (PS3.3 A.3, 2026d)
  error       (0008,0020) Study Date: Type 2: absent; a Type 2 attribute is required [General Study; PS3.3 C.7.2.1 (General Study Module Attributes)]
  error       (0008,0060) Modality: Type 1: absent; a Type 1 attribute is required [General Series; PS3.3 C.7.3.1 (General Series Module Attributes)]
  …
2 error(s), 0 warning(s), 22 not checked
Error: validate: broken.dcm: 2 error(s), 0 warning(s)
```

Exit status 3. Each finding names the attribute, the rule it breaks, and the
module and PS3.3 section it comes from.

### Enumerated Values and Defined Terms

```bash
go-dicom validate odd.dcm
```

```
  error       (0010,0040) Patient's Sex: Enumerated Values: the value is "X"; the Enumerated Values are M, F, O [Patient; PS3.3 C.7.1.1 (Patient Module Attributes)]
```

```bash
go-dicom validate odd2.dcm
```

```
  warning     (0018,5100) Patient Position: Defined Terms: the value is "SIDEWAYS"; the Defined Terms are HFP, HFS, HFDR, HFDL, HFV, HFI, FFDR, FFDL, FFP, FFS, FFV, FFI, LFP, LFS, LFDR, LFDL, RFP, RFS, RFDR, RFDL, AFP, AFS, AFDR, AFDL, PFP, PFS, PFDR, PFDL [General Series; PS3.3 C.7.3.1.1.2]
Error: validate: odd2.dcm: 1 warning(s)
```

A value outside Enumerated Values is an error; one outside Defined Terms is a
warning (exit status 2), since Defined Terms may be extended.

### Beyond the module tables

```bash
go-dicom validate rtdose.dcm
```

```
rtdose.dcm: 1.2.840.10008.5.1.4.1.1.481.2, checked as the RT Dose IOD (PS3.3 A.18, 2026d)
  error       (0002,0003) Media Storage SOP Instance UID: Consistency: 1.2.999.999.99.9.9999.9999.20030818153516, and SOP Instance UID (0008,0018) in the data set is 1.9.999.999.99.9.9999.9999.20030818153516 [Consistency; PS3.10 7.1]
  error       (0008,0018) SOP Instance UID: Value Representation: VR UI: value 1: "1.9.999.999.99.9.9999.9999.20030818153516" is not under a root of ISO/IEC 9834-1: the first arc is 0, 1 or 2, below 0 the second is 0 to 5 or 9, and below 1 it is 0 to 3 (PS3.5 9.1, ITU-T X.660 Annex A) [Value Representation; PS3.5 Table 6.2-1]
  error       (0008,1070) Operators' Name: Type 2: absent; a Type 2 attribute is required [RT Series; PS3.3 C.8.8.1 (RT Series Module Attributes)]
  error       (300C,0002)[1] (0008,1155) Referenced SOP Instance UID: Value Representation: VR UI: value 1: "1.2.123.456.78.9.0123.4567.89012345678901" is not in the format of VR UI (PS3.5 Table 6.2-1) [Value Representation; PS3.5 Table 6.2-1]
  …
4 error(s), 0 warning(s), 32 not checked
Error: validate: rtdose.dcm: 4 error(s), 0 warning(s)
```

pydicom's `rtdose.dcm` names one SOP Instance UID in its file meta and
another in its data set (PS3.10 7.1). The one in the data set starts `1.9`,
and below the arc 1 (iso) only 0 to 3 exist; and it references a UID with a
component that starts with a zero, which PS3.5 9.1 does not allow. The rule of such a
finding is the name of its check (`Consistency`, `Value Representation`), and
its reference is the section of the standard.

### A video

For an MPEG-2, H.264 or HEVC file, `validate` checks the attributes its
transfer syntax fixes (PS3.5 8.2.5 to 8.2.11: YBR_PARTIAL_420 and 3
samples, 8 bits or 10 for Main 10, no Pixel Aspect Ratio, Stereo Pairs
Present for the 3D and stereo syntaxes, the sizes of MP@HL and Table 8-4)
and reads the stream to check Rows, Columns, Number of Frames, Bits Stored,
Frame Time and Cine Rate against it, and its profile, level, chroma format
and container against the syntax. Each finding has a code:

```
  error       (0028,0010) Rows: Video (video-rows-mismatch): Rows is 52; the stream's pictures are 48 high [Video; PS3.5 8.2.7]
```

The standard asks the attributes to agree with the stream, and says the
stream rules when they do not; these are findings, and nothing refuses such
a file. `-video=false` leaves them out.

### Private elements and retired attributes

```bash
go-dicom validate ecg.dcm
```

```
ecg.dcm: 1.2.840.10008.5.1.4.1.1.9.1.1, checked as the 12-Lead ECG IOD (PS3.3 A.34.3, 2026d)
  error       (7001,1131) Private: Private Data Elements: a private data element without its Private Creator (7001,0011) [Private Data Elements; PS3.5 7.8.1]
  error       (7001,1132) Private: Private Data Elements: a private data element without its Private Creator (7001,0011) [Private Data Elements; PS3.5 7.8.1]
  error       (7001,1153) Private: Private Data Elements: a private data element without its Private Creator (7001,0011) [Private Data Elements; PS3.5 7.8.1]
  warning     (0010,1000) Other Patient IDs: Retired: a retired attribute (PS3.6); an instance made now does not use it [Retired; PS3.6]
  warning     (0032,1030) Reason for Study: Retired: a retired attribute (PS3.6); an instance made now does not use it [Retired; PS3.6]
  …
Error: validate: ecg.dcm: 3 error(s), 2 warning(s)
```

pydicom's `waveform_ecg.dcm` holds elements of the private block
(7001,11xx) with no Private Creator (7001,0011) to say whose they are. A check
can be left out:

```bash
go-dicom validate -private=false ecg.dcm
```

```
ecg.dcm: 1.2.840.10008.5.1.4.1.1.9.1.1, checked as the 12-Lead ECG IOD (PS3.3 A.34.3, 2026d)
  warning     (0010,1000) Other Patient IDs: Retired: a retired attribute (PS3.6); an instance made now does not use it [Retired; PS3.6]
  warning     (0032,1030) Reason for Study: Retired: a retired attribute (PS3.6); an instance made now does not use it [Retired; PS3.6]
  …
Error: validate: ecg.dcm: 2 warning(s)
```

### How much of PS3.3 is evaluated

```bash
go-dicom validate -coverage
```

```
Conditions of PS3.3 2026d evaluated:
  Type 1C and 2C attributes     1426 of 1891 (75%), 160 of them by its own presence
  Conditional modules            233 of  323 (72%), 188 of them by its own presence
  Conditional functional groups  108 of  171 (63%), 32 of them by its own presence
A condition decided by its own presence asks about something only the module, macro or attribute
records ("Required if cardiac synchronization was applied"): it is neither required nor forbidden.
```

The rest of the conditions are prose, and are reported as not checked.

### As JSON

```bash
go-dicom validate --json broken.dcm
```

```json
{
  "file": "broken.dcm",
  "sopClassUID": "1.2.840.10008.5.1.4.1.1.2",
  "iod": "CT Image",
  "iodSection": "A.3",
  "edition": "2026d",
  "findings": [
    {
      "severity": "error",
      "tag": "(0008,0020)",
      "path": "(0008,0020)",
      "name": "Study Date",
      "module": "General Study",
      "reference": "PS3.3 C.7.2.1 (General Study Module Attributes)",
      "rule": "Type 2",
      "message": "absent; a Type 2 attribute is required"
    },
    …
  ],
  "counts": { … }
}
```

`severity` is `error`, `warning` or `not checked`; `path` locates the
attribute, into sequences.

## What is checked

Each module the IOD makes Mandatory, or that is present, attribute by
attribute against its table, into sequences: Type 1 present with a value, Type
2 present, the value multiplicity of PS3.6, Enumerated Values and Defined
Terms, and item counts. A Type 1C or 2C attribute or a Conditional module
whose condition PS3.3 states in a fixed form is evaluated, both ways: absent
where it is required, and present where it shall not be. An enhanced
multi-frame image's functional group macros are checked against the IOD's
Functional Group Macros table, and each overlay group (6000 to 601E) against
the Overlay Plane module on its own.

Beyond the module tables, each on unless its flag turns it off:

| Check | Flag | What it reports |
|---|---|---|
| Value Representation | `-vr=false` | The form of every value, at any depth: its characters, length, date, time, number and UID syntax, PN groups and components, padding (PS3.5 6.2); a UID under iso or itu-t whose second arc ITU-T X.660 Annex A does not assign; the values of the file meta too. An error. |
| Context Group | `-cid=false` | A code not in the context group PS3.3 names for the attribute (PS3.16); a deprecated coding scheme such as SRT. An error for a non-extensible group the attribute is defined by, a warning otherwise. |
| Consistency | `-consistency=false` | Bits Allocated, Bits Stored and High Bit; Samples per Pixel for the Photometric Interpretation; the length of native Pixel Data; the Basic Offset Table; the file meta against the data set, and each meta element against PS3.10 Table 7.1-1 (its group length among them); one UID for two things; LUT Data against its LUT Descriptor (PS3.3 C.11); a Referenced Frame Number of an instance whose IOD is not multi-frame; a Referenced Series Sequence that references no instance (PS3.3 C.12.2). An error. |
| Retired | `-retired=false` | An attribute PS3.6 retires, and a Group Length in a data set (PS3.5 7.2). A warning. |
| Private Data Elements | `-private=false` | A private element without the Private Creator of its block; a Private Creator that is empty, not LO, of more than one value, or repeated in its group (PS3.5 7.8.1). An error. |
| Not in IOD | `-not-in-iod` | A standard attribute no module of the IOD names. A warning, off unless asked for. |

## What is not checked

- A condition PS3.3 states in prose ("Required if contrast media was used"):
  reported as not checked, with the condition as PS3.3 states it.
  `-coverage` says how many are evaluated.
- The bytes of Pixel Data and other bulk values; their presence and length are
  checked.
- Whether the instances a reference names exist, and whether an arc of
  joint-iso-itu-t (2), or an arc below the second, is allocated: that needs
  the OID registry. Under iso (1) the second arc is held to 0 to 3, and under
  itu-t (0) to 0 to 5 or 9.
- The functional groups of Enhanced MR Color Image, whose Functional Group
  Macros table is not its own, and SR content trees nested deeper than twelve
  levels of one table; both are reported as not checked.

## Compared with dciodvfy

Over 169 files (pydicom's test corpus and this repository's test data),
`validate` and dciodvfy are run side by side in continuous integration, and
every error one reports and the other does not is explained: none is
`validate` wrong; the rest are differences of policy or dciodvfy errors
(each with the section of the standard).
The table of what each reports is in
[CONFORMANCE.md, Validation against the IOD](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#87-validation-against-the-iod).

## Notes

> [!TIP]
> In a script, send standard output to `/dev/null` and read the exit status:
> `go-dicom validate broken.dcm > /dev/null || echo "needs a look"`.

- Exit status: 0 no error or warning, 1 the file could not be checked (not
  DICOM, or no SOP Class UID), 2 warnings and no error, 3 errors.
- A file that passed before can report errors or warnings now that the checks
  beyond the module tables are made, and its exit status changes with them. A
  script that gates on the exit status can leave a check out with its flag.
- The checks of the file meta need a file: `validate` reads the file's meta
  group and compares it with the data set.
- `-coverage` takes no file; it prints the counts and exits 0.

## See also

- [modify](modify.md), [show](show.md), [sr](sr.md)
- [Validation](../guides/validation.md)
- [validate](../packages/validate.md) package
- [Examples](../examples.md)
