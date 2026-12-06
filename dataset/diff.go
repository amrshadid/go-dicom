package dataset

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// DiffKind says how an element of one data set stands against the other.
type DiffKind int

const (
	// DiffAdded is an element, or an item of a sequence, that only the second
	// data set has.
	DiffAdded DiffKind = iota + 1
	// DiffRemoved is an element, or an item, that only the first data set has.
	DiffRemoved
	// DiffChanged is an element both have whose VR or value differ.
	DiffChanged
)

// String returns "added", "removed" or "changed".
func (k DiffKind) String() string {
	switch k {
	case DiffAdded:
		return "added"
	case DiffRemoved:
		return "removed"
	case DiffChanged:
		return "changed"
	}
	return "DiffKind(" + strconv.Itoa(int(k)) + ")"
}

// Difference is one place where two data sets differ.
type Difference struct {
	// Path locates the element in the path syntax of `go-dicom modify`:
	// attributes joined by ".", each sequence followed by the index of its
	// item, as in ReferencedSeriesSequence[0].SeriesInstanceUID. An attribute
	// is written by its keyword where the dictionary has one, as
	// (gggg,eeee) otherwise, and a private attribute by the creator of its
	// block, as (0009,xx01,"ACME 1.0"). For a whole item that only one
	// sequence has, Path ends in its index: ReferencedSeriesSequence[2].
	Path string
	// Tag is the tag of the element, which for a missing item is that of the
	// sequence.
	Tag tag.Tag
	// Kind says whether the element is only in B (DiffAdded), only in A
	// (DiffRemoved), or in both and different (DiffChanged).
	Kind DiffKind
	// A and B are the element in each data set, nil on the side that lacks
	// it. For a missing item they are the sequence that has it.
	A, B *dataelem.DataElement
	// Item is the index of the item for a whole item present in one
	// sequence and not the other, and nil otherwise.
	Item *int
	// VRChanged and ValueChanged say what differs in a DiffChanged element.
	// A sequence in one data set and a plain element in the other is a
	// change of VR.
	VRChanged, ValueChanged bool
	// FirstDifference is the offset of the first byte that differs in a
	// changed value that both data sets hold as bytes, and -1 otherwise.
	FirstDifference int64
	// Steps is Path as data: the attributes from the top down, each with the
	// index of the item the next one is in, -1 for the last. A missing item
	// ends in its own index.
	Steps []DiffStep
	// Detail is a sentence for a difference the other fields do not say,
	// such as which fragment of encapsulated Pixel Data differs.
	Detail string
	// Err is set when a value left in a file could not be read from it to be
	// compared. The element is then reported as changed, as the comparison
	// could not show it equal.
	Err error
}

// DiffStep is one level of a Difference's path.
type DiffStep struct {
	Tag tag.Tag
	// Item is the index of the item of this sequence the next step is in, or
	// -1 for the last step of a path that does not end in an item.
	Item int
}

// DiffOptions say what Diff leaves out and where it reads values from.
type DiffOptions struct {
	// IgnoreTags are attributes left out of the comparison at every depth.
	IgnoreTags []tag.Tag
	// IgnorePrivate leaves out every element of an odd group, private
	// creators included.
	IgnorePrivate bool
	// IgnoreGroups leaves out every element of these groups, such as 0x0002
	// for the file meta group of a data set that holds it.
	IgnoreGroups []uint16
	// IgnoreVR does not compare VRs. A data set read from an Implicit VR
	// Little Endian file (PS3.5 A.1) has the VR the dictionary gave its
	// elements and not one the file stated, so a VR is not compared when
	// either data set's transfer syntax is that one, whether or not this is
	// set.
	IgnoreVR bool
	// SourceA and SourceB are the files the values of A and B were left in,
	// where a data set was made by filereader's GetDatasetWithValuesInFile.
	// Such a value is compared from the file in chunks and never held whole.
	// Without the source, a value left in a file is compared by where it is
	// and how long, which is not a comparison of the bytes.
	SourceA, SourceB io.ReaderAt
	// BigEndianA and BigEndianB say that the file a side's values were left
	// in writes its words with the most significant byte first (Explicit VR
	// Big Endian, PS3.5 A.3). Such a value is compared with its words
	// reversed, as the data set holds the values it has in memory, so that a
	// file and its copy in another byte order are equal. The width is the
	// reader's: the VR's, and for native Pixel Data the sample width.
	BigEndianA, BigEndianB bool
}

// diffChunk is how much of a value left in a file is held at a time while two
// are compared.
const diffChunk = 64 * 1024

const implicitVRLittleEndianUID = "1.2.840.10008.1.2"

// Diff compares two data sets element by element, into sequences and their
// items, and returns where they differ, in tag order and, inside a sequence,
// item order. Equal data sets return nil.
//
// Elements are matched by tag and the items of a sequence by position. Values
// are compared as what they mean and not as the Go type they are held in: a
// uint16 and an int that hold the same number are equal, and so are two texts
// that differ only by the space or NUL that pads them to an even length
// (PS3.5 6.2). Anything else is compared byte for byte.
//
// The data sets are only read. A nil data set is an empty one.
func Diff(a, b *Dataset, opts DiffOptions) []Difference {
	if a == nil {
		a = NewDataset()
	}
	if b == nil {
		b = NewDataset()
	}
	d := &differ{opts: opts, rootA: a, rootB: b, ignore: map[tag.Tag]bool{}, groups: map[uint16]bool{}}
	for _, t := range opts.IgnoreTags {
		d.ignore[t] = true
	}
	for _, g := range opts.IgnoreGroups {
		d.groups[g] = true
	}
	d.ignoreVR = opts.IgnoreVR ||
		a.TransferSyntaxUID() == implicitVRLittleEndianUID || b.TransferSyntaxUID() == implicitVRLittleEndianUID
	d.compareSets("", nil, a, b)
	return d.found
}

type differ struct {
	opts         DiffOptions
	rootA, rootB *Dataset
	ignore       map[tag.Tag]bool
	groups       map[uint16]bool
	ignoreVR     bool
	found        []Difference
}

func (d *differ) skipped(t tag.Tag) bool {
	return d.ignore[t] || d.groups[t.Group()] || (d.opts.IgnorePrivate && t.IsPrivate())
}

// compareSets compares the elements of two data sets. prefix is the path to
// them, empty at the top and ending in "." inside an item, and steps the same
// as data.
func (d *differ) compareSets(prefix string, steps []DiffStep, a, b *Dataset) {
	ea, eb := a.ElementsInTagOrder(), b.ElementsInTagOrder()
	creatorsA, creatorsB := creatorsOf(ea), creatorsOf(eb)
	i, j := 0, 0
	for i < len(ea) || j < len(eb) {
		var elemA, elemB *dataelem.DataElement
		var t tag.Tag
		switch {
		case j >= len(eb) || (i < len(ea) && ea[i].MustTag() < eb[j].MustTag()):
			elemA, t = ea[i], ea[i].MustTag()
			i++
		case i >= len(ea) || eb[j].MustTag() < ea[i].MustTag():
			elemB, t = eb[j], eb[j].MustTag()
			j++
		default:
			elemA, elemB, t = ea[i], eb[j], ea[i].MustTag()
			i++
			j++
		}
		if d.skipped(t) {
			continue
		}
		switch {
		case elemB == nil:
			d.report(Difference{Path: prefix + stepName(t, creatorsA), Steps: leaf(steps, t), Tag: t, Kind: DiffRemoved, A: elemA, FirstDifference: -1})
		case elemA == nil:
			d.report(Difference{Path: prefix + stepName(t, creatorsB), Steps: leaf(steps, t), Tag: t, Kind: DiffAdded, B: elemB, FirstDifference: -1})
		default:
			// Named by the creator, so the same whichever block each
			// data set reserved for it.
			d.compareElement(prefix+stepName(t, creatorsA), steps, t, elemA, elemB)
		}
	}
}

func (d *differ) report(x Difference) {
	d.found = append(d.found, x)
}

// itemsOf returns the items of a sequence element, as data sets.
func itemsOf(e *dataelem.DataElement) ([]*Dataset, bool) {
	seq, ok := e.GetValue().(*sequence.Sequence)
	if !ok || seq == nil {
		return nil, e.GetVR() == dataelem.SQ
	}
	var items []*Dataset
	for _, it := range seq.Items() {
		ds, _ := it.(*Dataset)
		if ds == nil {
			ds = NewDataset()
		}
		items = append(items, ds)
	}
	return items, true
}

// leaf is steps with the attribute t added as the last.
func leaf(steps []DiffStep, t tag.Tag) []DiffStep {
	return append(append([]DiffStep(nil), steps...), DiffStep{Tag: t, Item: -1})
}

// inItem is steps with the attribute t added, in its item i.
func inItem(steps []DiffStep, t tag.Tag, i int) []DiffStep {
	return append(append([]DiffStep(nil), steps...), DiffStep{Tag: t, Item: i})
}

func (d *differ) compareElement(path string, steps []DiffStep, t tag.Tag, a, b *dataelem.DataElement) {
	itemsA, seqA := itemsOf(a)
	itemsB, seqB := itemsOf(b)
	if seqA && seqB {
		n := max(len(itemsA), len(itemsB))
		for i := 0; i < n; i++ {
			p := path + "[" + strconv.Itoa(i) + "]"
			item := i
			switch {
			case i >= len(itemsB):
				d.report(Difference{Path: p, Steps: inItem(steps, t, i), Tag: t, Kind: DiffRemoved, A: a, Item: &item, FirstDifference: -1})
			case i >= len(itemsA):
				d.report(Difference{Path: p, Steps: inItem(steps, t, i), Tag: t, Kind: DiffAdded, B: b, Item: &item, FirstDifference: -1})
			default:
				d.compareSets(p+".", inItem(steps, t, i), itemsA[i], itemsB[i])
			}
		}
		return
	}
	x := Difference{Path: path, Steps: leaf(steps, t), Tag: t, Kind: DiffChanged, A: a, B: b, FirstDifference: -1}
	if seqA != seqB {
		x.VRChanged = true
		d.report(x)
		return
	}
	vrA, vrB := a.GetVR(), b.GetVR()
	if !d.ignoreVR && vrA != "" && vrB != "" && vrA != vrB {
		x.VRChanged = true
	}
	differs, first, detail, err := d.valuesDiffer(t, a, b)
	x.Detail = detail
	if err != nil {
		x.Err = err
		differs = true
	}
	if differs {
		x.ValueChanged = true
		x.FirstDifference = first
	}
	if x.VRChanged || x.ValueChanged {
		d.report(x)
	}
}

// valuesDiffer reports whether two values differ, where in their bytes, and
// for encapsulated Pixel Data which fragment.
func (d *differ) valuesDiffer(t tag.Tag, a, b *dataelem.DataElement) (bool, int64, string, error) {
	fa, inA := a.GetValue().(dataelem.ValueInFile)
	fb, inB := b.GetValue().(dataelem.ValueInFile)
	if inA || inB {
		if t == pixelDataTag {
			encA := inA && compress.IsEncapsulated(d.rootA.TransferSyntaxUID())
			encB := inB && compress.IsEncapsulated(d.rootB.TransferSyntaxUID())
			if encA || encB {
				return d.compareFragments(fa, fb, encA, encB)
			}
		}
		differs, first, err := d.compareInFile(t, a, b, fa, fb, inA, inB)
		return differs, first, "", err
	}
	ba, okA := a.Bytes()
	bb, okB := b.Bytes()
	if !okA || !okB {
		// Not bytes either side can be asked for: the Go values.
		if fmt.Sprint(a.GetValue()) == fmt.Sprint(b.GetValue()) {
			return false, -1, "", nil
		}
		return true, -1, "", nil
	}
	if isText(a) && isText(b) {
		ba, bb = trimPad(ba), trimPad(bb)
	}
	if bytes.Equal(ba, bb) {
		return false, -1, "", nil
	}
	return true, firstByteDifference(ba, bb), "", nil
}

func isText(e *dataelem.DataElement) bool {
	info := dataelem.GetVRInfo(e.GetVR())
	return info != nil && info.IsText
}

// trimPad drops the trailing space and NUL a text value is padded with.
func trimPad(v []byte) []byte { return bytes.TrimRight(v, " \x00") }

// firstByteDifference is where two byte slices first differ; the length of the
// shorter when one is a prefix of the other.
func firstByteDifference(a, b []byte) int64 {
	n := min(len(a), len(b))
	for i := 0; i < n; i++ {
		if a[i] != b[i] {
			return int64(i)
		}
	}
	return int64(n)
}

// wordSize is the width of the words of a value left in a big endian file,
// which are reversed to compare. A little endian file's are left as they are.
//
// The width is the one the reader swaps at: the VR's for most values (2 for
// OW, 4 for OL and OF, 8 for OD and OV, none for OB and UN), and for native
// Pixel Data the sample width, which Bits Allocated gives. Taking OW's two
// bytes for Pixel Data of 32-bit samples transposed each sample's halves on
// one side only, so a big endian RT Dose and its correct little endian copy
// were reported as different from the first byte (#426).
func wordSize(t tag.Tag, e *dataelem.DataElement, root *Dataset, bigEndian bool) int {
	if !bigEndian {
		return 1
	}
	bitsAllocated := 0
	if t == pixelDataTag {
		// The values the data set keeps are little endian.
		if elem, ok := root.Get(tag.New(0x0028, 0x0100)); ok {
			if raw, ok := elem.Bytes(); ok && len(raw) >= 2 {
				bitsAllocated = int(binary.LittleEndian.Uint16(raw))
			}
		}
	}
	if width := dataelem.PixelDataSwapWidth(e.GetVR(), bitsAllocated); width > 1 {
		return width
	}
	return 1
}

// compareInFile compares values of which at least one is left in a file. The
// other is read from its own file or is in memory.
func (d *differ) compareInFile(t tag.Tag, a, b *dataelem.DataElement, fa, fb dataelem.ValueInFile, inA, inB bool) (bool, int64, error) {
	reader := func(e *dataelem.DataElement, f dataelem.ValueInFile, in bool, src io.ReaderAt) (io.Reader, int64, error) {
		if in {
			if src == nil {
				return nil, 0, fmt.Errorf("the value is left in a file and no source was given to read it from")
			}
			return io.NewSectionReader(src, f.Offset, f.Length), f.Length, nil
		}
		v, ok := e.Bytes()
		if !ok {
			return nil, 0, fmt.Errorf("the value cannot be read as bytes to be compared with one in a file")
		}
		return bytes.NewReader(v), int64(len(v)), nil
	}
	ra, na, err := reader(a, fa, inA, d.opts.SourceA)
	if err != nil {
		return true, -1, err
	}
	rb, nb, err := reader(b, fb, inB, d.opts.SourceB)
	if err != nil {
		return true, -1, err
	}
	sizeA, sizeB := 1, 1
	if inA {
		sizeA = wordSize(t, a, d.rootA, d.opts.BigEndianA)
	}
	if inB {
		sizeB = wordSize(t, b, d.rootB, d.opts.BigEndianB)
	}
	at, err := streamsDiffer(ra, rb, sizeA, sizeB)
	if err != nil {
		return true, -1, err
	}
	if at < 0 && na == nb {
		return false, -1, nil
	}
	if at < 0 {
		at = min(na, nb)
	}
	return true, at, nil
}

// fragment is one item of encapsulated Pixel Data: where its bytes are.
type fragment struct{ offset, length int64 }

// fragmentsOf lists the items of encapsulated Pixel Data left in a file: the
// Basic Offset Table first, then the fragments (PS3.5 A.4).
func fragmentsOf(src io.ReaderAt, v dataelem.ValueInFile) ([]fragment, error) {
	if src == nil {
		return nil, fmt.Errorf("the value is left in a file and no source was given to read it from")
	}
	var out []fragment
	for at := v.Offset; at+8 <= v.Offset+v.Length; {
		var head [8]byte
		if _, err := src.ReadAt(head[:], at); err != nil {
			return nil, err
		}
		n := int64(binary.LittleEndian.Uint32(head[4:]))
		out = append(out, fragment{at + 8, n})
		at += 8 + n
	}
	return out, nil
}

// compareFragments compares encapsulated Pixel Data by its fragments: how
// many, then each one's bytes. The Basic Offset Table is the first.
func (d *differ) compareFragments(fa, fb dataelem.ValueInFile, encA, encB bool) (bool, int64, string, error) {
	if !encA || !encB {
		return true, -1, "one is encapsulated and the other is not", nil
	}
	ia, err := fragmentsOf(d.opts.SourceA, fa)
	if err != nil {
		return true, -1, "", err
	}
	ib, err := fragmentsOf(d.opts.SourceB, fb)
	if err != nil {
		return true, -1, "", err
	}
	if len(ia) == 0 || len(ib) == 0 {
		return true, -1, "one is encapsulated and the other is not", nil
	}
	if len(ia) != len(ib) {
		return true, -1, fmt.Sprintf("%d fragments against %d", len(ia), len(ib)), nil
	}
	for i := range ia {
		ra := io.NewSectionReader(d.opts.SourceA, ia[i].offset, ia[i].length)
		rb := io.NewSectionReader(d.opts.SourceB, ib[i].offset, ib[i].length)
		at, err := streamsDiffer(ra, rb, 1, 1)
		if err != nil {
			return true, -1, "", err
		}
		if at < 0 && ia[i].length == ib[i].length {
			continue
		}
		if at < 0 {
			at = min(ia[i].length, ib[i].length)
		}
		name := fmt.Sprintf("fragment %d", i)
		if i == 0 {
			name = "the Basic Offset Table"
		}
		return true, at, fmt.Sprintf("%s differs from byte %d (%d bytes against %d)", name, at, ia[i].length, ib[i].length), nil
	}
	return false, -1, "", nil
}

// streamsDiffer compares two byte streams chunk by chunk and returns the
// offset of the first byte that differs, or -1 when they are the same up to
// the end of the shorter. A size above 1 reverses the words of that stream
// first, as a big endian file's are.
func streamsDiffer(a, b io.Reader, sizeA, sizeB int) (int64, error) {
	bufA, bufB := make([]byte, diffChunk), make([]byte, diffChunk)
	var offset int64
	for {
		na, errA := io.ReadFull(a, bufA)
		nb, errB := io.ReadFull(b, bufB)
		if errA != nil && errA != io.EOF && errA != io.ErrUnexpectedEOF {
			return 0, errA
		}
		if errB != nil && errB != io.EOF && errB != io.ErrUnexpectedEOF {
			return 0, errB
		}
		swapWords(bufA[:na], sizeA)
		swapWords(bufB[:nb], sizeB)
		n := min(na, nb)
		for i := 0; i < n; i++ {
			if bufA[i] != bufB[i] {
				return offset + int64(i), nil
			}
		}
		if na != nb {
			return offset + int64(n), nil
		}
		if na < diffChunk {
			return -1, nil
		}
		offset += int64(na)
	}
}

// swapWords reverses the bytes of each whole word of buf, in place.
func swapWords(buf []byte, size int) {
	if size <= 1 {
		return
	}
	for i := 0; i+size <= len(buf); i += size {
		for l, r := i, i+size-1; l < r; l, r = l+1, r-1 {
			buf[l], buf[r] = buf[r], buf[l]
		}
	}
}

// creatorsOf maps the tag of each private creator element of a data set,
// (gggg,00xx), to its creator.
func creatorsOf(elements []*dataelem.DataElement) map[tag.Tag]string {
	var creators map[tag.Tag]string
	for _, e := range elements {
		t := e.MustTag()
		if !t.IsPrivateCreator() || e.GetVR() == dataelem.SQ {
			continue
		}
		b, ok := e.Bytes()
		if !ok {
			continue
		}
		if creators == nil {
			creators = map[tag.Tag]string{}
		}
		creators[t] = strings.TrimRight(string(b), " \x00")
	}
	return creators
}

// stepName writes an attribute as one component of a path.
func stepName(t tag.Tag, creators map[tag.Tag]string) string {
	if t.IsPrivate() {
		if t.Element() >= 0x1000 {
			if creator := creators[tag.New(t.Group(), t.Element()>>8)]; creator != "" && !strings.Contains(creator, `"`) {
				return fmt.Sprintf("(%04X,xx%02X,%q)", t.Group(), t.Element()&0xFF, creator)
			}
		}
		return t.String()
	}
	if kw := t.GetKeyword(); kw != "" {
		return kw
	}
	return t.String()
}
