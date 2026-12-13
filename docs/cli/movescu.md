# movescu

Asks a Query/Retrieve SCP, with C-MOVE, to send a study or a series to a
destination AE title. The SCP opens its own association to that destination
and stores the instances there.

## When to use it

Use `movescu` to pull a study from a PACS to a workstation, a router or an
archive, or to have one PACS push a study to another. The destination must
be known to the SCP by AE title, with its host and port configured there;
`movescu` names it, it does not receive anything itself. To receive the
instances on the same association instead, with no configuration on the
PACS, use [getscu](getscu.md).

Find the Study or Series Instance UID first with [findscu](findscu.md).
Over HTTP the job is [wado](wado.md).

The closest tools are dcmtk's `movescu` (with `-aem`) and pynetdicom's
`python -m pynetdicom movescu`.

```mermaid
sequenceDiagram
    participant M as movescu
    participant Q as Q/R SCP (PACS)
    participant D as Move destination (DEST)
    M->>Q: C-MOVE-RQ, Move Destination DEST, Study Instance UID
    Q->>D: opens an association, C-STORE-RQ for each instance
    D-->>Q: C-STORE-RSP
    Q-->>M: C-MOVE-RSP Pending, then Success
```

## Examples

### Move a study to a destination

```bash
go-dicom storescp -port 11113 -bind 127.0.0.1 -aet DEST -output moved
```

```bash
go-dicom movescu -aec QRSCP -dest DEST -study 1.3.6.1.4.1.5962.1.2.1.20040119072730.12322 pacs:11112
```

```
Moving from pacs:11112 to DEST (level: STUDY)
C-MOVE completed: 1 instance(s) moved to DEST
```

On the destination:

```
Received: 1.3.6.1.4.1.5962.1.1.1.1.1.20040119072730.12322 (SOP Class: 1.2.840.10008.5.1.4.1.1.2) -> moved/1.3.6.1.4.1.5962.1.1.1.1.1.20040119072730.12322.dcm
```

The PACS must map `DEST` to the destination's host and port; for
[qrscp](qrscp.md) that is `-move-dest DEST=host:11113`.

### Move one series

```bash
go-dicom movescu -aec QRSCP -dest DEST -level SERIES -study 1.3.6.1.4.1.5962.1.2.4.20040826185059.5457 -series 1.3.6.1.4.1.5962.1.3.4.1.20040826185059.5457 pacs:11112
```

```
Moving from pacs:11112 to DEST (level: SERIES)
C-MOVE completed: 1 instance(s) moved to DEST
```

At `SERIES` level give both `-study` and `-series`. A retrieve names the unique key
of its level (PS3.4 C.4.2.2.1): `-study` at `STUDY`, `-series` at `SERIES`,
`-instance` at `IMAGE`. Without it the command stops before connecting and
says which flag is missing; a peer would refuse it with A900.

### Another model

```bash
go-dicom movescu -aec QRSCP -dest DEST -model hanging-protocol -instance 1.2.3.4 pacs:11112
go-dicom movescu -aec QRSCP -dest DEST -model composite-instance-root -instance 1.2.3.5 -frames 2,5 pacs:11112
```

`-model`, `-instance` and `-frames` are those of
[getscu](getscu.md#another-model-or-some-frames), for the models with a
C-MOVE: all of getscu's but `without-bulk-data`, which has C-GET alone.

### The Classic or Enhanced view

```bash
go-dicom movescu -aec QRSCP -dest DEST -view classic -study 1.2.3.4 pacs:11112
```

`-view` is that of [findscu](findscu.md#the-classic-or-enhanced-view)
(PS3.4 C.4.2.2.2.2). The destination must accept the classes the view sends.

### A query that matches nothing

```
Moving from pacs:11112 to DEST (level: STUDY)
C-MOVE completed: 0 instance(s) moved; nothing matched the query (the archive reported no sub-operation)
```

A C-MOVE that matches nothing ends with Success and no sub-operations, so
movescu says so rather than reporting a plain success.

### A destination the SCP does not know

```bash
go-dicom movescu -aec QRSCP -dest NOWHERE -study 1.3.6.1.4.1.5962.1.2.1.20040119072730.12322 pacs:11112
```

```
Moving from pacs:11112 to NOWHERE (level: STUDY)
Error: C-MOVE failed: DIMSE error [MOVE_FAILED]: C-MOVE failed with status 0xA801 (status=0xA801)
```

A801 is "Move Destination unknown" (PS3.4 C.4.2.1.5).

## Notes

- `-user`, `-password`, `-jwt` and `-pos-response` present a user identity
  to the peer, as for [echoscu](echoscu.md#as-a-user).
- `-dest` is required (`Error: -dest (move destination AE title) is required`).
- Exit status is 0 when the SCP reports Success, 1 on a failure status or a
  failed association. A study UID that matches nothing also ends in
  Success, with nothing sent: check the destination.
- `-timeout` is in seconds (default 120) and bounds the whole move. The
  `-tls…` options are those of [echoscu](echoscu.md); `-events` records the
  association ([Events](../events.md)).
- See [CONFORMANCE.md, Retrieve responses and statuses](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#251-retrieve-responses-and-statuses).

## See also

- [findscu](findscu.md), [getscu](getscu.md), [storescp](storescp.md), [qrscp](qrscp.md), [wado](wado.md)
- [Query and retrieve](../guides/query-retrieve.md)
- [Networking with an SCU](../guides/network-scu.md)
- [Examples](../examples.md)
