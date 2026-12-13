// Package dataset provides high-level data structure and operations for in-memory DICOM datasets.
//
// This package defines the Dataset type which represents a collection of DICOM data elements indexed
// by tag for efficient access. All Dataset operations are thread-safe using sync.RWMutex, supporting
// concurrent reads and exclusive writes.
//
// # What it is responsible for
//
// The package is the library's model of a data set, and the operations that
// need the whole of one:
//
//   - holding elements by tag in order, with sequences of nested data sets,
//     and finding them by tag, keyword, group, VR or private creator;
//   - reading values: as text, numbers or bytes, and text in its Specific
//     Character Set (GetTextValue, GetPersonName);
//   - pixel data: its description (GetPixelDataInfo), its frames, decoding
//     and encoding them through the compress codecs (PixelArray, Transcode),
//     and rendering a frame to an image with the Modality LUT, VOI LUT or
//     window, presentation LUT and ICC profile;
//   - the DICOM JSON Model and Native DICOM Model forms of a data set
//     (ToDICOMJSON, FromDICOMJSON, ToDICOMXML, FromDICOMXML);
//   - checks of values against their VR, and differences between two data
//     sets.
//
// It does not read or write files (filereader, filewriter), and it does not
// talk to the network. Which accessor to use for a value is tabled in
// docs/packages/dataset.md: Text, Values, Floats and Ints by tag,
// GetStringByKeyword by keyword, GetTextValue and GetPersonName for text in
// its character set.
//
// # Core Concepts
//
// ## Dataset
//
// A Dataset represents an in-memory DICOM dataset as a collection of data elements:
//   - Elements are indexed by 32-bit DICOM tag for O(1) lookup
//   - Insertion order is maintained for sequential iteration
//   - Thread-safe for concurrent access (RWMutex-protected)
//   - Supports nested datasets through Sequence elements
//
// ## DICOM Tags
//
// DICOM uses 32-bit tags in format (GGGG,EEEE) where:
//   - GGGG: Group number (16-bit)
//   - EEEE: Element number (16-bit)
//
// Tags are converted to/from uint32 for efficient indexing.
//
// ## Value Representations (VR)
//
// Each element has a VR indicating the data type (PN for person name, DS for decimal string, etc.).
// The dataset delegates VR-specific operations to other packages.
//
// # Basic Usage
//
// ## Creating a Dataset
//
//	import (
//	    "github.com/amrshadid/go-dicom/dataset"
//	    "github.com/amrshadid/go-dicom/dataelem"
//	    "github.com/amrshadid/go-dicom/tag"
//	)
//
//	// Create empty dataset
//	ds := dataset.NewDataset()
//
// ## Adding Elements by Tag
//
//	// Create element
//	elem := dataelem.NewDataElement(
//	    tag.New(0x0010, 0x0010), // (0010,0010) Patient Name
//	    dataelem.PN,              // Person Name VR
//	    []byte("Smith^John"),      // Value
//	)
//	if err := ds.Add(elem); err != nil {
//	    log.Fatal(err)
//	}
//
// ## Adding Elements by Keyword
//
//	// Add using DICOM keyword
//	if err := ds.AddByKeyword("PatientName", dataelem.PN, []byte("Smith^John")); err != nil {
//	    log.Fatal(err)
//	}
//
// ## Retrieving Elements
//
//	// Get by tag
//	elem, exists := ds.Get(tag.New(0x0010, 0x0010))
//	if exists {
//	    value := elem.GetValue()
//	}
//
//	// Get by keyword
//	elem, exists = ds.GetByKeyword("PatientName")
//	if exists {
//	    value := elem.GetValue()
//	}
//
// ## Removing Elements
//
//	// Remove by tag
//	removed := ds.Remove(tag.New(0x0010, 0x0010))
//
//	// Remove by keyword
//	removed = ds.RemoveByKeyword("PatientName")
//
// ## Updating Elements
//
//	// Update value in existing element
//	if err := ds.UpdateElement(tag.New(0x0010, 0x0010), []byte("Doe^Jane")); err != nil {
//	    log.Fatal(err)
//	}
//
// # Advanced Usage
//
// ## Querying Elements
//
// ### Get All Elements
//
//	all := ds.GetAll()
//	for _, elem := range all {
//	    fmt.Printf("%s: %v\n", elem.GetTag(), elem.GetValue())
//	}
//
// ### Get Elements by Group
//
// Retrieve all elements from a specific group (e.g., patient info group 0010):
//
//	patientGroup := ds.GetByGroup(0x0010)
//	for _, elem := range patientGroup {
//	    // Process patient elements
//	}
//
// ### Get Elements by VR
//
// Retrieve all elements with a specific VR (e.g., all person names):
//
//	personNames := ds.GetByVR(dataelem.PN)
//	for _, elem := range personNames {
//	    // Process person name elements
//	}
//
// ### Get Elements by Tag Range
//
// Retrieve all elements within a tag range:
//
//	start := tag.New(0x0008, 0x0000)
//	end := tag.New(0x0008, 0xFFFF)
//	rangeElems := ds.GetByTagRange(start, end)
//
// ### Filter Elements
//
// Retrieve elements matching custom criteria:
//
//	oddTagElems := ds.FilteredElements(func(elem *dataelem.DataElement) bool {
//	    t, ok := elem.Tag()
//	    return ok && t.Element()&1 == 1  // Odd element numbers
//	})
//
// ### Batch Operations
//
// Get multiple elements by tags:
//
//	tags := []tag.Tag{
//	    tag.New(0x0010, 0x0010),  // Patient Name
//	    tag.New(0x0010, 0x0020),  // Patient ID
//	}
//	elems := ds.GetElements(tags...)
//
// Remove multiple elements by tags:
//
//	removed := ds.RemoveElements(tags...)
//	fmt.Printf("Removed %d elements\n", removed)
//
// ## Iteration
//
// ### ForEach
//
// Iterate over all elements in insertion order:
//
//	err := ds.ForEach(func(elem *dataelem.DataElement) error {
//	    // Process element
//	    return nil
//	})
//
// ### Tags
//
// Get all tags in insertion order:
//
//	tags := ds.Tags()
//	for _, t := range tags {
//	    fmt.Println(t.Hex())
//	}
//
// ## Dataset Manipulation
//
// ### Clone
//
// Create a deep copy of the dataset:
//
//	cloned := ds.Clone()
//	// Cloned is independent; modifications don't affect original
//
// ### Merge
//
// Merge another dataset into this one (overwrites matching tags):
//
//	other := dataset.NewDataset()
//	// ... add elements to other ...
//	if err := ds.Merge(other); err != nil {
//	    log.Fatal(err)
//	}
//
// ### Sort
//
// Get elements sorted by tag:
//
//	sorted := ds.SortedDataset()
//	// Elements in sorted dataset are in ascending tag order
//
// ### Clear
//
// Remove all elements:
//
//	ds.Clear()
//	// Dataset is now empty
//
// ## Image Processing
//
// ### Pixel Data
//
// Access pixel array with decompression support:
//
//	pixelArray, err := ds.PixelArray()
//	if err != nil {
//	    log.Fatal(err)
//	}
//
// ### Drawing for display
//
// RenderFrame draws a frame through the whole pipeline of PS3.3 C.11:
// Modality LUT or rescale, VOI LUT or window, Presentation LUT, MONOCHROME1
// inverted, color converted. With no options it uses the image's own VOI;
// RenderOptions.Window gives another window:
//
//	img, err := ds.RenderFrame(0, nil)
//	img, err = ds.RenderFrame(0, &dataset.RenderOptions{
//	    Window: &dataset.Window{Center: 40, Width: 400},
//	})
//
// ## String Representations
//
// ### Standard String
//
// Get compact representation:
//
//	fmt.Println(ds.String())  // Lists all elements
//
// ### Formatted String
//
// Get a representation with formatting options:
//
//	opts := dataset.DefaultStringFormatOptions()
//	opts.MaxValueLength = 100
//	opts.ShowPrivateTags = false
//	str := ds.FormatString(opts)
//
// ### Tree View
//
// Get hierarchical representation with sequences:
//
//	tree := ds.TreeString()
//	fmt.Println(tree)  // Shows sequences with nesting
//
// # Data Structures
//
// ## Dataset
//
//	type Dataset struct {
//	    // Unexported fields:
//	    // - mu: sync.RWMutex (protects access)
//	    // - elements: map[uint32]*dataelem.DataElement (tag -> element)
//	    // - order: []uint32 (insertion order)
//	    // - parent: *Dataset (for nested sequences)
//	}
//
// Thread-safe collection of data elements indexed by tag.
//
// # API Reference
//
// ## Creation
//
// ### NewDataset
//
//	func NewDataset() *Dataset
//
// Creates new empty DICOM dataset.
//
// **Returns:** Dataset pointer
//
// **Example:**
//
//	ds := dataset.NewDataset()
//
// ## Core Operations
//
// ### Add
//
//	func (ds *Dataset) Add(elem *dataelem.DataElement) error
//
// Adds or replaces a data element.
//
// ### Get
//
//	func (ds *Dataset) Get(t tag.Tag) (*dataelem.DataElement, bool)
//
// Retrieves element by tag (O(1) lookup).
//
// ### Contains
//
//	func (ds *Dataset) Contains(t tag.Tag) bool
//
// Checks if tag exists in dataset.
//
// ### Remove
//
//	func (ds *Dataset) Remove(t tag.Tag) bool
//
// Removes element by tag, returns success status.
//
// ### Clear
//
//	func (ds *Dataset) Clear()
//
// Removes all elements from dataset.
//
// ### Length
//
//	func (ds *Dataset) Length() int
//
// Returns number of elements in dataset.
//
// ## Value Operations
//
// ### GetValue
//
//	func (ds *Dataset) GetValue(t tag.Tag) []byte
//
// Returns raw value bytes for tag (nil if not found). A value held as a Go
// string, as the library records some it builds, is returned as its bytes, as
// are the keyword and private-element forms.
//
// ### SetValue
//
//	func (ds *Dataset) SetValue(t tag.Tag, value []byte) error
//
// Sets the value of an element, or creates it. An existing element keeps its
// VR; a new one takes the dictionary's VR for the tag (OB for a tag the
// dictionary does not know).
//
// ### UpdateElement
//
//	func (ds *Dataset) UpdateElement(t tag.Tag, value []byte) error
//
// Updates existing element value (error if doesn't exist).
//
// ### GetTextValue
//
//	func (ds *Dataset) GetTextValue(t tag.Tag) (string, error)
//
// Returns a text value decoded with the data set's Specific Character Set
// (error if the tag is absent).
//
// ### SetTextValue
//
//	func (ds *Dataset) SetTextValue(t tag.Tag, vr dataelem.VR, text string) error
//
// Encodes text in the data set's Specific Character Set and sets it, creating
// the element with vr if it is absent.
//
// ### GetPersonName and SetPersonName
//
//	func (ds *Dataset) GetPersonName(t tag.Tag) (*charset.PersonName, error)
//	func (ds *Dataset) SetPersonName(t tag.Tag, pn *charset.PersonName) error
//
// The same for a PN value, by component group.
//
// ## Keyword Operations
//
// ### GetByKeyword
//
//	func (ds *Dataset) GetByKeyword(keyword string) (*dataelem.DataElement, bool)
//
// Retrieves element by DICOM keyword (e.g., "PatientName").
//
// ### GetValueByKeyword
//
//	func (ds *Dataset) GetValueByKeyword(keyword string) []byte
//
// Returns value bytes for keyword.
//
// ### SetValueByKeyword
//
//	func (ds *Dataset) SetValueByKeyword(keyword string, value []byte) error
//
// Sets value for keyword.
//
// ### GetStringByKeyword
//
//	func (ds *Dataset) GetStringByKeyword(keyword string) string
//
// Returns the value for keyword as a string with trailing NUL and spaces
// trimmed, or "" if the keyword is unknown or absent. The bytes are not
// decoded with the Specific Character Set; GetTextValue does that.
//
// ### SetStringByKeyword
//
//	func (ds *Dataset) SetStringByKeyword(keyword string, value string) error
//
// Sets string value for keyword (see SetValue for the VR of a new element).
//
// ## Collection Operations
//
// ### GetAll
//
//	func (ds *Dataset) GetAll() []*dataelem.DataElement
//
// Returns all elements in insertion order.
//
// ### Tags
//
//	func (ds *Dataset) Tags() []tag.Tag
//
// Returns all tags in insertion order.
//
// ### ForEach
//
//	func (ds *Dataset) ForEach(fn func(*dataelem.DataElement) error) error
//
// Iterates over elements, calls function for each.
//
// ### GetElements
//
//	func (ds *Dataset) GetElements(tags ...tag.Tag) []*dataelem.DataElement
//
// Returns multiple elements by tags.
//
// ### RemoveElements
//
//	func (ds *Dataset) RemoveElements(tags ...tag.Tag) int
//
// Removes multiple elements, returns count removed.
//
// ## Query Operations
//
// ### GetByGroup
//
//	func (ds *Dataset) GetByGroup(group uint16) []*dataelem.DataElement
//
// Returns all elements in a DICOM group.
//
// ### GetByVR
//
//	func (ds *Dataset) GetByVR(vr dataelem.VR) []*dataelem.DataElement
//
// Returns all elements with specific VR.
//
// ### GetByTagRange
//
//	func (ds *Dataset) GetByTagRange(start, end tag.Tag) []*dataelem.DataElement
//
// Returns elements within tag range (inclusive).
//
// ### FilteredElements
//
//	func (ds *Dataset) FilteredElements(filter func(*dataelem.DataElement) bool) []*dataelem.DataElement
//
// Returns elements matching filter function.
//
// ## Sequence Operations
//
// ### GetSequence
//
//	func (ds *Dataset) GetSequence(t tag.Tag) (*sequence.Sequence, error)
//
// Returns the sequence at t (error if absent or not a sequence). For a
// keyword, look the tag up first: ds.GetSequence(ds.KeywordToTag("...")).
//
// ### GetSequenceDataset
//
//	func (ds *Dataset) GetSequenceDataset(t tag.Tag, index int) (*Dataset, error)
//
// Returns item index of the sequence at t as a data set.
//
// ### AddSequence
//
//	func (ds *Dataset) AddSequence(t tag.Tag, seq *sequence.Sequence) error
//
// Adds seq as the sequence element at t.
//
// ## Dataset Operations
//
// ### Clone
//
//	func (ds *Dataset) Clone() *Dataset
//
// Creates deep copy of dataset.
//
// ### Merge
//
//	func (ds *Dataset) Merge(other *Dataset) error
//
// Merges other dataset into this one (overwrites matches).
//
// ### SortedDataset
//
//	func (ds *Dataset) SortedDataset() *Dataset
//
// Returns new dataset with elements sorted by tag.
//
// ## Image Processing
//
// ### PixelArray
//
//	func (ds *Dataset) PixelArray() (interface{}, error)
//
// Returns decompressed pixel array (may return [][][]uint16 or [][][]uint8).
// The type follows Bits Allocated, not Pixel Representation, so a signed image
// arrives in an unsigned type. Float Pixel Data and Double Float Pixel Data
// arrive as [][][]float32 and [][][]float64, NaN and the infinities as stored.
//
// ### Floating point pixels and real world values
//
//	func (ds *Dataset) StoredValues(f int) ([]float64, error)
//	func (ds *Dataset) RealWorldValues(f, item int) ([]float64, error)
//	func (ds *Dataset) ValueRange(ctx context.Context, frames FrameReader) (low, high float64, err error)
//
// StoredValues is a frame's stored values as numbers, integers with Bits
// Stored and their sign, floats as they are; RealWorldValues maps them by
// one of the frame's Real World Value Mapping items (PS3.3 C.7.6.16.2.11),
// for integer and floating point images alike. RenderFrame draws Float and
// Double Float Pixel Data (PS3.3 C.7.6.24, C.7.6.25): with no window, over
// the range a single Real World Value Mapping declares, else over the range
// of the values, NaN, the infinities and padding values left out and drawn
// at RenderOptions.NotANumber. ValueRange is that range, for drawing an
// image a frame at a time over one scale (RenderOptions.Range).
//
//	func (ds *Dataset) PixelPadding() (value int64, limit *int64, ok bool)
//
// PixelPadding reads Pixel Padding Value and Range Limit (PS3.3
// C.7.5.1.1.2), signed when the pixels are. Those pixels are outside the
// image, and an integer image's range for display leaves them out as well.
//
//	func (ds *Dataset) PixelAspect(f int) float64
//	func (ds *Dataset) Rescale(f int) (slope, intercept float64)
//
// PixelAspect is the height of a pixel over its width (Pixel Measures, Pixel
// Spacing, Imager or Nominal Scanned Pixel Spacing, else Pixel Aspect Ratio,
// PS3.3 C.7.6.3.1.7). RenderFrame draws one picture pixel per image pixel;
// scale the picture's height by this ratio to show it undistorted. Rescale
// is a frame's Rescale Slope and Intercept, from its functional groups or the
// data set, as rendering applies them.
//
// ### Overlay planes
//
//	func (ds *Dataset) Overlays() ([]Overlay, error)
//	func (ds *Dataset) OverlayPlane(o Overlay, f int) (*image.Alpha, bool, error)
//	func (o Overlay) PlaneFrame(f int) (int, bool)
//
// Overlays lists the overlay planes (PS3.3 C.9, groups 6000 to 601E) with
// their size, origin, type, label and frames; an overlay embedded in the
// unused high bits of the samples, a retired form, is listed as Embedded.
// OverlayPlane gives the plane drawn on image frame f as a mask in image
// coordinates, false when a multi-frame overlay has none for it (C.9.3.1.1).
// RenderOptions.Overlays burns them into a rendered picture, white by
// default, after the window and the Presentation LUT.
//
// ### Annotation
//
//	func (ds *Dataset) AnnotatePicture(img draw.Image, f int, which Annotation, opts *RenderOptions) AnnotationReport
//
// RenderOptions.Annotate burns patient and technique text into the corners
// of a rendered picture, as DICOMweb's annotation parameter asks (PS3.18
// 8.3.5.1.1), after the overlays. AnnotatePicture draws the same text into
// a picture already resized; its report says which lines did not fit, how
// many characters had no glyph, and whether the picture was too small (less
// than 64 pixels on a side) to annotate.
//
// ### PixelArrayInterpreted
//
//	func (ds *Dataset) PixelArrayInterpreted() (interface{}, error)
//
// The same data with (0028,0103) Pixel Representation applied: a signed data
// set yields [][][]int8, [][][]int16 or [][][]int32, an unsigned one yields
// exactly what PixelArray returns. Sign extension is from Bits Stored.
//
// ### GetWindowingParameters
//
//	func (ds *Dataset) GetWindowingParameters() *WindowingParams
//
// Extracts window/level from dataset or returns defaults.
//
// ### WindowingParameters and VOIChoices
//
//	func (ds *Dataset) WindowingParameters() (Window, bool)
//	func (ds *Dataset) VOIChoices(frame int) ([]VOIChoice, error)
//
// WindowingParameters is the first window as written, with its VOI LUT
// Function, and false when there is none (GetWindowingParameters answers
// 40/400 then). VOIChoices lists every VOI LUT Sequence item and every
// Window Center and Width pair of a frame (PS3.3 C.11.2), for
// RenderOptions.VOI to render with one.
//
// ### Decoding and rendering under a context
//
//	func (ds *Dataset) DecodeFrameContext(ctx context.Context, codestream []byte) ([]byte, error)
//	func (ds *Dataset) DecodedPixelDataContext(ctx context.Context) ([]byte, error)
//	func (ds *Dataset) RenderFrameContext(ctx context.Context, frame int, opts *RenderOptions) (image.Image, error)
//	func (ds *Dataset) RenderEachFrameContext(ctx context.Context, opts *RenderOptions, use func(int, image.Image) error) error
//	func (ds *Dataset) RenderFramesFromContext(ctx context.Context, frames FrameReader, list []int, opts *RenderOptions, use func(int, image.Image) error) error
//
// Each is its plain counterpart, which calls it with context.Background(),
// stopped once ctx is done with an error that is ctx's to errors.Is. The
// context goes to each frame's decoder (compress.ContextFrameDecompressor),
// which looks at it inside the frame, and is looked at before each frame
// and each band of rows drawn. PixelEncoder.EncodeInPlaceContext,
// TranscodeContext and DecompressInPlaceContext give it to every coder and
// decoder in the same way. A decoder a caller registered without a context
// variant is looked at only between frames.
//
// ### Decoding a video
//
//	func (ds *Dataset) DecodeVideo(stream io.ReaderAt, size int64, use func(frame int, samples []byte) error) error
//	func (ds *Dataset) DecodeVideoContext(ctx context.Context, stream io.ReaderAt, size int64, use func(frame int, samples []byte) error) error
//	func (ds *Dataset) OpenVideoFrames(ctx context.Context, stream io.ReaderAt, size int64) (*VideoFrames, error)
//
// A video's Pixel Data is one stream for all frames. DecodeVideo hands its
// decoded frames to use in order, RGB for YBR_PARTIAL_420 (the data set
// says RGB once decoded, PS3.5 8.2.7 note) or the luma for MONOCHROME2;
// VideoFrames reads them one at a time as a FrameReader, with the data set
// that describes them, decoding the stream once for frames read in order.
// DecodedPixelData, DecompressInPlace, RenderFrame and RenderEachFrame use
// the same decoder: compress.VideoDecoderFor's, this module's for MPEG-2,
// H.264 and H.265, or one a program registered with
// compress.RegisterVideoDecoder. A stream of another frame size or count
// than the data set says is refused.
//
// ### ApplyWindowing
//
//	func (ds *Dataset) ApplyWindowing(center, width int32) ([][][]uint8, error)
//
// Draws each frame with RenderFrame through the given window and gives a
// grayscale image's levels. Deprecated in favor of RenderFrame.
//
// ### ApplyVOILUT
//
//	func (ds *Dataset) ApplyVOILUT() (interface{}, error)
//
// Draws each frame with RenderFrame, its VOI LUT applied when it has one.
// Deprecated in favor of RenderFrame.
//
// ### GetModalityLUT
//
//	func (ds *Dataset) GetModalityLUT() (*VOILUTParameters, error)
//
// Returns the Modality LUT Sequence's parameters, if present.
//
// ### ApplyPresentationLUT
//
//	func (ds *Dataset) ApplyPresentationLUT() (interface{}, error)
//
// Draws each frame with RenderFrame through the whole grayscale pipeline.
// Deprecated in favor of RenderFrame.
//
// ### HasVOILUT
//
//	func (ds *Dataset) HasVOILUT() bool
//
// Checks if dataset has VOI LUT Sequence.
//
// ### HasModalityLUT
//
//	func (ds *Dataset) HasModalityLUT() bool
//
// Checks if dataset has Modality LUT Sequence.
//
// ## String Representations
//
// ### String
//
//	func (ds *Dataset) String() string
//
// Returns compact string representation.
//
// ### FormatString
//
//	func (ds *Dataset) FormatString(opts StringFormatOptions) string
//
// Returns a string formatted as opts says (DefaultStringFormatOptions gives
// a starting point).
//
// ### TreeString
//
//	func (ds *Dataset) TreeString() string
//
// Returns hierarchical representation with sequences.
//
// ### CompactString
//
//	func (ds *Dataset) CompactString() string
//
// Returns minimal string representation.
//
// ### SummaryString
//
//	func (ds *Dataset) SummaryString() string
//
// Returns summary with key elements.
//
// ## JSON Operations
//
// ### ToJSON
//
//	func (ds *Dataset) ToJSON() *JSONDataset
//	func (ds *Dataset) ToJSONString() (string, error)
//
// Converts the dataset to go-dicom's own JSON representation, which is not
// the DICOM JSON Model (see ToDICOMJSON). ToJSONString and ToJSONPretty give
// it as text.
//
// ### FromJSON
//
//	func (ds *Dataset) FromJSON(jsonDS *JSONDataset) error
//	func (ds *Dataset) FromJSONString(jsonStr string) error
//
// Loads the dataset from that representation.
//
// ### ToDICOMJSON
//
//	func (ds *Dataset) ToDICOMJSON() (map[string]DICOMJSONElement, error)
//
// Writes the DICOM JSON Model of PS3.18 Annex F, which ToJSON does not. The
// writing is shared with filereader/attributes.DICOMJSON, which writes the same
// document from a file's elements without linking this package and the codecs.
//
// FromDICOMJSON reads it back; FromDICOMJSONWithContext and
// FromDICOMJSONStringWithContext log their warnings to the logger the context
// carries (config.WithLogger) instead of config.Logger.
//
// ### ToDICOMXML and FromDICOMXML
//
//	func (ds *Dataset) ToDICOMXML() ([]byte, error)
//	func (ds *Dataset) FromDICOMXML(data []byte) error
//
// Write and read the Native DICOM Model of PS3.19 Annex A, the XML form of a
// data set that dcmtk's dcm2xml --native-format writes. The writer settles
// every VR as the DICOM JSON writer does, converts text to UTF-8 from the
// declared character set, writes a private attribute as gggg00ee beside its
// creator, and can hold large binary values out of line as BulkData
// (DICOMXMLOptions). The reader puts a private attribute back in a block of
// its creator, and can fetch BulkData through DICOMXMLReadOptions.
//
// ## Validation
//
// ### ValidateAllElements
//
//	func (ds *Dataset) ValidateAllElements() error
//
// Validates all elements against DICOM dictionary. IsValid reports the same
// as a bool.
//
// ### ValidateElement
//
//	func (ds *Dataset) ValidateElement(t tag.Tag) error
//
// Validates specific element.
//
// # Performance Characteristics
//
// | Operation | Complexity | Notes |
// |-----------|-----------|-------|
// | NewDataset | O(1) | Simple initialization |
// | Add | O(1) | Hash map insertion |
// | Get | O(1) | Hash map lookup |
// | Contains | O(1) | Hash map lookup |
// | Remove | O(n) | Linear removal from order slice |
// | GetAll | O(n) | Returns copy of all elements |
// | Length | O(1) | Map size |
// | Clear | O(1) | Reset map and slice |
// | Clone | O(n) | Deep copy all elements |
// | ForEach | O(n) | Iterates all elements |
// | GetByGroup | O(n) | Filters by group |
// | GetByVR | O(n) | Filters by VR |
// | GetByTagRange | O(n) | Filters by range |
// | FilteredElements | O(n) | Custom filter |
// | Merge | O(m) | m = elements in other |
// | GetSequence | O(1) | Hash map lookup |
// | PixelArray | O(p) | p = pixel count (may decompress) |
// | ApplyWindowing | O(p) | p = pixel count |
//
// # Thread Safety
//
// All Dataset methods are thread-safe:
//   - Read operations (Get, Contains, GetAll, etc.) acquire RLock (concurrent)
//   - Write operations (Add, Remove, Merge, etc.) acquire Lock (exclusive)
//   - Iteration via ForEach properly protects access
//   - Safe for concurrent readers and single writer
//
// # Concurrency Example
//
//	// Safe concurrent reads
//	go func() {
//	    elem, _ := ds.Get(tag)
//	}()
//	go func() {
//	    all := ds.GetAll()
//	}()
//
//	// Exclusive write
//	ds.Add(elem)
//
// # Use Cases
//
// ## Reading DICOM Files
//
// Parse file and work with dataset in memory.
//
// ## Building DICOM Files
//
// Create dataset, add elements, write to file.
//
// ## Image Viewer
//
// Access pixel data, apply windowing and LUTs.
//
// ## DICOM Server
//
// Store and retrieve datasets, modify via protocol.
//
// ## Data Processing Pipeline
//
// Read file, modify elements, write to new file.
//
// ## Multi-modal Analysis
//
// Merge multiple datasets, query across modalities.
//
// # Limitations
//
//   - Clone is a deep copy, sequences included, so it costs memory in
//     proportion to the data set
//   - Sequences use separate Sequence type for nested datasets
//   - No built-in transaction support for multi-element operations
//   - Thread-safety is fine-grained (operation-level, not dataset-level)
//
// # Related Packages
//
// - **dataelem**: Data element definitions and operations
// - **tag**: DICOM tag definitions and dictionary
// - **element**: Value encoding/decoding
// - **sequence**: DICOM sequence handling
// - **filereader**: Reading DICOM files into datasets
// - **filewriter**: Writing datasets to DICOM files
// - **compress**: Pixel data decompression
// - **jsonrep**: JSON representation conversion
//
// # Best Practices
//
// ## Use Keywords When Available
//
// Keywords are more readable than tag numbers:
//
//	// Better
//	ds.GetByKeyword("PatientName")
//	// Rather than
//	ds.Get(tag.New(0x0010, 0x0010))
//
// ## Check Existence Before Access
//
// Always check for existence:
//
//	if elem, ok := ds.Get(t); ok {
//	    value := elem.GetValue()
//	}
//
// ## Use Type-Specific Methods
//
// Use GetTextValue, GetPersonName, etc. instead of manual conversion:
//
//	// Better: decoded with the Specific Character Set
//	value, err := ds.GetTextValue(t)
//	// Rather than
//	elem, _ := ds.Get(t)
//	value := string(elem.GetValue().([]byte))
//
// ## Clone Before Modification
//
// Clone dataset when you want independent copy:
//
//	original := dataset.NewDataset()
//	// ... add elements ...
//	modified := original.Clone()
//	// Modify 'modified' without affecting 'original'
//
// ## Use Batch Operations
//
// Batch operations are more efficient than individual calls:
//
//	// Better
//	elems := ds.GetElements(tags...)
//	// Rather than
//	for _, t := range tags {
//	    elem, _ := ds.Get(t)
//	}
//
// ## Validate After Building
//
// Validate dataset after construction:
//
//	ds := dataset.NewDataset()
//	// ... add elements ...
//	if err := ds.ValidateAllElements(); err != nil {
//	    log.Printf("Validation error: %v\n", err)
//	}
//
// # DICOM Compliance
//
// Implements DICOM standard for:
// - Data element storage and retrieval (PS3.5)
// - Tag indexing and organization
// - Keyword-to-tag mapping
// - Value representation handling
// - Sequence nesting
// - Windowing and VOI LUT (PS3.3)
//
// See: https://www.dicomstandard.org/
package dataset
