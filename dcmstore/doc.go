// Package dcmstore is an on-disk store of DICOM instances with an index that
// answers the hierarchical queries a C-FIND asks.
//
// It exists because [github.com/amrshadid/go-dicom/network.QueryRetrieveHandler]
// takes callbacks — OnFind, OnGet, OnMoveInstances — and every adopter had to
// write the same thing behind them before they could serve anything: file the
// received instances somewhere, index the attributes a query matches on, then
// implement the matching rules from PS3.4 C.2.2. Those rules are the fiddly part,
// and they are worth implementing once with tests rather than in every downstream
// project.
//
// # A working archive
//
//	store, err := dcmstore.Open("./archive")
//	if err != nil {
//		log.Fatal(err)
//	}
//	defer store.Close()
//
//	scp := network.NewSCP(network.SCPConfig{AETitle: "ARCHIVE", Port: 11112})
//	scp.SetHandler(dcmstore.NewHandler(store))
//	scp.SetSupportedAbstractSyntaxes(dcmstore.SupportedSOPClasses())
//
//	log.Fatal(scp.ListenAndServe(ctx))
//
// That accepts C-STORE, answers C-FIND at all four levels, and serves C-GET and
// C-MOVE from what it has received.
//
// # On disk
//
// Instances are files, named after their SOP Instance UID, under a directory per
// study and series:
//
//	archive/
//	  index.json             <- the index as of its last snapshot
//	  index.log              <- what has changed since
//	  1.2.1/                 <- StudyInstanceUID
//	    1.2.1.1/             <- SeriesInstanceUID
//	      1.2.1.1.1.dcm      <- SOPInstanceUID
//
// The tree mirrors the hierarchy a query walks, so a study is one directory and
// can be copied or archived as one.
//
// Every UID that becomes a path component is validated first. A UID is dotted
// decimal (PS3.5 9.1), and it arrives from a peer — see
// [github.com/amrshadid/go-dicom/fileutil.InstanceFilePath], which refuses
// anything that could traverse out of the store rather than sanitizing it into
// something that resembles a UID.
//
// # The index
//
// index.json holds the query attributes of every instance, so answering a query
// does not mean reading the archive. A store or a removal does not rewrite it:
// it appends a record to index.log, which Open replays onto it. When the log
// holds more records than the archive has instances it is folded into a new
// index.json, so a store costs the same in an archive of a hundred thousand
// instances as in an empty one. Each change is recorded before its file is
// put in place or deleted, and synced, so a store stopped between the two is
// settled from the disk at the next Open: a file written and not indexed is
// indexed, and an entry whose file never arrived is not kept.
//
// index.json is written atomically, and a store whose
// index is missing or unreadable rebuilds it by walking the tree — losing an
// index costs a slow start, not the archive. A file that cannot be read is
// skipped with a warning, so one corrupt instance does not make the rest
// unqueryable.
//
// Only the attributes PS3.4 C.6.1.1 and C.6.2.1 define as keys are indexed,
// and those a DICOMweb search returns for each level (PS3.18 10.6.3.3): the
// rows, columns, bits allocated and number of frames of an image, its
// timezone offset, and when its performed procedure step began. An index of
// every attribute of every instance would hold the whole archive in memory,
// which is what storing the files was meant to avoid. Instance Availability
// (0008,0056) is answered ONLINE: what the index lists is a file in the store.
//
// # Text
//
// The index holds text as UTF-8, whatever Specific Character Set (0008,0005)
// an instance arrived in; the file is kept as it was sent. A query's text is
// read in the character set the query declares, so a name matches however the
// two were written. An answer with anything outside ASCII declares ISO_IR 192,
// and one in the default repertoire declares nothing (PS3.4 C.4.1.1.3.2).
//
// The index file carries a version. One written in an earlier form, where an
// instance was indexed in the bytes it arrived with, is rebuilt from the files
// the first time the store is opened. Version 3, written before the log, is
// read as it is and written again as version 4, which an older release
// rebuilds rather than read without its log.
//
// # Matching
//
// [Store.Query] matches by the rules of PS3.4 C.2.2, through package
// [github.com/amrshadid/go-dicom/matching], which matches a query against any
// data set the same way: the store runs it against its index. The rules:
//
//   - Universal (C.2.2.2.3) — a zero-length query value matches everything, and
//     the attribute is returned.
//
//   - Single value (C.2.2.2.1) — equality, with the padding PS3.5 6.2 permits
//     ignored, and dates and times compared at whatever precision each was
//     written to. A person name is matched whatever its case, here and with
//     wildcards, so "smith*" finds SMITH^JOHN; every other VR is matched as
//     written, and accents are kept.
//
//   - List of UID (C.2.2.2.2) — a backslash-separated list of UIDs.
//
//   - Wildcard (C.2.2.2.4) — "*" and "?" for the string VRs, and literal
//     characters everywhere else. A "*" in a UI is a "*", not "everything".
//
//   - Range (C.2.2.2.5) — "lower-upper" for DA, TM and DT, either end optional,
//     both inclusive. A partial bound covers the period it names, so
//     "2024-2024" is the whole year. A date written 1997.04.24 or a time
//     written 09:30:00, the forms of ACR-NEMA that older equipment still
//     writes, is read as the date or time it is.
//
//   - Sequence (C.2.2.2.6) — a query sequence whose single item holds attributes
//     to match against the items of the stored sequence. It matches if any one
//     stored item satisfies every attribute in the query item; the criteria must
//     be met by the same item, so a station from one scheduled step and a date
//     from another is not a match.
//
//   - Empty value (C.2.2.2.7) — "" matches an entity where the attribute is
//     empty or absent.
//
//   - Multiple values (C.2.2.2.8) — a key of more than one value, CT\MR,
//     matches an entity that matches any one of them.
//
// An attribute the index does not hold is treated as an unsupported optional key
// and returned with a zero-length value, which C.2.2.1.2 allows. Matching on it
// instead would return nothing at all, and an empty result reads to the requestor
// as an empty archive rather than as an unsupported query.
//
// # Which sequences are matched
//
// Sequence matching needs the nested attributes in the index, and an index holding
// every nested attribute of every instance would put the whole data set back in
// memory. So the indexed sequences are the ones the standard defines as matching
// keys:
//
//   - (0040,0100) Scheduled Procedure Step Sequence, which every Modality Worklist
//     query filters on (PS3.4 K.6.1.2.2) — scheduled station AE title and name,
//     start date and time, modality, performing physician, description, step ID
//     and location.
//   - (0040,0275) Request Attributes Sequence — requested procedure ID, scheduled
//     step ID and description, requested procedure description.
//
// Any other sequence is an unsupported optional key, as is an attribute inside an
// indexed sequence that is not itself indexed.
//
// A response returns the stored item that matched rather than whichever came
// first, so it describes the step the query was about.
//
// # Retrieval
//
// A retrieval returns instances whatever level it names: a C-GET at STUDY level
// transfers every instance in the matching studies. [Handler] answers C-GET and
// C-MOVE with the bytes stored (network.CGetStoredSender and
// network.CMoveStoredSender): each instance goes in the transfer syntax its file
// holds, opened when it is about to be sent, so a thousand-instance study is not
// held in memory before the first is sent, and the retrieval stops when the
// requestor sends C-CANCEL. An instance the peer accepts no context of its own
// syntax for is re-encoded in one it accepted, unless [Handler.SendAsStored] is
// set; one in a syntax this library cannot decode fails, counted.
//
// # Other models
//
// [Handler] answers the non-patient models as well (network.NonPatientStorageSOPClasses):
// Hanging Protocol, Color Palette, Generic Implant Template, Implant Assembly
// Template, Implant Template Group, Defined Procedure Protocol and Protocol
// Approval (PS3.4 Annexes U, X, BB, HH and II). A C-FIND on one reads each
// stored instance of the model's storage classes and matches it whole, so
// any attribute of the model's tables is a key, sequences included; a C-MOVE
// or C-GET names instances by SOP Instance UID, one or a list, and sends only
// those of the model's classes. The models have no Query/Retrieve Level, and
// one sent anyway is not a key.
//
// Composite Instance Root Retrieve (Annex Y) sends at IMAGE level the
// instances an identifier names by SOP Instance UID, of any class, and at
// FRAME level a new instance of the frames its Frame Range Key names
// (multiframe.ExtractFrames), with a new SOP Instance UID and the Frame
// Extraction Sequence. A Frame Range Key that names frames the instance does
// not have fails that sub-operation, counted; an identifier with no Frame
// Range Key, or more than one SOP Instance UID, is A900, as is any level but
// IMAGE and FRAME. Composite Instance Retrieve Without Bulk Data (Annex Z)
// sends instances without the attributes of Table Z.1-1
// (network.WithoutBulkData), in their own transfer syntax, or Explicit VR
// Little Endian when that one encapsulated the pixel data they no longer
// have. What these two make is made when it is about to be sent.
//
// # One Store to a directory
//
// [Open] takes a lock on the directory (a .lock file in it, locked with
// flock on Unix and LockFileEx on Windows) and a second Open, in this process
// or another, fails with a [*LockedError] matching [ErrLocked] until the first
// Store is closed or its process ends. [Store.Close] releases it; a closed
// Store refuses changes with [ErrClosed]. Where the platform has no file lock
// (js, wasip1, plan9) nothing is locked. Each file renamed into place is
// followed by a sync of its directory, so the rename outlives a crash; on
// Windows, which cannot sync a directory, the rename is left to the file
// system.
//
// # Memory
//
// The index is in memory: one entry per instance, read at Open and kept until
// Close. A query matches against it and holds its answer whole, one data set
// per matching patient, study, series or instance; [QueryOptions.Limit] bounds
// the answer, and a DICOMweb server bounds its searches the same way
// (dicomweb.WithMaxSearchResults).
//
// # Logging
//
// What the store reports goes to the logger its context carries
// ([github.com/amrshadid/go-dicom/config.LoggerFromContext]): a network server
// and a DICOMweb server hand their handlers a context carrying their own
// logger, so a store's lines go where its server's do. Calls given a context
// with no logger write to config.Logger.
//
// # What this is not
//
// It is files and an index, with no external dependency, and it is not a
// database. The counts a query can ask for are computed by scanning the index, so
// an archive of millions of instances wants something with real indexes behind it.
// The interfaces [Handler] satisfies are the network package's own, so replacing
// this with a database-backed store is a matter of implementing them.
//
// # As received
//
// Over the network [Handler] takes each C-STORE as the bytes the peer sent
// (network.CStoreStreamer) and writes them untouched, after File Meta
// Information made from the command, in the transfer syntax they arrived in:
// a private class, a private or unknown transfer syntax and an encoding this
// library would have written otherwise are all kept as sent. The data set is
// spooled to the store's directory as it arrives, synced, and renamed into
// place once its header, read with bulk values left in the file, says where it
// belongs. A data set whose own SOP Class or Instance UID is not its command's
// is refused with A900, Data Set does not match SOP Class. One this library
// cannot read, in a private syntax, is kept and indexed by its command's SOP
// Class and Instance UIDs alone: a retrieval by its SOP Instance UID finds it,
// a query by anything else does not.
//
// [Store.Store], given a decoded data set, writes an uncompressed instance as
// Explicit VR Little Endian and a compressed one in the syntax it arrived in,
// which is the only record of its codec; its pixel data is never decoded or
// recompressed.
package dcmstore
