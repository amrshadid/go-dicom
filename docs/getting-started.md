# Getting started

Install go-dicom, read a file, print a few of its attributes, change one and
write the file back: once in Go and once on the command line. It is for
someone who has not used the library before.

## Overview

A file is read into a `DICOMFile`, the file meta group and the elements as
stored. `GetDataset` turns those into a `Dataset`, which is what you query and
change. `filewriter` writes a data set back as a file.

```mermaid
flowchart LR
  F[ct.dcm] -->|filereader.ReadDICOMFile| D[DICOMFile]
  D -->|GetDataset| S[Dataset]
  S -->|get, set, remove| S
  S -->|filewriter| O[changed.dcm]
```

The command line does the same jobs without code: `info` and `show` read,
`modify` changes, `diff` compares.

## Install

go-dicom is a Go library and a command line. The command line is one static
binary with nothing to install beside it, published for each platform with
every [release](https://github.com/amrshadid/go-dicom/releases/latest):

| Platform | Build | Install with |
|---|---|---|
| macOS, Apple Silicon | `go-dicom-macos-arm64` | the install script |
| macOS, Intel | `go-dicom-macos-amd64` | the install script |
| Linux, x86-64 | `go-dicom-linux-amd64` | the install script |
| Linux, ARM64 | `go-dicom-linux-arm64` | the install script |
| Linux, x86 32-bit | `go-dicom-linux-386` | the install script |
| Windows, x86-64 | `go-dicom-windows-amd64.exe` | PowerShell, below |
| Anything else Go builds for | from source | `go install`, below |

```mermaid
flowchart LR
  R[("Release<br/>builds + SHA256SUMS")] --> S["install.sh"]
  S -->|"picks the build<br/>for this machine"| C{"checksum<br/>matches?"}
  C -->|yes| P["on your PATH"]
  C -->|no| X["refused,<br/>nothing installed"]
```

### As a library

In a Go module, with Go 1.25 or later:

```bash
go get github.com/amrshadid/go-dicom
```

### macOS

The install script picks the build for your Mac (Apple Silicon or Intel),
checks it against the checksums published with the release, and puts it in a
directory already on your `PATH`:

```bash
curl -fsSL https://raw.githubusercontent.com/amrshadid/go-dicom/main/install.sh | sh
go-dicom version
```

> [!TIP]
> If you download the binary through a browser instead, macOS marks it as
> quarantined and Gatekeeper refuses to run it. Clear the flag with
> `xattr -d com.apple.quarantine ~/.local/bin/go-dicom` (or wherever you put it).

### Linux

The same script. It is POSIX `sh`, so it also runs in a minimal container,
and the Linux builds are statically linked:

```bash
curl -fsSL https://raw.githubusercontent.com/amrshadid/go-dicom/main/install.sh | sh
go-dicom version
```

It installs to `~/.local/bin` or `~/bin` when one is on your `PATH`, and to
`/usr/local/bin` otherwise (asking for `sudo` only then). To choose the place
or the version, download the script and run it yourself:

```bash
curl -fsSL -O https://raw.githubusercontent.com/amrshadid/go-dicom/main/install.sh
less install.sh                          # about a hundred lines
sh install.sh v1.12.1                    # a given release
PREFIX=/usr/local/bin sh install.sh      # a given directory
```

### Windows

The install script does not run on Windows. In PowerShell, download the build
and the release's checksums, and compare them before you run it:

```powershell
$r = "https://github.com/amrshadid/go-dicom/releases/latest/download"
Invoke-WebRequest "$r/go-dicom-windows-amd64.exe" -OutFile go-dicom.exe
Invoke-WebRequest "$r/SHA256SUMS" -OutFile SHA256SUMS
(Get-FileHash go-dicom.exe -Algorithm SHA256).Hash.ToLower()
Select-String go-dicom-windows-amd64.exe SHA256SUMS
```

The hash printed by `Get-FileHash` must equal the one on the `SHA256SUMS`
line. Then move `go-dicom.exe` to a folder on your `PATH` and run
`go-dicom version`.

### From source

On any platform Go builds for:

```bash
go install github.com/amrshadid/go-dicom@latest
```

Or from a clone, which stamps the version into the binary:

```bash
git clone https://github.com/amrshadid/go-dicom
cd go-dicom
make build
./go-dicom version
```

The samples on this page use `CT_small.dcm` from pydicom's test files, saved
as `ct.dcm`.

## Read a file in Go

```go
package main

import (
	"fmt"
	"log"
	"os"

	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
)

func main() {
	f, err := os.Open("ct.dcm")
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()

	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(f))
	if err != nil {
		log.Fatal(err)
	}
	ds := df.GetDataset()

	fmt.Println("Patient:  ", ds.GetStringByKeyword("PatientName"))
	fmt.Println("Modality: ", ds.GetStringByKeyword("Modality"))
	fmt.Println("Study:    ", ds.GetStringByKeyword("StudyInstanceUID"))
	fmt.Println("Syntax:   ", df.FileMetaInfo.TransferSyntaxUID)

	info, err := ds.GetPixelDataInfo()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("Image:    ", info.Columns, "x", info.Rows, "at", info.BitsStored, "bits")
}
```

It prints:

```
Patient:   CompressedSamples^CT1
Modality:  CT
Study:     1.3.6.1.4.1.5962.1.2.1.20040119072730.12322
Syntax:    1.2.840.10008.1.2.1
Image:     128 x 128 at 16 bits
```

`GetStringByKeyword` returns an empty string for an attribute that is not
there; `ContainsByKeyword` says whether it is.

## Read a file on the command line

```console
$ go-dicom info ct.dcm
=== DICOM File Information ===
File:         ct.dcm
Size:         39206 bytes
…
Key DICOM Elements:
─────────────────────────────────────
Patient Name:    CompressedSamples^CT1
Patient ID:      1CT1
Study Date:      20040119
Modality:        CT
Study Desc:      e+1

Image Dimensions:
─────────────────────────────────────
Rows:            128
Columns:         128
$ go-dicom show ct.dcm::PatientName
0010,0010    PN  22      CompressedSamples^CT1
$ go-dicom show ct.dcm | head -6
=== DICOM File: ct.dcm ===
Tag          VR  Length  Value
─────────────────────────────────────────────
0002,0000    UL  4       192
0002,0001    OB  2       <2 bytes>
0002,0002    UI  26      1.2.840.10008.5.1.4.1.1.2
```

`show` prints every element as stored, nested items indented under their
sequence. `show file::Element` takes a keyword, a tag (`0010,0010`) or the
dictionary name, and prints that one element whole.

`go-dicom version -v` also prints the edition of the DICOM Standard the
dictionary, UID registry, IOD tables and de-identification tables come from,
and the source of the private dictionary:

```console
$ go-dicom version -v
go-dicom version 1.12.1
DICOM Standard edition: 2026d (PS3.3, PS3.4, PS3.6, PS3.15)
Private dictionary: pydicom v3.0.2 (GDCM)
```

A dictionary file of your own is loaded with the global `-dict <file>`, given
before the command's name and repeatable, or with `GO_DICOM_DICT`, a list of
files separated as `PATH` is. A `.json` file is go-dicom's JSON format, any
other DCMTK's `.dic` format (DCMTK's `private.dic` loads whole). Its private
attributes name and type the private elements read after it:

```console
$ go-dicom -dict private.dic show scan.dcm
```

## Change an attribute and write the file

In Go, change the data set and write it with `filewriter`:

```go
package main

import (
	"log"
	"os"

	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
)

func main() {
	f, err := os.Open("ct.dcm")
	if err != nil {
		log.Fatal(err)
	}
	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(f))
	f.Close()
	if err != nil {
		log.Fatal(err)
	}
	ds := df.GetDataset()

	if err := ds.SetStringByKeyword("PatientName", "Roe^Richard"); err != nil {
		log.Fatal(err)
	}
	ds.RemoveByKeyword("PatientBirthDate")

	out, err := os.Create("ct-changed.dcm")
	if err != nil {
		log.Fatal(err)
	}
	w := filewriter.NewDICOMFileWriter(filebase.NewFileWriter(out))
	w.SetFileMetaInfo(&filewriter.FileMetaInfo{
		MediaStorageSOPClassUID:    ds.GetStringByKeyword("SOPClassUID"),
		MediaStorageSOPInstanceUID: ds.GetStringByKeyword("SOPInstanceUID"),
		TransferSyntaxUID:          filewriter.StorageTransferSyntax(ds),
	})
	if err := w.AddDataElements(filewriter.ElementsFromDataset(ds)); err != nil {
		log.Fatal(err)
	}
	if err := w.Write(); err != nil {
		log.Fatal(err)
	}
	if err := out.Close(); err != nil {
		log.Fatal(err)
	}
}
```

`ElementsFromDataset` carries the nested sequence items with it, and
`StorageTransferSyntax` keeps a compressed file in its own syntax and writes
an uncompressed one as Explicit VR Little Endian.

On the command line, `modify` does the same, and `diff` shows what changed:

```console
$ go-dicom modify -set PatientName='Roe^Richard' -delete PatientBirthDate ct.dcm ct-changed.dcm
Wrote ct-changed.dcm: 2 change(s), transfer syntax 1.2.840.10008.1.2.1
$ go-dicom diff ct.dcm ct-changed.dcm --ignore-meta
--- ct.dcm
+++ ct-changed.dcm
(0010,0010) Patient's Name
- PN CompressedSamples^CT1
+ PN Roe^Richard
(0010,0030) Patient's Birth Date
- DA
```

Only the edited attributes differ: `modify` writes everything else as it was
read, the file's `ISO_IR 100` declaration included, because the new name fits
that set. [Character sets](guides/character-sets.md) explains what happens to
text a file's set cannot hold.

## Limits and gotchas

- **`GetStringByKeyword` is for text.** Numbers stored in binary (US, UL, FL
  and the rest) are bytes, and reading them as a string gives nonsense. The
  image attributes are gathered by `GetPixelDataInfo`;
  [Reading and writing](guides/reading-and-writing.md#binary-numbers) shows
  how to read the others.
- **`SetStringByKeyword` changes an attribute that is there.** To add one,
  use `AddByKeyword` with its VR; see
  [Reading and writing](guides/reading-and-writing.md#set-add-and-remove).
- **A file from someone else is untrusted input.** `ReadDICOMFile` sets no
  limit on how large a value or a header may be.
  [Reading and writing](guides/reading-and-writing.md#read-untrusted-files-with-limits)
  shows the options that bound a read.
- **Errors are returned, not logged away.** Every call that can fail says so,
  and the samples here stop at the first one.

## See also

- [Reading and writing](guides/reading-and-writing.md): read options and
  limits, data elements, sequences, private tags, DICOM JSON and XML.
- [Pixel data](guides/pixel-data.md): decoding, compressing and transcoding.
- [Rendering](guides/rendering.md): a frame as a PNG or JPEG, and volumes.
- [De-identification](guides/deidentification.md): the PS3.15 profiles and
  burned-in text.
- [Validation](guides/validation.md): checking a file against its IOD.
- [Structured reports](guides/structured-reports.md),
  [Media and DICOMDIR](guides/media-and-dicomdir.md),
  [Character sets](guides/character-sets.md),
  [Configuration and errors](guides/configuration-and-errors.md).
- [Examples](examples.md): the common jobs, as commands and as Go.
