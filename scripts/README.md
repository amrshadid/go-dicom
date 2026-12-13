# scripts

What the library's build, tests and CI run that is not Go library code.
Each folder holds one kind of script.

| Folder | What is in it | Run by |
|---|---|---|
| `gen/` | Generators of Go tables from the DICOM Standard (PS3.3, 3.4, 3.6, 3.15, 3.16) and from pydicom's private dictionary. `standard.sh EDITION` runs them all and checks each download against `standard.sha256`. | `standard-edition.yml`; by hand when the edition moves |
| `check/` | Checks of this library against other implementations: `interop.sh` (pynetdicom, DCMTK, Orthanc), `deid-tools.py` (pydicom deid, dicom-anonymizer), `benchmark.py` (DCMTK, pydicom), and the Go helpers `roundtrip` and `jpeglossless`. | the interop CI job; Go tests |
| `fixtures/` | Writers of committed test fixtures, each checked by an outside library (pydicom, libjpeg). Run once when a fixture changes; the output is committed. | by hand |
| `tools/` | Installers of the outside tools the checks use, each pinned and hash-checked (dcm4che, dcmqi, DCMTK's dcmdump, dicom3tools, the MPEG-2 reference decoder mpeg2decode, a static ffmpeg build for the video job), `fetch-mpeg2-conformance.sh`, `fetch-h264-conformance.sh` and `fetch-hevc-conformance.sh`, which fetch the ISO/IEC 13818-4, H.264.1 and H.265.1 conformance bitstreams, and `dcm4chee-arc.sh`, which starts and stops the archive's containers. | the interop and video CI jobs; the MPEG-2, H.264 and H.265 decoder tests |
| `lib/sh/` | Shell helpers of CI and the release: `release-tag.sh` (whether a push to main publishes), `fuzz-targets.sh` (the fuzz targets), `api-diff.sh` (the exported API against a released tag) with `api-diff-accepted.txt`, `test-outcomes.sh` (records every test CI runs and lists the ones that ran in no job, the skip audit), `download.sh` (a download that gives up a stalled transfer and tries again, for the conformance streams, ffmpeg and the standard). | the test, fuzz and release workflows |
| `requirements/` | The Python packages of each check, one file per virtual environment: `interop.txt`, `authoring.txt`, `deid.txt`. | the interop CI job; a laptop |

## Conventions

Every script starts the same way:

1. A shebang (`#!/usr/bin/env bash`, `#!/usr/bin/env python3`; `#!/bin/sh`
   for the POSIX-only `gen/standard.sh`).
2. `SPDX-License-Identifier: MIT`.
3. A header comment, or the module docstring: what the script does and why,
   how to run it, and a `Needs:` line naming what it needs installed.
4. Shell: `set -euo pipefail` (`set -eu` in POSIX sh). Python is run with
   `-I` so the working directory cannot shadow a module.

Outside tools are pinned and checked by hash: a version under a tag, an image
by digest, a download by SHA-256. A Python check lists its packages in
`requirements/`, not inline in a workflow, so CI and a laptop install the
same set. Paths are given from the repository root
(`scripts/check/interop.sh`), as the workflows and the docs cite them.

A new script goes in the folder of its kind. If a script fits none of them,
that is the moment to add a folder here, not to put the script loose in
`scripts/`.
