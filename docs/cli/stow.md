# stow

Uploads DICOM files to a DICOMweb service (STOW-RS, PS3.18 10.5), as they
are, in batches, and reports any instance the server refuses.

## When to use it

Use `stow` to send files to a DICOMweb server: the HTTP counterpart of
[storescu](storescu.md), for servers reached over HTTPS, through a proxy,
or with a token. It walks directories and passes over files that are not
DICOM.

It sends the files unchanged: it does not compress or transcode them (use
[compress](compress.md) first, or [storescu](storescu.md) `-syntax` over
DIMSE). dcmtk has no DICOMweb tools; in Python, `dicomweb-client`'s
`store_instances` does the same job.

## Examples

### Upload files

```bash
go-dicom stow https://pacs.example.org/dicom-web rgb.dcm cine.dcm
```

```
Stored 2 instance(s)
```

### Upload a directory

```bash
go-dicom stow https://pacs.example.org/dicom-web big/
```

```
Stored 3 instance(s)
```

The directory is walked; `big/readme.txt`, not DICOM, was passed over. Files
go in requests of up to 100 files or 64 MiB.

### Into one study

```bash
go-dicom stow -study 1.2.3.4 https://pacs.example.org/dicom-web us.dcm
```

```
  refused 1.2.826.0.1.3680043.8.498.60462359955763750474035947786807696063: the data set does not match its SOP class (A900H)
Stored 0 instance(s), 1 refused
Error: stow: the server refused 1 instance(s)
```

`-study` posts to that study's resource; the server refuses an instance of
another study, here with failure reason A900H, whose standard text the
message repeats. Each refused instance is named with the server's reason and
status, and the rest are still sent.

### With a token

```bash
DICOMWEB_TOKEN=s3cret go-dicom stow https://pacs.example.org/dicom-web study/
```

```
Stored 2 instance(s)
```

> [!CAUTION]
> `stow` sends patient data off this machine. Use `https://` beyond a test
> setup, and set `DICOMWEB_TOKEN` rather than `-token`, which shows in the
> process list. `-tls-insecure` skips verifying the server: testing only.

## Notes

- Exit status is 0 when every instance was stored, 1 when the server
  refused any (`Error: stow: the server refused 1 instance(s)`) or a request
  failed.
- A file given by name that is not DICOM stops the command before anything
  is sent:
  `Error: stow: notdicom.txt is not a DICOM file: no SOP Class UID (0008,0016), so there is nothing to propose it as`.
- `-user`, `-header`, `-tls-ca` and `-timeout` are those of [qido](qido.md).
- See [CONFORMANCE.md, DICOMweb](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#41-dicomweb).

## See also

- [qido](qido.md), [wado](wado.md), [storescu](storescu.md), [qrscp](qrscp.md)
- [DICOMweb client](../guides/dicomweb-client.md)
- [TLS and security](../guides/tls-and-security.md)
- [Examples](../examples.md)
