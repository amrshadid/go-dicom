# Built with go-dicom

What go-dicom is used for in practice: projects built on it, and which parts
of the library each one leans on. Each has its own repository, license and
state of readiness.

## NoPACs: a medical imaging archive

[NoPACs](https://github.com/amrshadid/nopacs) is a medical imaging archive in
one Go module, built as two static binaries: a server and a command line. It
receives DICOM, de-identifies it, routes it to a storage, catalogs it as
patient, study and series, and serves it to other systems through an API with
keys, as a core that research and clinical platforms are built on.

> [!IMPORTANT]
> NoPACs is in early development and has no release yet. It is **not a
> cleared medical device**: a site that uses it in clinical care is
> responsible for its own validation and regulatory obligations. Until a
> de-identification profile has been checked on test data, send it only
> synthetic or public test data. See its
> [README](https://github.com/amrshadid/nopacs#readme).

### What it does

- **Receives** DICOM over the network, per tenant, from callers it lists, and
  over STOW-RS for the keys it lists.
- **De-identifies** what it receives by profile, and checks the result again.
- **Archives** each study to a directory or an S3 bucket as patient / study /
  series, with a manifest and checksums verified against what was sent, and a
  quarantine (with its reason) for what cannot be archived.
- **Serves** the archive back: a catalog, each instance's header as JSON, and
  DICOMweb (QIDO-RS, WADO-RS, STOW-RS); C-FIND, C-MOVE and C-GET for viewers
  and workstations.
- **Speaks to scanners** the way they expect an archive to: storage
  commitment, a modality worklist with MPPS.
- **Sends on** archived studies to other systems over DIMSE and STOW-RS, and
  queries other archives to pull studies in.

### How it uses go-dicom

```mermaid
flowchart TB
  M(["Modalities and PACS"]) -->|"C-STORE, C-FIND,<br/>C-MOVE, C-GET"| N["network<br/>SCP and SCU"]
  W(["Web clients"]) -->|"QIDO, WADO, STOW"| WEB["dicomweb"]
  N --> D["dataset · tag · dataelem<br/>filereader · filewriter"]
  WEB --> D
  D --> A["anonymize<br/>de-identification profiles"]
  D --> C["compress · encaps<br/>pixel data"]
  D --> Q["matching<br/>query keys"]
  A --> S[("NoPACs archive<br/>directory or S3")]
  C --> S
  Q --> S
  classDef core fill:#f3e9e6,stroke:#c8201a,stroke-width:2px,color:#141414
  class D core
```

| go-dicom part | What NoPACs does with it |
|---|---|
| [`network`](packages/network.md) | Its DICOM receivers (C-STORE, C-FIND, C-MOVE, C-GET, storage commitment, worklist, MPPS) and its sending and pulling (SCU) |
| [`dicomweb`](packages/dicomweb.md) | STOW-RS receiving and sending on |
| [`dataset`](packages/dataset.md), [`tag`](packages/tag.md), [`dataelem`](packages/dataelem.md) | Every header it reads, indexes, corrects or answers with |
| [`filereader`](packages/filereader.md), [`filewriter`](packages/filewriter.md) | Reading what arrives, with bounded reads for untrusted input, and writing what it archives |
| [`anonymize`](packages/anonymize.md) | Its de-identification profiles and the check after them |
| [`compress`](packages/compress.md), [`encaps`](packages/encaps.md) | Pixel data: frames, transcoding, rendered images |
| [`matching`](packages/matching.md) | Answering C-FIND and QIDO-RS queries |
| [`charset`](packages/charset.md), [`validate`](packages/validate.md), [`uid`](packages/uid.md) | Text in its declared character set, instance checks, new UIDs |

NoPACs is also how much of go-dicom gets checked against real use: what it
needs from the library is asked for, built here, and pinned there before a
release.

## Your project here

Built something on go-dicom? Open a
[discussion](https://github.com/amrshadid/go-dicom/discussions) with a link
and a line on what it does, and it can be listed here.

## See also

- [Getting started](getting-started.md)
- [Contributing and reporting](contributing.md)
- [Conformance statement](../CONFORMANCE.md)
