// Package dicomweb is DICOMweb, the HTTP services of DICOM PS3.18: searching
// a service for studies, series and instances (QIDO-RS), retrieving them
// (WADO-RS) and storing them (STOW-RS), and the URI service, WADO-URI
// (PS3.18 9), which names one instance by query parameters. OPTIONS on any
// resource is Retrieve Capabilities (PS3.18 8.9): a WADL description of what
// the server serves, which [Client.Capabilities] reads.
//
// [Client] is what a program uses to reach an archive, a cloud imaging store
// or a viewer's back end that speaks HTTP, where the network package reaches
// one that speaks DIMSE. [Server] is the other side: an http.Handler that
// answers the three services over an archive.
//
// # Quick start
//
//	client, err := dicomweb.NewClient("https://pacs.example.org/dicom-web",
//		dicomweb.WithBearerToken(token))
//	if err != nil {
//		log.Fatal(err)
//	}
//
//	studies, err := client.SearchForStudies(ctx, dicomweb.Query{
//		Match: map[string]string{"PatientName": "Doe*", "StudyDate": "20240101-20241231"},
//		Limit: 20,
//	})
//
// Each result is a data set, as a C-FIND result is.
//
// # Retrieving
//
// [Client.RetrieveStudy], [Client.RetrieveSeries] and [Client.RetrieveInstance]
// return data sets. A study held whole in memory may be large, so
// [Client.RetrieveEach] hands each instance over as it arrives, as the Part 10
// file the server sent:
//
//	err := client.RetrieveEach(ctx, study, "", "", func(p dicomweb.Part) error {
//		return os.WriteFile(name(p), p.Data, 0o644)
//	})
//
// [Client.RetrieveMetadata] returns the instances without their pixel data,
// which is how a study is examined without downloading it.
//
// # Frames, rendered pictures and bulk data
//
// [Client.RetrieveFrames] retrieves frames of an instance by number, in the
// order asked, each a [MediaPart] whose MediaType and TransferSyntax say what
// its bytes are. [FrameOptions] asks for them uncompressed (the default),
// as stored (TransferSyntax "*"), or in a compressed type such as image/jpeg
// or image/jls:
//
//	frames, err := client.RetrieveFrames(ctx, study, series, instance, []int{1, 2},
//		dicomweb.FrameOptions{})
//
// [Client.RetrieveRendered] retrieves a study, a series, an instance or
// frames drawn as pictures, image/jpeg unless [RenderedOptions] names
// another, with its window, viewport and quality; [Client.RetrieveThumbnail]
// one small picture that stands for the resource.
//
// Metadata names each value it leaves out by a BulkDataURI.
// [Client.RetrieveBulkData] retrieves one, and
// [Client.RetrieveMetadataWithBulkData] retrieves metadata and every value
// it names and puts each in its element, so each data set is the instance
// whole, its Pixel Data uncompressed. A BulkDataURI is fetched only from the
// service's own host, since the request carries the client's credentials.
//
// # Storing
//
// [Client.Store] sends Part 10 files, and [Client.StoreDatasets] data sets.
// A server answers for each instance, and may keep some and refuse others:
// the [StoreResult] says which, and why.
//
// [Client.StoreStream] sends instances that are not in memory: it is given a
// function that returns each instance's Part 10 bytes as a reader, and writes
// the request body through a pipe as they are read, so memory does not grow
// with the study. The body goes out chunked, one part for each reader.
//
// # Which calls hold the response
//
// The buffered calls return the whole answer and hold it in memory, under
// the response bound below; each has a twin that hands what it reads to a
// function as it arrives, under a bound for one item, so memory holds an
// item and not the answer:
//
//	Buffered                                  Streaming twin
//	SearchForStudies, ...Series, ...Instances SearchEach (a data set at a time)
//	RetrieveStudy, RetrieveSeries,            RetrieveEach (a file at a time),
//	  RetrieveInstance                          RetrieveStream (a file as a reader)
//	RetrieveMetadata                          RetrieveMetadataEach (a data set at a time)
//	RetrieveFrames                            RetrieveFramesStream (a frame as a reader)
//	RetrieveBulkData                          RetrieveBulkDataStream (a part as a reader)
//	RetrieveRendered                          RetrieveRenderedStream (a picture as a reader)
//	Store (the body built in memory)          StoreStream (a reader at a time)
//	StoreDatasets (every file encoded first)  StoreDatasetsStream (a data set at a time)
//
// RetrieveMetadataWithBulkData, RetrieveThumbnail, RetrieveMetadataJSON and
// StoreMetadata have no twin: the first puts values back into data sets it
// returns together, a thumbnail is one small picture, and the last two are
// for answers and requests that fit in memory. A [StreamPart]'s Data is
// valid only inside the function it is handed to; what the function leaves
// is read and dropped, and a read after it returns fails.
//
// # Limits
//
// A response is read up to [DefaultMaxResponseBytes] unless
// [WithMaxResponseBytes] says otherwise, and one that runs past the bound is
// an error. A status the request did not want is a [*StatusError], which
// carries the start of the server's explanation.
//
// The parts of a multipart response are read together within that bound,
// whatever their number. Worklists (UPS-RS) are not implemented.
//
// # XML
//
// Data sets come as DICOM JSON by default. [WithMetadataEncoding] with
// [EncodingXML] has searches, metadata and stores ask for the Native DICOM
// Model (PS3.19 Annex A) instead, which every origin server is required to
// offer; the answer is read in whichever form it comes, so the data sets
// are the same either way. The server answers in XML whoever asks for it:
// a search or metadata as multipart/related; type="application/dicom+xml",
// one document a data set, and the account of a store as one
// application/dicom+xml document.
//
// # Serving
//
// [NewServer] returns a handler for the three services over a [Backend],
// which is the archive: a search asks it what a C-FIND would ask, so a study
// that matches over DIMSE matches over HTTP, a retrieve asks it for the
// files it holds, and a store gives it instances to keep. A dcmstore.Store
// is a Backend as it is. The same server answers WADO-URI on its base URI,
// and [Server.WADOURI] at a path of its own, such as /wado.
//
//	store, err := dcmstore.Open(dir)
//	if err != nil {
//		log.Fatal(err)
//	}
//	defer store.Close()
//	http.Handle("/dicom-web/", http.StripPrefix("/dicom-web", dicomweb.NewServer(store)))
//
// A search names the attributes to match by keyword or by tag, as
// /studies?PatientName=Doe*&StudyDate=20240101-20241231, with includefield,
// limit and offset; an attribute inside a sequence is Sequence.Attribute. The
// answer is DICOM JSON, an empty list when nothing matches (200 and [], PS3.18
// 10.6.3 as CP-2473 changed it; the client takes a 204 from an older server
// as the same empty answer). Each result holds the
// attributes PS3.18 10.6.3.3 lists for its level that the archive has a value
// for, and any asked for with includefield.
//
// A study, a series or an instance is retrieved as multipart/related;
// type="application/dicom". With transfer-syntax=*, or a request that
// accepts anything, each instance is the file the archive holds, byte for
// byte. A request that names no transfer syntax asks for Explicit VR Little
// Endian, and an instance held compressed is decoded for it; a video
// (MPEG-2, H.264, H.265) is sent as stored instead, as PS3.18 8.7.3.1
// allows for lossy pixel data no syntax asked for applies to. Another native
// syntax, or a lossless compressed one the library codes, is made with
// dataset.Dataset.Transcode; a lossy syntax is served only to the instances
// already in it, since a lossy copy would need a new SOP Instance UID, and
// an instance held lossy is not coded again into a compressed syntax.
// [ChooseInstances] makes the same choice for a server of one's own.
// /metadata returns the instances as DICOM JSON with Pixel Data and other
// bulk values named and not carried.
//
// Frames of an instance, …/instances/{instance}/frames/1,2, come one part a
// frame in the order asked. A request that says nothing gets them
// uncompressed, application/octet-stream in Explicit VR Little Endian, as
// PS3.18 makes the default, a compressed frame decoded for it. With
// application/octet-stream and transfer-syntax=*, or the frame's own type
// (image/jpeg, image/jls, image/jp2, image/dicom-rle), each frame is the bytes
// the file holds. A frame is read from the file by where it lies, not by
// loading the instance. A frame number the image does not have is 404.
// Float and Double Float Pixel Data have frames too, their floats little
// endian. A frame of a 1-bit image that starts inside a byte is sent from
// the lowest bit of its first byte, as a 1-bit image of one frame is laid
// out.
// A compressed type or syntax the frame is not held in is encoded on
// request with the library's coders, a type named alone into its lossless
// default; a lossy syntax only when named, losing what [WithFrameEncoding]
// sets. A frame held lossy is not coded again.
//
// Metadata gives a BulkDataURI for each value it leaves out, and
// …/instances/{instance}/bulkdata/{tag}, with /{item}/{tag} for each level
// of sequence, serves it from where it lies in the file, little endian.
// Pixel Data there is its frames, joined in one part when uncompressed.
// …/bulkdata of a study, a series or an instance sends every such value, a
// part each whose Content-Location is the BulkDataURI metadata gives it.
//
// A video's Pixel Data is one stream for all frames, which is served whole
// in the media type PS3.18 Table 8.7.3-5 gives its syntax, with the
// transfer-syntax parameter: video/mpeg for MPEG-2 as stored, video/mp4 for
// H.264 (remuxed from a transport or bare stream into a fragmented MP4,
// every NAL unit unchanged), video/H265 for HEVC as its Annex B stream. Its
// Pixel Data bulk data is the stream, bare or in a multipart body, and when
// the request says nothing; its frames are the stream, sent once, when the
// request accepts that type; its …/rendered is the stream for a video
// Accept type (Table 8.7.4-1). Any other form of a frame of a video is
// made from its decoded frames (dataset.VideoFrames), by this module's
// decoders or one registered with compress.RegisterVideoDecoder:
// uncompressed frames are RGB, as the data set says once decoded, and a
// rendered frame or a thumbnail is drawn from them. A frame of an H.264
// or H.265 video predicted from other frames, which this module does not
// decode, is 406 before anything is sent, naming the nearest frames that
// decode. A video whose stream uses coding no decoder here decodes is 406
// for any other form, and the refusal names the bulk data URI where the
// stream is.
//
// The fuzzymatching, emptyvaluematching and multiplevaluematching
// parameters (PS3.18 8.3.4.2, 8.3.4.5, 8.3.4.6) are applied by a backend that
// is a MatchingBackend, as *dcmstore.Store is; with any other, the search is
// made without them and the response carries the Warning each section
// prescribes. It does not authenticate, and it serves
// whatever the archive holds to whoever reaches it, so a deployment wraps it
// in a handler that decides who may.
//
// …/rendered and …/thumbnail, of an instance or of frames, and the
// thumbnail of a series or a study, draw a frame with Dataset.RenderFrame,
// as image/jpeg or image/png. The window, viewport and quality query
// parameters are applied. iccprofile=yes embeds the instance's own ICC
// profile (Dataset.ICCProfile) in the PNG or JPEG, the pixels unchanged,
// and a Warning says so when there is none to embed; no, or no parameter,
// embeds none. iccprofile=srgb, adobergb, rommrgb or displayp3 converts the
// pixels from the instance's profile into that color space and embeds its
// profile (RenderOptions.ColorSpace); an instance without a profile is
// taken to be sRGB. What is not done, a flipped viewport region or a
// conversion through a profile that cannot be applied, one of lookup
// tables or a malformed one, is refused with 400 saying why, and a study
// or a series rendered whole with 501. With no window given and none in the image, a frame is drawn
// over the range its Bits Stored can hold, the identity VOI LUT of PS3.3
// C.11.2.1.2.2, so every frame of an image is on one scale.
//
// Instances are stored as the application/dicom parts of a multipart
// request, or as metadata and bulk data (PS3.18 10.5.1.4: DICOM JSON or the
// Native DICOM Model, each value held by BulkDataURI in a part whose
// Content-Location is that URI), to /studies or into a study. Compressed
// pixel data is kept as it came, its Image Pixel Description read from its
// first frame when the metadata leaves it out; PNG and GIF are made native
// pixels; an instance whose bulk data is missing or does not fit is refused
// (C000H). Each is kept or refused on its own,
// and the answer lists both: 200 when all were kept, 202 when some were, 409
// when none was. An instance sent into a study it is not of is refused
// (A900H). A request is read up to [DefaultMaxStoreBytes] unless
// [WithMaxStoreBytes] says otherwise. A backend that is a [StreamBackend]
// is given each instance as it arrives, byte for byte, read only as far as
// its header first ([WithMaxHeaderBytes]); any other is given a data set
// read whole, and a part it holds whole is bounded on its own
// ([DefaultMaxPartBytes], [WithMaxPartBytes]): an instance larger than the
// bound, or whose bulk data is, is refused A700H and the request read on.
//
// A search of studies, series or instances answers at most
// [DefaultMaxSearchResults] results unless [WithMaxSearchResults] says
// otherwise, whatever limit the request gives; when there were more, the
// answer carries the Warning of PS3.18 8.3.4.4 and the client pages on with
// offset.
//
// # What the client is not told
//
// A failure inside the archive is answered 500 with a generic message, and
// an instance the archive did not keep is answered 0110H, so that nothing
// of the archive's files or errors reaches a client. The cause goes to the
// server's logger instead ([WithLogger]), with the request's method, path
// and status, never its query. Without one it goes to the logger the
// request's context carries (config.WithLogger), which is config.Logger
// when it carries none.
package dicomweb
