# validate

Checks a DICOM file against what its SOP class requires: the IOD's modules
and their attributes, as PS3.3 lists them, and prints each finding as an
error, a warning, or "not checked".

## When to use it

Use `validate` on a file you wrote, or one a device sent, to find missing
Type 1 and Type 2 attributes, values outside Enumerated Values or Defined
Terms, a wrong value multiplicity, sequences with the wrong number of items,
and, for enhanced multi-frame images, functional group macros that are
missing or misplaced. The rules are generated from the standard; the
edition is printed with each result.

It does not check context groups (PS3.16), rules that tie one attribute to
another, attributes the IOD does not name, or the bytes of Pixel Data (only
its presence and length). A condition PS3.3 states in prose is reported as
"not checked", never as passed.

dcmtk has no such tool; the closest is `dciodvfy` from dicom3tools.

## Examples

### A clean file

```bash
go-dicom validate ct.dcm
```

```
ct.dcm: 1.2.840.10008.5.1.4.1.1.2, checked as the CT Image IOD (PS3.3 A.3, 2026d)
  not checked Single-Frame CT Series: Usage C: absent; whether it is required was not checked: Required if the SOP Class UID of this instance is 1.2.840.10008.5.1.4.1.1.2.3 (CT Image Storage - For Processing). May be present otherwise. [Single-Frame CT Series; PS3.3 A.3 Table A.3-1]
  …
0 error(s), 0 warning(s), 34 not checked
```

Exit status 0: no error and no warning. The "not checked" lines are the
conditions a person has to judge.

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
2 error(s), 0 warning(s), 34 not checked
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
  warning     (0018,5100) Patient Position: Defined Terms: the value is "SIDEWAYS"; the Defined Terms are HFP, HFS, HFDR, … [General Series; PS3.3 C.7.3.1.1.2]
Error: validate: odd2.dcm: 1 warning(s)
```

A value outside Enumerated Values is an error; one outside Defined Terms is a
warning (exit status 2), since Defined Terms may be extended.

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
    …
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

## Notes

> [!TIP]
> In a script, send standard output to `/dev/null` and read the exit status:
> `go-dicom validate broken.dcm > /dev/null || echo "needs a look"`.

- Exit status: 0 no error or warning, 1 the file could not be checked (not
  DICOM, or no SOP Class UID), 2 warnings and no error, 3 errors.
- Each module the IOD makes Mandatory, or that is present, is checked. A
  Type 1C or 2C attribute or a Conditional module whose condition PS3.3
  states in a fixed form naming one attribute is evaluated, both ways.
- Each overlay group (6000 to 601E) is checked against the Overlay Plane
  module on its own.
- See [CONFORMANCE.md, Validation against the IOD](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#87-validation-against-the-iod).

## See also

- [modify](modify.md), [show](show.md), [sr](sr.md)
- [Validation](../guides/validation.md)
- [Examples](../examples.md)
