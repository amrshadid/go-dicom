# commitscu

Asks a peer, with Storage Commitment (N-ACTION), to take responsibility for
instances you sent it, and with `-wait` receives the answer (N-EVENT-REPORT)
on the same association: which instances are committed and which failed.

## When to use it

Use `commitscu` after [storescu](storescu.md), before deleting the local
copies: a C-STORE success says the peer received an instance, a commitment
says it keeps it. Modalities do this before they clear their disks.

It names instances by SOP Class UID and SOP Instance UID; it sends no files.
With `-wait` it receives the result on its own association; with `-port` it
also listens, as its `-aet` title, for a peer that reports on a second
association it opens back, and takes the result from whichever comes first.

dcmtk has no stand-alone storage commitment tool; pynetdicom does it in a
script with `send_n_action`.

```mermaid
sequenceDiagram
    participant C as commitscu
    participant P as Peer (Storage Commitment SCP)
    C->>P: N-ACTION-RQ, Transaction UID, Referenced SOP Sequence
    P-->>C: N-ACTION-RSP Success (request accepted)
    alt -wait, same association
        P->>C: N-EVENT-REPORT-RQ, committed and failed instances
        C-->>P: N-EVENT-REPORT-RSP
    else -port, second association
        P->>C: opens an association back to the requestor's AE title
        P->>C: N-EVENT-REPORT-RQ
        C-->>P: N-EVENT-REPORT-RSP
    end
```

## Examples

### Commit one instance and wait for the result

```bash
go-dicom commitscu -aec QRSCP -wait -instance 1.2.840.10008.5.1.4.1.1.2:1.3.6.1.4.1.5962.1.1.1.1.1.20040119072730.12322 pacs:11112
```

```
Requesting Association with pacs:11112 (AE: QRSCP)
Association accepted
N-ACTION accepted (status 0x0000), transaction 2.25.72476684535058411742724187949748159949
Requested commitment for 1 instance(s)

Result for transaction 2.25.72476684535058411742724187949748159949
  committed: 1.3.6.1.4.1.5962.1.1.1.1.1.20040119072730.12322
```

`-instance` is `sopClassUID:sopInstanceUID`, repeated for each instance.
Read both from the files with
`go-dicom show file.dcm::SOPClassUID` and `::SOPInstanceUID`.

### An instance the peer does not hold

```bash
go-dicom commitscu -aec QRSCP -wait -instance 1.2.840.10008.5.1.4.1.1.2:1.3.6.1.4.1.5962.1.1.1.1.1.20040119072730.12322 -instance 1.2.840.10008.5.1.4.1.1.4:1.2.3.4.5 -transaction 1.2.826.0.1.3680043.10.511.77 pacs:11112
```

```
…
Result for transaction 1.2.826.0.1.3680043.10.511.77
  committed: 1.3.6.1.4.1.5962.1.1.1.1.1.20040119072730.12322
  FAILED:    1.2.3.4.5 (reason 0x0112)
Error: 1 instance(s) were not committed
```

Exit status 1. The reason is a Failure Reason of PS3.3 C.14.1.1: 0112 no
such object instance, 0119 class/instance conflict, 0110 processing failure.
`-transaction` sets the Transaction UID; without it one is generated.

### A peer that reports on an association of its own

```bash
go-dicom commitscu -aet MODALITY -aec ARCHIVE -port 11113 -instance 1.2.840.10008.5.1.4.1.1.2:1.3.6.1.4.1.5962.1.1.1.1.1.20040119072730.12322 pacs:11112
```

```
Listening on [::]:11113 as MODALITY for the result
Requesting Association with pacs:11112 (AE: ARCHIVE)
Association accepted
N-ACTION accepted (status 0x0000), transaction 2.25.31771276457412440185329316290637014217
Requested commitment for 1 instance(s)

Result for transaction 2.25.31771276457412440185329316290637014217
  committed: 1.3.6.1.4.1.5962.1.1.1.1.1.20040119072730.12322
```

The peer must know `MODALITY` at this host and port. The listener takes
only Storage Commitment reports, and only until the result for this
transaction arrives or `-timeout` passes. With `-tls` it serves TLS too,
which needs `-tls-cert` and `-tls-key`.

### Request only

```bash
go-dicom commitscu -aec QRSCP -instance 1.2.840.10008.5.1.4.1.1.2:1.3.6.1.4.1.5962.1.1.1.1.1.20040119072730.12322 pacs:11112
```

```
…
N-ACTION accepted (status 0x0000), transaction 2.25.125638844098516347986487787840692619253
Requested commitment for 1 instance(s)
The result arrives as an N-EVENT-REPORT; use -wait to receive it here,
or run a server to receive it on a separate association.
```

> [!IMPORTANT]
> Without `-wait`, exit status 0 means only that the request was accepted,
> not that anything was committed.

## Notes

- `-user`, `-password`, `-jwt` and `-pos-response` present a user identity
  to the peer, as for [echoscu](echoscu.md#as-a-user).
- Exit status: 0 when every instance was committed (or, without `-wait`,
  when the request was accepted); 1 when any failed, the request was
  refused, or the association failed.
- At least one `-instance` is required.
- [qrscp](qrscp.md) answers on the same association, and commits an
  instance only if it holds it under the SOP class named and its file is on
  disk. Without `-wait` its report has nowhere to go: it logs
  `failed to report storage commitment … peer released association`.
- `-timeout` is in seconds (default 30). The `-tls…` options are those of
  [echoscu](echoscu.md); `-events` records the association
  ([Events](../events.md)).
- See [CONFORMANCE.md, Storage commitment](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#26-storage-commitment).

## See also

- [storescu](storescu.md), [qrscp](qrscp.md), [mppsscu](mppsscu.md)
- [Workflow services](../guides/workflow-services.md)
- [Networking with an SCU](../guides/network-scu.md)
- [Examples](../examples.md)
