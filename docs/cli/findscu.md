# findscu

Sends a C-FIND query to a peer and prints each match: patients, studies,
series or instances from a Query/Retrieve SCP, or scheduled procedure steps
from a Modality Worklist SCP.

## When to use it

Use `findscu` to find what a PACS holds before retrieving it with
[movescu](movescu.md) or [getscu](getscu.md), to check that a study
arrived, or to see what a worklist server offers a modality.

It only queries; it retrieves nothing. Over HTTP the same job is
[qido](qido.md). For UPS worklists (Unified Procedure Step), use
[upsscu](upsscu.md) `-query`.

The closest tools are dcmtk's `findscu` and pynetdicom's `python -m
pynetdicom findscu`. Where dcmtk takes `-k` keys, this command has
`-patient-name`, `-patient-id` and `-key GGGG,EEEE[=value]`.

## Examples

### Find studies by patient name

```bash
go-dicom findscu -aec QRSCP -patient-name 'Compressed*' pacs:11112
```

```
Querying pacs:11112 (level: STUDY)

--- Result 1 ---
  Study Date                               20040119
  Query/Retrieve Level                     STUDY
  Patient's Name                           CompressedSamples^CT1
  Patient ID                               1CT1
  Study Instance UID                       1.3.6.1.4.1.5962.1.2.1.20040119072730.12322
…
Found 3 result(s)
```

The query always asks for Patient's Name, Patient ID, Study Instance UID and
Study Date. `*` and `?` are wildcards. No match prints `Found 0 result(s)`
and exits 0.

### Series of one study, with more keys

```bash
go-dicom findscu -aec QRSCP -level SERIES -key 0020,000D=1.3.6.1.4.1.5962.1.2.1.20040119072730.12322 -key 0008,0060 -key 0020,000E pacs:11112
```

```
Querying pacs:11112 (level: SERIES)

--- Result 1 ---
  Study Date                               20040119
  Query/Retrieve Level                     SERIES
  Modality                                 CT
  Patient's Name                           CompressedSamples^CT1
  Patient ID                               1CT1
  Study Instance UID                       1.3.6.1.4.1.5962.1.2.1.20040119072730.12322
  Series Instance UID                      1.3.6.1.4.1.5962.1.3.1.1.20040119072730.12322

Found 1 result(s)
```

`-key GGGG,EEEE=value` matches on a value; `-key GGGG,EEEE` with no value
asks for the attribute without matching on it. `-level` is `PATIENT`,
`STUDY` (default), `SERIES` or `IMAGE`.

### A date range

```bash
go-dicom findscu -aec QRSCP -key 0008,0020=20040801-20041231 pacs:11112
```

```
…
Found 2 result(s)
```

### A modality worklist

```bash
go-dicom findscu -aec WLMSCP -worklist -modality MR -date 20261204 ris:11112
```

```
Querying ris:11112 (Modality Worklist)

--- Result 1 ---
  Accession Number                         ACC1001
  Referring Physician's Name
  Patient's Name                           Roe^Richard
  Patient ID                               PID1001
…
  Scheduled Procedure Step Sequence
    Item 1
      Modality                                 MR
      Scheduled Station AE Title               MR01
      Scheduled Procedure Step Start Date      20261204
      Scheduled Procedure Step Start Time      090000
…
  Requested Procedure ID                   RP1001

Found 1 result(s)
```

`-worklist` asks for the keys a modality needs: the patient, the order, the
requested procedure and the Scheduled Procedure Step Sequence. `-modality`,
`-date` (`YYYYMMDD`, a range, or `today`) and `-station-aet` match inside the
scheduled step and need `-worklist`; `-level` is refused with it, since
Basic Worklist has no levels.

### Another information model

```bash
go-dicom findscu -aec QRSCP -sop-class 1.2.840.10008.5.1.4.1.2.1.1 pacs:11112
```

By default the command uses whichever of Patient Root, Study Root,
Patient/Study Only or Modality Worklist the peer accepts. `-sop-class` names
one by UID, and `-model` by name:

```bash
go-dicom findscu -aec QRSCP -model hanging-protocol -key 0072,0002=CHEST* -key 0008,0018 pacs:11112
```

`-model` takes `patient`, `study`, `patient-study-only`, `worklist`,
`ups-pull`, `ups-watch`, `ups-query`, `hanging-protocol`, `color-palette`,
`generic-implant-template`, `implant-assembly-template`,
`implant-template-group`, `defined-procedure-protocol` and
`protocol-approval`. The non-patient and UPS models have no Query/Retrieve
Level and none of the patient keys, so name what to match and return with
`-key`. `composite-instance-root` and `without-bulk-data` have no C-FIND:
they are retrieval models, for [getscu](getscu.md) and [movescu](movescu.md).

### The Classic or Enhanced view

```bash
go-dicom findscu -aec QRSCP -level IMAGE -view enhanced -key 0020,000D=1.2.3.4 -key 0008,0016 pacs:11112
```

`-view classic` or `-view enhanced` asks the archive for its CT, MR and PET
images as Classic single-frame images or as enhanced multi-frame ones (the
Query/Retrieve View, PS3.4 C.4.1.2.2.2): it proposes Enhanced Multi-Frame
Image Conversion and, when the peer agrees, names the view in the query. A
peer that does not agree fails the command:
`the peer did not agree to Enhanced Multi-Frame Image Conversion`. The view
applies to Patient Root, Study Root and Patient/Study Only. Retrieve what it
finds with the same `-view` on [getscu](getscu.md) or [movescu](movescu.md).

## Notes

- `-user`, `-password`, `-jwt` and `-pos-response` present a user identity
  to the peer, as for [echoscu](echoscu.md#as-a-user).
- Exit status is 0 when the query completed (whatever it found), 1 when the
  association or the query failed.
- Values are printed as the peer sent them, padding included.
- `-timeout` (seconds, default 30) bounds the whole query. `-events` records
  the association ([Events](../events.md)); the `-tls…` options are those of
  [echoscu](echoscu.md).
- How a go-dicom server matches is in [CONFORMANCE.md, Matching in the archive](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#27-matching-in-the-archive).

## See also

- [movescu](movescu.md), [getscu](getscu.md), [qrscp](qrscp.md), [wlmscp](wlmscp.md), [qido](qido.md)
- [Query and retrieve](../guides/query-retrieve.md)
- [Workflow services](../guides/workflow-services.md)
- [Networking with an SCU](../guides/network-scu.md)
- [Examples](../examples.md)
