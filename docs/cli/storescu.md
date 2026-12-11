# storescu

Sends DICOM files to a peer with C-STORE, all on one association, and
reports each file's result. It can send images in another transfer syntax
when the peer accepts it.

## When to use it

Use `storescu` to push files to a PACS, a router, a viewer or a test
server: a study after [anonymize](anonymize.md), files made with
[create](create.md), or a backlog after an outage. It proposes a
presentation context for each SOP class and transfer syntax among the files,
a private or retired class and a private syntax included, and sends every
file in turn. Files that need more than the 128 contexts an association
carries are sent over several associations, with a warning.

It sends the files you name, and every DICOM file under a directory you
name (subdirectories included; files that are not DICOM, and DICOMDIR, are
skipped). It does not query or retrieve. To
send over HTTP instead, use [stow](stow.md).

The closest tools are dcmtk's `storescu` and `dcmsend`, and pynetdicom's
`python -m pynetdicom storescu`.

## Examples

### Send a study

```bash
go-dicom storescu -aec STORESCP pacs:11112 study/*.dcm
```

```
Requesting Association with pacs:11112 (AE: STORESCP)
Association accepted
Sending: study/ct.dcm
  Stored successfully
Sending: study/mr.dcm
  Stored successfully

Results: 2 sent, 0 failed
```

`-aec` is the peer's AE title, `-aet` yours (default `STORESCU`). The
peer often admits only calling titles it knows.

### When the peer stores with a warning

A peer that keeps an instance but changed or doubted something answers a
warning (PS3.4 B.2.3): `B000` coercion of data elements, `B006` elements
discarded, `B007` data set does not match the SOP class. The instance was
stored, so it counts as sent, and the warning is named:

```
Sending: study/ct.dcm
  Stored with a warning: 0xB000 (Warning)
  The peer said: PatientName coerced

Results: 1 sent, 0 failed
```

The second line appears only when the peer sent an Error Comment. Before
1.13 a warning was reported as `C-STORE failed` and counted as failed.

### When the peer refuses your calling title

```bash
go-dicom storescu -aec STORESCP pacs:11112 ct.dcm
```

```
Requesting Association with pacs:11112 (AE: STORESCP)
Association failed: association error [ASSOCIATION_REJECTED]: association rejected: result=1, source=1, reason=3 (rejected-permanent, service-user: calling-AE-title-not-recognized)

Results: 0 sent, 1 failed
Error: 1 file(s) failed to send
```

Reason 3 is "calling AE title not recognized": give the title the peer
knows you by, `-aet CT01`.

### Send compressed, losslessly

```bash
go-dicom storescu -aec STORESCP -syntax jpeg-ls pacs:11112 ct.dcm
```

```
…
Sending: ct.dcm
  As JPEG-LS Lossless
  Stored successfully
```

`-syntax` takes any name [compress](compress.md) takes (`rle`, `jpeg-ls`,
`jpeg2000`, `htj2k`, …), an uncompressed one (`explicit`, `implicit`,
`deflated`, `big-endian`) or a UID. The file is re-encoded in memory; it is
not changed on disk. A file the peer does not accept in that syntax goes as
it is.

```mermaid
sequenceDiagram
    participant S as storescu
    participant P as Peer (Storage SCP)
    S->>P: A-ASSOCIATE-RQ, JPEG-LS among the proposed syntaxes
    P-->>S: A-ASSOCIATE-AC, JPEG-LS accepted
    Note over S: decode, encode as JPEG-LS
    S->>P: C-STORE-RQ (JPEG-LS data)
    P-->>S: C-STORE-RSP Success
    S->>P: A-RELEASE-RQ
```

### Send 8-bit images as JPEG

```bash
go-dicom storescu -aec STORESCP -syntax jpeg -quality 90 pacs:11112 rgb.dcm
go-dicom storescu -aec STORESCP -jpeg-quality 85 pacs:11112 rgb.dcm
```

```
Sending: rgb.dcm
  As JPEG Baseline, lossy; the SOP Instance UID is kept
  Stored successfully
…
Sending: rgb.dcm
  As JPEG Baseline, quality 85
  Stored successfully
```

`-jpeg-quality` sends uncompressed 8-bit images as JPEG Baseline when the
peer accepts it, and the rest as they are. `-chroma 422` halves the color
resolution.

> [!WARNING]
> `-syntax jpeg`, `jpeg-extended`, `jpeg-ls-near`, `jpeg2000-lossy`,
> `htj2k-lossy`, `jpeg-xl-lossy` and `-jpeg-quality` lose detail. Unlike
> [compress](compress.md), which gives a lossy copy a new SOP Instance UID,
> `storescu` keeps the UID, so the peer holds a lossy instance under the
> original's UID.

## Notes

- `-user`, `-password`, `-jwt` and `-pos-response` present a user identity
  to the peer, as for [echoscu](echoscu.md#as-a-user).
- Exit status is 0 when every file was stored, 1 when any failed
  (`Error: 1 file(s) failed to send`). A file that cannot be read counts as
  failed; a directory given as an argument is one of them.
- `-timeout` is in seconds (default 60). `-events` records the association
  as JSON lines ([Events](../events.md)). The `-tls…` options are those of
  [echoscu](echoscu.md).
- See [CONFORMANCE.md, Transfer syntaxes negotiated by default](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#31-transfer-syntaxes-negotiated-by-default).

## See also

- [storescp](storescp.md), [qrscp](qrscp.md), [echoscu](echoscu.md), [compress](compress.md), [stow](stow.md)
- [Networking with an SCU](../guides/network-scu.md)
- [Pixel data](../guides/pixel-data.md)
- [TLS and security](../guides/tls-and-security.md)
- [Examples](../examples.md)
