# DICOMweb server

How to serve an archive over HTTP with
[`dicomweb.Server`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#Server),
or with `qrscp -web`. The server answers QIDO-RS, WADO-RS and STOW-RS over a
`Backend`, and `*dcmstore.Store` is one.

## Overview

`Server` is an `http.Handler`. It reads requests, picks the response form,
and leaves storing and matching to the `Backend`. One archive can then answer
a DIMSE peer and an HTTP client alike.

```mermaid
flowchart LR
    C[HTTP client] --> M["http.ServeMux /dicom-web/"]
    M --> A[your auth handler]
    A --> S["dicomweb.Server"]
    S -->|"Query, Locate, Open, Put"| B[Backend]
    B --> D[("dcmstore.Store or your own")]
    P[DIMSE peer] --> Q["network SCP"] --> D
```

> [!WARNING]
> `Server` does no authentication. Whatever wraps it decides who gets in.
> Do not mount it bare on an address other machines can reach.

## Serving a dcmstore archive

```go
store, err := dcmstore.Open(dir)
if err != nil {
	return err
}
defer store.Close()
mux := http.NewServeMux()
mux.Handle("/dicom-web/", http.StripPrefix("/dicom-web",
	requireToken("s3cret", dicomweb.NewServer(store, dicomweb.WithMaxStoreBytes(1<<30)))))

l, err := net.Listen("tcp", "127.0.0.1:41090")
if err != nil {
	return err
}
srv := &http.Server{Handler: mux}
go srv.Serve(l)
defer srv.Close()
```

The paths are relative to where the handler is mounted, so the service at
`/dicom-web` goes through `http.StripPrefix`. The token check is a plain
wrapper:

```go
// requireToken refuses a request without the bearer token.
func requireToken(token string, next http.Handler) http.Handler {
	want := []byte("Bearer " + token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), want) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="dicomweb"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}
```

A client with the token stored and searched. A client without it got
`answered 401 Unauthorized: unauthorized`.

| Option | Effect |
|---|---|
| `WithMaxStoreBytes(n)` | Bounds the body of one STOW request. Past it the server answers 413. Default 4 GiB (`DefaultMaxStoreBytes`). |
| `WithMaxHeaderBytes(n)` | Bounds what is held of a part streamed to a `StreamBackend` before its SOP Instance UID, study and series have been read. A part whose identifying attributes lie past it is refused, unlisted. Default 64 MiB (`DefaultMaxHeaderBytes`). |
| `WithFrameEncoding(e)` | How much a frame encoded on request into a lossy syntax may lose. Default `DefaultFrameEncoding`: JPEG quality 90, JPEG-LS NEAR 2, JPEG 2000 at 10:1, JPEG XL (`image/jxl` with 1.2.840.10008.1.2.4.112) at distance 1. |

A backend that is also a `StreamBackend` (`*dcmstore.Store` is) is given
each stored instance as its bytes arrive: the server reads a part as far as
the attributes that identify it, refuses it there if it is of another study
(A900), and hands the backend the file byte for byte through `PutStream`. A
request then holds no more of an instance than its header, however large its
pixel data. Any other backend is given a data set read whole, through `Put`.

A `Server` holds no state of its own. It is safe for use by several
goroutines when its `Backend` is. Every response carries
`X-Content-Type-Options: nosniff`.

## Routes

| Method and path | Service | Answers |
|---|---|---|
| `GET /studies`, `/series`, `/instances` | QIDO-RS | DICOM JSON, or [XML](#json-and-xml); 200 and `[]` when nothing matches (PS3.18 10.6.3, CP-2473) |
| `GET /studies/{study}/series`, `.../series/{series}/instances`, `/studies/{study}/instances` | QIDO-RS | the same, within a study or series |
| `GET /studies/{study}[/series/{series}[/instances/{instance}]]` | WADO-RS | `multipart/related; type="application/dicom"` |
| `GET` any of those with `/metadata` | WADO-RS | DICOM JSON or [XML](#json-and-xml), with a BulkDataURI for each value left out |
| `GET .../instances/{instance}/frames/{list}` | WADO-RS | one part per frame |
| `GET .../instances/{instance}/bulkdata/{tag}` | WADO-RS | one value, `application/octet-stream` |
| `GET` a study, series or instance with `/bulkdata` | WADO-RS | every bulk value, one part each |
| `GET` an instance or its frames with `/rendered` or `/thumbnail` | WADO-RS | `image/jpeg` (default) or `image/png` |
| `GET /studies/{study}/thumbnail`, `.../series/{series}/thumbnail` | WADO-RS | the first image's first frame |
| `POST /studies`, `POST /studies/{study}` | STOW-RS | 200 all kept, 202 some, 409 none |
| `GET /{npi-name}` | Non-Patient Instance search (PS3.18 12.6) | DICOM JSON or XML of the category's instances that match, each with its Retrieve URL; 200 and `[]` when nothing matches |
| `GET /{npi-name}/{uid}` | Non-Patient Instance retrieve (12.4) | DICOM JSON (default), XML, or the file as `application/dicom`; 404 for an instance of another category |
| `POST /{npi-name}`, `POST /{npi-name}/{uid}` | Non-Patient Instance store (12.5) | as STOW-RS; an instance of another category, or another UID, is refused |
| `OPTIONS /`, `OPTIONS /{any resource}` | Retrieve Capabilities (PS3.18 8.9) | a WADL document (Annex H) of the resource and those under it, its methods, parameters and media types; `application/json` in Annex G's form when asked; Allow lists the resource's methods |
| `GET /?requestType=WADO&studyUID=…&seriesUID=…&objectUID=…` | WADO-URI (PS3.18 9) | the instance as `application/dicom` (Explicit VR Little Endian unless `transferSyntax` names another; `anonymize=yes` de-identified), or rendered: `image/jpeg` (default), `image/png` or `image/gif` of an image, an animated GIF of several frames, `text/html` or `text/plain` of a report, an encapsulated document as itself |

`Server.WADOURI()` answers the URI service at a path of its own, as
`qrscp -web` does at `/wado`: `mux.Handle("/wado", server.WADOURI())`.

`{npi-name}` is `color-palettes`, `defined-procedure-protocols`,
`hanging-protocols`, `implant-templates`, `inventories` or
`protocol-approvals` (PS3.18 Table 12.1.1-1). Search and retrieve need a
backend that is a `NonPatientBackend` (`*dcmstore.Store` is); another
answers them with 404.

These are real answers from `qrscp -web`, using `curl` on one instance's
resources:

| Request | Status |
|---|---|
| `.../frames/1` | 200 `multipart/related; type="application/octet-stream"` |
| `.../frames/1`, `Accept: multipart/related; type="image/jpeg"` | 200, the frame encoded on request |
| `.../frames/2` (a one-frame image) | 404 |
| `.../frames/x` | 400 |
| `.../rendered`, `.../thumbnail` | 200 `image/jpeg` |
| `.../rendered`, `Accept: image/gif` | 406 |
| `/studies/{study}/rendered`, `Accept: multipart/related; type="image/png"` | 200, every frame of the study |
| `.../instances/{presentation state}/rendered` | 200, the frames it refers to with it applied |
| `.../instances/{presentation state}/thumbnail` | 200, the first of those pictures |
| `.../instances/{presentation state}/rendered?window=…` | 400 |
| more parts than `WithRenderLimit` allows | 413 |
| `.../bulkdata/7FE00010` | 200 `multipart/related; type="application/octet-stream"` |
| `/studies/{study}/bulkdata` | 200 |
| `DELETE /studies/{study}` | 405 with `Allow` |
| `/studies?PatientName=Nobody` | 200 `[]` |

A refused request gets a status and a short reason in the body. The reason
describes the request, never the archive's files.

## Transfer syntaxes

The server picks each instance's form from the request's `Accept` header or
its `accept` parameter:

| The request asks for | The instance is sent |
|---|---|
| `transfer-syntax=*`, anything, or nothing | as stored, byte for byte |
| `type="application/dicom"` with no syntax | Explicit VR Little Endian, decoded if needed |
| the stored syntax | as stored |
| a native syntax, or a lossless one this library encodes | transcoded losslessly |
| a lossy syntax it is not already in | refused, 406 |

A lossy copy is a new instance, which needs a new SOP Instance UID. A
retrieve does not assign one.

Every media type the request lists is tried, highest `q` first and the more
specific first among equal `q` (RFC 9110 12.5.1), and each instance is sent
in the first it can be given in. So with

```text
Accept: multipart/related; type="application/dicom"; transfer-syntax=1.2.840.10008.1.2.4.50;q=0.9,
        multipart/related; type="application/dicom"; transfer-syntax=1.2.840.10008.1.2.1;q=0.5
```

a study of one JPEG Baseline image and one uncompressed image comes back
whole: the first as stored, the second in Explicit VR Little Endian, each
part with its own `transfer-syntax`. An instance that fits no entry is left
out: 206 if others are sent, 406 if none are. The same ranking chooses
between DICOM JSON and plain JSON, and among the forms of frames.

> [!NOTE]
> Frames work differently. A frame asked for in a lossy type, such as
> `image/jpeg` with the JPEG Baseline syntax, is encoded at the server's
> `FrameEncoding`. A type named without a syntax gets its lossless default.
> Pixels already held lossy are never encoded again.

A handler of your own can use the same rules. `ChooseInstances` and
`ChooseFrames` take the request, the stored syntax, and whether the pixels
were coded lossily:

```go
req.Header.Set("Accept", `multipart/related; type="application/dicom"; transfer-syntax=1.2.840.10008.1.2.4.80`)
form, err := dicomweb.ChooseInstances(req, "1.2.840.10008.1.2.1", false)
fmt.Printf("%+v %v\n", form, err)

req.Header.Set("Accept", `multipart/related; type="application/dicom"; transfer-syntax=1.2.840.10008.1.2.4.50`)
_, err = dicomweb.ChooseInstances(req, "1.2.840.10008.1.2.1", false)
var refused *dicomweb.RequestError
if errors.As(err, &refused) {
	fmt.Println(refused.Status(), refused)
}
```

```text
{Syntax:1.2.840.10008.1.2.4.80 Transcode:true Bare:false} <nil>
406 the instance is held in transfer syntax 1.2.840.10008.1.2.1 and cannot be sent in 1.2.840.10008.1.2.4.50: it is lossy, ...
```

`ParseRender` and `Render.Picture` do the same for rendered pictures.

## JSON and XML

Search results, metadata and the account of a store are DICOM JSON unless
the request ranks something else higher:

| The request accepts | The answer is |
|---|---|
| nothing said, `*/*`, `application/*` or `application/dicom+json` | DICOM JSON |
| `application/json` ranked above DICOM JSON | the same JSON, labeled `application/json` |
| `multipart/related; type="application/dicom+xml"`, or `application/dicom+xml` | the Native DICOM Model (PS3.19 Annex A) |

In XML a search or metadata is `multipart/related; type="application/dicom+xml"`,
one document a data set (PS3.18 10.4.3, 10.6.3), and the account of a store
is one `application/dicom+xml` document, as dcm4che's `stowrs` asks for it.
A value metadata leaves out is a `BulkData uri` in XML where it is a
`BulkDataURI` in JSON, at the same address. Each document is made whole
before it is sent, so metadata holds one instance in memory at a time.

## Writing a Backend

[`Backend`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#Backend)
has four methods:

| Method | Does |
|---|---|
| `Query(ctx, identifier)` | Answers a search as a C-FIND would. The identifier carries Query/Retrieve Level (0008,0052): `STUDY`, `SERIES` or `IMAGE`. Results come in an order that does not change between calls, so paging works. |
| `Locate(ctx, study, series, instance)` | Names the SOP Instance UIDs held of a study, a series or one instance. None, with no error, when nothing is held. |
| `Open(ctx, sopInstanceUID)` | Returns the Part 10 file as held. The caller closes it. |
| `Put(ctx, instance)` | Keeps an instance. An error refuses it with reason 0110H. |

This read-only Backend serves Part 10 files already on disk. It uses the
[`matching`](https://pkg.go.dev/github.com/amrshadid/go-dicom/matching)
package for queries:

```go
// skipLevel leaves Query/Retrieve Level out of matching: no instance holds one.
var skipLevel = matching.Options{
	Skip: func(parent tag.Tag, elem *dataelem.DataElement) bool {
		t, _ := elem.Tag()
		return parent == 0 && t == tag.New(0x0008, 0x0052)
	},
}

type folder struct {
	paths map[string]string           // SOP Instance UID -> file
	attrs map[string]*dataset.Dataset // SOP Instance UID -> its attributes
	order []string
}

func (f *folder) Query(ctx context.Context, identifier *dataset.Dataset) ([]*dataset.Dataset, error) {
	// A real archive answers each level once (one study, not one per
	// instance); this sketch answers IMAGE level only.
	if identifier.GetStringByKeyword("QueryRetrieveLevel") != "IMAGE" {
		return nil, nil
	}
	id, err := matching.Compile(identifier, skipLevel)
	if err != nil {
		return nil, err
	}
	var answers []*dataset.Dataset
	for _, uid := range f.order {
		if id.MatchDataset(f.attrs[uid]) {
			answer, err := matching.Response(identifier, f.attrs[uid], skipLevel)
			if err != nil {
				return nil, err
			}
			answers = append(answers, answer)
		}
	}
	return answers, nil
}

func (f *folder) Locate(ctx context.Context, study, series, instance string) ([]string, error) {
	var uids []string
	for _, uid := range f.order {
		ds := f.attrs[uid]
		if ds.GetStringByKeyword("StudyInstanceUID") != study ||
			(series != "" && ds.GetStringByKeyword("SeriesInstanceUID") != series) ||
			(instance != "" && uid != instance) {
			continue
		}
		uids = append(uids, uid)
	}
	return uids, nil
}

func (f *folder) Open(ctx context.Context, sopInstanceUID string) (io.ReadSeekCloser, error) {
	return os.Open(f.paths[sopInstanceUID])
}

func (f *folder) Put(ctx context.Context, instance *dataset.Dataset) error {
	return errors.New("this archive is read-only") // each instance refused, 0110H
}
```

It is mounted the same way: `mux.Handle("/files/", http.StripPrefix("/files",
dicomweb.NewServer(files)))`. An instance search for `Modality=MR` found one
match. A retrieve returned the file. A store came back with one failed
instance and a `*StatusError`.

> [!IMPORTANT]
> Drop Query/Retrieve Level from matching, as `skipLevel` does above. No
> stored instance holds that attribute, so without the skip nothing matches.

## qrscp -web

`qrscp` serves its archive over DIMSE and, with `-web`, over DICOMweb at
`/dicom-web`:

```console
$ go-dicom qrscp -port 41003 -bind 127.0.0.1 -output archive -web 41080
Starting DICOM Query/Retrieve SCP
  AE Title:  QRSCP
  Port:      41003
  Storage:   archive
  ...
  DICOMweb:  http://127.0.0.1:41080/dicom-web
Listening for associations... (Ctrl+C to stop)
  ...
  Web: GET /dicom-web/studies -> 200
  Web: POST /dicom-web/studies -> 200
```

Each request is logged by method, path and status. The query string is
left out, since a search can carry a patient's name.

| `-web` value | Listens on | Token |
|---|---|---|
| `41080` or `:41080` | `127.0.0.1` only | optional |
| `localhost:41080`, `127.0.0.1:41080` | that loopback address | optional |
| `0.0.0.0:41080`, or any other host | that address | required |

```console
$ go-dicom qrscp -port 41004 -bind 127.0.0.1 -output archive -web 0.0.0.0:41081
Error: -web 0.0.0.0:41081 can be reached from other machines, so it needs -web-token (or DICOMWEB_TOKEN): without one anybody who can reach the port can read the archive
```

Without a token, the service answers only a request whose `Host` is
`localhost` or a loopback address, and any other with 403: a web page
whose own name an attacker points at 127.0.0.1 (DNS rebinding) would
otherwise be of the same origin as the archive for the browser on this
machine. With a token, every request needs `Authorization: Bearer <token>`.
Otherwise the answer is 401. A path outside `/dicom-web` gets 404. Under `-tls`, the
service is HTTPS with the same certificate, and with `-tls-ca` it asks for a
client certificate. See [TLS and security](tls-and-security.md#dicomweb-over-https).

> [!TIP]
> Set the token in `DICOMWEB_TOKEN` rather than with `-web-token`. Anyone
> on the machine can read a command-line option in the process list.

## Limits and gotchas

- **No UPS-RS.**
- **OPTIONS reaches the server.** A CORS handler in front of it that answers
  preflight requests (OPTIONS with `Access-Control-Request-Method`) keeps
  doing so; any other OPTIONS it should pass on, as it is Retrieve
  Capabilities. A method a resource does not have is 405 with an Allow
  header that includes OPTIONS.
- **STOW with metadata and separate bulk data** (`type="application/dicom+json"`
  or `"application/dicom+xml"`, PS3.18 10.5.1.4) is held in memory until the
  request ends, since a multi-frame image's frames are parts that do not say
  how many follow. Compressed pixel data is kept as it came; its Image Pixel
  Description, when the metadata leaves it out, is read from the first
  frame's header (JPEG, JPEG-LS, JPEG 2000, HTJ2K, JPEG XL). PNG and GIF are
  made native pixels, a transparent pixel black, a palette made RGB; what
  the metadata gave that the server replaced or removed is kept in the
  Original Attributes Sequence. Pixel data in a lossy syntax is marked Lossy
  Image Compression 01 with the syntax's method (a 00 is corrected and
  recorded). A video is kept as it came, but its stream is not read, so its
  metadata must describe it.
- **Fuzzy matching is answered literally**, with a `Warning: 299` header.
  `includefield=all` asks the archive for every attribute of the levels a
  search returns; what comes back is what the archive indexes (with
  dcmstore, about 26 attributes).
- **A study or series rendered** is every frame of every image in it, a
  part each in `multipart/related`, each the same bytes as the frame
  rendered alone, ordered as PS3.18 8.3.5.1 orders them: by Dimension Index
  Values, then Image Position (Patient) along the normal, then Image
  Position (Volume), then the archive's order (a key is used only when
  every frame has it). A video is its stream when the request accepts the
  video's type, else its first frame; an encapsulated document is itself
  when its type is accepted; a report is text when `WithRenderText` makes
  it and `text/html` or `text/plain` is accepted. What no accepted part is
  made of is left out and counted in a `Warning: 299` header; 406 when
  nothing is left. The instances are read once without their bulk data for
  the order, then rendered a frame at a time, so the memory follows a frame
  and not the study. `WithRenderLimit(frames, bytes)` bounds a response
  (10,000 parts and 2 GiB by default): more parts is 413 before anything is
  sent, more bytes breaks the response off, as does a client that goes
  away. The server sets no bound of its own on requests rendered at once;
  put one in front of it if you need one.
- **A presentation state rendered** (PS3.18 8.3.5.1) is every frame of every
  image it refers to, drawn through it by `pstate.Render`: its displayed
  area fitted into the viewport's `vw,vh`, its annotations and activated
  overlays, its ICC profile applied. `window`, a viewport region, and a
  frames resource are 400. A Blending or Advanced Blending state is every
  frame of the images it is drawn on (`pstate.PresentationState.BlendDrawnOn`),
  blended by `pstate.RenderBlend` with the other series read from the
  archive, headers first and only the slices the frame passes through
  whole; a series or registration it names that the archive does not hold
  is 501, a series of more instances than `WithRenderLimit`'s parts is 413
  before any of it is opened, and a backend that fails while the series is
  read is 500. A Planar MPR state is a plane through a volume, not frames
  of the images it names, and is 501. A state that cannot be applied is 400 with the reason. Its thumbnail is the first of those
  pictures, fitted to 128 pixels or to the viewport's `vw,vh`, as any
  thumbnail is.
- **An instance with no Pixel Data** that is not a presentation state gets
  501. Float and Double Float images are rendered: with no window,
  every frame over the whole image's range (its Real World Value Mapping's,
  or else that of every frame's values, read once per request), so one value
  is one gray in every frame.
- **Overlay planes are drawn** over rendered pictures, thumbnails and
  WADO-URI pictures, in white, each on the frames it belongs to (PS3.3 C.9).
  `WithRenderedOverlays(false)` leaves them out, and `Render.SetOverlays`
  does the same for a caller that answers with `ParseRender`. An overlay
  whose data cannot be read with the instance's attributes (malformed, or
  longer than 1 MiB) is left out rather than failing the picture.

  Why they are on by default. PS3.18 (2026e) does not name overlays among
  the rendered parameters. Its §8.3.5.1 says: "The set of transformations
  specified by the parameters in this section shall be applied to the images
  as if the parameters were a Presentation State", and "Presentation State
  transformations are applied using the appropriate rendering pipeline
  specified in Section N.2 "Pixel Transformation Sequence" in PS3.4". PS3.4
  N.2 says: "The Referenced Image Storage SOP Instance may also contain
  bit-mapped overlays. The Softcopy Presentation State Storage SOP Classes
  specify a mechanism for turning these on or off (i.e., displaying them or
  not)." A real presentation state must decide for each overlay of the image
  (PS3.3 C.11.7, Overlay Activation Layer (60xx,1001), Type 2C, "Required if
  Group 60xx is present in the referenced image(s)"), so the pipeline has no
  default for a request without one. The standard does not settle it.

  They are drawn because an overlay plane is content the modality or a
  reader put there on purpose: annotations, regions of interest, marks. A
  picture without them can show less than the image holds. dcm4chee-arc
  draws them too: its WADO-RS and WADO-URI rendering uses dcm4che's
  `DicomImageReadParam`, whose `overlayActivationMask` defaults to `0xf`
  (groups 6000 to 6006) in white (`overlayGrayscaleValue` `0xffff`), and
  neither path changes it. Orthanc's behaviour was not confirmed.
  `WithRenderedOverlays(false)` gives the other choice.
- **`annotation=patient,technique` is burned in** (PS3.18 8.3.5.1.1) on
  rendered pictures, thumbnails and WADO-URI pictures, after the viewport,
  so the text is the same size whatever the picture is scaled from. Patient
  information goes top left, technique information in the other corners; see
  [Rendering](rendering.md#annotation) for what each holds. A value that is
  not one of the two keywords gets 400. A picture less than 64 pixels on a
  side is sent without text and with a `Warning: 299` saying so; lines that
  do not fit, and characters the font has no glyph for (drawn as boxes),
  are reported the same way. `Render.Annotation` gives what a request asked
  for, to a caller that answers with `ParseRender`, and `Render.SetAnnotation`
  changes it.

  The patient keyword draws Patient's Name, ID, Birth Date and Sex into the
  pixels, where no header filter can take them out again, so by default the
  server draws technique text alone. A keyword held back is named in a
  `Warning: 299` and the picture is sent without it, as v1.12.1 did for the
  whole parameter. A server whose pictures may show the patient's identity
  gives `WithRenderedAnnotation(dataset.AnnotatePatient|dataset.AnnotateTechnique)`;
  `WithRenderedAnnotation(0)` draws no text. A server whose pictures go
  where identifiers must not also gives `WithRenderedOverlays(false)`, since
  an overlay plane can hold text too.
- **STOW failure reasons are A900H, C000H and 0110H.** A900H means the
  instance is not of the study in the path. C000H means its metadata and
  bulk data could not be made one instance: a value it references was not
  sent, was sent in a type it cannot be held in, or does not fit the image
  the metadata describes. 0110H means `Put` failed. A part that is not a
  DICOM file, or metadata naming no instance, has no UID, so it shows only
  in the status.
- **A request past the store bound gets 413.** Instances that arrived whole
  before that point are kept.
- [CONFORMANCE.md §4.1](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#41-dicomweb)
  lists every supported form and how each was checked.

## See also

- [DICOMweb client](dicomweb-client.md)
- [Query/retrieve and worklist](query-retrieve.md) for `dcmstore` and the
  matching rules
- [TLS and security](tls-and-security.md)
- [`dicomweb` on pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb)
