# go-dicom

[![Go Reference](https://pkg.go.dev/badge/github.com/amrshadid/go-dicom.svg)](https://pkg.go.dev/github.com/amrshadid/go-dicom)
[![Docs](https://img.shields.io/badge/docs-go--dicom.shadid.dev-blue)](https://go-dicom.shadid.dev/)
[![Tests](https://github.com/amrshadid/go-dicom/actions/workflows/test.yml/badge.svg?branch=main)](https://github.com/amrshadid/go-dicom/actions/workflows/test.yml)
[![Release](https://img.shields.io/github/v/release/amrshadid/go-dicom?sort=semver)](https://github.com/amrshadid/go-dicom/releases/latest)
[![Go Version](https://img.shields.io/github/go-mod/go-version/amrshadid/go-dicom)](https://go.dev/dl/)
[![License: MIT](https://img.shields.io/github/license/amrshadid/go-dicom)](./LICENSE)

A comprehensive, high-performance Go library for reading, writing, manipulating, and **networking** DICOM (Digital Imaging and Communications in Medicine) data. The Go equivalent of Python's pydicom + pynetdicom.

<p align="center">
  <img src=".github/assets/demo.gif" alt="Reading a DICOM file, then standing up an archive, storing two studies into it with C-STORE, and querying them back with C-FIND — all from the CLI" width="100%">
</p>

<p align="center">
  <em>Reading a file, then an archive that stores, indexes and answers queries — nothing staged, every command really runs.</em>
</p>

## Overview

go-dicom is designed for healthcare IT systems, medical imaging applications, PACS systems, and clinical data management.
> **Not a medical device.** go-dicom is a general-purpose library, not a
> medical device, and it carries no regulatory clearance. A product that uses
> it in a clinical setting treats it as software of unknown provenance (SOUP,
> IEC 62304) and validates it for its own intended use: the integrator is
> responsible for that validation. [CONFORMANCE.md](./CONFORMANCE.md) states
> what it does and does not do, and how each claim is checked.

It provides:

- **Complete DICOM file I/O** with support for all transfer syntaxes (.dcm, .ima, DICOMDIR, raw)
- **DICOM networking** — SCU/SCP with C-ECHO, C-STORE, C-FIND, C-MOVE, C-GET, and all N-DIMSE services
- **Thread-safe dataset operations** for concurrent processing
- **5,000+ standard DICOM tags** with O(1) lookup
- **Private tags typed from GDCM's private dictionary** (8,858 attributes across 423 private creators, see [THIRD_PARTY_NOTICES](./THIRD_PARTY_NOTICES)); one it does not know, or whose value does not fit the listed VR, is kept as UN, byte for byte; add your own with `tag.RegisterPrivate`, `tag.LoadDictionary` (DCMTK's `.dic` format, its `private.dic` loads whole, or JSON) or, on the command line, `go-dicom -dict <file> <command>` and `GO_DICOM_DICT`
- **De-identification / anonymization** per DICOM PS3.15 Annex E, including blacking out text burned into the pixels, compressed images too
- **DICOMweb, client and server** — search (QIDO-RS), retrieve (WADO-RS: instances, metadata, frames, rendered images, thumbnails and bulk data, and metadata with its bulk data resolved into whole data sets) and store (STOW-RS) over HTTP, as a package and as `qido`, `wado` and `stow`; `dicomweb.Server`, and `qrscp -web` over the archive, answer the same three, with metadata, frames, rendered images, thumbnails and bulk data; and the workflow services of PS3.18, client and server: UPS-RS with its WebSocket event channel, Storage Commitment, and the Modality Scheduled and Performed Procedure Steps (`upsscp -web`, `upsscu -web`, `wlmscp -web`)
- **Rendering for display** — a windowed PNG or JPEG of any frame, as a viewer shows it: the modality, VOI and presentation lookup tables or rescale and window, MONOCHROME1, YBR and palette color, ICC profiles (matrix, lookup table and floating point), overlay planes, Float and Double Float pixel data; and presentation states applied whole (`pstate`, `convert --pstate`), blending and planar MPR states included
- **Video decoded in pure Go** — MPEG-2, H.264 (every profile up to High 4:4:4, the Extended profile, and every view of an MVC stream) and HEVC (version 1, the range and screen content extensions, and the views and layers of MV-HEVC and SHVC), checked bit for bit against the reference decoders on their conformance suites; frames read one at a time (`dataset.VideoFrames`), rendered, served over DICOMweb and written out by `convert --frame`
- **Inspection** — `show --json` gives every element with its byte offsets in the file, and `-events` on the network commands logs every PDU, presentation context and DIMSE message of an association as JSON lines. Both formats are written down, each with a JSON Schema: [`show --json`](docs/show-json.md) and [`-events`](docs/events.md)
- **Pixel data extraction** with multi-frame and multi-bit-depth support
- **Edits that change nothing else** — preserve mode (`filewriter.WriteOptions.Preserve`, and `modify` and `anonymize` by default) writes a changed file in the transfer syntax and character set it was read in, its file meta and every value it did not change byte for byte; every writer replaces its output whole, so a failed write leaves the file that was there
- **Validation against the IOD, compared with dciodvfy** — module and attribute tables generated from PS3.3, 75% of its conditions evaluated, and checks beyond the tables (value representation, context groups, rules between attributes, retired attributes, private data elements); every Error that `validate` and dciodvfy disagree on over 169 files is explained in CI
- **Multi-frame conversion** — a series of Classic CT, MR or PET images as one Legacy Converted Enhanced image and back (`multiframe`, `convert-multiframe`), and the Query/Retrieve View of PS3.4 C.4.1.2.2.2 for an archive, with UIDs derived so a conversion is repeatable
- **Waveforms** — the whole Waveform Module, every sample format the standard defines, the limits of the 16 Waveform Storage IODs, a channel in physical units, a Waveform Annotation SR resolved to channels and times; `waveform` lists and exports a file as CSV, and `create` makes one from a CSV
- **Codes and context groups** — the context groups and coding schemes of PS3.16, generated from the standard (`codes`)
- **30+ international character encodings** (Japanese, Chinese, Korean, Arabic, etc.), read and written in the set a file declares; text the set cannot hold is re-declared `ISO_IR 192` by default (`filewriter.WriteOptions`, `-unencodable`)
- **TLS support** for encrypted DICOM communication (HIPAA compliance)
- **CLI tools** — 39 commands: file inspection and conversion (`show`, `info`, `validate`, `diff`, `sr`, `seg`, `rtstruct`, `waveform`, `convert`, `codify`, `tag-doc`), making and editing a file (`create`, `modify`, `extract`), transfer syntax and form (`compress`, `decompress`, `convert-multiframe`), media (`dicomdir`), de-identification and sharing (`anonymize`, `reidentify`, `share`), the full network set (`echoscu`, `echoscp`, `storescu`, `storescp`, `findscu`, `movescu`, `getscu`, `commitscu`, `mppsscu`, `upsscu`, `upsscp`, `ianscu`, `qrscp`, `wlmscp`) with `access-check` for the servers' access policies, and DICOMweb (`qido`, `wado`, `stow`)

## Quick Start

### Installation

**As a library:**

```bash
go get github.com/amrshadid/go-dicom
```

**As a CLI** — a single static binary, no CGO, nothing to install alongside it.

The script works out which build suits your machine, verifies it against the
checksums published with the release, and puts it somewhere already on your `PATH`:

```bash
curl -fsSL https://raw.githubusercontent.com/amrshadid/go-dicom/main/install.sh | sh
```

It is worth reading before piping anything to a shell — it is about a hundred lines:
[`install.sh`](./install.sh). To run it separately, or to choose where it lands:

```bash
curl -fsSL -O https://raw.githubusercontent.com/amrshadid/go-dicom/main/install.sh
less install.sh
sh install.sh                          # the latest release
sh install.sh v1.12.1                  # a specific one
PREFIX=/usr/local/bin sh install.sh    # somewhere of your choosing
```

<details>
<summary>Or download it yourself</summary>

Pick your platform from the [latest release](https://github.com/amrshadid/go-dicom/releases/latest):

| Platform | File |
|---|---|
| macOS, Apple Silicon | `go-dicom-macos-arm64` |
| macOS, Intel | `go-dicom-macos-amd64` |
| Linux, x86-64 | `go-dicom-linux-amd64` |
| Linux, ARM64 | `go-dicom-linux-arm64` |
| Linux, x86 32-bit | `go-dicom-linux-386` |
| Windows, x86-64 | `go-dicom-windows-amd64.exe` |

Then, on macOS or Linux:

```bash
# Verify it before you run it. SHA256SUMS is published with the release.
shasum -a 256 -c --ignore-missing SHA256SUMS     # sha256sum -c on Linux

mkdir -p ~/.local/bin
install -m 755 go-dicom-macos-arm64 ~/.local/bin/go-dicom
go-dicom help
```

If you downloaded through a browser rather than with `curl`, macOS attaches a
quarantine flag and Gatekeeper will refuse to run the binary. Clear it with:

```bash
xattr -d com.apple.quarantine ~/.local/bin/go-dicom
```

On Windows, put `go-dicom-windows-amd64.exe` in a directory on your `PATH`.

</details>

<details>
<summary>Or build it from source</summary>

```bash
git clone https://github.com/amrshadid/go-dicom
cd go-dicom
make build        # stamps the version; ./go-dicom version confirms it
```

`go install github.com/amrshadid/go-dicom@latest` also works and builds from source.
Note that it resolves through the Go module proxy, which serves each version exactly
as it was first published — so for a release whose tag was later moved, the binaries
attached to the release and a `go install` of that version are not the same build.
`make build` from a clone always matches the source you have.

</details>

### DICOM Networking (SCU Client)

```go
package main

import (
    "context"
    "fmt"
    "log"

    "github.com/amrshadid/go-dicom/network"
)

func main() {
    ctx := context.Background()

    // Create SCU (client) — equivalent to pynetdicom's AE().associate()
    scu := network.NewSCU(network.SCUConfig{
        CallingAE: "MY_APP",
        CalledAE:  "PACS",
        Address:   "pacs.hospital.com:11112",
    })

    // Associate with the server
    if err := scu.Associate(ctx, nil); err != nil {
        log.Fatal(err)
    }
    defer scu.Release(ctx)

    // C-ECHO (verification/ping)
    if err := scu.Echo(ctx); err != nil {
        log.Fatal(err)
    }
    fmt.Println("Server is reachable!")

    // C-STORE (send a dataset)
    // err = scu.Store(ctx, dataset)

    // C-FIND (query) — results stream on a Go channel
    // results, _ := scu.Find(ctx, queryDataset)
    // for result := range results {
    //     fmt.Println(result.DataSet)
    // }

    // C-MOVE (retrieve to another AE)
    // err = scu.Move(ctx, queryDataset, "DEST_AE")
}
```

### DICOM Networking (SCP Server)

```go
package main

import (
    "context"
    "fmt"
    "log"

    "github.com/amrshadid/go-dicom/dataset"
    "github.com/amrshadid/go-dicom/network"
)

func main() {
    ctx := context.Background()

    // Create SCP (server) — equivalent to pynetdicom's AE().start_server()
    scp := network.NewSCP(network.SCPConfig{
        AETitle: "MY_SCP",
        Port:    11112,
    })

    // Set handler for incoming requests
    scp.SetHandler(&network.StorageHandler{
        OnStore: func(ctx context.Context, sopClass, sopInstance string, ds *dataset.Dataset) uint16 {
            fmt.Printf("Received: %s\n", sopInstance)
            // Save to disk, database, forward to another PACS, etc.
            return network.StatusSuccess
        },
    })

    // Listen and serve (blocks, handles associations in goroutines)
    log.Fatal(scp.ListenAndServe(ctx))
}
```

### Read a DICOM File

```go
package main

import (
    "fmt"
    "log"
    "os"

    "github.com/amrshadid/go-dicom/filebase"
    "github.com/amrshadid/go-dicom/filereader"
    "github.com/amrshadid/go-dicom/tag"
)

func main() {
    file, err := os.Open("patient.dcm")
    if err != nil {
        log.Fatal(err)
    }
    defer file.Close()

    // Wrap the file in a byte-order-aware reader
    reader := filebase.NewFileReader(file)

    dicomFile, err := filereader.ReadDICOMFile(reader)
    if err != nil {
        log.Fatal(err)
    }

    // Non-fatal parse issues (unknown tags, retired tags, VR mismatches)
    for _, w := range dicomFile.Warnings {
        log.Println("warning:", w)
    }

    // Convert to a Dataset — nested sequences become child Datasets
    ds := dicomFile.GetDataset()

    // Access elements by tag
    if elem, ok := ds.Get(tag.New(0x0010, 0x0010)); ok { // Patient Name
        fmt.Printf("Patient: %s\n", elem.GetValue())
    }

    fmt.Println("Transfer Syntax:", dicomFile.FileMetaInfo.TransferSyntaxUID)
}
```

### Read a file and write it back

```go
df, _ := filereader.ReadDICOMFile(filebase.NewFileReader(in))

w := filewriter.NewDICOMFileWriter(filebase.NewFileWriter(out))
w.SetFileMetaInfo(&filewriter.FileMetaInfo{ /* ... */ })
for _, e := range filewriter.ElementsFromDataset(df.GetDataset()) {
    _ = w.AddDataElement(e)
}
_ = w.Write()
```

`ElementsFromDataset` descends into sequences. Copying `Value` and ignoring
`Items` writes a file that looks complete with every nested item missing — the
element is present, its length is zero, and nothing reports it.

### Work with Sequences

Nested sequences (SQ) are parsed recursively into child `Dataset` values:

```go
ds := dicomFile.GetDataset()

// (0040,A730) ContentSequence
if seq, err := ds.GetSequence(tag.New(0x0040, 0xA730)); err == nil {
    for i := 0; i < seq.Length(); i++ {
        item, _ := seq.Get(i)
        child := item.(*dataset.Dataset)

        // Child datasets know their parent
        if code, ok := child.Get(tag.New(0x0008, 0x0100)); ok {
            fmt.Printf("item %d code value: %s\n", i, code.GetValue())
        }
    }
}
```

### Command-Line Tools

```bash
# Build the CLI
go build -o go-dicom .

# === File Operations ===
./go-dicom show patient.dcm           # Every element, as stored
./go-dicom show patient.dcm --json    # The same as JSON, with where each element sits in the file
./go-dicom info patient.dcm           # Key metadata and image dimensions
./go-dicom validate ct.dcm            # What its SOP class requires and it lacks (PS3.3 IOD tables)
./go-dicom convert patient.dcm out.json  # Convert to JSON, CSV or NIfTI
./go-dicom convert ct.dcm ct.png --format png --window 40,400   # A PNG or JPEG, as a viewer shows it
./go-dicom codify patient.dcm         # Go source that recreates the file
./go-dicom modify -set PatientName=Doe^Jane -insert 'RequestAttributesSequence[0].RequestedProcedureID=RP1' in.dcm out.dcm  # Edit attributes; syntax and pixels kept
./go-dicom modify -insert-file '(0009,xx10,"ACME",OB)=blob.bin' -delete-all InstanceCreationDate in.dcm out.dcm  # A binary value from a file; every occurrence of an attribute
./go-dicom compress -syntax jpeg-ls ct.dcm ct-jls.dcm    # Every syntax the library writes; lossy ones only with -quality, -near, -ratio or -psnr
./go-dicom decompress ct-jls.dcm ct.dcm                  # Native pixel data again
./go-dicom convert scan.dcm scan.json --format dicom-json   # DICOM JSON (PS3.18 Annex F), sequences and binary values included
./go-dicom create scan.json copy.dcm                         # ...and back; also from a PNG or JPEG, or a PDF
./go-dicom convert scan.dcm scan.xml --format dicom-xml     # The Native DICOM Model (PS3.19 Annex A), dcm2xml's native XML
./go-dicom create scan.xml copy.dcm                          # ...and back
./go-dicom create study.json instances/                         # DICOM JSON array (a WADO-RS metadata response): one file each, by SOP Instance UID
./go-dicom create -template ct.dcm report.pdf report.dcm     # An Encapsulated PDF in the CT's study
./go-dicom anonymize study/ clean/    # De-identify a file or a directory (PS3.15 Annex E)
./go-dicom share -redact 0,0,640,40 us.dcm us.png   # A picture with no attributes, burned-in text blacked out
./go-dicom share -preview us.dcm check.png          # Outline the text a detector finds, to look at
./go-dicom anonymize -redact auto us.dcm clean.dcm  # Black out what it finds; it can miss, so look
./go-dicom anonymize -explain -profile clean-descriptors ct.dcm  # What is done to each attribute, and why; writes nothing
./go-dicom anonymize -encrypt-for lab.pem study/ clean/          # Keep the originals, encrypted for a certificate (PS3.15 E.1.1)
./go-dicom reidentify -key lab.key -cert lab.pem clean/ restored/ # ...and restore them with the private key
./go-dicom diff a.dcm b.dcm           # What differs, element by element; exit 0 equal, 1 different, 2 error
./go-dicom dicomdir study/            # Write study/DICOMDIR (File IDs must be PS3.10 names; --copy-to renames copies)
./go-dicom dicomdir --list study/     # List a DICOMDIR as a tree (--json for a document)
./go-dicom sr report.dcm              # A structured report's content tree as a document (--json too)
./go-dicom tag-doc 0010,0010          # What a tag means, from the dictionary
./go-dicom waveform ecg.dcm           # The multiplex groups and channels of a waveform (-csv 0 for samples)
./go-dicom create -iod '12-lead ECG' -units uV rhythm.csv ecg.dcm   # A waveform instance from a CSV
./go-dicom convert-multiframe -to enhanced series/ enhanced/        # Classic CT, MR or PET images as one enhanced image (-to classic back)

# === Network Operations (like pynetdicom CLI) ===
# Verification (ping a PACS). -aec names the PACS's AE title: servers,
# go-dicom's included, refuse the default ANY-SCP
./go-dicom echoscu -aec PACS pacs.hospital.com:11112

# Answer verification requests. A server with no -allow, -access or TLS
# listens on this machine only (-bind 127.0.0.1) or refuses to start;
# -allow-any opens it to every caller on purpose
./go-dicom echoscp -port 11112 -bind 127.0.0.1

# Send DICOM files (.dcm, .ima, any DICOM format), or every DICOM file in a directory
./go-dicom storescu -aec PACS pacs:11112 study/*.dcm
./go-dicom storescu -aec PACS pacs:11112 study/

# Send 8-bit images as JPEG Baseline when the peer accepts it (lossy)
./go-dicom storescu -aec PACS -jpeg-quality 90 pacs:11112 us/*.dcm
./go-dicom storescu -aec PACS -syntax jpeg-ls pacs:11112 ct/*.dcm   # Any syntax the library writes, by compress's names

# Start a storage server (receive files): on this machine only, or for the
# callers listed
./go-dicom storescp -port 11112 -bind 127.0.0.1 -output ./received/
./go-dicom storescp -port 11112 -allow MODALITY1,10.20.0.0/16 -output ./received/

# Query for patients/studies
./go-dicom findscu -aec PACS -patient-name "Smith*" -level STUDY pacs:11112

# Ask the worklist what is scheduled for this MR today, steps included
./go-dicom findscu -worklist -modality MR -date today -aec RIS ris:104

# Serve a worklist: one file per scheduled exam, read again at every query
./go-dicom wlmscp -dir ./worklist -aet RIS -port 104 -allow MR1,CT1

# Retrieve studies to a destination
./go-dicom movescu -aec PACS -dest MY_SCP -study 1.2.3.4 pacs:11112

# Retrieve on the same association, with no second server to run
./go-dicom getscu -aec PACS -study 1.2.3.4 -output ./retrieved/ pacs:11112

# Ask an archive to take responsibility for instances you have sent
./go-dicom commitscu -aec PACS -instance 1.2.840.10008.5.1.4.1.1.2:1.2.3.4 -wait pacs:11112

# Tell the RIS a scheduled exam has started, then that it is done (MPPS)
./go-dicom mppsscu -aec RIS -patient-id P123 -accession A42 -modality MR ris:104
./go-dicom mppsscu -aec RIS -complete <step uid> -series <series uid> -protocol "T1 AX" ris:104

# Find unified procedure steps waiting, take one, and finish it (UPS)
./go-dicom upsscu -aec TPS -query -state SCHEDULED tps:104
./go-dicom upsscu -aec TPS -claim <step uid> tps:104
./go-dicom upsscu -aec TPS -complete <step uid> -transaction <uid from -claim> tps:104
./go-dicom upsscu -aec TPS -get <step uid> -attrs ProcedureStepState tps:104
./go-dicom upsscu -aec TPS -watch global tps:104             # Subscribe and print each event report

# Log what happens on the association as JSON lines: every PDU with its bytes,
# the presentation contexts as proposed and answered, every DIMSE message
./go-dicom storescu -aec PACS -events trace.jsonl pacs:11112 study/*.dcm

# === DICOMweb (HTTP) ===
# Search, download and upload against a DICOMweb service
./go-dicom qido -match "PatientName=Smith*" -limit 20 https://pacs.hospital.com/dicom-web
./go-dicom wado -study 1.2.3.4 https://pacs.hospital.com/dicom-web ./retrieved/
./go-dicom stow https://pacs.hospital.com/dicom-web study/

# A storage and query/retrieve archive in one command: stores what it is
# sent, indexes it, answers C-FIND, C-MOVE and C-GET against it, and
# commits what it holds (commitscu above works against it)
./go-dicom qrscp -port 11112 -bind 127.0.0.1 -output ./archive/

# The same archive over HTTP as well: DICOMweb search, retrieve and store at
# http://127.0.0.1:8080/dicom-web, on this machine only. To be reached from
# other machines it must be given an address and a token
./go-dicom qrscp -port 11112 -bind 127.0.0.1 -output ./archive/ -web 8080
./go-dicom qido -match "PatientName=smith*" http://127.0.0.1:8080/dicom-web
./go-dicom wado -study 1.2.3.4 http://127.0.0.1:8080/dicom-web ./retrieved/
./go-dicom stow http://127.0.0.1:8080/dicom-web study/
DICOMWEB_TOKEN=... ./go-dicom qrscp -output ./archive/ -allow PRISMA1 -web 0.0.0.0:8080

# Admit only the callers listed: these AE titles, from these addresses. Any
# other is refused before anything is negotiated
./go-dicom qrscp -port 11112 -output ./archive/ -allow PRISMA1,CT_2,10.20.0.0/16
# A title admitted only from its own address, and the list kept in a file
# (one entry to a line, # for comments)
./go-dicom qrscp -port 11112 -output ./archive/ -allow PRISMA1@10.20.1.5 -allow-file modalities.txt
# Per-service rules, move destinations and limits in a JSON policy, and a
# check of what it admits before the server uses it
./go-dicom access-check -access policy.json -aet ARCHIVE
./go-dicom qrscp -port 11112 -aet ARCHIVE -output ./archive/ -access policy.json

# Any network command over TLS. With -tls-ca a server requires a client
# certificate from that CA and a client verifies the server against it
./go-dicom storescp -port 2762 -output ./received/ \
    -tls -tls-cert node.crt -tls-key node.key -tls-ca ca.crt
./go-dicom storescu -aec PACS -tls -tls-cert node.crt -tls-key node.key -tls-ca ca.crt \
    pacs:2762 image.dcm

# Get help — `help <command>` works for every command above
./go-dicom -h
./go-dicom help qrscp
```

## Architecture

### Module Organization

The library is organized into focused packages, each handling a specific DICOM aspect:

#### Core I/O
| Package | Description |
|---------|-------------|
| [filebase](./filebase/) | Low-level binary I/O with byte order handling |
| [filereader](./filereader/) | DICOM file reading (preamble, meta info, dataset) |
| [filereader/attributes](./filereader/attributes/) | The parser alone, for a program that reads attributes and no pixels: the same elements, without linking the codecs |
| [filewriter](./filewriter/) | DICOM file writing with validation |
| [fileutil](./fileutil/) | Byte order detection, padding, caching, codec integration |
| [fileset](./fileset/) | File-set management and DICOMDIR: reads the record tree from its byte offsets, and generates a conformant index |

#### Data Model
| Package | Description |
|---------|-------------|
| [dataset](./dataset/) | Thread-safe in-memory dataset with rich query API |
| [dataelem](./dataelem/) | Data element representation with all 28+ VRs |
| [tag](./tag/) | Tag definitions, dictionary (5,000+ standard tags) |
| [element](./element/) | Value encoding, decoding, and conversion. Deprecated: use `values` and `valuerep` |
| [sequence](./sequence/) | Thread-safe ordered sequence container |
| [uid](./uid/) | UID management, validation, and classification |
| [valuerep](./valuerep/) | Value representation validation and parsing |
| [values](./values/) | Value conversion and encoding |
| [multival](./multival/) | Type-safe multi-value lists. Deprecated: use `values` |

#### Networking (DICOM Upper Layer Protocol)
| Package | Description |
|---------|-------------|
| [network](./network/) | DICOM networking — SCU/SCP, DIMSE services, PDU encoding, TLS |
| [dcmstore](./dcmstore/) | An on-disk store of instances with an index that answers C-FIND at every level, and the handler that makes it an archive: C-STORE, C-FIND, C-GET, C-MOVE and storage commitment. `qrscp` is this package behind a command |
| [matching](./matching/) | C-FIND matching (PS3.4 C.2.2.2) of a query against a data set, sequences item by item, and the answer built from a match; the archive in `dcmstore` matches with it |

#### Encoding and Compression
| Package | Description |
|---------|-------------|
| [charset](./charset/) | 30+ encodings (ISO 2022, Unicode, CJK), applied automatically on read |
| [compress](./compress/) | The pixel data coders, each read and written: DEFLATE, RLE Lossless, JPEG Baseline and Extended, JPEG Lossless, JPEG-LS lossless and near-lossless, JPEG 2000 and HTJ2K through `compress/jpeg2000`, and JPEG XL through `compress/jpegxl`; the MPEG-2, H.264 and HEVC video decoders (`VideoDecoderFor`, `VideoLayers`); the limits on what a decode may cost, and the registry for a decoder of your own |
| [compress/jpeg2000](./compress/jpeg2000/) | JPEG 2000 Part 1 codestreams in pure Go, decoded and encoded, lossless and lossy; High-Throughput JPEG 2000 (Part 15) decoded and encoded too |
| [encaps](./encaps/) | Encapsulated pixel data parsing and frame extraction |

#### Imaging and Clinical
| Package | Description |
|---------|-------------|
| [pixels](./pixels/) | Pixel data access and statistical analysis |
| [overlays](./overlays/) | Overlay groups, ROI analysis, graphics. Deprecated: `Dataset.Overlays` reads overlay planes |
| [volume](./volume/) | A series assembled into a stack with its geometry: slice order along the normal, spacing, pixel spacing, tilted and unevenly spaced stacks with their true geometry, and typed refusals for slices off one line, mixed sizes, duplicates and missing geometry; one file per slice, Enhanced and Legacy Converted multi-frame, or an RT Dose's frames by their Grid Frame Offset Vector |
| [waveforms](./waveforms/) | The Waveform Module (PS3.3 C.10.9): multiplex groups and channels in every sample format, a channel in physical units, the limits of the 16 Waveform Storage IODs, annotations and presentation states |
| [multiframe](./multiframe/) | Classic single-frame CT, MR and PET images to one Legacy Converted Enhanced image and back, and the Query/Retrieve View an archive presents |
| [codes](./codes/) | The Code of a Code Sequence item, and the context groups and coding schemes of PS3.16, generated from the standard |
| [sr](./sr/) | Structured reports: the PS3.3 C.17 content tree, read and written, including by-reference relationships. A tree read and written back keeps everything it was read with. `StructuredReport` alongside it is a simpler bespoke model, written as a content tree that dcmtk and pydicom read |
| [validate](./validate/) | An instance checked against its IOD: modules, attribute Types, value multiplicity, Enumerated Values and Defined Terms, generated from PS3.3; conditions in a fixed form evaluated, those in prose reported as not checked; beyond the tables, value representations, context groups, rules between attributes, retired attributes and private data elements. Compared with dciodvfy in CI |
| [anonymize](./anonymize/) | De-identification per DICOM PS3.15 Annex E — the whole of Table E.1-1, sequences and repeating groups included |

#### Serialization and Utilities
| Package | Description |
|---------|-------------|
| [dicomweb](./dicomweb/) | DICOMweb (PS3.18) over HTTP. `Client`: search (QIDO-RS), retrieve (WADO-RS) and store (STOW-RS). `Server`, an `http.Handler` over an archive: the same three, with metadata, frames, rendered images, thumbnails and bulk data. UPS-RS (`Worklist`), Storage Commitment (`Commitments`), Modality Scheduled and Performed Procedure Steps, each client and server |
| [jsonrep](./jsonrep/) | A flat summary struct of common attributes, for feeding a web API. Not the DICOM JSON Model — see `dataset.ToDICOMJSON` for that. Deprecated |
| [config](./config/) | Thread-safe global configuration |
| [errors](./errors/) | DICOM-specific error types |
| [hooks](./hooks/) | Extensible callback/plugin system |
| [util](./util/) | General utilities (hex dump, dataset info). Deprecated |
| [cli](./cli/) | Command-line interface framework. Deprecated: the command's implementation is in `internal/cli`, and these names are aliases of it |

## Networking Features

### pynetdicom Feature Parity

go-dicom's `network` package provides feature parity with [pynetdicom](https://github.com/pydicom/pynetdicom), reimplemented in Go with goroutines, channels, and `context.Context`.

| Feature | pynetdicom | go-dicom | Notes |
|---------|-----------|----------|-------|
| C-ECHO (Verification) | Yes | Yes | `scu.Echo(ctx)` |
| C-STORE (Storage) | Yes | Yes | `scu.Store(ctx, ds)` |
| C-FIND (Query) | Yes | Yes | `scu.Find(ctx, ds)` — streams via Go channel |
| C-MOVE (Retrieve) | Yes | Yes | `scu.Move(ctx, ds, dest)`; SCP opens an association to the destination AE and transfers via C-STORE sub-operations |
| C-GET (Get) | Yes | Yes | `scu.Get(ctx, ds)` with `SCUConfig.OnCStore`; SCP transfers instances via C-STORE sub-operations |
| N-EVENT-REPORT | Yes | Yes | Full N-DIMSE service support |
| N-GET | Yes | Yes | `scu.NGet` for every attribute, `scu.NGetAttributes` for those named in the Attribute Identifier List; the SCP gives the list to the handler |
| N-SET | Yes | Yes | |
| N-ACTION | Yes | Yes | |
| N-CREATE | Yes | Yes | |
| N-DELETE | Yes | Yes | |
| SCU (Client) | Yes | Yes | `network.NewSCU()` |
| SCP (Server) | Yes | Yes | `network.NewSCP()` with goroutine-per-association |
| TLS Encryption | Yes | Yes | `SCUConfig.TLS` / `SCPConfig.TLS`, and `-tls` on every network command |
| Association Negotiation | Yes | Yes | Full A-ASSOCIATE-RQ/AC/RJ state machine |
| Presentation Context Negotiation | Yes | Yes | Abstract + Transfer Syntax negotiation |
| Extended Negotiation | Yes | Yes | Async ops, SCP/SCU role selection, user identity — negotiated on the wire |
| Storage SOP Classes | 165 | 169 | Every one pynetdicom lists, plus 4 recent standard additions |
| SOP Class UIDs named | 256 | 256 | Full parity, checked against pynetdicom's own table |
| Transfer Syntax Support | 39 | 41 | 4 negotiated by default; `AllTransferSyntaxes()` gives every encapsulated syntax but the SMPTE ST 2110 ones, which are for DICOM-RTV (pynetdicom 2.1 with pydicom 3.0) |
| Storage Commitment | Yes | Yes | N-ACTION request, N-EVENT-REPORT result |
| Query/Retrieve Models | 2 | 4 | Patient Root, Study Root, Patient/Study Only, Modality Worklist |
| Modality Worklist | Yes | Yes | MWL SOP Class with WorklistHandler, matched by package `matching`; `wlmscp` serves a directory of worklist files |
| MPPS | Yes | Yes | N-CREATE/N-SET both directions, verified against pynetdicom; `MPPSHandler` keeps the F.7.2 state machine over a pluggable store |
| Print Management | Yes | Yes | Film session, film box, image box, print action |
| Unified Procedure Step | Yes | Yes | Push and Watch: state machine and Transaction UID enforced by `UPSHandler`, subscriptions and N-EVENT-REPORT fan-out by `UPSSubscriptionStore` |
| Handler Interface | evt_handlers | Handler interface | Go-idiomatic with BaseHandler embedding |
| CLI Tools | 8 | 13 | All 8 of pynetdicom's, plus `commitscu`, `mppsscu`, `upsscu`, `upsscp` and `wlmscp` |
| Async Operations | Thread pool | Goroutines | Native Go concurrency |
| Context/Cancellation | N/A | context.Context | Timeouts, graceful shutdown |

### Limitations

Known gaps, stated plainly so you can judge fit before adopting:

| Area | Status |
|------|--------|
| **Move destination resolution** | A C-MOVE names its destination only by AE title, so the SCP must be told how to reach it via `SCPConfig.MoveDestinations` or `SCPConfig.ResolveMoveDestination`. An unresolvable title is answered with `StatusMoveDestUnknown` rather than guessed at. |
| **Asynchronous operations** | Enforced as an SCU: a negotiated window bounds how many operations are outstanding, each matched to its response by Message ID. C-MOVE and C-GET take the association exclusively. As an SCP, `SCPConfig.MaxOperationsPerformed` above one performs that many of an association's operations at once (C-FIND, C-MOVE, C-ECHO, N-services; C-STORE read beside them; C-GET and storage commitment alone), lowering the window it agrees to; the default is one at a time. |
| **Large result sets** | A C-FIND, C-GET or C-MOVE handler that returns a slice builds all of it before the first result goes out; its context is canceled on C-CANCEL. Implement `CFindStreamer`, `CGetStreamer` or `CMoveStreamer` to send results as they are found; sub-operations are abandoned on cancel either way. |
| **Compressing pixel data** | Seventeen syntaxes are compressed *to*, on a send and in a data set: **RLE Lossless** (`Dataset.CompressRLELosslessInPlace`), **JPEG-LS Lossless** (`Dataset.CompressJPEGLSLosslessInPlace`), **JPEG-LS Near-Lossless** (`.81`, with the error allowed in `NetworkConfig.JPEGLSNear`, losslessly when none is, or `Dataset.CompressJPEGLSNearLosslessInPlace`), **JPEG 2000 Lossless** (`.90`, `Dataset.CompressJPEG2000LosslessInPlace`), **JPEG Lossless** (`.57` and `.70`, `Dataset.CompressJPEGLosslessInPlace` and `CompressJPEGLosslessSV1InPlace`), **JPEG Baseline** for 8-bit images and **JPEG Extended** (`.51`) for unsigned images of 8 or up to 12 bits, both when `NetworkConfig.JPEGQuality` is set (or with `Dataset.CompressJPEGBaselineInPlace` and `CompressJPEGExtendedInPlace`), **lossy JPEG 2000** (`.91`) at the ratio or PSNR in `NetworkConfig.JPEG2000Rate` (or with `Dataset.CompressJPEG2000InPlace`), **JPEG 2000 Part 2 Multi-component** lossless (`.92`, `Dataset.CompressJPEG2000Part2LosslessInPlace`) and lossy (`.93`) at the same rate (`Dataset.CompressJPEG2000Part2InPlace`), **HTJ2K Lossless** and **Lossless RPCL** (`.201`, `.202`, `Dataset.CompressHTJ2KLosslessInPlace` and `CompressHTJ2KLosslessRPCLInPlace`), **lossy HTJ2K** (`.203`) at the same rate (or with `Dataset.CompressHTJ2KInPlace`), **Deflated Image Frame Compression** (`.8.1`, lossless, any image including 1-bit segmentations, `Dataset.CompressDeflatedImageFrameInPlace`), **JPEG XL Lossless** (`.110`, gray or RGB at 8 or 16 bits allocated, `Dataset.CompressJPEGXLLosslessInPlace`), and **JPEG XL** (`.112`) at the distance in `NetworkConfig.JPEGXLDistance` (or with `Dataset.CompressJPEGXLInPlace`). JPEG Baseline codes a color image at full chroma (YBR_FULL), or halved across as YBR_FULL_422 with `NetworkConfig.JPEGChroma422` (`EncoderParams.JPEGChroma422`, `go-dicom compress -chroma 422`). `dataset.PixelEncoders` lists the seventeen, with whether each is lossy and what it takes. Every other compressed target fails rather than sending bytes described as something they are not, with `dataset.ErrNoEncoder`; a lossy target the `NetworkConfig` does not allow fails with `network.ErrLossyNotAllowed`. Nothing lossy is written unasked: JPEG Baseline and Extended need a quality, JPEG-LS Near-Lossless an allowed error, lossy JPEG 2000, JPEG 2000 Part 2 and HTJ2K a rate; lossy JPEG XL a distance. |
| **Concurrent use of one SCU** | Safe to share: several goroutines may use one `SCU`. As many operations overlap as the negotiated asynchronous operations window allows (one when none was negotiated), and the rest wait for a slot. C-MOVE and C-GET wait for the association to themselves. |

### Interoperability

Every release is tested against [pynetdicom](https://github.com/pydicom/pynetdicom) and
[dcmtk](https://dcmtk.org/) in CI — C-ECHO and C-STORE in both directions, C-GET and
C-MOVE sub-operations, storage commitment, MPPS and print management — with the
transferred data verified by pydicom rather than by this library's own reader.

This matters more than the unit suite: every serious defect this project has had was
code agreeing with itself. Reintroducing one of them, the N-SET that named its target
with Affected instead of Requested SOP Instance UID, leaves the unit tests green and
fails the interoperability tests.

```bash
go build -o go-dicom .
PYNETDICOM_BIN=/path/to/venv/bin DCMTK_BIN=/usr/bin ./scripts/check/interop.sh
```

The fixture is pydicom's `CT_small.dcm`, not a file this project generates, so it
exercises encodings the library would not think to produce itself.

### Supported File Formats

The network module works with any DICOM data regardless of source format:

| Format | Extension | Support |
|--------|-----------|---------|
| Standard DICOM | `.dcm` | Full |
| Siemens IMA | `.ima` | Full |
| DICOMDIR | `DICOMDIR` | Read and write. The record tree is built from the byte offsets, so a file whose records are stored out of tree order reads correctly; generated files are verified against pydicom and dcmtk |
| Raw DICOM | (none) | Full |
| DICOM Part 10 | `.dicom` | Full |

### Handler Patterns

```go
// 1. Echo-only (verification server)
scp.SetHandler(&network.EchoHandler{})

// 2. Storage with callback
scp.SetHandler(&network.StorageHandler{
    OnStore: func(ctx context.Context, sopClass, sopInstance string, ds *dataset.Dataset) uint16 {
        // Save to disk, database, cloud storage, etc.
        return network.StatusSuccess
    },
})

// 3. Query/Retrieve with callbacks
scp.SetHandler(&network.QueryRetrieveHandler{
    OnFind: func(ctx context.Context, sopClass string, query *dataset.Dataset) ([]*dataset.Dataset, error) {
        // Search database, return matching results
        return results, nil
    },
})

// 4. Modality Worklist
scp.SetHandler(&network.WorklistHandler{
    OnWorklist: func(ctx context.Context, query *dataset.Dataset) ([]*dataset.Dataset, error) {
        // Return scheduled procedures
        return procedures, nil
    },
})

// 5. Composite handler (mix & match)
h := network.NewCompositeHandler()
h.SetStoreHandler(myStoreHandler)
h.SetFindHandler(myFindHandler)
scp.SetHandler(h)

// 6. Custom handler (implement the interface)
type MyHandler struct { network.BaseHandler }
func (h *MyHandler) HandleCStore(ctx context.Context, req *network.CStoreRequest) (*network.CStoreResponse, error) {
    // Full control over request processing
}
```

### Extended Negotiation

Extended negotiation items are carried in the A-ASSOCIATE-RQ/AC User Information
item. SCP/SCU role selection is what allows an SCU to also act as an SCP for a
SOP Class on an association it initiated — required for C-GET, where the peer
sends C-STORE sub-operations back over the same association.

```go
scu := network.NewSCU(network.SCUConfig{
    CallingAE: "MY_APP",
    CalledAE:  "PACS",
    Address:   "pacs.hospital.com:11112",
    ExtendedNegotiation: &network.ExtendedNegotiation{
        // Allow the peer to send C-STORE back to us for C-GET
        RoleSelections: []network.SCPSCURoleSelection{
            {SOPClassUID: network.CTImageStorageUID, SCURole: true, SCPRole: true},
        },
        // Permit up to 4 outstanding operations in each direction
        AsyncOperations: &network.AsynchronousOperationsWindow{
            MaxOperationsInvoked:   4,
            MaxOperationsPerformed: 4,
        },
        // Authenticate with the remote AE
        UserIdentity: &network.UserIdentityNegotiation{
            Type:           network.UserIdentityUsernamePassword,
            PrimaryField:   []byte("operator"),
            SecondaryField: []byte("password"),
        },
        // Ask for relational queries and combined datetime matching (PS3.4 C.5.1.1)
        SOPClassExtended: []network.SOPClassExtendedNegotiation{{
            SOPClassUID: network.StudyRootQueryRetrieveFind,
            ServiceData: network.QueryExtendedNegotiation{RelationalQueries: true, CombinedDateTime: true}.Encode(),
        }},
    },
})

// After associating, inspect what the peer agreed to
if role, ok := scu.Association().RoleSelectionFor(network.CTImageStorageUID); ok {
    fmt.Println("peer accepted SCP role:", role.SCPRole)
}
if info, ok := scu.Association().AgreedSOPClassExtended(network.StudyRootQueryRetrieveFind); ok {
    fmt.Println("relational queries:", network.DecodeQueryExtendedNegotiation(info).RelationalQueries)
}
```

As an SCP, `SCPConfig.AnswerSOPClassExtended` answers each SOP Class Extended
Negotiation sub-item; `network.AnswerQueryRetrieveNegotiation` answers the
Query/Retrieve classes with what the handler supports, and the agreed bytes
reach the handler in `CFindRequest.ExtendedNegotiation` (and the C-MOVE and
C-GET requests). Without it no sub-item is answered, which agrees to nothing.

### Association Info in Handlers

SCP handlers can read the association's details from the request context
without changing the `Handler` interface:

```go
scp.SetHandler(&network.StorageHandler{
    OnStore: func(ctx context.Context, sopClass, sopInstance string, ds *dataset.Dataset) uint16 {
        // Returns nil when called outside an association, so check it.
        if info := network.AssociationInfoFromContext(ctx); info != nil {
            log.Printf("from %s (%s) via %s",
                info.CallingAE, info.RemoteAddr, info.PeerImplementationVersion)
        }
        return network.StatusSuccess
    },
})
```

## Features

### DICOM Standards Compliance

| Standard | Status |
|----------|--------|
| DICOM PS3.5 - Data Structures and Encoding | Supported (incl. nested sequences, undefined-length items, even-length padding) |
| DICOM PS3.6 - Data Dictionary | Supported (5,000+ tags) |
| DICOM PS3.7 - Message Exchange (DIMSE) | Supported |
| DICOM PS3.8 - Network Communication (Upper Layer) | Supported |
| DICOM PS3.10 - Media Storage and File Format | Supported |
| DICOM PS3.15 - Security (TLS, de-identification) | Supported — the Basic Profile covers every attribute in Table E.1-1, verified to leave none of them unchanged across pydicom's corpus |
| Native DICOM Model (Part 19, XML) | Supported — `dataset.ToDICOMXML`, `WriteDICOMXML`, `FromDICOMXML`: every VR, person name components, sequences, private creators, InlineBinary and BulkData (uri or uuid), text converted to UTF-8 from the Specific Character Set, and documents in an ISO-8859 XML encoding read. Base64 binary is little endian, as in DICOM JSON (dcmtk 3.7.0 writes OW big endian). Compared once with dcm2xml 3.7.0 and the PS3.19 A.1.6 schema on 195 files; the CI tests round trips and fuzzes the reader |
| DICOM JSON Model (Part 18) | Supported — `dataset.ToDICOMJSON`, `FromDICOMJSON`, compared in CI with pydicom's `to_json` on ten corpus files of every encoding. `filereader/attributes.DICOMJSON` writes the same document, byte for byte, from a file's elements without linking `dataset` or the codecs, and gives a `BulkDataURI` for the values a caller chooses. A private attribute whose VR the file does not state takes GDCM's, resolved through the file's own private creator, and is UN with its value as InlineBinary when that is unknown or does not fit |
| ISO 2022 - Character set escape sequences | Supported |

### Performance

Measured against pydicom on its own test corpus, same machine, 300 iterations:

| File | go-dicom | pydicom | |
|---|---|---|---|
| `CT_small.dcm` (39 KB, 258 elements) | 110 µs | 499 µs | **4.5x** |
| `MR_small.dcm` (10 KB, 73 elements) | 23 µs | 219 µs | **9.5x** |
| `rtplan.dcm` (2.7 KB, 36 elements) | 31 µs | 138 µs | **4.5x** |

Reproduce with `go test ./filereader/ -bench=Parse` and the corpus path in
`GODICOM_PYDICOM_DATA`.

### Command-line jobs against dcmtk and pydicom

The table above times the parser inside one process. What a person waits for
is a command, from its start to its exit, so `scripts/check/benchmark.py` runs the
same jobs as whole processes with go-dicom's command line, dcmtk's tools and
pydicom (with pynetdicom for the network), and prints these tables. Nothing in
them is estimated: they are what the script printed.

Date: 2026-12-13. Machine: a GitHub-hosted Linux runner, 4 cores (the
Benchmarks workflow's "Against dcmtk and pydicom" job, run 49114319460).
Versions: go-dicom 1.13 as on `develop` (`ee7854fc`), built with Go 1.26.12;
dcmtk 3.6.9, OpenJPEG 2.5.4, pydicom 3.0.2 with pynetdicom 3.0.4 on Python
3.12.16 and numpy 2.5.5 (the JPEG, JPEG-LS and JPEG 2000 plugins are
pylibjpeg's libjpeg and openjpeg).

Each cell is the median of 10 timed runs after one warm-up run, in
milliseconds; the programs take turns within a row, so a change in the
machine's load reaches all of them alike. The runner is a shared machine
(one-minute load average 1.9 before the jobs and 2.1 after, on 4 cores):
read the figures as the order of magnitude and the ratios. The same job
times v1.12.1 on the same runner in the same run, so a change between
releases shows there first.

The test images are generated by the script (a 2048x2048, 8-bit picture of
gradients, edges and noise), and every compressed file is made by a program
other than the one decoding it: dcmtk's `dcmcrle`, `dcmcjpeg` and `dcmcjpls`,
and OpenJPEG's `opj_compress`. Before anything is timed, the script checks that
every program decodes each lossless file to exactly the samples that were
encoded; for JPEG Baseline, which is lossy, each program's largest difference
from the original is 30 (the same for all three). So the programs are doing
the same job.

- **Read:** `go-dicom show`, `dcmdump`, and `dcmread` then `print(ds)`.
- **Decode:** `go-dicom convert --format nifti` (which decodes and writes the
  pixels), `dcmdrle`, `dcmdjpeg` and `dcmdjpls`, and `dcmread` then
  `pixel_array.tofile`. dcmtk has no JPEG 2000 decoder; `opj_decompress` is
  OpenJPEG's own tool on the codestream of the same image.
- **Send:** a C-STORE of an uncompressed file over loopback: `go-dicom storescu`,
  dcmtk's `storescu` and pynetdicom's `send_c_store`, to the same dcmtk
  `storescp`, and to a server of each one's own project.
- "pydicom (after import)" is the time from after `import pydicom` to the end
  of the job, measured inside the process; the difference from the process
  column is starting Python and importing.

| Read a file and print every element (ms) | go-dicom | dcmtk | pydicom | pydicom (after import) |
|---|---:|---:|---:|---:|
| a 128x128 image, 16 KiB | 11 | 10 | 205 | 0.8 |
| a 2048x2048 image, 4 MiB | 11 | 12 | 208 | 2.6 |
| an 8192x8192 image, 64 MiB | 11 | 39 | 237 | 27 |

| Decode a 2048x2048 image and write the pixels (ms) | go-dicom | dcmtk | pydicom | pydicom (after import) | opj_decompress |
|---|---:|---:|---:|---:|---:|
| RLE Lossless | 37 | 22 | 237 | 27 | n/a |
| JPEG Baseline (lossy) | 60 | 33 | 264 | 56 | n/a |
| JPEG Lossless | 126 | 53 | 355 | 144 | n/a |
| JPEG-LS Lossless | 183 | 143 | 540 | 328 | n/a |
| JPEG 2000 Lossless | 383 | n/a | 523 | 311 | 308 |

`opj_decompress` is OpenJPEG's own tool, run on the codestream of the JPEG 2000 file: dcmtk has no JPEG 2000 decoder, and this is the reference one.

| Send a file over loopback with C-STORE (ms) | go-dicom | dcmtk | pydicom | pydicom (after import) |
|---|---:|---:|---:|---:|
| 4 MiB, to one peer (dcmtk storescp) | 65 | 101 | 367 | 150 |
| 4 MiB, to its own kind of server | 25 | 81 | 299 | 81 |
| 64 MiB, to one peer (dcmtk storescp) | 179 | 120 | 527 | 309 |
| 64 MiB, to its own kind of server | 167 | 120 | 510 | 293 |

What the numbers say, as they are: reading is as fast as dcmtk's, and faster
for the 64 MiB file. Sending 4 MiB is faster than dcmtk's; sending 64 MiB
takes about 1.5 times as long. Decoding is slower than dcmtk's: RLE by about
1.7 times, JPEG Baseline by 1.8, JPEG Lossless by 2.4 and JPEG-LS Lossless by
1.3; JPEG 2000 Lossless takes about 1.25 times as long as OpenJPEG's own tool.
Part of each go-dicom decode is writing its output safely: the command writes
a temporary file, syncs it to disk and renames it into place, so a crash never
leaves half a file, where dcmtk and pydicom write the file and exit. Most of a
pydicom process is starting Python and importing pydicom, which is the whole
of a small job.

Reproduce with `go build -o go-dicom . && GODICOM=./go-dicom DCMTK_BIN=<dcmtk's
directory> python3 scripts/check/benchmark.py` (`--runs` sets the number of timed
runs, `--verbose` prints every timing, `--skip-send` leaves out the network
jobs). It needs numpy, pydicom, pynetdicom, pillow and the pylibjpeg plugins
named above, dcmtk and OpenJPEG; it writes its files to a temporary directory
and removes them.

### Conformance

[CONFORMANCE.md](./CONFORMANCE.md) is a DICOM Conformance Statement in the
structure of PS3.2: the SOP classes negotiated in each role, the transfer
syntaxes, the enforced limits, and a plainly stated list of what the library does
not do. It is the document to hand to someone evaluating go-dicom for a clinical
deployment, and every claim in it was checked against the code rather than
described from memory.

### Transfer Syntax Support

Two capabilities are distinct and worth separating: whether the **data set**
parses, and whether **pixel data** can be decoded. A compressed instance
transfers and stores correctly even when its pixels cannot be decompressed —
which is enough for an archive or a router, and not enough for a viewer.

| Transfer Syntax | Data set | Pixel data | Network |
|-----------------|----------|------------|---------|
| Implicit VR Little Endian | Read/Write | Yes | Yes |
| Explicit VR Little Endian | Read/Write | Yes | Yes |
| Explicit VR Big Endian | Read/Write | Yes | Yes |
| Deflated Explicit VR LE | Read/Write | Yes | Yes |
| RLE Lossless | Read/Write | **Yes** | Yes |
| JPEG Baseline (`.50`) | Read/Write | **Yes** | Yes |
| JPEG Extended (`.51`) | Read/Write | **Yes** | Yes |
| JPEG Lossless (`.57`, `.70`) | Read/Write | **Yes** | Yes |
| JPEG-LS Lossless / Near-Lossless (`.80`, `.81`) | Read/Write | **Yes** | Yes |
| JPEG 2000 Lossless / Lossy (`.90`, `.91`) | Read/Write | **Yes** | Yes |
| HTJ2K (`.201`-`.203`) | Read/Write | **Yes** | Yes |
| JPEG 2000 Part 2 Multi-component (`.92`, `.93`) | Read/Write | **Yes** | Yes |
| JPEG XL (`.110`-`.112`) | Read/Write | **Yes**, lossless (Modular) and lossy (VarDCT) frames, recompressed JPEG; `.110` and `.112` encoded | Yes, as far as decoded |
| MPEG-2 (`.100`-`.101.1`) | Read/Write | **Yes**, every frame | Yes |
| MPEG-4 AVC/H.264 (`.102`-`.106.1`) | Read/Write | **Yes**, every frame, every view of an MVC stream | Yes |
| HEVC/H.265 (`.107`, `.108`) | Read/Write | **Yes**, every frame, the views and layers of MV-HEVC and SHVC | Yes |

Pixel data is returned in the color space the Photometric Interpretation names, so a
`YBR_FULL` instance yields YBR rather than RGB — the same as pydicom — and a JPEG
whose attribute says `RGB` is not converted from YCbCr, whatever its stream's markers
say, as in dcmtk. Both planar configurations, 1 to 64 bits, and subsampled
`YBR_FULL_422` are handled.

High-Throughput JPEG 2000 (ITU-T T.814) decodes through the same decoder: its
HT code-blocks, cleanup and refinement passes, beside everything below. It is
encoded too, in pure Go, in all three syntaxes: lossless (`.201`), lossless in
RPCL order with a tile-part for each resolution (`.202`), and lossy at a ratio
or a PSNR (`.203`).

JPEG 2000 Part 2 Multi-component (`.92`, `.93`) decodes through the same
decoder, with the multiple component transformations of Part 2's Annex J,
the only Part 2 feature PS3.5 A.4.4 allows: dependency and decorrelation
transforms, reversible and irreversible, and the 5/3 and 9/7 wavelet across
components. A multi-frame image held as one codestream whose components are
its frames decodes too. It is encoded a frame a codestream, with Part 1's
tools under Part 2's Rsiz, which OpenJPEG and Apple's decoder both read.

JPEG XL decodes in pure Go (`compress/jpegxl`): frames in Modular mode, the
mode JPEG XL Lossless (`.110`) is coded in, checked sample for sample against
libjxl's `djxl`, and frames in VarDCT mode, which lossy `.112` and the pixel
decode of a recompressed JPEG (`.111`) use, within one level of `djxl` at
8 bits. A recompressed JPEG decodes to RGB, and its data set then says RGB.

JPEG XL Lossless (`.110`) is encoded too, in pure Go (`jpegxl.EncodeLossless`,
`Dataset.CompressJPEGXLLosslessInPlace`, `go-dicom compress -syntax jxl`): a
bare codestream in Modular mode, gray or RGB at 1 to 16 bits, which `djxl`
decodes to the samples given. The coding is plain (the gradient predictor,
YCoCg for RGB, prefix codes, runs as LZ77 copies) and its files are about
the size of JPEG-LS's and of `cjxl -d 0 -e 1`'s.

Lossy JPEG XL (`.112`) is encoded too (`Dataset.CompressJPEGXLInPlace`,
`go-dicom compress -syntax jpeg-xl-lossy -distance N`): the same Modular
frame with each residual quantized, a gray sample within half a step of its
value. The distance sets the step and is not cjxl's perceptual scale; below
0.5 nothing is lost.

Every JPEG XL codestream feature decodes, splines, layers, animation, HLG
and PQ and XYB with an ICC profile included. Two cases are carried and not
decoded: floating point samples, which Pixel Data does not hold
(`jpegxl.DecodeFloat` decodes them), and an XYB image whose ICC profile has no
way into it. Such a file is read, stored, de-identified and sent as it is;
decoding, rendering or redacting its pixels fails with an error that is
`dataset.ErrUndecodedSyntax` to `errors.Is`, and the DICOMweb server answers
406 where the pixels are needed and sends the frames as stored
(`image/jxl`).

MPEG-2, H.264 and HEVC video decode in pure Go, to RGB or to the luma:
`dataset.DecodeVideo` and `VideoFrames` give the frames one at a time, and
`DecodedPixelData`, rendering, DICOMweb and `convert --frame` use them.
H.264 decodes in every profile up to High 4:4:4 and the Extended profile, at
8 to 14 bits, and HEVC in version 1 and the range and screen content
extensions, up to 16 bits; `DecodeVideoLayers` decodes every view of an MVC
or MV-HEVC stream and the layers of SHVC. Each matches the reference
decoder on its conformance suite, bit for bit. A frame predicted from one the
stream does not hold is refused rather than decoded wrongly, and the frames
after it still decode ([CONFORMANCE.md §8.6](./CONFORMANCE.md#86-media-key-object-selection-and-video)).

JPEG 2000 decodes both wavelets at 1 to 16 bits, signed or unsigned, with any
number of tiles and quality layers.
JPEG Extended decodes at both 8 and 12 bits, the 12-bit case in pure Go.
JPEG-LS decodes at 2 to 16 bits, lossless and near-lossless, single or multi component,
in both line- and sample-interleaved modes. A 6 or 7 bit frame that dcmtk coded
without an LSE segment is refused by name: its CharLS uses default thresholds
there that T.87 does not. This library's own frames carry their thresholds in
an LSE segment where the two differ, so dcmtk reads them (CONFORMANCE §8.2).

Values in an Explicit VR Big Endian file are normalised to little endian while
parsing and converted back on write, so byte order never reaches code above
`filereader`.

**RLE Lossless decodes**, single- and multi-frame, grayscale and color, as does
every JPEG syntax in the table above — all in pure Go, with no codec to install
and nothing to register. `Dataset.PixelArray()` decompresses them without being
asked. Verified against pydicom on its own test corpus, and checked in CI on
every push: **all 50** of the files in that corpus pydicom can decode decode
here to the same samples, compared whole rather than by their leading values,
with nothing skipped.

**JPEG 2000 is written as well as read**, lossless: `jpeg2000.Encode` and
`Dataset.CompressJPEG2000LosslessInPlace` produce `.90` with the reversible 5/3
wavelet at 1 to 16 bits, signed or unsigned, gray or color, in pure Go. OpenJPEG
decodes what they write to the samples that went in, which CI checks on every
push over pydicom's corpus. Lossy too: `jpeg2000.EncodeLossy` and
`Dataset.CompressJPEG2000InPlace` write `.91` with the irreversible 9/7 wavelet
at a compression ratio or a PSNR, and OpenJPEG decodes it at the PSNR its own
encoder reaches at the same size.

**Lossless JPEG is written as well as read**: `compress.EncodeJPEGLossless`,
`Dataset.CompressJPEGLosslessInPlace` (`.57`, the predictor that codes each
frame smallest) and `Dataset.CompressJPEGLosslessSV1InPlace` (`.70`) write
Process 14 at 2 to 16 bits, gray or color. dcmtk's `dcmdjpeg` decodes what they
write to the samples that went in, which CI checks over pydicom's corpus.

**JPEG 2000 decodes too**: `.90` and `.91`, both the 5/3
reversible and 9/7 irreversible wavelets, with the reversible and irreversible
component transforms. A reversible codestream matches pydicom sample for sample;
an irreversible one is held to a tolerance of one up to 12 bits and two at 16,
because the 9/7 filter is defined in real arithmetic and ISO 15444-4 grades a
decoder on how close it comes rather than on equality. All five progression
orders, progression order changes, user-defined precincts, the code-block
style options, packed packet headers (PPM, PPT) and a region of interest
decode. Features it does not implement are refused by name rather than
decoded wrongly. Subsampled components decode in the codec, each at its own size; a
DICOM frame with one is refused, since no Photometric Interpretation PS3.5
allows for JPEG 2000 describes it.
[CONFORMANCE.md §8.1](./CONFORMANCE.md#81-pixel-data) lists every one.

**Compressed frames can be extracted**, which is the step before decoding. For a
compressed instance, `PixelData` holds the encapsulation exactly as it appears in
the file — the Basic Offset Table and each fragment with its `(FFFE,E000)`
header, the same bytes pydicom exposes — so frames can be separated and handed to
a decoder of your choosing:

```go
frames, err := ds.ExtractEncapsulatedFrames() // fragments and offset table
frame, err := ds.GetEncapsulatedFrame(0)      // one frame, still compressed
```

Multi-frame compressed images split correctly; verified against pydicom on
`SC_rgb_rle_2frame.dcm`.

To put your own decoder in place of a bundled one — a faster codec, a CGO
binding, or one that accepts something this module refuses:

```go
compress.GetExternalRegistry().RegisterExternalDecoder(compress.JPEG_2000, myDecoder)
```

Every codec in the registry now has a pure-Go decoder, so registering is about
substitution rather than filling a gap. Whatever is registered last is what
`Dataset.PixelArray()` uses.

Any type with `Decompress([]byte) ([]byte, error)` and `CanDecompress([]byte) bool`
will do; `Dataset.PixelArray()` routes frames through it automatically once
registered. `compress.GetExternalCompressionStatus()` reports which codecs
currently have a decoder.

### Thread Safety

All mutable data structures use `sync.RWMutex` for concurrent access. Datasets, sequences, and managers are safe for concurrent reads with exclusive writes. The SCP server spawns a goroutine per association for concurrent client handling.

### De-identification Profiles

The `anonymize` package supports multiple de-identification profiles per DICOM PS3.15:

- **Basic Profile** - Standard tag removal/replacement
- **Clean Descriptors** - Remove text descriptions
- **Clean Graphics** - Clean annotation text, keep overlays you cleaned (or a detector searched), remove the rest
- **Retain Long Full Dates** - Keep dates for longitudinal studies
- **Retain Long Modified Dates** - Move each patient's dates by a keyed shift, keeping intervals
- **Retain Patient Characteristics** - Keep age, sex, size, weight
- **Retain Device Identity** - Keep device information
- **Retain UIDs** - Keep original UIDs
- **Retain Safe Private** - Keep safe private tags

Text drawn into the pixels is not an attribute. `-redact x,y,w,h` blacks out rectangles you name, and `-redact auto` blacks out what a built-in detector finds (`anonymize.NewTextDetector`, pure Go, no OCR engine). The detector is not a promise: it misses text that is faint, very small, hand written or drawn over a busy part of the picture, so an automatic redaction is recorded as unverified and the image is never marked as free of burned-in text by it. When what it finds covers more than a quarter of the picture, which on the measured scans means it took anatomy for lettering, `-redact auto` refuses by name and writes nothing rather than black out the scan. `share -preview` and `-detect` show what it finds before anything is changed. Redaction works a frame at a time, with the pixels left in the input file: a 1 GB, 500-frame image is redacted in about 25 MB, and a compressed one in under 50 MB, however large the image.

## Building

```bash
# Build the library
go build ./...

# Build the CLI tool
go build -o go-dicom .

# Run all tests
go test -race ./...

# Run network tests specifically
go test -v ./network/...

# Run tests with coverage
go test -race -coverprofile=coverage.out ./... && go tool cover -html=coverage.out

# Run linter
golangci-lint run ./...
```

## Examples

Coming from another toolkit: [Coming from pydicom](./docs/coming-from-pydicom.md)
and [Coming from dcmtk](./docs/coming-from-dcmtk.md) map the calls and commands
you know to their equivalents here, and [Examples](./docs/examples.md) shows the
common jobs as command lines and as Go, every Go sample run by `go test`
([`examples/commonjobs`](./examples/commonjobs/)).

See the [examples](./examples/) directory for complete working examples:

- **[Read DICOM](./examples/input_output/read_dicom/)** - Reading DICOM files and accessing elements
- **[Write DICOM](./examples/input_output/write_dicom/)** - Creating DICOM files from scratch
- **[Modify DICOM](./examples/input_output/modify_dicom/)** - Modifying existing DICOM files
- **[Print Dataset](./examples/input_output/printing_dataset/)** - Displaying dataset contents
- **[Sequences](./examples/metadata_processing/sequences/)** - Working with nested sequences
- **[Image Processing](./examples/image_processing/)** - Reslicing, downsizing, waveforms
- **[Networking](./examples/networking/)** - SCU/SCP, C-ECHO, C-STORE, C-FIND, handler patterns

## Contributing

Contributions are welcome. Please read [CONTRIBUTING.md](./CONTRIBUTING.md) for guidelines.

1. Fork the repository
2. Create a feature branch (`git checkout -b feature/my-feature`)
3. Make your changes with tests
4. Run `make all` to verify
5. Submit a pull request

## Security

For security concerns, especially regarding Protected Health Information (PHI), please see [SECURITY.md](./SECURITY.md).

## License

MIT License - see [LICENSE](./LICENSE) for details.

## Acknowledgments

- [DICOM Standard](https://www.dicomstandard.org/) - The foundation this library is built on
- [pydicom](https://pydicom.github.io/) - Python DICOM library that inspired the API design
- [pynetdicom](https://github.com/pydicom/pynetdicom) - Python DICOM networking library that inspired the network module
- [Go Community](https://golang.org/) - Excellent standard library and ecosystem

## Resources

- [DICOM Standard Browser](https://dicom.innolitics.com/ciods) - Interactive tag browser
- [pynetdicom Documentation](https://pydicom.github.io/pynetdicom/) - Reference for DICOM networking concepts
- [DICOM PS3.5 - Data Structures](https://dicom.nema.org/medical/dicom/current/output/html/part05.html)
- [DICOM PS3.6 - Data Dictionary](https://dicom.nema.org/medical/dicom/current/output/html/part06.html)
- [DICOM PS3.7 - Message Exchange](https://dicom.nema.org/medical/dicom/current/output/html/part07.html)
- [DICOM PS3.8 - Network Communication](https://dicom.nema.org/medical/dicom/current/output/html/part08.html)
- [DICOM PS3.10 - Media Storage](https://dicom.nema.org/medical/dicom/current/output/html/part10.html)
- [DICOM PS3.15 - Security Profiles](https://dicom.nema.org/medical/dicom/current/output/html/part15.html)
