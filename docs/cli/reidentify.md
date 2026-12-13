# reidentify

Restores the attributes that [anonymize](anonymize.md) `-encrypt-for` kept,
encrypted for a certificate, in a de-identified file or in every DICOM file
under a directory.

## When to use it

Use `reidentify` when you hold the private key of a certificate a file was
de-identified for, and need the patient back: a registry that sent data out
and gets findings back, or a site that de-identified for a trial and must
trace a result to a patient. Without that key nothing in the file gives the
patient back.

`anonymize -encrypt-for` writes the original of every attribute it changes
or removes into the Encrypted Attributes Sequence (0400,0500) of the output,
as PS3.15 E.1.1 describes. `reidentify` opens the items encrypted for the
holder of the key and puts those attributes back: a removed attribute
returns, and a changed one takes its original value, UIDs included. The
file meta follows the restored SOP Instance UID.

It restores nothing else. Pixel Data is never part of what was kept, so an
image that was redacted stays redacted. The Encrypted Attributes Sequence
stays in the output, and so do the attributes that record the
de-identification: they say what was done to the file, not what it holds
now.

## Examples

### Restore a file

```bash
go-dicom anonymize -encrypt-for registry.pem scan.dcm clean.dcm
go-dicom reidentify -key registry.key -cert registry.pem clean.dcm restored.dcm
```

```
Re-identified 1 file(s)
```

```bash
go-dicom show restored.dcm::PatientName
```

```
0010,0010    PN  8       Doe^Jane
```

### A whole directory

```bash
go-dicom reidentify -key registry.key -cert registry.pem clean-study/ restored-study/
```

Each file is written under the output at the same relative path. A file with
no item for the certificate (not de-identified with `-encrypt-for`, or for
other recipients) is named and not written:

```
skipped notes.txt: not a DICOM file
skipped other.dcm: anonymize: no Encrypted Attributes Sequence item is for this certificate
Re-identified 2 file(s), skipped 2
```

## Options

| Flag | Meaning |
|---|---|
| `-key <file>` | The private key, a PEM file, as PKCS#8 (`PRIVATE KEY`) or PKCS#1 (`RSA PRIVATE KEY`), without a passphrase. |
| `-cert <file>` | The certificate the key belongs to. Only the items encrypted for it are opened. The file may hold several certificates; each that holds the key's public key is used and the others are left out. Without it each item is tried with the key, and one that does not open is passed over; an item encrypted for several recipients then needs `-cert`. |
| `-h`, `-help` | Show the help. |

The key file must be readable by its owner alone: on a system with Unix
permissions a file the group or others can read is refused, as
`anonymize -key-file` refuses one, with a message that suggests `chmod 600`.

## Notes

- When a file holds several items for the certificate (it was de-identified
  more than once), the last is applied first and the first last, so that the
  attributes as they were before any de-identification win.
- An item that is for the certificate and cannot be read is an error, and the
  file is not written. Without `-cert`, a file where no item opens is skipped
  with why each item did not. Writing over the input is refused.
- Every value but the image's own Pixel Data is read into memory, the Pixel
  Data of an icon inside a sequence included.
- A file is written in the transfer syntax it was read in, and the values it
  holds that were not restored are written as the file had them.
- Exit status is 0 when every file was written or skipped and 1 on any error.

## See also

- [anonymize](anonymize.md), [modify](modify.md)
- [De-identification](../guides/deidentification.md)
