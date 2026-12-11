# storescp

Runs a DICOM Storage SCP: it accepts C-STORE requests and writes each
instance it receives to a directory as `<SOP Instance UID>.dcm`, until it is
stopped.

## When to use it

Use `storescp` as the destination of a modality, a PACS export, a C-MOVE,
or a test of [storescu](storescu.md). It accepts every storage SOP class,
current and retired, and compressed transfer syntaxes as well as the
uncompressed ones, and writes each instance as the bytes it was sent, in the
transfer syntax it arrived in, without decoding it. It also answers C-ECHO.

It keeps no index and answers no query. For a server that stores and then
answers C-FIND, C-MOVE, C-GET and DICOMweb, use [qrscp](qrscp.md).

The closest tools are dcmtk's `storescp` and pynetdicom's `python -m
pynetdicom storescp`.

## Examples

### Receive into a directory

```bash
go-dicom storescp -port 11112 -output received -allow 127.0.0.1,::1
```

```
Starting DICOM Store SCP
  AE Title: STORESCP
  Port:     11112
  Output:   received
  Allow:    addresses 127.0.0.1/32, ::1/128
Listening for associations... (Ctrl+C to stop)
Received: 1.3.6.1.4.1.5962.1.1.1.1.1.20040119072730.12322 (SOP Class: 1.2.840.10008.5.1.4.1.1.2) -> received/1.3.6.1.4.1.5962.1.1.1.1.1.20040119072730.12322.dcm
Received: 1.3.6.1.4.1.5962.1.1.4.1.1.20040826185059.5457 (SOP Class: 1.2.840.10008.5.1.4.1.1.4) -> received/1.3.6.1.4.1.5962.1.1.4.1.1.20040826185059.5457.dcm
```

`-allow` here admits callers from this machine only (see below). Senders
must call it by its AE title, `STORESCP` unless `-aet` sets
another. `-aet` takes several, comma separated or repeated
(`-aet ARCHIVE,ARCHIVE_QR`), and the server answers to each on the one
port; a caller calling any other title is refused with reason 7, called
AE title not recognized. The output directory is made if it is not there (default: the
current directory).

### Admit only known callers

```bash
go-dicom storescp -port 11112 -output received -allow CT01@10.0.0.5
```

```
…
Refused "STORESCU" from 10.0.0.5:50253: no rule names its calling AE title on -allow
Received: 1.3.6.1.4.1.5962.1.1.1.1.1.20040119072730.12322 (SOP Class: 1.2.840.10008.5.1.4.1.1.2) -> …
```

`-allow` takes calling AE titles, IP addresses, CIDR ranges and
`TITLE@ADDRESS`, comma separated and repeatable; `-allow-file` reads them
from a file, one to a line, `#` for comments. Any other caller is refused
before anything is negotiated: an unknown title with reason 3 (calling AE
title not recognized), an unknown address with no reason given. A host name
is not resolved; it is read as an AE title. A caller `-allow` admits may use
every service the server offers.

### Grant services per caller

```bash
go-dicom storescp -port 11112 -output received -aet ARCHIVE,ARCHIVE_QR -access access.json
```

```
Starting DICOM Store SCP
  AE Title: ARCHIVE, ARCHIVE_QR
  Port:     11112
  Output:   received
  Access:   access.json
Listening for associations... (Ctrl+C to stop)
```

`-access` reads an access policy, a JSON file of rules: each names its
callers (by called and calling AE title, address, verified client
certificate) and the services they may use (`storage`, `verification`,
`find`, `move`, ...), with C-MOVE destinations and limits per caller. A
caller no rule matches is refused before anything is negotiated; a context
for a service it is not granted is rejected; and a request outside its grant
is refused before it reaches the handler. Its rules and those of `-allow`
grant together. [Access control](../guides/access-control.md) describes the
file, and [access-check](access-check.md) prints what one admits before a
server is started with it.

### Refuses to start open

A server reachable from other machines over plain TCP, with neither
`-allow` nor `-access`, would admit anyone who names its AE title, so it
does not start:

```bash
go-dicom storescp -port 11112 -output received
```

```
Error: listening on every interface over plain TCP with neither -allow nor -access, anyone who can reach the port may associate; give -allow or -access, -tls, -bind 127.0.0.1, or -allow-any to start open anyway
```

`-bind 127.0.0.1` (this machine only), `-tls`, `-allow` or `-access` each
let it start; `-allow-any` starts it open on purpose, and the banner says so
(`Open:     -allow-any: any caller that names an AE title may associate`).
Every server command (`echoscp`, `storescp`, `qrscp`, `wlmscp`, `upsscp`)
behaves the same.

### Keep classes and syntaxes it does not know

```bash
go-dicom storescp -port 11112 -bind 127.0.0.1 -output received -accept-unknown-classes -accept-unknown-syntaxes
```

```
…
  Accept:   unknown SOP classes and transfer syntaxes, for C-STORE
Listening for associations... (Ctrl+C to stop)
Received: 1.3.12.2.1107.5.99.1.1 (SOP Class: 1.3.12.2.1107.5.9.1) -> received/1.3.12.2.1107.5.99.1.1.dcm
```

`-accept-unknown-classes` accepts, for C-STORE only, a SOP class the server
does not list: a private one, such as Siemens CSA Non-Image Storage
(`1.3.12.2.1107.5.9.1`), or a storage class of a later edition than this
program's dictionary. A class the dictionary knows as something else, a
query model or an N-service, is still refused, and any request other than a
C-STORE sent on such a context is answered 0211H, Unrecognized Operation.
`-accept-unknown-syntaxes` accepts a transfer syntax the server does not
list, a private one such as GE's Implicit VR Big Endian
(`1.2.840.113619.5.2`) included. Either way the instance is written as the
bytes that arrived, never decoded.

### TLS only

```bash
go-dicom storescp -port 2762 -output received -tls -tls-cert node.crt -tls-key node.key -tls-ca ca.crt
```

With `-tls`, `-tls-cert` and `-tls-key` are required; `-tls-ca` requires
clients to present a certificate issued by one of its CAs. `-tls-profile
modified-bcp195-rfc8996` (or `bcp195-rfc8996`) keeps to a TLS profile of
PS3.15 Annex B, as DCMTK's `+pm` (or `+pg`) does.

### Log what arrives, as data

```bash
go-dicom storescp -port 11112 -bind 127.0.0.1 -output received -events received.jsonl
```

`-events` appends every PDU, association event and DIMSE message as JSON
lines, including a record of each file stored; see [Events](../events.md).

## Notes

- Files are named by the SOP Instance UID the sender gives, which is checked
  before it becomes a path; an instance with an unusable UID is answered
  0117H, invalid object instance, and not written. An instance received
  twice is written over.
- Each file is the data set as it arrived, after File Meta Information made
  from the C-STORE command: its SOP Class, SOP Instance and the transfer
  syntax of the presentation context, and the calling and called AE titles.
  The data set is not parsed, so a checksum of it is a checksum of what the
  sender sent. A file appears whole or not at all.
- The server listens on every interface of the machine, on `-port` (default
  11112), or on one address with `-bind`, and runs until interrupted (Ctrl+C or SIGTERM). On the first signal it
  stops taking associations and lets those in an operation finish (up to
  30 seconds; a second signal ends them at once), as `network.SCP.Shutdown` does.
  On every interface, or any address but the loopback, it needs `-allow`,
  `-access`, `-tls` or `-allow-any` to start (see above).
- It serves at most 32 associations at once (`-max-associations`; a caller
  over it is refused rejected-transient, local-limit-exceeded, and tries
  later), takes a data set of at most 2 GiB (`-max-dataset-size`, in bytes;
  a peer sending more is aborted), and gives each PDU a minute to be written
  (`-write-timeout`). `-1` (`-1ns` for the timeout) removes a bound.
- See [CONFORMANCE.md, SOP classes supported as SCP](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#22-sop-classes-supported-as-scp)
  and [Security and enforced limits](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#7-security-and-enforced-limits).

## See also

- [storescu](storescu.md), [qrscp](qrscp.md), [movescu](movescu.md), [echoscp](echoscp.md)
- [Running an SCP](../guides/network-scp.md)
- [TLS and security](../guides/tls-and-security.md), [Access control](../guides/access-control.md)
- [access-check](access-check.md)
- [Examples](../examples.md)
