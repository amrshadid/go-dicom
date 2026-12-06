package dataset

import (
	"bytes"
	"fmt"
	"io"
	"strconv"
	"strings"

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
	// Err is set when a value left in a file could not be read from it to be
	// compared. The element is then reported as changed, as the comparison
	// could not show it equal.
	Err error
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
	d := &differ{opts: opts, ignore: map[tag.Tag]bool{}, groups: map[uint16]bool{}}
	for _, t := range opts.IgnoreTags {
		d.ignore[t] = true
	}
	for _, g := range opts.IgnoreGroups {
		d.groups[g] = true
	}
	d.ignoreVR = opts.IgnoreVR ||
		a.TransferSyntaxUID() == implicitVRLittleEndianUID || b.TransferSyntaxUID() == implicitVRLittleEndianUID
	d.compareSets("", a, b)
	return d.found
}

type differ struct {
	opts     DiffOptions
	ignore   map[tag.Tag]bool
	groups   map[uint16]bool
	ignoreVR bool
	found    []Difference
}

func (d *differ) skipped(t tag.Tag) bool {
	return d.ignore[t] || d.groups[t.Group()] || (d.opts.IgnorePrivate && t.IsPrivate())
}

// compareSets compares the elements of two data sets. prefix is the path to
// them, empty at the top and ending in "." inside an item.
func (d *differ) compareSets(prefix string, a, b *Dataset) {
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
			d.report(Difference{Path: prefix + stepName(t, creatorsA), Tag: t, Kind: DiffRemoved, A: elemA, FirstDifference: -1})
		case elemA == nil:
			d.report(Difference{Path: prefix + stepName(t, creatorsB), Tag: t, Kind: DiffAdded, B: elemB, FirstDifference: -1})
		default:
			// Named by the creator, so the same whichever block each
			// data set reserved for it.
			d.compareElement(prefix+stepName(t, creatorsA), t, elemA, elemB)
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

func (d *differ) compareElement(path string, t tag.Tag, a, b *dataelem.DataElement) {
	itemsA, seqA := itemsOf(a)
	itemsB, seqB := itemsOf(b)
	if seqA && seqB {
		n := max(len(itemsA), len(itemsB))
		for i := 0; i < n; i++ {
			p := path + "[" + strconv.Itoa(i) + "]"
			item := i
			switch {
			case i >= len(itemsB):
				d.report(Difference{Path: p, Tag: t, Kind: DiffRemoved, A: a, Item: &item, FirstDifference: -1})
			case i >= len(itemsA):
				d.report(Difference{Path: p, Tag: t, Kind: DiffAdded, B: b, Item: &item, FirstDifference: -1})
			default:
				d.compareSets(p+".", itemsA[i], itemsB[i])
			}
		}
		return
	}
	x := Difference{Path: path, Tag: t, Kind: DiffChanged, A: a, B: b, FirstDifference: -1}
	if seqA != seqB {
		x.VRChanged = true
		d.report(x)
		return
	}
	vrA, vrB := a.GetVR(), b.GetVR()
	if !d.ignoreVR && vrA != "" && vrB != "" && vrA != vrB {
		x.VRChanged = true
	}
	differs, first, err := d.valuesDiffer(a, b)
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

// valuesDiffer reports whether two values differ, and where in their bytes.
func (d *differ) valuesDiffer(a, b *dataelem.DataElement) (bool, int64, error) {
	fa, inA := a.GetValue().(dataelem.ValueInFile)
	fb, inB := b.GetValue().(dataelem.ValueInFile)
	if inA || inB {
		return d.compareInFile(a, b, fa, fb, inA, inB)
	}
	ba, okA := a.Bytes()
	bb, okB := b.Bytes()
	if !okA || !okB {
		// Not bytes either side can be asked for: the Go values.
		if fmt.Sprint(a.GetValue()) == fmt.Sprint(b.GetValue()) {
			return false, -1, nil
		}
		return true, -1, nil
	}
	if isText(a) && isText(b) {
		ba, bb = trimPad(ba), trimPad(bb)
	}
	if bytes.Equal(ba, bb) {
		return false, -1, nil
	}
	return true, firstByteDifference(ba, bb), nil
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

// compareInFile compares values of which at least one is left in a file. The
// other is read from its own file or is in memory.
func (d *differ) compareInFile(a, b *dataelem.DataElement, fa, fb dataelem.ValueInFile, inA, inB bool) (bool, int64, error) {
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
	at, err := streamsDiffer(ra, rb)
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

// streamsDiffer compares two byte streams chunk by chunk and returns the
// offset of the first byte that differs, or -1 when they are the same up to
// the end of the shorter.
func streamsDiffer(a, b io.Reader) (int64, error) {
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
