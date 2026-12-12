// Package network implements DICOM networking: the Upper Layer Protocol from
// PS3.8, the DIMSE message exchange from PS3.7, and the service classes that
// run over them. It is what lets a program talk to a PACS, a modality, or any
// other DICOM peer over TCP.
//
// Both roles are provided: a Service Class User ([SCU], the client that
// initiates) and a Service Class Provider ([SCP], the server that responds).
//
// # Concepts
//
// Four terms carry most of the weight, and the API mirrors them directly:
//
//   - Application Entity (AE) title — the name a DICOM node answers to. Peers
//     are addressed by AE title as well as host and port, and an SCP rejects an
//     association whose called AE title is not its own (SCPConfig.AETitle, or
//     one of SCPConfig.AETitles for an SCP that answers to several), unless
//     SCPConfig.AcceptAnyCalledAE leaves that to SCPConfig.Admit.
//   - Association — the negotiated session. Everything happens inside one; it
//     is established, used, then released.
//   - Presentation context — a pairing of an abstract syntax (a SOP Class: what
//     kind of object) with a transfer syntax (how it is encoded). Both sides
//     negotiate a set at association time, and every message travels on one.
//   - DIMSE service — the operation itself: C-ECHO, C-STORE, C-FIND, and so on.
//
// # Client
//
// Associate, issue operations, release. The association must exist before any
// operation, and be released when finished.
//
//	scu := network.NewSCU(network.SCUConfig{
//		CallingAE: "MY_APP",
//		CalledAE:  "PACS",
//		Address:   "pacs.hospital.com:11112",
//	})
//
//	if err := scu.Associate(ctx, nil); err != nil {
//		log.Fatal(err)
//	}
//	defer scu.Release(ctx)
//
//	// Verification: confirms the peer is reachable and accepts the AE title.
//	if err := scu.Echo(ctx); err != nil {
//		log.Fatal(err)
//	}
//
//	// Send an instance. The data set must carry SOP Class UID (0008,0016) and
//	// SOP Instance UID (0008,0018); the presentation context is chosen from
//	// the former.
//	if err := scu.Store(ctx, ds); err != nil {
//		log.Fatal(err)
//	}
//
// Passing nil for the presentation contexts proposes a default set covering
// verification, the common storage SOP classes, and query/retrieve; an
// association carries at most 128 contexts. Pass an
// explicit slice to narrow or extend that.
//
// Query results stream on a channel, since a C-FIND can match arbitrarily many
// instances and the peer sends them one at a time:
//
//	results, err := scu.Find(ctx, queryDS)
//	if err != nil {
//		log.Fatal(err)
//	}
//	for r := range results {
//		if r.Err != nil {
//			return r.Err
//		}
//		process(r.DataSet)
//	}
//
// The channel closes when the peer sends its final status. Always drain it or
// cancel the context, or the receiving goroutine blocks.
//
// # Retrieval
//
// C-GET and C-MOVE both retrieve instances; they differ in where the data goes.
//
// C-GET returns instances over the same association, as C-STORE
// sub-operations. Set SCUConfig.OnCStore to receive them — without it they are
// acknowledged and discarded, and the retrieval completes having kept nothing:
//
//	scu := network.NewSCU(network.SCUConfig{
//		CallingAE: "MY_APP", CalledAE: "PACS", Address: addr,
//		OnCStore: func(ctx context.Context, sopClass, sopInstance string, ds *dataset.Dataset) uint16 {
//			save(ds)
//			return network.StatusSuccess
//		},
//	})
//	err := scu.Get(ctx, queryDS)
//
// C-MOVE sends them to a third party named only by AE title, over a separate
// association, while the requestor watches the counts:
//
//	err := scu.Move(ctx, queryDS, "WORKSTATION")
//
// An SCP performing C-MOVE must be able to resolve that title to an address
// through SCPConfig.MoveDestinations or SCPConfig.ResolveMoveDestination, or it
// answers with [StatusMoveDestUnknown].
//
// # Server
//
// An SCP listens, negotiates, and dispatches each request to a [Handler].
// ListenAndServe blocks, handling each association in its own goroutine.
//
//	scp := network.NewSCP(network.SCPConfig{
//		AETitle:         "MY_SCP",
//		Port:            11112,
//		MaxAssociations: 32,
//	})
//
//	scp.SetHandler(&network.StorageHandler{
//		OnStore: func(ctx context.Context, sopClass, sopInstance string, ds *dataset.Dataset) uint16 {
//			return network.StatusSuccess
//		},
//	})
//
//	log.Fatal(scp.ListenAndServe(ctx))
//
// The SOP classes and transfer syntaxes an SCP accepts are
// SCPConfig.AbstractSyntaxes and SCPConfig.TransferSyntaxes, read before it
// listens. Nil keeps the defaults, which include query and retrieve; a non-nil
// list is used exactly as given, so an empty one accepts nothing.
// [StorageAndVerificationSyntaxes] is the list for a storage-only archive.
// The default storage classes are the current ones and the retired ones
// ([RetiredStorageSOPClassUIDs]). SCPConfig.AcceptAbstractSyntax and
// SCPConfig.AcceptTransferSyntax accept, for C-STORE alone, a class or a
// syntax the lists do not hold, a private one included; [AcceptStorageLike]
// is the ready-made rule for classes. The defaults grow by Modality Performed
// Procedure Step for an [MPPSHandler], and by Instance Availability
// Notification for an [InstanceAvailabilityReceiver], which is given each
// notification parsed; [SCU.NotifyInstanceAvailability] sends one.
//
// A [Server] from [StartServer] stops in one of two ways. [Server.Stop] cancels
// the context every handler was given, cutting what is in flight.
// A program that has to bind the socket itself, to choose which of IPv4 and
// IPv6 a wildcard covers, or to hand the server a descriptor it was given,
// passes the listener to [SCP.Serve] or [StartServerOn]; the server wraps it
// for TLS when it has a TLS configuration, and closes it when it stops.
//
// [Server.Shutdown] refuses new associations and lets the operations in
// progress finish, until the context it is given ends; it returns a
// [*ShutdownError] counting the associations it then had to abort. The
// listener stays open while it drains, so a caller is answered with an
// A-ASSOCIATE-RJ, rejected-transient, temporary congestion, which tells it to
// try again later, rather than refused at the TCP level; it is closed when
// the drain ends.
//
// The handler runs on the association's goroutine, so a slow handler holds that
// association open; hand long work to a queue. Handlers may be called
// concurrently for different associations and must be safe for concurrent use.
//
// Ready-made handlers cover the common shapes: [EchoHandler] for verification,
// [StorageHandler] for C-STORE, [QueryRetrieveHandler] for C-FIND, C-MOVE, and
// C-GET, [WorklistHandler] for Modality Worklist, and [CompositeHandler] to
// combine separate handlers per service. For full control, implement [Handler]
// directly, embedding [BaseHandler] to inherit defaults for the rest. Its
// defaults answer C-ECHO and refuse everything else, C-STORE included: a
// handler says Success for an instance only when it has kept it.
//
// A C-STORE handler that also implements [CStoreStreamer] is given the data
// set as the bytes the peer sent, read from the association as it reads,
// instead of a decoded copy assembled in memory. Memory stays bounded whatever
// the instance's size, and [WriteCStoreFile] writes the bytes as a Part 10 file
// untouched, so what is stored is what was sent.
//
// [SCU.StoreStream] is the same for sending: the data set goes out as a reader
// holds it, on the presentation context for the SOP class in exactly that
// transfer syntax, in two PDUs of memory, and the peer's status comes back
// whatever it is. [StoreStreamRequestFromFile] builds the request for a Part 10
// file.
//
// [AssociationInfoFromContext] gives a handler the calling AE title, peer
// address, negotiated contexts, and peer implementation details without
// changing the Handler signature. It returns nil outside an association.
//
// # Statuses
//
// A DIMSE response carries a 16-bit status, not an error. [StatusSuccess] means
// the operation completed, [StatusPending] that more responses follow, and
// values such as [StatusOutOfResources] or [StatusUnableToProcess] indicate
// failure. Handlers return a status, and rejecting a request by returning a
// failure status is normal rather than exceptional.
//
// # Transfer syntaxes
//
// Data sets are encoded using the syntax negotiated for the presentation
// context they travel on, not a fixed one. [EncodeDataset] and [DecodeDataset]
// expose that directly, and [Association.TransferSyntaxFor] reports what was
// agreed for a context. Implicit VR Little Endian, Explicit VR Little Endian,
// Explicit VR Big Endian, and Deflated Explicit VR Little Endian are handled;
// compressed syntaxes carry an Explicit VR Little Endian data set with
// compressed pixel data.
//
// # Extended negotiation
//
// Optional items negotiated alongside the presentation contexts, supplied via
// SCUConfig.ExtendedNegotiation: an asynchronous operations window, SCP/SCU
// role selection, and user identity (username and password, Kerberos, SAML, or
// JWT), and SOP Class Extended Negotiation (QueryExtendedNegotiation and
// RetrieveExtendedNegotiation for Query/Retrieve), whose agreed outcome is
// Association.AgreedSOPClassExtended. Role selection is what permits a peer
// to send C-STORE back over an association this AE initiated, which C-GET
// requires. An SCP answers SOP Class Extended Negotiation through
// SCPConfig.AnswerSOPClassExtended, and its handler finds the outcome in
// the request's ExtendedNegotiation.
//
// # Security
//
// DICOM over TCP is unauthenticated and unencrypted by default. Set
// SCUConfig.TLS and SCPConfig.TLS for encrypted transport, with
// TLSConfig.CAFile for each side to verify the other; SCPConfig.OutboundTLS
// covers the associations an SCP opens itself. Checking the called AE title is a
// naming convention, not authentication — anything reachable on the port can
// claim any calling AE title unless TLS with client certificates or user
// identity negotiation is in use. An SCP is bounded by default:
// DefaultMaxAssociations at once, DefaultMaxDataSetSize for one data set and
// DefaultWriteTimeout for each PDU written; Unlimited removes a bound.
//
// SCPConfig.Admit decides who may associate, before anything is negotiated:
// it is given the calling and called AE titles, the remote address and, over
// TLS, the verified certificate chains, and admits the caller or refuses it
// with an A-ASSOCIATE-RJ of its choosing. An SCP that lists its callers there
// is closed to everyone else, and a refused caller learns nothing of what it
// supports. It is asked only about well-formed AE titles, and the SCP goes on
// checking the called AE title itself unless SCPConfig.AcceptAnyCalledAE is
// set.
//
// SCPConfig.Access is an AccessPolicy: rules that grant services (storage,
// find, move, get, worklist, commitment, MPPS, IAN, each UPS SOP class, or SOP
// classes by UID) to callers named by the AE title they called, their calling
// AE title, their address, the TLS client certificate the handshake verified
// and the user SCPConfig.VerifyIdentity verified. Nothing is granted that no
// rule grants. A caller no rule matches is refused before anything is
// negotiated, saying no more than PS3.8 Table 9-21 allows; a context for a
// service it is not granted is rejected at negotiation (PS3.8 9.3.3.2, result
// 3); and each request is checked again before its handler, answered Refused:
// Not Authorized (0124H) when it is not granted. A rule says where its
// callers may send a C-MOVE (their own title unless it says more), a
// destination not allowed being answered Move Destination Unknown (A801H),
// and how many associations they may hold, as AccessLimits do per calling
// title and per address, a caller over a limit refused rejected-transient,
// local-limit-exceeded. Each decision is an EVTAccessGranted or
// EVTAccessRefused event, whose AccessDecision says why for an audit trail.
// ReadAccessPolicy reads a policy written in JSON. The associations an SCP
// opens for a request (C-MOVE sub-operations, storage commitment results, UPS
// event reports) call out under the AE title the request called when it is
// one of the SCP's own, and under AETitle otherwise.
//
// SCPConfig.VerifyIdentity verifies the caller's User Identity item (PS3.7
// D.3.3.7) once Admit has admitted it: UsernamePasswordVerifier checks a user
// name and password, JWTVerifier a JSON Web Token signed with HS256, RS256 or
// ES256, and a function of your own a Kerberos ticket or a SAML assertion. An
// identity refused is an A-ASSOCIATE-RJ, permanent, service user, no reason
// given; one verified reaches NarrowAbstractSyntaxes and every handler, in
// AssociationInfo.Identity, and is confirmed to a caller that asked for a
// positive response. SCPConfig.RequireIdentity refuses a caller without one.
// An SCU presents one with UsernameIdentity, PasswordIdentity, JWTIdentity,
// SAMLIdentity or KerberosIdentity in SCUConfig.ExtendedNegotiation, warns
// once when it goes over a connection without TLS, and reads the peer's
// confirmation with Association.UserIdentityResponse. Events carry the item
// with its fields zeroed, in the PDU's bytes and decoded, so neither a log of
// events nor the command line's -events holds the credential.
//
// A panic in a handler ends the association it happened on, with an A-ABORT
// and its stack in the log, and nothing else: the server and its other
// associations go on. A panic in an event handler is logged and passed over.
// Goroutines a handler starts itself are its own to guard.
//
// Decoders reject input that would otherwise exhaust memory: a PDU's length
// is checked against what one of its type can be before its body is read
// ([MaxAssociatePDULength] before an association exists, the advertised
// Maximum Length after, [MaxPDULengthLimit] in any case) and the body is
// allocated as its bytes arrive, deflated data sets are capped at
// [MaxInflatedDatasetSize], and element lengths are checked against the bytes
// actually available. The parsers have fuzz targets that run in CI.
//
// # Events
//
// An SCU reports what happens on its associations to SCUConfig.Events, and an
// SCP to SCPConfig.Events: see [EventType]. The EVTPDUSent and EVTAssocAborted
// of an A-ABORT this side sent carry a [LocalAbort] saying why: a timeout, a
// protocol violation by the peer, a handler that panicked, the server
// stopping, or the application asking ([AbortCause]), with the error behind
// it. The PDU says only what PS3.8 Table 9-26 lets it, which several causes
// share.
//
// A TLS server that turns a client away during the handshake reports
// EVTTLSHandshakeFailed, before any association exists, with the client's
// address and a [TLSHandshakeError] naming the check that failed; it carries
// nothing of the client's certificate.
//
// # Logging
//
// Everything this package reports goes through [DefaultLogger], which writes to
// config.Logger — so one call configures the whole library, and a program
// embedding an SCP can redirect or silence it:
//
//	config.SetLogger(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
//
// Messages carry a component=network attribute, so a shared logger can filter
// this package in or out. To change the verbosity of the network layer alone,
// without touching the rest of the library:
//
//	network.SetDefaultLogLevel(network.LogLevelSilent) // report nothing
//	network.DebugLogger()                              // everything, to stderr
//
// The default is [LogLevelWarn], matching config.Logger's own default: failures
// and refusals are reported, PDU and DIMSE detail is not.
//
// A server or client can be given a logger of its own, SCPConfig.Logger or
// SCUConfig.Logger, a *slog.Logger: everything it logs then goes there, at
// every level, and nothing to DefaultLogger. Nil means DefaultLogger, as
// before. Two servers in one process can so keep apart lines that name AE
// titles, addresses and SOP Instance UIDs. A logger in the context a server
// is started with (config.WithLogger) does not take the package's own lines;
// its handlers are given it, unless the server has its own Logger, which then
// wins. [DefaultLogger] lists the order.
//
// That includes the validation warnings dataset.Add raises while a command
// set or data set it received is decoded (a retired attribute, a VR the
// dictionary does not give): the data set is built with
// dataset.AddWithContext under a context carrying the logger
// (config.WithLogger), the way a file read with ReadOptions.Logger builds its
// own. Each handler of a server, and a client's OnCStore, is given that
// context too, so config.LoggerFromContext(ctx) in it is the server's or
// client's logger, and the built-in UPS handler logs there as it applies an
// N-SET. Not covered: a panic in an event handler when the application calls
// EventManager.Emit itself, and anything the application adds to a data set
// with dataset.Add rather than AddWithContext(ctx, ...). DecodeDataset and
// DecodeCommandDataset, called directly, log to config.Logger as before.
//
// # Low-level protocol
//
// The Upper Layer itself is exported for tools that test or inspect it, not
// for building services: the PDUs (PDU, AssociateRQ, AssociateAC,
// AssociateRJ, PDataTF, PDVItem, ReleaseRQ, ReleaseRP, AbortPDU and their
// items), DecodePDU, EncodePDU and PDUTypeString, Transport, Dial, Listener
// and Listen, and Association. An SCU, an SCP or a Server reads and writes
// them for you, with the state machine, the bounds and the timers of PS3.8;
// code that drives a Transport itself has none of these unless it applies
// them. Within the 1.x promise these keep their names and meaning, but new
// behavior arrives in the services above them first.
//
// # Limitations
//
//   - As an SCP, operations of one association are performed one at a time
//     unless SCPConfig.MaxOperationsPerformed is above one; then C-GET and
//     storage commitment still run alone. An SCU enforces its own window.
//   - Pixel data is compressed *to* the sixteen syntaxes dataset.PixelEncoders
//     lists, and decoded from every syntax but the video syntaxes. It is
//     transcoded in both directions as the negotiated context requires; the
//     lossy targets need their NetworkConfig parameter. A context needing any other compressed target
//     fails rather than sending bytes described as something they are not.
//   - C-MOVE and C-GET take the association exclusively, so neither overlaps with
//     another operation. Both interleave traffic that is not their own response —
//     a C-GET receives C-STORE sub-operation requests, a C-MOVE has a cancel
//     watcher reading the association.
package network
