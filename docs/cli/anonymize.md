# anonymize

De-identifies a DICOM file, or every DICOM file under a directory, with the
Basic Application Level Confidentiality Profile of PS3.15 Annex E and,
optionally, one of its options. The input is never changed.

## When to use it

Use `anonymize` before files leave the place they were made: for research,
teaching, a bug report or a second opinion. It removes or replaces the
attributes PS3.15 Table E.1-1 lists, replaces UIDs consistently across the
run so a study stays one study, sets Patient Identity Removed to `YES`, and
records the method in De-identification Method.

It also deals with text burned into the pixels, which no attribute holds:
an image that may carry it is refused until you say where the text is
(`-redact`), let a detector find it (`-redact auto`), or say there is none
(`-allow-burned-in`).

`-explain` shows what it would do to each attribute of a file, and why,
before anything is written. `-encrypt-for` keeps the originals, encrypted for
a certificate, so that a registry can restore them with
[reidentify](reidentify.md).

It does not rename files, so a file name that identifies the patient still
does. It does not write a DICOMDIR (write a new one with
[dicomdir](dicomdir.md)). To hand on a picture rather than a DICOM file, use
[share](share.md).

dcmtk has no single tool for this (`dcmodify -ea` per attribute comes
closest); pydicom users usually write a script, or use `deid`.

## Examples

### One file

```bash
go-dicom anonymize scan.dcm clean.dcm
```

```
De-identified 1 file(s)
```

```bash
go-dicom show clean.dcm::DeidentificationMethod
```

```
0012,0063    LO  42      Basic Application Confidentiality Profile
```

### A whole study

```bash
go-dicom anonymize study/ clean-study/
```

```
skipped notes.txt: not a DICOM file
De-identified 2 file(s), skipped 1
```

The directory is walked, and each DICOM file is written under the output at
the same relative path. Files that are not DICOM are named and left out.
Give the whole study in one run: the new UIDs are consistent within a run,
not between runs.

### Keep the dates, and keep the UID mapping

```bash
go-dicom anonymize -profile retain-dates -uid-map uids.json study/ clean-study/
```

```json
{
  "1.3.6.1.4.1.5962.1.1.1.1.1.20040119072730.12322": "2.25.71595864987662876829484160226624910532",
  …
```

The new UIDs are random `2.25` UIDs, different on every run. To continue
a run's UIDs in a later one, give its map back with `-seed-uid-map` (it may
be the same file as `-uid-map`, which is then written back with the new
UIDs added):

```bash
go-dicom anonymize -seed-uid-map uids.json -uid-map uids.json more/ clean-more/
```

### The same UIDs from every run, with a key

```bash
go-dicom anonymize -uids keyed -key-file uid.key study/ clean-study/
```

With `-uids keyed`, each new UID is derived from the original with
HMAC-SHA256 under the key in `-key-file` (at least 16 bytes, raw or written
as hex), so every run and every machine with the same key gives the same
UIDs and no map is kept. The key file is refused when its group or others
can read it. `-uid-map` and `-seed-uid-map` do not go with `-uids keyed`.

`-key-file` is used by `-uids keyed`, `-pseudonymize`, the keyed date shift
of `retain-dates-modified` and, with `retain-device-identity`, the AE
titles that option cleans: each is written as a keyed pseudonym of 16
characters, the same for one device in every file and every run with the key,
instead of `DEIDENTIFIED`. A key none of these uses is refused.

The same key gives keyed pseudonyms with `-pseudonymize`, a list of `id`
(Patient ID, with its issuer), `name` (Patient's Name, written as `ANON^`
and a code), `accession` and `study-id`:

```bash
go-dicom anonymize -pseudonymize id,name -key-file uid.key study/ clean-study/
```

### Shift the dates

```bash
go-dicom anonymize -profile retain-dates-modified -key-file uid.key study/ clean-study/
```

Every date of a patient moves by the same number of days, derived from the
key and the patient, so intervals hold and the dates are gone; another run
with the same key gives the same patient the same shift. `-date-shift
min:max` sets the range (default `-3650:-365`, one to ten years earlier),
`-preserve-weekday` shifts by whole weeks, and `-date-shift-fixed N`
moves every file by N days with no key. Times are kept; a date that cannot
be read as one is removed or emptied as the Basic Profile says.

`-profile` applies Annex E options on top of the Basic Profile, one or
several separated by commas (`-profile retain-uids,retain-dates`):
`clean-descriptors`, `clean-graphics`, `clean-structured-content`,
`retain-dates` (or `retain-dates-full`), `retain-dates-modified`,
`retain-patient-characteristics`,
`retain-device-identity`, `retain-institution-identity`, `retain-uids` or
`retain-safe-private`. Each applies its whole column of PS3.15 Table E.1-1;
the [de-identification guide](../guides/deidentification.md#profiles-and-options)
lists what each keeps and which wins where two disagree.

> [!CAUTION]
> The `-uid-map` file links the output back to the originals, and so to the
> patient; so does the key of `-uids keyed`, for any original UID its holder
> knows. Keep them apart from the output, or do not write the map.

### An ultrasound image with text in the picture

```bash
go-dicom anonymize us.dcm clean.dcm
```

```
Error: anonymize: us.dcm: it may hold text burned into the pixels: its modality is US (ultrasound), and Burned In Annotation (0028,0301) does not say there is none. Give -redact x,y,width,height for where the text is, -redact auto to fill what a detector finds, or -allow-burned-in if there is none
```

```bash
go-dicom anonymize -redact 0,0,320,60 us.dcm clean.dcm
```

`-redact x,y,w,h` fills a rectangle with black in every frame, counted in
pixels from the top left; repeat it for more rectangles. The output says
Burned In Annotation `NO` and records the Clean Pixel Data Option.

### Let a detector find the text

```bash
go-dicom anonymize -detect us.dcm
```

```
248,10,63,43
8,11,78,42
140,19,44,10
…
```

```bash
go-dicom anonymize -redact auto us.dcm clean.dcm
```

```
  us.dcm: 10 region(s) detected and filled
De-identified 1 file(s)
```

`-detect` prints the regions in the form `-redact` takes and writes nothing.
`-redact auto` fills them, leaves Burned In Annotation as it was, and records
"Burned-in text redacted where detected, unverified" in the method.

> [!WARNING]
> A detector misses faint, small, handwritten or busy-background text. Look
> at each image before it leaves you.

### See what it will do, before it does it

```bash
go-dicom anonymize -explain -profile clean-descriptors ct.dcm
```

```
(0008,0016)	SOPClassUID	-	Basic Profile	keep
(0008,0018)	SOPInstanceUID	U	Basic Profile	uid
(0008,0080)	InstitutionName	X/Z/D	Basic Profile	dummy
(0010,0010)	PatientName	Z	Basic Profile	empty
(0010,0020)	PatientID	Z/D	Basic Profile	dummy
(0020,000D)	StudyInstanceUID	U	Basic Profile	uid
…
```

`-explain` takes one file (or a directory, whose first DICOM file it reads),
the same `-profile` and the other options as a run would, and writes
nothing. It prints one line for each attribute of the file's top level,
separated by tabs: the tag, the keyword, the code of PS3.15 Table E.1-1 that
applies (`-` when the table lists none, and the attribute is kept), the
column that code is from (`Basic Profile` or the option that overrides it)
and the action: `remove`, `empty`, `replace`, `keep`, `clean`, `uid` or
`dummy`. Items of sequences are de-identified by the same rules and are not
listed.

### Clean the text that says who

```bash
go-dicom anonymize -profile clean-descriptors,retain-patient-characteristics study/ clean/
go-dicom anonymize -profile clean-descriptors -clean-text scrub study/ clean/
```

Text an option keeps in a cleaned form (a description, a comment, a
characteristic of the patient) is replaced by `CLEANED` with `-clean-text
replace`, the default. With `-clean-text scrub` the text stays and what the
file itself names as identifying is taken out of it: the patient's name and
its parts, the IDs, the dates and the places in the attributes the profile
removes or replaces. It cannot know who else the text names, so it keeps
text about anyone the file does not name elsewhere, and says so on the
standard error. Read what it leaves before the file goes out.

`-clean-text` does nothing unless an option in `-profile` marks an attribute
C.

### Choose for the SOP class

```bash
go-dicom anonymize -choices iod study/ clean/
```

Where Table E.1-1 gives a choice (`X/Z`, `X/D`, `X/Z/D`, `Z/D`, `X/Z/U*`),
`-choices keep`, the default, keeps the attribute, emptied or given a dummy.
`-choices iod` takes the first code of the choice the instance's IOD allows
(PS3.3 gives each attribute a Type): an attribute no module requires is
removed, one that must be present is emptied or given a dummy, and one that
must have a value gets the dummy. Check what each does to a file with
`-explain -choices iod`.

### Keep the originals for a registry

```bash
go-dicom anonymize -encrypt-for registry.pem study/ clean-study/
go-dicom reidentify -key registry.key -cert registry.pem clean-study/ restored/
```

`-encrypt-for` takes a PEM file of one or more RSA certificates and can be
given more than once. The run keeps the original of every attribute it
changes or removes, encrypted for each certificate, in the Encrypted
Attributes Sequence (0400,0500) of the output (PS3.15 E.1.1); nobody without
a key of one of them can read it. [reidentify](reidentify.md) puts the
attributes back. Pixel Data is never part of it, so a redacted image stays
redacted. `-key-transport pkcs1|oaep` (default `pkcs1`, as the standard says;
`oaep` is RSAES-OAEP with SHA-256) and `-cipher aes128|aes256` (default
`aes128`) say how, and are refused without `-encrypt-for`.

> [!WARNING]
> The output then holds the original data, in a form its recipients can open.
> It is de-identified for everyone else, and for them it is not: send it to
> the recipients only. Values of any size are read into memory: every value
> but the image's own Pixel Data, the Pixel Data of an icon inside a sequence
> included.

### Overlays

```bash
go-dicom anonymize -profile clean-graphics -overlay-redact 6000:0,0,512,40 ct.dcm clean.dcm
go-dicom anonymize -profile clean-graphics -overlay-redact auto ct.dcm clean.dcm
```

Without it an overlay is removed with its group, as the Basic Profile says.
`-overlay-redact group:x,y,w,h` (the group in hex, `6000` to `601E`, counted
from the overlay's top left bit; repeat it) fills a rectangle of that
overlay with zero bits, and keeps the overlay. The rectangles have to cover
all the text: that is the claim the output makes. `-overlay-redact auto`
lets the detector of `-redact auto` look at each overlay, and warns on the
standard error that it can miss; the overlay is then recorded as unverified.
Both need `clean-graphics` in `-profile` and are refused without it. A file
with no overlay in a named group is not an error.

## Notes

- The text a compressed frame carries outside its pixels (JPEG comment and
  application segments, JPEG 2000 and HTJ2K COM segments, JPEG XL metadata
  boxes) is cut out by default, without decoding, so the samples are the
  same; `-keep-jpeg-text` leaves it in. A frame in a syntax that is not
  searched (video) is named on the standard error and written as it is;
  `-require-text-clean` skips that file instead.
- Unless `-redact` is given the pixels are never read into memory; they are
  copied as the output is written. A redacted compressed image is written
  uncompressed, so nothing is encoded again and no quality is lost.
- An image is taken to hold burned-in text when Burned In Annotation is
  `YES`, or when it is of a kind that often does (ultrasound, endoscopy,
  secondary and screen captures) and does not say `NO`.
- When what `-redact auto` finds covers more than a quarter of the picture,
  nothing is filled and that file is not written.
- What the profile keeps is written as the file had it, byte for byte: the
  same VR, padding and character set (a Latin-1 file stays Latin-1 unless a
  replaced value needs another set). The file meta is the anonymizer's own:
  the file's Private Information and Source Application Entity Title are not
  carried over.
- An output file that already exists is replaced whole, and so is the
  `-uid-map` file: a failed or interrupted write leaves the file that was there and no temporary file. Writing over the input itself is
  refused: `the output is the input; the original would be lost`.
- Exit status is 0 when every DICOM file was written and 1 on any error.

## See also

- [reidentify](reidentify.md), [share](share.md), [modify](modify.md), [diff](diff.md), [dicomdir](dicomdir.md)
- [De-identification](../guides/deidentification.md)
- [Examples](../examples.md)
