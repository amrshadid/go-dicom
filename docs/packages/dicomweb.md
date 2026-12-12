# dicomweb

DICOMweb (PS3.18) over HTTP: a client for QIDO-RS search, WADO-RS retrieve and
STOW-RS store, and a server, an `http.Handler`, that answers the same services
over an archive.

`import "github.com/amrshadid/go-dicom/dicomweb"` · [pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb)

## When to use it

- Search, fetch or upload against a DICOMweb archive (client).
- Put an HTTP face on an archive you already have, or on a
  [dcmstore](dcmstore.md) store that also answers DIMSE (server).

The command line's `qido`, `wado` and `stow` use the client, and
`qrscp -web` the server.

## How it fits together

```mermaid
flowchart LR
    C["Client (NewClient, Option)"] -- "QIDO-RS: SearchForStudies, SearchForSeries, SearchForInstances" --> S
    C -- "WADO-RS: RetrieveStudy, RetrieveMetadata, RetrieveFrames, RetrieveRendered" --> S
    C -- "STOW-RS: Store, StoreDatasets, StoreStream" --> S
    S["Server (NewServer), an http.Handler"] --> B{{"Backend: Query, Locate, Open, Put"}}
    B --- D["*dcmstore.Store"]
    B --- O["your own archive"]
    D --- N["network SCP via dcmstore.Handler"]
```

The server speaks HTTP and leaves storage and matching to the `Backend`.
`*dcmstore.Store` is a `Backend` as it is, so one archive can answer DIMSE and
HTTP alike.

## Key types and functions

| Name | What it is for |
|---|---|
| [`NewClient`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#NewClient), [`Client`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#Client) | A client for a base URL such as `https://host/dicom-web`. |
| [`WithBearerToken`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#WithBearerToken), [`WithBasicAuth`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#WithBasicAuth), [`WithHTTPClient`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#WithHTTPClient) | Credentials and transport. |
| [`WithMaxResponseBytes`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#WithMaxResponseBytes) | Bound what a response may hold. |
| [`WithMetadataEncoding`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#WithMetadataEncoding), [`EncodingXML`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#EncodingXML) | Ask for search results, metadata and store accounts as XML (the Native DICOM Model) instead of DICOM JSON. |
| [`Client.SearchForStudies`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#Client.SearchForStudies), [`Query`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#Query) | QIDO-RS; matches, fields, limit and offset. |
| [`Client.SearchEach`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#Client.SearchEach) | The same, one result at a time. |
| [`Client.RetrieveStudy`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#Client.RetrieveStudy), [`Client.RetrieveInstance`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#Client.RetrieveInstance) | WADO-RS instances as data sets. |
| [`Client.RetrieveEach`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#Client.RetrieveEach), [`Client.RetrieveStream`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#Client.RetrieveStream) | Instances one at a time, without holding all of them. |
| [`Client.RetrieveMetadata`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#Client.RetrieveMetadata), [`Client.RetrieveFrames`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#Client.RetrieveFrames), [`Client.RetrieveRendered`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#Client.RetrieveRendered) | Metadata, frames, and rendered pictures. |
| [`Client.Store`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#Client.Store), [`Client.StoreDatasets`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#Client.StoreDatasets), [`StoreResult`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#StoreResult) | STOW-RS from files or data sets, with what was stored and what failed. |
| [`Client.RetrieveMetadataEach`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#Client.RetrieveMetadataEach), [`Client.RetrieveFramesStream`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#Client.RetrieveFramesStream), [`Client.RetrieveBulkDataStream`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#Client.RetrieveBulkDataStream), [`Client.RetrieveRenderedStream`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#Client.RetrieveRenderedStream), [`Client.StoreDatasetsStream`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#Client.StoreDatasetsStream) | Streaming twins of the buffered calls: each item handed over as it arrives, under a bound for one item. |
| [`Client.StoreMetadata`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#Client.StoreMetadata), [`MetadataInstance`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#MetadataInstance), [`BulkPart`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#BulkPart) | STOW-RS as metadata and separate bulk data (PS3.18 10.5.1.4). |
| [`Client.Capabilities`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#Client.Capabilities), [`Capabilities`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#Capabilities), [`ParseCapabilities`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#ParseCapabilities) | Retrieve Capabilities (PS3.18 8.9): the server's WADL description and which methods it gives a resource; the server answers OPTIONS with it. |
| [`Client.RetrieveWADOURI`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#Client.RetrieveWADOURI), [`WADOURIRequest`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#WADOURIRequest), [`ParseWADOURI`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#ParseWADOURI), [`Server.WADOURI`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#Server.WADOURI) | WADO-URI (PS3.18 9): the request, its client call, and the server's handler at a path of its own. |
| [`NewServer`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#NewServer), [`Server`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#Server), [`Backend`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#Backend) | The server and the archive it serves. |
| [`WithMaxStoreBytes`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#WithMaxStoreBytes), [`WithFrameEncoding`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#WithFrameEncoding) | Server limits and how frames are sent. |
| [`WithMaxPartBytes`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#WithMaxPartBytes), [`WithMaxSearchResults`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#WithMaxSearchResults) | The bound of a store part held whole (1 GiB) and of the results of one search (10000). |
| [`WithRenderLimit`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#WithRenderLimit), [`WithRenderText`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#WithRenderText) | The bound of a rendered study, series or presentation state (10000 parts, 2 GiB), and the text a rendered study gives of a report. |
| [`WithLogger`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#WithLogger) | Where the server logs what a client is not told: the cause of a 500, why an instance was not kept. |
| [`StatusError`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#StatusError), [`ResponseTooLargeError`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dicomweb#ResponseTooLargeError) | HTTP failures and a response past the bound. |

## Example

```go
// Serve an archive over DICOMweb, then store, search and retrieve through
// the client. Both ends run in one program.
package main

import (
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"

	"github.com/amrshadid/go-dicom/dcmstore"
	"github.com/amrshadid/go-dicom/dicomweb"
)

func main() {
	ctx := context.Background()

	store, err := dcmstore.Open(os.Args[1]) // the archive directory
	if err != nil {
		log.Fatal(err)
	}
	defer store.Close()
	ln, err := net.Listen("tcp", "127.0.0.1:43180")
	if err != nil {
		log.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("/dicom-web/", http.StripPrefix("/dicom-web", dicomweb.NewServer(store)))
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	defer srv.Close()

	client, err := dicomweb.NewClient("http://127.0.0.1:43180/dicom-web")
	if err != nil {
		log.Fatal(err)
	}

	// STOW-RS: send a Part 10 file as it is.
	file, err := os.ReadFile(os.Args[2])
	if err != nil {
		log.Fatal(err)
	}
	stored, err := client.Store(ctx, "", file)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("stored:", len(stored.Stored), "failed:", len(stored.Failed))

	// QIDO-RS: each result is a data set, as a C-FIND result is.
	studies, err := client.SearchForStudies(ctx, dicomweb.Query{
		Match: map[string]string{"PatientName": "Compressed*"},
		Limit: 10,
	})
	if err != nil {
		log.Fatal(err)
	}
	for _, s := range studies {
		study := s.GetStringByKeyword("StudyInstanceUID")
		fmt.Println("study:", s.GetStringByKeyword("PatientName"), study)

		// WADO-RS: the instances without their bulk data.
		meta, err := client.RetrieveMetadata(ctx, study, "", "")
		if err != nil {
			log.Fatal(err)
		}
		for _, m := range meta {
			fmt.Println("  instance:", m.GetStringByKeyword("SOPInstanceUID"), m.GetStringByKeyword("Modality"))
		}
	}
}
```

It serves a [dcmstore](dcmstore.md) archive on 127.0.0.1:43180, stores
`CT_small.dcm` (`stored: 1 failed: 0`), finds its study and lists its
instance's metadata.

## Notes

- The client reads a response up to `DefaultMaxResponseBytes` unless
  `WithMaxResponseBytes` says otherwise; the server reads a STOW-RS request up
  to `DefaultMaxStoreBytes` unless `WithMaxStoreBytes` says otherwise.
- A backend that is a `StreamBackend` (`*dcmstore.Store` is) is given each
  stored instance through `PutStream` as it arrives, byte for byte, so a
  request holds no more of an instance than its header (bounded by
  `WithMaxHeaderBytes`); any other backend is given a data set through `Put`.
- A part the server holds whole (a Part 10 file for a backend that does not
  stream, and every part of a request of metadata and bulk data) is bounded
  by `DefaultMaxPartBytes` (1 GiB) unless `WithMaxPartBytes` says otherwise.
  An instance larger than that, or whose bulk data is, is listed as refused
  with A700H (Out of Resources) and the rest of the request is read; metadata
  larger than it names no instance and is counted as unreadable. The whole
  request past `WithMaxStoreBytes` is still 413.
- A search answers at most `DefaultMaxSearchResults` (10000) results unless
  `WithMaxSearchResults` says otherwise, with no limit given or a larger one;
  when there were more it adds `Warning: 299 ... "The number of results
  exceeded the maximum supported by the server. Additional results can be
  requested."` (PS3.18 8.3.4.4), and the client pages on with `offset`.
- A client is told a 500 happened, and that an instance was not kept
  (0110H), never why. The cause goes to the logger `WithLogger` gives, at
  error level, with the method, path and status of the request but not its
  query (a search can hold a patient's name); a refusal the archive's own
  data caused (pixels in a syntax the server does not decode) is logged at
  warning level. Without `WithLogger` the lines go to the logger the
  request's context carries, `config.Logger` when it carries none. The
  logger also travels in each request's context, so a backend finds it with
  `config.LoggerFromContext`.
- `fuzzymatching`, `emptyvaluematching` and `multiplevaluematching`
  reach a backend that is a `MatchingBackend` (`*dcmstore.Store` is), with no
  Warning; any other backend matches as before and the response carries the
  Warning each parameter's section prescribes.
- The Non-Patient Instance service (PS3.18 12: hanging protocols, color
  palettes, implant templates, defined procedure protocols, protocol
  approvals, inventories) is served at `/{npi-name}` over a backend that is a
  `NonPatientBackend`; see the [server guide](../guides/dicomweb-server.md#routes).
- The server answers search results, metadata and store accounts in XML to
  a request that ranks it highest; see the
  [server guide](../guides/dicomweb-server.md#json-and-xml).
- Rendered pictures use `Dataset.RenderFrame`; see [Rendering](../guides/rendering.md).
- A video (MPEG-2, H.264, H.265) is served whole in its own media type:
  `video/mpeg` as stored, `video/mp4` (H.264 remuxed into MP4 when it is held
  in a transport stream), `video/H265` as the Annex B stream. Its Pixel Data
  bulk data, its frames asked for in that type, and its rendered form with a
  video `Accept` are the stream. Any other form of a frame of a video is
  made from its decoded frames, by this module's decoders or one registered
  with `compress.RegisterVideoDecoder`: RGB `application/octet-stream`, a
  rendered frame, a thumbnail. A frame of an H.264 or HEVC video predicted
  from other frames is 406 naming the nearest frames that decode. A video
  whose stream uses a coding no decoder here decodes is 406 naming the bulk
  data URI. An instance asked for with no transfer syntax named is sent
  as stored when it is a video. See [video](video.md).
- What is served, and with which media types, is in
  [CONFORMANCE.md §4.1](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#41-dicomweb).

> [!CAUTION]
> The server does not authenticate. It serves whatever the archive holds to
> whoever reaches it. Wrap it in a handler that decides who may, and serve it
> over TLS.

## See also

[dcmstore](dcmstore.md) · [network](network.md) · [matching](matching.md) ·
[DICOMweb client](../guides/dicomweb-client.md) ·
[DICOMweb server](../guides/dicomweb-server.md) ·
[TLS and security](../guides/tls-and-security.md)
