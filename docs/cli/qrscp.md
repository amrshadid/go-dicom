# qrscp

Runs a small DICOM archive: it stores what it is sent (C-STORE), indexes it,
answers C-FIND, C-MOVE and C-GET against what it holds, commits instances
(Storage Commitment), and with `-web` serves the same store over DICOMweb.

## When to use it

Use `qrscp` as a test PACS for an SCU, a modality simulator or a viewer; as
a local archive for a study set; or as the DICOMweb server behind
[qido](qido.md), [wado](wado.md) and [stow](stow.md). It needs no
configuration file: point `-output` at a directory, name the C-MOVE
destinations with `-move-dest`, and it runs.

It is one process with one store on disk. It keeps instances as the bytes
they arrived as, in the transfer syntax they were sent in, sends those bytes
back for a C-GET or C-MOVE (it re-encodes only for a peer that accepts none
of an instance's own syntax, or a DICOMweb client that asks for another),
does not route, has no web viewer, and does not serve Modality
Worklist (use [wlmscp](wlmscp.md)), MPPS or UPS.

The closest tools are dcmtk's `dcmqrscp` (which needs `dcmqrscp.cfg`) and
pynetdicom's `qrscp` application.

```mermaid
flowchart LR
    SCU["storescu / modality"] -- C-STORE --> Q[qrscp]
    F["findscu"] -- C-FIND --> Q
    G["getscu"] -- "C-GET (same association)" --> Q
    M["movescu"] -- "C-MOVE, dest DEST" --> Q
    Q -- "C-STORE to DEST=host:port" --> D["storescp -aet DEST"]
    W["qido / wado / stow"] -- "HTTP /dicom-web" --> Q
    Q --- S[("-output directory + index")]
```

## Examples

### Run an archive

```bash
go-dicom qrscp -port 11112 -output archive -move-dest DEST=workstation:11113 -web 8080 -allow 127.0.0.1,::1
```

```
Starting DICOM Query/Retrieve SCP
  AE Title:  QRSCP
  Port:      11112
  Storage:   archive
  Allow:     addresses 127.0.0.1/32, ::1/128
  Indexed:   0 instance(s) already present
  Services:  Verification, Storage, Query/Retrieve, Storage Commitment
  SOP Classes: 203
  DICOMweb:  http://127.0.0.1:8080/dicom-web
  WADO-URI:  http://127.0.0.1:8080/wado
Listening for associations... (Ctrl+C to stop)
```

Callers use the called AE title `QRSCP` unless `-aet` sets another, or
several (`-aet ARCHIVE,ARCHIVE_QR`), each answered on the one port. A
C-MOVE's sub-operations call the destination under the title the C-MOVE
was asked of, so a destination that admits `ARCHIVE_QR` admits them.
`-move-dest` maps each C-MOVE destination's AE title to its host and port,
comma separated; a destination not listed is refused with A801. `-allow`
admits only the callers listed, here this machine; it works as for
[storescp](storescp.md), with `-allow-file` for a list in a file.
`-access access.json` grants services per caller instead: queries and
retrieves to the workstations, storage to the modalities, and for each
caller the C-MOVE destinations it may name (its own title unless a rule
lists more; any other is answered A801, as an unknown one is). See
[Access control](../guides/access-control.md).

### Fill it, then query it

```bash
go-dicom storescu -aec QRSCP pacs:11112 ct.dcm mr.dcm report.dcm j2k.dcm
```

The archive prints each instance as it stores it:

```
  Stored: 1.3.6.1.4.1.5962.1.1.1.1.1.20040119072730.12322 -> 1.3.6.1.4.1.5962.1.2.1.20040119072730.12322/1.3.6.1.4.1.5962.1.3.1.1.20040119072730.12322/1.3.6.1.4.1.5962.1.1.1.1.1.20040119072730.12322.dcm
…
```

Files are kept as `study/series/instance.dcm` under `-output`, as they
arrived (compressed or not), with an index beside them (`index.json`,
`index.log`). On the next start the index is read back
(`Indexed: 6 instance(s) already present`).

```bash
go-dicom findscu -aec QRSCP -patient-name 'Compressed*' pacs:11112
go-dicom movescu -aec QRSCP -dest DEST -study 1.3.6.1.4.1.5962.1.2.1.20040119072730.12322 pacs:11112
go-dicom getscu -aec QRSCP -study 1.3.6.1.4.1.5962.1.2.1.20040119072730.12322 -output retrieved pacs:11112
go-dicom commitscu -aec QRSCP -wait -instance 1.2.840.10008.5.1.4.1.1.2:1.3.6.1.4.1.5962.1.1.1.1.1.20040119072730.12322 pacs:11112
```

Each of these is shown with its output on its own page.

### DICOMweb with a token

```bash
DICOMWEB_TOKEN=s3cret go-dicom qrscp -port 11112 -output archive -move-dest DEST=workstation:11113 -web 8080 -allow 127.0.0.1,::1
```

```
…
  DICOMweb:  http://127.0.0.1:8080/dicom-web (bearer token required)
  WADO-URI:  http://127.0.0.1:8080/wado (bearer token required)
```

A request without the token is answered 401. `-web 8080` (a port alone)
listens on this machine only, and without a token answers only requests
addressed to `localhost` or a loopback address (403 otherwise), so a web
page cannot reach it by pointing its own name at 127.0.0.1 (DNS
rebinding); `-web host:port` listens beyond it and needs a token. `DICOMWEB_TOKEN` keeps the token out of the process list, where
`-web-token` would show it.

A DICOMweb request the archive could not answer is printed as `-> 500`,
and the client is told only that it failed. Why goes to the command's log
on standard error (errors are shown unless `GODICOM_LOG` sets another
level), with the request's path and not its query: an instance file
that could not be opened, a store that could not keep an instance.

## Notes

- Matching follows PS3.4 C.2.2; where the standard leaves a choice (case
  of names, accents, character sets), see
  [CONFORMANCE.md, Matching in the archive](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#27-matching-in-the-archive).
- A peer that proposes extended negotiation gets relational queries and
  retrieval, combined date and time, fuzzy names, timezone adjustment,
  Enhanced Multi-Frame Image Conversion, empty value and multiple value
  matching agreed, and each applied on that association. Under the
  conversion, a query or retrieval naming Query/Retrieve View `CLASSIC` or
  `ENHANCED` is answered from the archive's enhanced CT, MR and PET images as
  Classic images, or its Classic ones as Legacy Converted Enhanced images,
  with the instances that refer to them updated (PS3.4 C.3.5). The view is
  made from the instances' headers, at most 2000 instances and 256 MiB of
  headers for one request (`-view-instances` and `-view-cache-bytes`; `-1`
  for no limit); a request naming no Patient ID or Study Instance
  UID over a larger archive is refused, A700 for C-FIND and A701 for C-MOVE
  and C-GET. A query or retrieval at a level its model lacks (PATIENT on
  Study Root) is answered A900; under relational queries a key below the
  query level comes back with no value. The DICOMweb side applies `fuzzymatching`,
  `emptyvaluematching` and `multiplevaluematching`.
- Every storage class is accepted, the retired ones (Ultrasound Image
  Storage (Retired) and the like) included. `-accept-unknown-classes` also
  accepts, for C-STORE only, a private class or one of a later edition, and
  `-accept-unknown-syntaxes` a transfer syntax qrscp does not list, a
  private one included (see [storescp](storescp.md#keep-classes-and-syntaxes-it-does-not-know)).
  Any other request on such a context is answered 0211H. An instance whose
  data set qrscp cannot read, in a private syntax, is kept and indexed by
  the SOP Class and Instance UIDs of its C-STORE alone: a C-GET or C-MOVE
  by its SOP Instance UID retrieves it, a query by anything else does not
  find it, and it is sent only to a peer that accepts its own syntax.
- A data set whose own SOP Class or Instance UID is not the one its C-STORE
  names is refused with A900, as dcmtk's `storescp` refuses it.
- Storage Commitment is answered on the same association; an instance is
  committed only if the store holds it under the SOP class named and its
  file is on disk. See [Storage commitment](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#26-storage-commitment).
  The DICOMweb side answers the same question at
  `/dicom-web/commitment-requests/{TransactionUID}` (PS3.18 13), each
  result kept for 24 hours.
- `-max-ops` lets one association run several C-FIND, C-MOVE and C-ECHO
  operations at once (default 1); C-GET always runs alone.
- With `-tls`, `-tls-outbound` makes the C-MOVE and commitment associations
  qrscp opens use TLS too.
- The DIMSE port listens on every interface of the machine, or on one
  address with `-bind`. The server runs
  until interrupted (Ctrl+C or SIGTERM). On the first signal it
  stops taking associations and lets those in an operation finish (up to
  30 seconds; a second signal ends them at once), as `network.SCP.Shutdown` does.
  Beyond the loopback it needs
  `-allow`, `-access`, `-tls` or `-allow-any` to start, as
  [storescp](storescp.md#refuses-to-start-open) does.
- `-max-associations`, `-max-dataset-size` and `-write-timeout` bound it as
  they bound [storescp](storescp.md).
- What the DICOMweb side serves: [CONFORMANCE.md, DICOMweb](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#41-dicomweb).

## See also

- [storescu](storescu.md), [findscu](findscu.md), [movescu](movescu.md), [getscu](getscu.md), [commitscu](commitscu.md)
- [qido](qido.md), [wado](wado.md), [stow](stow.md), [storescp](storescp.md)
- [Running an SCP](../guides/network-scp.md)
- [Query and retrieve](../guides/query-retrieve.md)
- [DICOMweb server](../guides/dicomweb-server.md)
- [TLS and security](../guides/tls-and-security.md)
- [Examples](../examples.md)
