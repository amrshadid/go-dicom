# echoscp

Runs a DICOM server that answers C-ECHO (the Verification service) and
nothing else, until it is stopped.

## When to use it

Use `echoscp` to check the other direction of a link: that a modality, a
PACS or a firewall can reach this machine, with the AE title you give it.
It stores nothing and answers no query, so it is safe to leave running
while you configure a remote node.

To receive images, use [storescp](storescp.md); for a server that also
answers queries and retrieves, use [qrscp](qrscp.md). Both answer C-ECHO
too.

The closest tools are dcmtk's `storescp` (which answers echoes) and
pynetdicom's `python -m pynetdicom echoscp`.

## Examples

### Listen for echoes

```bash
go-dicom echoscp -port 11112 -allow 10.0.0.0/8
```

```
Starting DICOM Echo SCP
  AE Title: ECHOSCP
  Port:     11112
  Allow:    addresses 10.0.0.0/8
Listening for verification requests... (Ctrl+C to stop)
```

`-allow` admits callers from 10.0.0.0/8 only; without it, or `-access`,
`-tls` or `-bind 127.0.0.1`, the server refuses to start, since anyone who
can reach the port could associate (`-allow-any` starts it open on
purpose). Both work as for [storescp](storescp.md#admit-only-known-callers).
Ctrl+C stops it (`Shutting down...`). From another machine:

```bash
go-dicom echoscu -aec ECHOSCP myhost:11112
```

```
Requesting Association with myhost:11112 (AE: ECHOSCP)
Association accepted
Sending C-ECHO...
C-ECHO response: Success (0x0000)
Releasing Association
```

### Answer to another AE title

```bash
go-dicom echoscp -port 11112 -bind 127.0.0.1 -aet MYNODE
```

The server answers only to its own titles (`ECHOSCP` unless `-aet` sets
others; `-aet A,B` or `-aet A -aet B` gives it two). An association called
with any other title is rejected with reason 7, called AE title not
recognized.

### TLS only

```bash
go-dicom echoscp -port 2762 -tls -tls-cert node.crt -tls-key node.key
```

With `-tls` every association must come over TLS; `-tls-cert` and
`-tls-key` are then required. `-tls-ca` makes clients present a certificate
issued by one of its CAs (mutual TLS).

### See each association

```bash
go-dicom echoscp -port 11112 -bind 127.0.0.1 -events -
```

The console shows only the startup lines. `-events` writes every PDU, the
association's events and every DIMSE message as JSON lines, to a file or to
standard output for `-`; see [Events](../events.md).

## Notes

- The server listens on every interface of the machine, on `-port` (default
  11112); `-bind 127.0.0.1` (or any one address) listens on that address only.
  `-allow`, `-allow-file`, `-access` and `-allow-any` work as for
  [storescp](storescp.md); beyond the loopback one of them, or `-tls`, is
  needed to start.
- `-max-associations`, `-max-dataset-size` and `-write-timeout` bound it as
  they bound [storescp](storescp.md).
- It runs until interrupted (Ctrl+C or SIGTERM). On the first signal it
  stops taking associations and lets those in an operation finish (up to
  30 seconds; a second signal ends them at once), as `network.SCP.Shutdown` does.

## See also

- [echoscu](echoscu.md), [storescp](storescp.md), [qrscp](qrscp.md)
- [Network concepts](../guides/network-concepts.md)
- [Running an SCP](../guides/network-scp.md)
- [TLS and security](../guides/tls-and-security.md)
- [Examples](../examples.md)
