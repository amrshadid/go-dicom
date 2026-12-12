# dcmstore

An on-disk store of DICOM instances with an index that answers C-FIND queries,
and a `network.Handler` that serves Verification, Storage and Query/Retrieve
from it. Together they are a small archive.

`import "github.com/amrshadid/go-dicom/dcmstore"` · [pkg.go.dev](https://pkg.go.dev/github.com/amrshadid/go-dicom/dcmstore)

## When to use it

- You need an SCP that receives images and answers C-FIND, C-MOVE and C-GET,
  without writing the filing, indexing and matching yourself.
- You want a DICOMweb server: `dicomweb.NewServer` takes a `*Store` as its
  backend.
- You want to file instances by study and series and query them in code.

The command line's `qrscp` is this package behind `network`.

## Key types and functions

| Name | What it is for |
|---|---|
| [`Open`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dcmstore#Open), [`Store`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dcmstore#Store) | Open or create an archive directory and load its index. The directory is locked: a second `Open` of it, in any process, fails with a `*LockedError` matching `ErrLocked`. |
| [`Store.Close`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dcmstore#Store.Close) | Release the directory; a closed store refuses changes with `ErrClosed`. |
| [`Store.Store`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dcmstore#Store.Store), [`Store.Put`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dcmstore#Store.Put) | File a data set and index it. |
| [`Store.PutStream`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dcmstore#Store.PutStream) | File a Part 10 file as it is read, byte for byte, spooled to disk; makes a store a `dicomweb.StreamBackend`. |
| [`Store.Query`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dcmstore#Store.Query) | Answer a C-FIND identifier at its Query/Retrieve Level. |
| [`Store.QueryWith`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dcmstore#Store.QueryWith), [`QueryOptions`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dcmstore#QueryOptions) | The same, with what the association agreed by extended negotiation applied, at most `Limit` responses, and in a Query/Retrieve View (`View`: the CLASSIC or ENHANCED view of PS3.4 C.4.1.2.2.2, each patient's made by `multiframe.ApplyView` from the instances' headers and kept until the store changes; the pixels of what it made are made when a retrieval sends it). |
| [`Store.SetViewLimits`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dcmstore#Store.SetViewLimits), [`ViewLimits`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dcmstore#ViewLimits) | What a request in a Query/Retrieve View may cost: the instances whose headers it reads (`DefaultViewInstances`, 2000) and the bytes of headers it reads and the store keeps (`DefaultViewCacheBytes`, 256 MiB). Past them a C-FIND is refused with A700 and a C-MOVE or C-GET with A701, with an Error Comment that says to name a Patient ID or Study Instance UID. |
| [`Store.QueryMatching`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dcmstore#Store.QueryMatching) | The same, with `matching.Options` given, as a DICOMweb search asks; makes a store a `dicomweb.MatchingBackend`. |
| [`Store.MatchingInstances`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dcmstore#Store.MatchingInstances), [`Instance`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dcmstore#Instance) | The instances a query names, as index entries. |
| [`Store.Load`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dcmstore#Store.Load), [`Store.Open`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dcmstore#Store.Open) | Read an instance back as a data set or as its file. |
| [`Store.Locate`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dcmstore#Store.Locate) | The SOP Instance UIDs under a study, series or instance. |
| [`Store.InstanceAvailability`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dcmstore#Store.InstanceAvailability) | The Instance Availability Notification for a stored study. |
| [`Store.Remove`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dcmstore#Store.Remove), [`Store.Rebuild`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dcmstore#Store.Rebuild) | Delete one instance; rebuild the index from the files. |
| [`NewHandler`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dcmstore#NewHandler), [`Handler`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dcmstore#Handler) | A `network.Handler` over a store; `OnStored` is called after each instance is written. It takes each C-STORE as the bytes sent (`HandleCStoreStream`) and answers C-GET and C-MOVE with the bytes stored (`PlanCGet`, `SendCGet`, `PlanCMove`, `SendCMove`); `SendAsStored` keeps a retrieval to those bytes. |
| [`SupportedSOPClasses`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dcmstore#SupportedSOPClasses), [`SupportedTransferSyntaxes`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dcmstore#SupportedTransferSyntaxes) | What to give the SCP to accept. |
| [`QueryNegotiation`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dcmstore#QueryNegotiation) | The extended negotiation the handler supports and applies for C-FIND: relational queries, combined date and time, fuzzy names, timezone adjustment, Enhanced Multi-Frame Image Conversion (the Query/Retrieve View, which C-MOVE and C-GET apply too), empty value and multiple value matching. |
| [`RetrieveNegotiation`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dcmstore#RetrieveNegotiation) | The extended negotiation the handler supports for C-MOVE and C-GET: relational retrieval, and Enhanced Multi-Frame Image Conversion (a retrieval in the Query/Retrieve View it names). |
| [`QueryLevel`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dcmstore#QueryLevel), [`Level`](https://pkg.go.dev/github.com/amrshadid/go-dicom/dcmstore#Level) | Read Query/Retrieve Level from a query. |

## Example

```go
// File instances into an archive directory and query it as a C-FIND would.
package main

import (
	"context"
	"fmt"
	"log"
	"os"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/dcmstore"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
)

func main() {
	ctx := context.Background()
	store, err := dcmstore.Open(os.Args[1]) // created if it does not exist
	if err != nil {
		log.Fatal(err)
	}
	defer store.Close()

	for _, path := range os.Args[2:] {
		f, err := os.Open(path)
		if err != nil {
			log.Fatal(err)
		}
		df, err := filereader.ReadDICOMFile(filebase.NewFileReader(f))
		f.Close()
		if err != nil {
			log.Fatal(err)
		}
		if _, err := store.Store(ctx, df.GetDataset()); err != nil {
			log.Fatal(err)
		}
	}
	fmt.Println("instances:", store.Count())

	query := dataset.NewDataset()
	for _, k := range []struct {
		keyword string
		vr      dataelem.VR
		value   string
	}{
		{"QueryRetrieveLevel", dataelem.CS, "STUDY"},
		{"ModalitiesInStudy", dataelem.CS, "MR"},
		{"PatientName", dataelem.PN, ""},
		{"StudyInstanceUID", dataelem.UI, ""},
	} {
		if err := query.AddByKeyword(k.keyword, k.vr, k.value); err != nil {
			log.Fatal(err)
		}
	}
	matches, err := store.Query(ctx, query)
	if err != nil {
		log.Fatal(err)
	}
	for _, m := range matches {
		fmt.Println(m.GetStringByKeyword("PatientName"), m.GetStringByKeyword("StudyInstanceUID"))
	}
}
```

Given a new directory, `CT_small.dcm` and `MR_small.dcm`, it prints
`instances: 2` and the one study whose modalities include MR.

To serve the same store over the network:

```go
scp := network.NewSCP(network.SCPConfig{AETitle: "ARCHIVE", Port: 11112})
scp.SetHandler(dcmstore.NewHandler(store))
scp.SetSupportedAbstractSyntaxes(dcmstore.SupportedSOPClasses())
if err := scp.ListenAndServe(ctx); err != nil {
	log.Fatal(err)
}
```

## Notes

- Over the network an instance is kept as the bytes it arrived as, in the
  transfer syntax it was sent in, after File Meta Information made from the
  C-STORE command, and indexed from its header; `Instance.TransferSyntaxUID`
  records the syntax. A data set whose own SOP Class or Instance UID is not
  its command's is refused with A900, and one that does not parse in a
  syntax the library knows is refused with C000 and not kept. One the
  library cannot read, in a private syntax, is kept and indexed by its command's UIDs alone, so it is
  retrieved by its SOP Instance UID and found by no other key.
- A C-GET or C-MOVE sends each instance's stored bytes in its own syntax
  when the peer accepts it, and re-encodes it otherwise, as the decoding
  retrieval did; with `Handler.SendAsStored` such an instance fails,
  counted, instead. One in a syntax this library cannot decode is sent only
  in its own.
- Besides Patient Root and Study Root, the handler answers the non-patient
  models (Hanging Protocol, Color Palette, the three Implant Template models,
  Defined Procedure Protocol and Protocol Approval: C-FIND by any attribute,
  C-MOVE and C-GET by SOP Instance UID), Composite Instance Root Retrieve
  (IMAGE level by SOP Instance UID, FRAME level as a new instance of the
  frames asked for, `multiframe.ExtractFrames`) and Composite Instance
  Retrieve Without Bulk Data (`network.WithoutBulkData`). A non-patient
  C-FIND reads each stored instance of the model's classes rather than the
  index. See the [query/retrieve guide](../guides/query-retrieve.md#non-patient-models-and-retrieval-by-instance).
- `Store.Store`, given a decoded data set, writes uncompressed instances as
  Explicit VR Little Endian and compressed ones in their own syntax.
- Files sit under `<study>/<series>/<instance>.dcm`. Every UID is checked
  before it becomes part of a path; see [fileutil](fileutil.md).
- `index.json` holds the indexed attributes and `index.log` the changes since.
  A missing or unreadable index is rebuilt from the files at `Open`.
- Only the keys PS3.4 C.6.1.1 and C.6.2.1 define, and those a DICOMweb search
  returns, are indexed. A query on any other attribute is not matched on.
- A `Store` is safe for concurrent use within one process, and holds its
  directory alone: `Open` locks it (flock on Unix, `LockFileEx` on Windows;
  nothing on js, wasip1 and plan9) until `Close` or the process ends.
- Each file renamed into place is followed by a sync of its directory (not
  on Windows, which cannot sync one).
- The index is in memory, one entry per instance. A query holds its whole
  answer; `QueryOptions.Limit` bounds it.
- What the store logs goes to the logger the context carries
  (`config.WithLogger`), which a network or DICOMweb server sets to its own.
- Matching is [matching](matching.md)'s, run against the index; what is
  supported is in [CONFORMANCE.md §2.7](https://github.com/amrshadid/go-dicom/blob/main/CONFORMANCE.md#27-matching-in-the-archive).

## See also

[network](network.md) · [matching](matching.md) · [dicomweb](dicomweb.md) ·
[Network SCP](../guides/network-scp.md) · [Query and retrieve](../guides/query-retrieve.md) ·
[DICOMweb server](../guides/dicomweb-server.md)
