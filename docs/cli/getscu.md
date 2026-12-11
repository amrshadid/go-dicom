# getscu

Retrieves a study or a series from a Query/Retrieve SCP with C-GET, and
writes each instance it receives to a directory as `<SOP Instance UID>.dcm`.
The instances come back on the same association.

## When to use it

Use `getscu` to fetch a study to this machine when the PACS has no entry
for you as a move destination, or a firewall keeps it from connecting back:
C-GET needs only the one connection you open. The PACS must support C-GET,
which not every one does; if it does not, use [movescu](movescu.md) with a
[storescp](storescp.md) running here.

Find the UIDs first with [findscu](findscu.md). Over HTTP the job is
[wado](wado.md).

The closest tools are dcmtk's `getscu` and pynetdicom's `python -m
pynetdicom getscu`.

```mermaid
sequenceDiagram
    participant G as getscu
    participant Q as Q/R SCP (PACS)
    G->>Q: A-ASSOCIATE-RQ, Q/R GET and storage classes (SCP role)
    G->>Q: C-GET-RQ, Study Instance UID
    Q->>G: C-STORE-RQ for each instance, same association
    G-->>Q: C-STORE-RSP
    Q-->>G: C-GET-RSP Success
```

## Examples

### Retrieve a study

```bash
go-dicom getscu -aec QRSCP -study 1.3.6.1.4.1.5962.1.2.1.20040119072730.12322 -output retrieved pacs:11112
```

```
C-GET from pacs:11112 (level: STUDY)
Received: 1.3.6.1.4.1.5962.1.1.1.1.1.20040119072730.12322 -> retrieved/1.3.6.1.4.1.5962.1.1.1.1.1.20040119072730.12322.dcm
C-GET completed: 1 instance(s) retrieved to retrieved
```

The output directory is made if it is not there (default: the current
directory).

### Retrieve one series

```bash
go-dicom getscu -aec QRSCP -level SERIES -study 1.3.6.1.4.1.5962.1.2.4.20040826185059.5457 -series 1.3.6.1.4.1.5962.1.3.4.1.20040826185059.5457 -output retrieved pacs:11112
```

At `SERIES` level give both `-study` and `-series`.

### Another model, or some frames

```bash
go-dicom getscu -aec QRSCP -model hanging-protocol -instance 1.2.3.4 -output retrieved pacs:11112
go-dicom getscu -aec QRSCP -model composite-instance-root -instance 1.2.3.5 -frames 2,5 -output retrieved pacs:11112
go-dicom getscu -aec QRSCP -model without-bulk-data -instance 1.2.3.6 -output retrieved pacs:11112
```

`-model` retrieves on a model by name, in place of the first of Patient
Root, Study Root and Patient/Study Only the peer accepts: those three
(`patient`, `study`, `patient-study-only`, with `-level`, `-study` and
`-series` as usual), the non-patient models (`hanging-protocol`,
`color-palette`, `generic-implant-template`, `implant-assembly-template`,
`implant-template-group`, `defined-procedure-protocol`,
`protocol-approval`), `composite-instance-root` and `without-bulk-data`.
All but the first three name instances by SOP Instance UID: `-instance`,
several separated by commas. With `composite-instance-root`, `-frames`
asks for those frames of one multi-frame image, and the archive sends a new
instance holding them (PS3.4 Annex Y), with a new SOP Instance UID.
`without-bulk-data` gets the instances without their Pixel Data and other
bulk data (Annex Z).

### The Classic or Enhanced view

```bash
go-dicom getscu -aec QRSCP -view enhanced -study 1.2.3.4 -output retrieved pacs:11112
```

`-view` is that of [findscu](findscu.md#the-classic-or-enhanced-view): the
instances as the archive's Classic or Enhanced view presents them (PS3.4
C.4.3.2.2.2). With `-view enhanced` getscu also proposes the Legacy Converted
Enhanced CT, MR and PET classes, which that view sends.

### Nothing matched

```bash
go-dicom getscu -aec QRSCP -study 1.2.3.4 -output retrieved pacs:11112
```

```
C-GET from pacs:11112 (level: STUDY)
C-GET completed: 0 instance(s) retrieved to retrieved
```

Exit status 0: the count is the answer.

## Notes

- `-user`, `-password`, `-jwt` and `-pos-response` present a user identity
  to the peer, as for [echoscu](echoscu.md#as-a-user).
- `getscu` proposes the storage SOP classes of common images (CT, enhanced
  CT, MR, enhanced MR, ultrasound, secondary capture, CR, DX, XA). An
  instance of another class, a structured report for example, cannot be
  sent back to it, and the C-GET fails:
  `Error: C-GET failed: DIMSE error [GET_FAILED]: C-GET failed with status 0xA702 (status=0xA702)`.
  Retrieve such instances with [movescu](movescu.md) or [wado](wado.md).
- Exit status is 0 when the SCP reports Success, 1 on a failure status or a
  failed association.
- An instance received twice is written over.
- Each instance is written as the bytes the archive sent, never decoded,
  after File Meta Information made from its C-STORE, as
  [storescp](storescp.md) writes one: sequence length forms, private and UN
  elements and the character set stay as sent. It is in the transfer syntax
  of the context it arrived on, which the archive chose.
- `-timeout` is in seconds (default 120) and bounds the whole retrieval. The
  `-tls…` options are those of [echoscu](echoscu.md); `-events` records the
  association ([Events](../events.md)).
- See [CONFORMANCE.md, Retrieve responses and statuses](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#251-retrieve-responses-and-statuses).

## See also

- [findscu](findscu.md), [movescu](movescu.md), [qrscp](qrscp.md), [wado](wado.md)
- [Query and retrieve](../guides/query-retrieve.md)
- [Networking with an SCU](../guides/network-scu.md)
- [Examples](../examples.md)
