# wado

Retrieves a study, a series or one instance from a DICOMweb service
(WADO-RS, PS3.18 10.4) and writes each instance to a directory as
`<SOP Instance UID>.dcm`; or prints the metadata as DICOM JSON.

## When to use it

Use `wado` to download from a DICOMweb server, the HTTP counterpart of
[getscu](getscu.md) and [movescu](movescu.md): one HTTPS connection out,
no AE titles, and a token or Basic credentials if the server wants them.
Find the UIDs first with [qido](qido.md).

It retrieves DICOM instances and metadata only; it does not ask for
rendered images or thumbnails (make a picture locally with
[convert](convert.md)). dcmtk has no DICOMweb tools; in Python,
`dicomweb-client`'s `retrieve_study` does the same job.

## Examples

### Download a study

```bash
go-dicom wado -study 1.3.6.1.4.1.5962.1.2.1.20040119072730.12322 https://pacs.example.org/dicom-web study/
```

```
  study/1.3.6.1.4.1.5962.1.1.1.1.1.20040119072730.12322.dcm
Retrieved 1 instance(s) to study/
```

Each instance is written as the server sent it.

### One series, or one instance

```bash
go-dicom wado -study 1.3.6.1.4.1.5962.1.2.4.20040826185059.5457 -series 1.3.6.1.4.1.5962.1.3.4.1.20040826185059.5457 https://pacs.example.org/dicom-web series/
```

```
  series/1.3.6.1.4.1.5962.1.1.4.1.1.20040826185059.5457.dcm
Retrieved 1 instance(s) to series/
```

`-instance` narrows to one instance of `-series`.

### In a transfer syntax you choose

```bash
go-dicom wado -study 1.3.6.1.4.1.5962.1.2.1.20040119072730.12322 -transfer-syntax 1.2.840.10008.1.2.4.80 https://pacs.example.org/dicom-web jls/
go-dicom show jls/1.3.6.1.4.1.5962.1.1.1.1.1.20040119072730.12322.dcm::TransferSyntaxUID
```

```
  jls/1.3.6.1.4.1.5962.1.1.1.1.1.20040119072730.12322.dcm
Retrieved 1 instance(s) to jls/
0002,0010    UI  22      1.2.840.10008.1.2.4.80
```

Without `-transfer-syntax` each instance comes as it is stored. A server
that cannot give the syntax asked for refuses the request:
`answered 406 Not Acceptable: the instance is held in transfer syntax 1.2.840.10008.1.2.1 and cannot be sent in 1.2.840.10008.1.2.4.100: this server does not encode it`.

### Only the metadata

```bash
go-dicom wado -study 1.3.6.1.4.1.5962.1.2.1.20040119072730.12322 -metadata https://pacs.example.org/dicom-web > study.json
```

```json
[
  {
    "00080005": {
      "Value": [
        "ISO_IR 192"
      ],
      "vr": "CS"
    },
…
```

The metadata is every instance's attributes as DICOM JSON, without the
pixel data. [create](create.md) turns it back into files, but those files
hold no pixels: download the instances for those.

### A study that is not there

```bash
go-dicom wado -study 1.2.3 https://pacs.example.org/dicom-web none/
```

```
Error: wado: after 0 instance(s): dicomweb: https://pacs.example.org/dicom-web/studies/1.2.3 answered 404 Not Found: the archive holds no such instances
```

## Notes

- `-study` is required. Exit status is 0 when everything asked for was
  written, 1 on any HTTP or write error; the error says how many instances
  were written before it.
- An instance already in the output directory is written over, through a
  temporary file renamed into place: a failed or interrupted write leaves the file that was there and no temporary file. A new file is made
  readable by all (0644, less the umask); a file written over keeps its
  permission.
- Authentication and TLS options are those of [qido](qido.md): set
  `DICOMWEB_TOKEN` rather than `-token`, which shows in the process list.
- `-timeout` is in seconds; by default there is no limit.
- See [CONFORMANCE.md, DICOMweb](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#41-dicomweb).

## See also

- [qido](qido.md), [stow](stow.md), [getscu](getscu.md), [create](create.md), [qrscp](qrscp.md)
- [DICOMweb client](../guides/dicomweb-client.md)
- [Examples](../examples.md)
