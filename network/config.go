package network

import (
	"context"
	"io"
	"log/slog"
	"net"
	"strings"
	"time"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataset"
)

const (
	// DefaultMaxPDUSize is the default maximum PDU size (16 KB).
	DefaultMaxPDUSize = 16384

	// DefaultPort is the default DICOM port.
	DefaultPort = 11112

	// DefaultAETitle is the default Application Entity title.
	DefaultAETitle = "GODICOM"

	// DefaultARTIMTimeout is the ARTIM timer timeout (Association Request/Reject/Release Timer).
	DefaultARTIMTimeout = 30 * time.Second

	// DefaultDIMSETimeout is the default timeout for DIMSE operations.
	DefaultDIMSETimeout = 60 * time.Second

	// DefaultNetworkTimeout is the default TCP connection timeout.
	DefaultNetworkTimeout = 30 * time.Second

	// DefaultMaxAssociations is the most associations an SCP serves at once
	// when SCPConfig.MaxAssociations is zero.
	DefaultMaxAssociations = 32

	// DefaultMaxDataSetSize is the largest data set of one message an SCP
	// takes when NetworkConfig.MaxDataSetSize is zero: 2 GiB, above any one
	// uncompressed image but a modest whole-slide level.
	DefaultMaxDataSetSize = 2 << 30

	// DefaultWriteTimeout is how long an SCP gives each PDU to be written
	// when NetworkConfig.WriteTimeout is zero.
	DefaultWriteTimeout = 60 * time.Second

	// Unlimited, set as SCPConfig.MaxAssociations, NetworkConfig.MaxDataSetSize
	// or NetworkConfig.WriteTimeout, removes the bound an SCP otherwise
	// applies by default.
	Unlimited = -1

	// MaxMaxPDUSize was meant as the largest PDU size allowed, and is zero:
	// it never bounded anything.
	//
	// Deprecated: a PDU received is bounded by MaxPDULengthLimit, and by the
	// Maximum Length the receiver advertised (NetworkConfig.MaxPDUSize).
	MaxMaxPDUSize = 0

	// MinPDUSize is the minimum PDU size required by the standard.
	MinPDUSize = 4096

	// ProtocolVersion is the DICOM Upper Layer protocol version.
	ProtocolVersion uint16 = 1
)

// NetworkConfig holds configuration for DICOM network operations.
type NetworkConfig struct {
	// MaxPDUSize is the maximum PDU size to propose during association negotiation.
	MaxPDUSize uint32

	// ARTIMTimeout is the ARTIM timer (PS3.8 9.1.5): how long an SCP waits
	// for the A-ASSOCIATE-RQ on a connection it accepted, and an SCU for the
	// A-ASSOCIATE-AC or A-RELEASE-RP. Zero is the default; less than zero is
	// no limit.
	ARTIMTimeout time.Duration

	// DIMSETimeout is how long each PDU of an established association has to
	// arrive: an SCU waiting for a response, or an SCP waiting for the next
	// request. An SCP aborts an association that is idle for longer. Zero is
	// the default; less than zero is no limit.
	DIMSETimeout time.Duration

	// NetworkTimeout is the timeout for establishing TCP connections.
	NetworkTimeout time.Duration

	// WriteTimeout is how long each PDU has to be written to the peer. A
	// peer that stops reading fills the connection's buffers and holds the
	// write for as long as it likes; with this set the write fails instead.
	// When the context of the call has a deadline too, the earlier of the two
	// applies. On an SCP zero is DefaultWriteTimeout; on an SCU zero is no
	// bound. Less than zero (Unlimited) is no bound.
	WriteTimeout time.Duration

	// JPEGQuality allows an image to be sent as JPEG Baseline or JPEG
	// Extended, at this quality from 1 to 100, when that is the only syntax
	// the peer accepts for it. Both are lossy, so nothing is sent that way
	// unless this is set: zero refuses, and the send fails. JPEG Baseline
	// applies to 8-bit images; JPEG Extended to unsigned images of 8 bits,
	// or of no more than 12 stored in 16. Anything else is refused whatever
	// this says.
	JPEGQuality int

	// JPEGChroma422 has a color image sent as JPEG Baseline coded with its
	// chroma halved horizontally, described as YBR_FULL_422, rather than at
	// full resolution as YBR_FULL: a smaller image for the same quality, and
	// a second loss, of color detail finer than two pixels, which is why it
	// is not the default. It takes effect only with JPEGQuality, and changes
	// nothing for grayscale or for JPEG Extended.
	JPEGChroma422 bool

	// JPEGLSNear is the allowed error, NEAR of ITU-T T.87, for an image sent
	// as JPEG-LS Lossless and Near-Lossless (1.2.840.10008.1.2.4.81) when that
	// is the only syntax the peer accepts for it: every sample arrives within
	// this much of its value. Zero, the default, codes the image losslessly
	// under that syntax, which it allows, so nothing is lost unasked. A signed
	// image is sent only at zero. It runs from 0 to 255.
	JPEGLSNear int

	// JPEG2000Rate allows an image to be sent as lossy JPEG 2000
	// (1.2.840.10008.1.2.4.91), or lossy HTJ2K (1.2.840.10008.1.2.4.203),
	// when that is the only syntax the peer accepts for it, at this
	// compression ratio or this PSNR, one of them. It is
	// lossy, so nothing is sent that way unless this is set: the zero value
	// refuses, and the send fails.
	JPEG2000Rate compress.JPEG2000Rate

	// JPEGXLDistance is the distance, 0 to 25, for an image sent as JPEG XL
	// (1.2.840.10008.1.2.4.112) when that is the only syntax the peer
	// accepts for it, which sets a quantization step
	// (dataset.Dataset.CompressJPEGXLInPlace). Zero, the
	// default, codes the image losslessly under that syntax, which it
	// allows, so nothing is lost unasked. A signed image is sent only
	// losslessly.
	JPEGXLDistance float64

	// MaxDataSetSize bounds the data set of one message, which is held in
	// memory whole while it arrives. A peer sending more is aborted. On an
	// SCP zero is DefaultMaxDataSetSize; on an SCU zero is no limit. Less than
	// zero (Unlimited) is no limit. A C-STORE given to a CStoreStreamer is not
	// held whole; the bound still applies to it, counted as its bytes are
	// read.
	MaxDataSetSize int64

	// MaxNonStoreDataSetSize bounds, on an SCP, the data set of every request
	// other than a C-STORE: a C-FIND, C-MOVE or C-GET identifier, and the
	// attribute list of an N-ACTION, N-CREATE, N-SET or N-EVENT-REPORT. These
	// are held in memory whole before the handler sees them, and are
	// kilobytes in practice, so an SCP that sets MaxDataSetSize high to
	// receive large images can still refuse a 256 MiB query from a peer
	// admitted only to search. A peer sending more is aborted once this many
	// bytes have arrived. Zero leaves these requests to MaxDataSetSize; a
	// value above MaxDataSetSize is held to MaxDataSetSize. An SCU does not
	// read it.
	MaxNonStoreDataSetSize int64

	// ImplementationClassUID and ImplementationVersionName are the identity
	// sent in every A-ASSOCIATE-RQ and A-ASSOCIATE-AC (PS3.7 D.3.3.2), in place
	// of this library's DefaultImplementationClassUID and
	// DefaultImplementationVersionName. An application with a UID root of its
	// own names itself with them; an empty one keeps the default. The class
	// UID is at most 64 characters of digits and dots, and the version name
	// at most 16 characters of the default repertoire. An SCU given one that
	// is not refuses to associate; an SCP keeps the default and logs it.
	ImplementationClassUID    string
	ImplementationVersionName string
}

// DefaultNetworkConfig returns a NetworkConfig with sensible defaults.
func DefaultNetworkConfig() NetworkConfig {
	return NetworkConfig{
		MaxPDUSize:     DefaultMaxPDUSize,
		ARTIMTimeout:   DefaultARTIMTimeout,
		DIMSETimeout:   DefaultDIMSETimeout,
		NetworkTimeout: DefaultNetworkTimeout,
	}
}

// SCUConfig holds configuration for a Service Class User (client).
type SCUConfig struct {
	// CallingAE is the AE title of this SCU (the client).
	CallingAE string

	// CalledAE is the AE title of the target SCP (the server).
	CalledAE string

	// Address is the target address in "host:port" format.
	Address string

	// Network holds low-level network settings.
	Network NetworkConfig

	// ExtendedNegotiation carries optional A-ASSOCIATE-RQ extended negotiation
	// items: asynchronous operations window, SCP/SCU role selection, and user
	// identity (username/password, Kerberos, SAML, JWT). Nil proposes none.
	ExtendedNegotiation *ExtendedNegotiation

	// TLS, when set, makes Associate connect over TLS.
	TLS *TLSConfig

	// DialFunc, when set, makes the connection in place of dialing Address.
	// It returns the connection the association runs on, with any TLS already
	// done, so TLS is not applied to it.
	DialFunc func(ctx context.Context) (net.Conn, error)

	// Events, when set, is told what happens on each association: every
	// PDU, the association's own events and every DIMSE message. See
	// EventType.
	Events *EventManager

	// Logger, when set, is where everything this SCU logs goes: its
	// associations, their negotiation, a panic in a handler of its Events,
	// and the validation warnings of the command sets and data sets it
	// receives, which go to config.Logger otherwise. OnCStore is given it in
	// its context (config.LoggerFromContext). Nil means the package's DefaultLogger, as before. A logger
	// given here receives every line at every level; filter with its
	// handler's level.
	Logger *slog.Logger

	// OnCStore receives instances the peer sends as C-STORE sub-operations
	// during a C-GET. Return a DIMSE status; StatusSuccess accepts the
	// instance.
	//
	// When nil, incoming instances are acknowledged with StatusSuccess and
	// discarded — the C-GET still completes, but nothing is retained. Set this
	// to actually keep what a C-GET retrieves.
	OnCStore CStoreSubOperationFunc

	// OnCStoreStream receives the instances of a C-GET as the bytes the peer
	// sent, a fragment at a time, in place of OnCStore's decoded data set. It
	// is given the instance's SOP class and SOP instance UID, the transfer
	// syntax of the presentation context it arrived on, and data, an io.Reader
	// of the data set's encoded bytes: no preamble and no File Meta
	// Information, as StoreStreamRequest.DataSet has them.
	//
	// What is held at any moment is the P-DATA-TF last read, so memory stays
	// bounded whatever the instance's size, and a callback that reads slowly
	// slows the peer. Read returns io.EOF once the last fragment has been read,
	// and any other end is an error for which errors.Is(err,
	// io.ErrUnexpectedEOF) is true, after which the association is over and
	// whatever was made of the bytes is incomplete (see CStoreStreamer, which
	// the SCP side of this is). A callback that returns before reading to the
	// end has the rest read and discarded. data is valid only until it
	// returns. The returned status is sent as the C-STORE-RSP.
	//
	// When both OnCStoreStream and OnCStore are set, OnCStoreStream is used and
	// OnCStore is not called.
	OnCStoreStream CStoreSubOperationStreamFunc

	// OnUPSEvent handles the UPS N-EVENT-REPORTs the peer sends on this
	// SCU's association, as ReceiveUPSEvent and ServeUPSEvents read them: an
	// SCP may report the events of a subscription on the association the
	// subscription came on. The status it returns is sent in the
	// N-EVENT-REPORT-RSP. When nil, each report is acknowledged with
	// StatusSuccess and only returned by ReceiveUPSEvent.
	OnUPSEvent UPSEventFunc

	// OnStorageCommitmentResult handles the storage commitment results the
	// peer reports on this SCU's association, as
	// ReceiveStorageCommitmentResult and CommitAndWait read them. The status
	// it returns is sent in the N-EVENT-REPORT-RSP; a failure tells the
	// archive the result was not taken. When nil, each report is
	// acknowledged with StatusSuccess.
	OnStorageCommitmentResult StorageCommitmentResultFunc
}

// CStoreSubOperationStreamFunc handles an instance pushed by a peer as a
// C-STORE sub-operation during a C-GET, as the bytes of its data set.
type CStoreSubOperationStreamFunc func(ctx context.Context, sopClassUID, sopInstanceUID, transferSyntaxUID string,
	data io.Reader) uint16

// CStoreSubOperationFunc handles an instance pushed by a peer as a C-STORE
// sub-operation during a C-GET.
type CStoreSubOperationFunc func(ctx context.Context, sopClassUID, sopInstanceUID string, ds *dataset.Dataset) uint16

// SCPConfig holds configuration for a Service Class Provider (server).
type SCPConfig struct {
	// AETitle is the AE title of this SCP. It is the title the SCP calls out
	// as when an association it opens has no request to answer for, and the
	// one it is known by in its log.
	AETitle string

	// AETitles are more AE titles this SCP answers to on the same port, as
	// one SCP may have several (PS3.8 7.1.1.4: the called title is "its (or
	// one of its)" names). A caller is admitted for AETitle or any of these;
	// a called title outside them is refused rejected-permanent,
	// service-user, called-AE-title-not-recognized (PS3.8 Table 9-21). The
	// A-ASSOCIATE-AC echoes the title that was called (PS3.8 Table 9-17),
	// handlers see it in AssociationInfo.CalledAE, and the associations the
	// SCP opens for a request call out under it (see ResolveOutbound). With
	// AETitle empty the first of these is AETitle. Each must be well formed
	// (PS3.5 6.2); one that is not is logged and answered to by no one.
	AETitles []string

	// Port is the TCP port to listen on. NewSCP reads 0 as DefaultPort;
	// StartServer and StartServerTLS read it as any free port.
	Port int

	// BindAddress is the address to bind to. Empty string means all interfaces.
	BindAddress string

	// Network holds low-level network settings.
	Network NetworkConfig

	// MaxAssociations is the maximum number of concurrent associations.
	// Zero is DefaultMaxAssociations; less than zero (Unlimited) is no limit.
	// A caller over the limit is refused rejected-transient, by the
	// service-provider (presentation related function), local-limit-exceeded
	// (PS3.8 Table 9-21), so it knows to try again later. A connection
	// counts against the limit once its A-ASSOCIATE-RQ has arrived, so
	// connections that send nothing cannot fill it; until then it waits with
	// at most 256 others, 64 from one address, and past that is closed
	// unanswered.
	MaxAssociations int

	// MaxOperationsPerformed is how many operations of one association the
	// SCP performs at once, for a requestor that negotiated an asynchronous
	// operations window (PS3.7 D.3.3.3). 0 and 1 perform them one at a
	// time, in the order received, and agree a window of 1.
	//
	// Above 1, the window the A-ASSOCIATE-AC agrees is lowered to it, and
	// C-ECHO, C-FIND, C-MOVE and the N-services other than storage
	// commitment run concurrently, each answering as it finishes, so a
	// slow query does not hold up the requests behind it; a C-CANCEL reaches
	// the operation it names. A C-STORE runs beside them, its data set read
	// as it arrives. A C-GET and a storage commitment N-ACTION, which read
	// the association themselves, wait for the operations in flight to end
	// and then run alone. Handlers must then be safe for concurrent use. A
	// requestor that negotiates no window is served one operation at a time
	// whatever this says.
	MaxOperationsPerformed int

	// Admit, when set, decides who may associate. It is called once per
	// association, after the A-ASSOCIATE-RQ is read and before it is answered
	// or any presentation context is negotiated, so a caller it refuses
	// learns nothing of what the SCP supports. It returns nil to admit the
	// caller, or the A-ASSOCIATE-RJ to refuse it with; RejectCallingAE,
	// RejectCalledAE and RejectBusy are the usual ones.
	//
	// It is asked only about a request whose two AE titles are well formed
	// (PS3.5 6.2: 1 to 16 printable characters of the default repertoire, no
	// backslash, not all spaces), and is given them without their leading and
	// trailing spaces. A request with a title that is not is refused by the
	// SCP, as calling-AE-title-not-recognized or called-AE-title-not-recognized,
	// without the function being asked: an allow list would refuse such a
	// title anyway, and a deny list or a log line should never meet one.
	//
	// The called AE title is still the SCP's to check. A caller the function
	// admits is refused, called-AE-title-not-recognized, when it asked for a
	// title other than AETitle, so adding a function that only observes does
	// not open the SCP to every title. Set AcceptAnyCalledAE for the function
	// to decide the called title as well.
	//
	// It runs on a goroutine of its own and has ARTIMTimeout to answer; its
	// context is canceled then and the caller refused with RejectBusy. ARTIM
	// also bounds how long the caller takes to send its request, so a
	// connection can be held for up to twice ARTIM before it is answered. A
	// function that ignores its context keeps its goroutine until it returns.
	// A panic in it refuses the caller (rejected-permanent, service-user,
	// no-reason-given) and is logged. So is a result, source and reason that
	// PS3.8 Table 9-21 does not define, which is sent as that refusal
	// instead. Each refusal is logged at the info level, the AE titles
	// quoted, and reported to Events as EVTAssocRejected, whose Description
	// names it. LoggingEventHandlers on the same log leaves out a refusal
	// the SCP's line has already put there, so it appears once; at the
	// default warning level, where the SCP's line is not written, theirs is
	// the one that appears.
	// Callers turned away by MaxAssociations are refused before it is asked.
	//
	// It is called concurrently for different connections and must be safe
	// for concurrent use.
	Admit func(ctx context.Context, req *AssociationRequest) *AssociationRejection

	// AcceptAnyCalledAE leaves the called AE title to Admit: the SCP does
	// not refuse a title other than AETitle or AETitles by itself. Admit
	// then refuses the titles it does not answer to, with RejectCalledAE. It
	// has no effect without Admit: an SCP with no admission function answers
	// only to AETitle and AETitles.
	AcceptAnyCalledAE bool

	// Access, when set, says who may associate and which services each
	// caller may use (see AccessPolicy). Admit, when set, is asked first and
	// still applies. A caller no rule matches is refused next, before the
	// called title is compared, so it is told the same thing whichever title
	// it asked for, and before anything is negotiated. What the rules grant
	// is then intersected with NarrowAbstractSyntaxes. A request whose AE
	// titles are not well formed (PS3.5 6.2) is refused before either is
	// asked, as with Admit. Nil keeps today's behavior: any caller that
	// names one of the SCP's titles may use every service the SCP supports.
	// Rules that can never match or grant are logged when the SCP is made,
	// and grant nothing (AccessPolicy.Check finds them first).
	Access *AccessPolicy

	// NarrowAbstractSyntaxes, when set, chooses the SOP classes a caller may
	// negotiate, after Admit has admitted it and before its presentation
	// contexts are negotiated. It returns the abstract syntaxes allowed for
	// this association: a proposed context whose abstract syntax is not in the
	// list, or is not one the SCP supports to begin with, is rejected with the
	// result "abstract syntax not supported" (PS3.8 9.3.3.2, Table 9-18,
	// result 3), and the association goes on with the rest. A caller whose
	// every context is rejected has an association with none to use, as one
	// that proposed only classes the SCP does not support has.
	//
	// It narrows and never widens: a class that is not among AbstractSyntaxes
	// is not accepted because the function lists it. A nil result leaves the
	// SCP's own set as it is, and an empty, non-nil one accepts nothing. A
	// store-only caller is given the storage and verification classes, and
	// never negotiates a Query/Retrieve one.
	//
	// It is given what Admit is, and runs under the same bounds: on a
	// goroutine of its own, with ARTIMTimeout to answer, a panic or a timeout
	// refusing the caller as they do there. It is called concurrently for
	// different connections and must be safe for concurrent use.
	NarrowAbstractSyntaxes func(ctx context.Context, req *AssociationRequest) []string

	// AcceptAbstractSyntax, when set, is asked about each proposed abstract
	// syntax the SCP's own set (AbstractSyntaxes, or the defaults) does not
	// hold, once per association, before NarrowAbstractSyntaxes is. Returning
	// AcceptAsStorage accepts the context for C-STORE only: any other
	// request sent on it is answered 0211H, Unrecognized Operation, without
	// reaching the handler. Refuse, or a panic, refuses the context with
	// "abstract syntax not supported", as the SCP does today. AcceptStorageLike
	// accepts every class that may be a storage class, private ones and those
	// of a later edition included. Nil keeps today's behavior. It is called
	// on the goroutine accepting the association, so it answers at once, and
	// concurrently for different connections.
	AcceptAbstractSyntax func(abstractSyntax string, role RoleProposal) AbstractSyntaxDecision

	// AcceptTransferSyntax, when set, is asked about each proposed transfer
	// syntax the SCP's set (TransferSyntaxes, or the defaults) does not hold,
	// for a storage context: one whose abstract syntax is a storage class
	// (current or retired) or was accepted with AcceptAsStorage. Returning
	// true accepts the syntax, a private one such as GE's Implicit VR Big
	// Endian included; a syntax the SCP holds is chosen before it when the
	// requestor proposes both. It is asked only when the handler takes
	// C-STOREs as a stream (CStoreStreamer), so the bytes are never decoded
	// by the SCP and reach the handler as sent; for any other handler, and
	// for every context that is not a storage one, the context is refused
	// as today. Nil keeps today's behavior. It is called concurrently for
	// different connections, and a panic in it refuses the syntax.
	AcceptTransferSyntax func(abstractSyntax, transferSyntax string) bool

	// AnswerSOPClassExtended answers a requestor's SOP Class Extended
	// Negotiation sub-item (PS3.7 D.3.3.5) for a SOP class this SCP accepts:
	// given the proposed service-class application information, it returns
	// the information to agree to and true, or false to leave the class
	// unanswered, which agrees to none of what was proposed. Nil, the
	// default, answers none, as before. AnswerQueryRetrieveNegotiation
	// answers the Query/Retrieve classes with the behaviors a handler
	// supports. What was agreed reaches the handler in the request's
	// ExtendedNegotiation. It is called concurrently for different
	// associations and must be safe for concurrent use.
	AnswerSOPClassExtended func(sopClassUID string, proposed []byte) (agreed []byte, ok bool)

	// VerifyIdentity, when set, verifies the User Identity item of a request
	// Admit has admitted (PS3.7 D.3.3.7), before NarrowAbstractSyntaxes, so
	// that narrowing can go by the user. It is asked only for a request that
	// carries the item. The identity it returns reaches NarrowAbstractSyntaxes
	// in AssociationRequest.Identity and every handler in
	// AssociationInfo.Identity, and when the caller asked for a positive
	// response the A-ASSOCIATE-AC carries one: empty for a user name, with or
	// without a password, and its ServerResponse for the other types. An
	// error refuses the association, permanent, service user, no reason
	// given (PS3.7 D.3.3.7.2), and is logged as the verifier wrote it, so it
	// must not hold the credential. A nil identity with a nil error lets the
	// caller in as though it had sent none. It runs under the bounds Admit
	// runs under: a panic refuses as an error does, and a verifier that has
	// not answered within ARTIM refuses as Admit's would. It is called
	// concurrently for different connections and must be safe for concurrent
	// use. UsernamePasswordVerifier and JWTVerifier are two; a Kerberos
	// ticket or a SAML assertion is the caller's to verify, from the raw
	// bytes in AssociationRequest.UserIdentity.
	VerifyIdentity func(ctx context.Context, req *AssociationRequest) (*VerifiedIdentity, error)

	// RequireIdentity refuses, permanent, service user, no reason given, a
	// caller with no verified identity: one that sent no User Identity item,
	// or whose item VerifyIdentity let in without an identity. Without
	// VerifyIdentity it refuses every caller.
	RequireIdentity bool

	// Events, when set, is told what happens on each association the SCP
	// accepts, and on those it opens itself: C-MOVE sub-operations, storage
	// commitment results and UPS event reports. A Server started with it
	// uses it as its Events.
	Events *EventManager

	// AbstractSyntaxes are the SOP classes the SCP accepts. They are read by
	// NewSCP and StartServer before the listener opens, so no association is
	// ever negotiated with a wider set, which setting them afterwards with
	// SetSupportedAbstractSyntaxes cannot promise: the accept loop is already
	// running when StartServer returns.
	//
	// Nil and empty are different. Nil keeps the defaults, which include
	// query and retrieve (Patient Root, Study Root and Patient/Study Only
	// FIND, MOVE and GET) as well as verification, every storage class
	// (AllStorageSOPClassUIDs and RetiredStorageSOPClassUIDs) and storage
	// commitment. A non-nil list is used exactly as given, so an empty one
	// accepts nothing. StorageAndVerificationSyntaxes
	// is the list for a storage-only archive.
	AbstractSyntaxes []string

	// TransferSyntaxes are the transfer syntaxes the SCP accepts, read when
	// AbstractSyntaxes are. Nil keeps the defaults (DefaultTransferSyntaxes);
	// a non-nil list is used exactly as given, so an empty one accepts no
	// presentation context at all.
	TransferSyntaxes []string

	// Logger, when set, is where everything this SCP logs goes: the
	// associations it accepts, those it opens itself (C-MOVE sub-operations,
	// storage commitment results, UPS event reports), its admission
	// decisions, a panic in a handler or in a handler of its Events, the
	// validation warnings of the command sets and data sets it receives, and,
	// for a Server, the start-up line and accept errors (Server.Logger writes
	// here). Each handler is given it in its context
	// (config.LoggerFromContext). Nil means the package's DefaultLogger, as before, and
	// Server.Logger keeps its own default. A logger given here receives every
	// line at every level; filter with its handler's level. The lines name AE
	// titles, addresses and SOP Instance UIDs, which is why a server may want
	// them kept apart from another's.
	Logger *slog.Logger

	// TLS, when set, makes ListenAndServe and StartServer accept associations
	// over TLS only.
	TLS *TLSConfig

	// OutboundTLS, when set, is used for the associations the SCP opens
	// itself: C-MOVE sub-operations, storage commitment results and UPS event
	// reports. It is separate from TLS because a peer the SCP calls need not
	// be reached the way the SCP is.
	OutboundTLS *TLSConfig

	// MoveDestinations maps a destination AE title to its "host:port" address,
	// for resolving the Move Destination of a C-MOVE request.
	//
	// C-MOVE sends the retrieved instances to a third party rather than back to
	// the requestor, and the request names that party only by AE title. Without
	// a way to resolve it there is nowhere to send them, and the SCP answers
	// with StatusMoveDestUnknown.
	MoveDestinations map[string]string

	// ResolveMoveDestination resolves a destination AE title to a "host:port"
	// address. It takes precedence over MoveDestinations, for callers that look
	// destinations up in a database or configuration service.
	ResolveMoveDestination func(aeTitle string) (address string, ok bool)

	// StorageCommitmentReportWait is how long an association is held open,
	// after the N-ACTION-RSP of a storage commitment request, for a
	// StorageCommitmentReporter to report the result on it. Zero is
	// DefaultStorageCommitmentReportWait.
	StorageCommitmentReportWait time.Duration

	// CommitmentRequestors maps a requestor's AE title to its "host:port"
	// address, for reporting a storage commitment result on a new association.
	//
	// PS3.4 §J.3 allows the N-EVENT-REPORT to arrive long after the N-ACTION,
	// which is what an archive that verifies durability before promising it has
	// to do. By then the original association is gone, so the SCP has to reach
	// the requestor itself — and a request names its sender only by Calling AE
	// title. Without a way to resolve it there is nowhere to send the result.
	CommitmentRequestors map[string]string

	// ResolveCommitmentRequestor resolves a requestor AE title to a "host:port"
	// address, taking precedence over CommitmentRequestors.
	ResolveCommitmentRequestor func(aeTitle string) (address string, ok bool)

	// ResolveOutbound, when set, decides how every association the SCP opens
	// for a request is made, in place of MoveDestinations,
	// ResolveMoveDestination, CommitmentRequestors, ResolveCommitmentRequestor
	// and OutboundTLS: the C-MOVE sub-operation associations and the storage
	// commitment results of ReportStorageCommitment. It is given the request's
	// association, and returns the AE titles, the address or dial function,
	// the TLS settings and the timeouts to use, so a result goes out as the
	// sender the request belonged to. Nil keeps the address lookups, as before.
	ResolveOutbound OutboundResolver
}

// resolveCommitmentRequestor maps a requestor AE title to an address,
// preferring the resolver function over the static map.
func (c *SCPConfig) resolveCommitmentRequestor(aeTitle string) (string, bool) {
	if c.ResolveCommitmentRequestor != nil {
		if addr, ok := c.ResolveCommitmentRequestor(aeTitle); ok {
			return addr, true
		}
	}
	addr, ok := c.CommitmentRequestors[aeTitle]
	return addr, ok
}

// resolveMoveDestination maps a destination AE title to an address, preferring
// the resolver function over the static map.
func (c *SCPConfig) resolveMoveDestination(aeTitle string) (string, bool) {
	if c.ResolveMoveDestination != nil {
		if addr, ok := c.ResolveMoveDestination(aeTitle); ok {
			return addr, true
		}
		return "", false
	}
	addr, ok := c.MoveDestinations[aeTitle]
	return addr, ok
}

// applyDefaults fills in any zero-valued config fields with defaults.
func (c *SCUConfig) applyDefaults() {
	if c.CallingAE == "" {
		c.CallingAE = DefaultAETitle
	}
	if c.Network.MaxPDUSize == 0 {
		c.Network.MaxPDUSize = DefaultMaxPDUSize
	}
	if c.Network.ARTIMTimeout == 0 {
		c.Network.ARTIMTimeout = DefaultARTIMTimeout
	}
	if c.Network.DIMSETimeout == 0 {
		c.Network.DIMSETimeout = DefaultDIMSETimeout
	}
	if c.Network.NetworkTimeout == 0 {
		c.Network.NetworkTimeout = DefaultNetworkTimeout
	}
}

// applyDefaults fills in any zero-valued config fields with defaults.
func (c *SCPConfig) applyDefaults() {
	if c.AETitle == "" && len(c.AETitles) > 0 {
		c.AETitle = strings.Trim(c.AETitles[0], " ")
	}
	if c.AETitle == "" {
		c.AETitle = DefaultAETitle
	}
	if c.Port == 0 {
		c.Port = DefaultPort
	}
	if c.Network.MaxPDUSize == 0 {
		c.Network.MaxPDUSize = DefaultMaxPDUSize
	}
	if c.Network.ARTIMTimeout == 0 {
		c.Network.ARTIMTimeout = DefaultARTIMTimeout
	}
	if c.Network.DIMSETimeout == 0 {
		c.Network.DIMSETimeout = DefaultDIMSETimeout
	}
	if c.Network.NetworkTimeout == 0 {
		c.Network.NetworkTimeout = DefaultNetworkTimeout
	}
	// The bounds a server needs against a peer that misbehaves, on unless
	// set to Unlimited (an SCP had none by default).
	if c.MaxAssociations == 0 {
		c.MaxAssociations = DefaultMaxAssociations
	}
	if c.Network.MaxDataSetSize == 0 {
		c.Network.MaxDataSetSize = DefaultMaxDataSetSize
	}
	if c.Network.WriteTimeout == 0 {
		c.Network.WriteTimeout = DefaultWriteTimeout
	}
}
