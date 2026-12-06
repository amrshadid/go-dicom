package cli

import (
	"cmp"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/tag"
)

// diffSchemaVersion is the version of the document `diff --json` prints. It
// goes up when a field is renamed, removed or changes meaning; a field added
// does not change it.
const diffSchemaVersion = 1

// DiffCommand compares two DICOM files element by element.
type DiffCommand struct {
	asJSON        bool
	quiet         bool
	ignoreMeta    bool
	ignorePrivate bool
	ignore        diffTagList
	help          bool
	// out is where the report goes; nil means standard output.
	out io.Writer
}

// NewDiffCommand creates a new diff command.
func NewDiffCommand() *DiffCommand {
	return &DiffCommand{}
}

// Name returns the command name.
func (dc *DiffCommand) Name() string {
	return "diff"
}

// Description returns the command description.
func (dc *DiffCommand) Description() string {
	return "Compare two DICOM files element by element"
}

// diffTagList is the repeatable --ignore flag: tags, written as
// (0010,0010), 0010,0010, 00100010 or as a keyword, separated by commas.
type diffTagList []tag.Tag

func (l *diffTagList) String() string { return fmt.Sprint(len(*l)) }

// Set adds the tags of one use of the flag.
func (l *diffTagList) Set(value string) error {
	// A tag is written with a comma in it, so the list is split on the
	// commas that are outside parentheses and not between two hex groups:
	// (0010,0010),(0008,0020) and PatientName,StudyDate are lists,
	// 0010,0010 is a tag. Told apart by trying the whole text first.
	if t, err := parseTagArgument(value); err == nil {
		*l = append(*l, t)
		return nil
	}
	for _, part := range splitTagList(value) {
		t, err := parseTagOrKeyword(part)
		if err != nil {
			return err
		}
		*l = append(*l, t)
	}
	return nil
}

// splitTagList splits on the commas that separate tags.
func splitTagList(s string) []string {
	var parts []string
	depth, start := 0, 0
	for i, r := range s {
		switch r {
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				parts = append(parts, s[start:i])
				start = i + 1
			}
		}
	}
	return append(parts, s[start:])
}

// parseTagOrKeyword reads a tag by its numbers or by its keyword.
func parseTagOrKeyword(s string) (tag.Tag, error) {
	s = strings.TrimSpace(s)
	if t, err := parseTagArgument(s); err == nil {
		return t, nil
	}
	if t := tag.GlobalDictionary().GetByKeyword(s); t != 0 {
		return t, nil
	}
	return 0, fmt.Errorf("%q is neither a tag like (0010,0010) nor a keyword like PatientName", s)
}

// AddFlags adds command flags to the flag set.
func (dc *DiffCommand) AddFlags(fs *flag.FlagSet) {
	fs.BoolVar(&dc.help, "h", false, "Show help for this command")
	fs.BoolVar(&dc.help, "help", false, "Show help for this command")
	fs.BoolVar(&dc.asJSON, "json", false, "Print the differences as JSON")
	fs.BoolVar(&dc.quiet, "quiet", false, "Print nothing; the exit status says whether the files differ")
	fs.BoolVar(&dc.quiet, "q", false, "Print nothing; the exit status says whether the files differ")
	fs.BoolVar(&dc.ignoreMeta, "ignore-meta", false, "Leave the file meta group (0002) out of the comparison")
	fs.BoolVar(&dc.ignorePrivate, "ignore-private", false, "Leave private elements out of the comparison")
	fs.Var(&dc.ignore, "ignore", "A tag or keyword to leave out, at every depth; repeatable, or a comma list")
}

// Execute runs the diff command.
//
// The exit status is the answer, as diff(1)'s is: 0 for equal files, 1 for
// files that differ, 2 for anything that kept the comparison from being made.
func (dc *DiffCommand) Execute(args []string) error {
	err := dc.run(args)
	if err == nil {
		return nil
	}
	var exit *ExitError
	if errors.As(err, &exit) {
		return err
	}
	return &ExitError{Code: 2, Err: err}
}

func (dc *DiffCommand) run(args []string) error {
	fs := flag.NewFlagSet("diff", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	dc.AddFlags(fs)

	positional, err := ParseArgs(fs, args)
	if err != nil {
		return fmt.Errorf("diff: failed to parse flags: %v", err)
	}
	if dc.help {
		dc.showHelp()
		return nil
	}
	if len(positional) != 2 {
		return fmt.Errorf("diff: expected two files, got %d\nRun 'go-dicom diff -h' for usage", len(positional))
	}

	a, err := openDiffFile(positional[0])
	if err != nil {
		return fmt.Errorf("diff: %v", err)
	}
	defer a.close()
	b, err := openDiffFile(positional[1])
	if err != nil {
		return fmt.Errorf("diff: %v", err)
	}
	defer b.close()

	opts := dataset.DiffOptions{IgnoreTags: dc.ignore, IgnorePrivate: dc.ignorePrivate}
	entries, err := compareFiles(a, b, opts, dc.ignoreMeta)
	if err != nil {
		return fmt.Errorf("diff: %v", err)
	}

	out := orStdout(dc.out)
	if dc.asJSON {
		doc := diffDocument{
			SchemaVersion: diffSchemaVersion,
			A:             positional[0],
			B:             positional[1],
			Equal:         len(entries) == 0,
			Warnings: diffWarnings{
				A: append([]string{}, a.df.Warnings...),
				B: append([]string{}, b.df.Warnings...),
			},
			IgnoredTags: []string{},
			IgnoredMeta: dc.ignoreMeta,
			IgnoredPriv: dc.ignorePrivate,
			Differences: append([]diffEntry{}, entries...),
		}
		for _, t := range dc.ignore {
			doc.IgnoredTags = append(doc.IgnoredTags, t.String())
		}
		encoder := json.NewEncoder(out)
		encoder.SetIndent("", "  ")
		encoder.SetEscapeHTML(false)
		if err := encoder.Encode(doc); err != nil {
			return fmt.Errorf("diff: %v", err)
		}
	} else if !dc.quiet && len(entries) > 0 {
		writeDiffText(out, positional[0], positional[1], entries)
	}
	// A file the reader could only partly read is compared as far as it went.
	// Said on standard error, where the report is not, so that "no
	// difference" is not taken for more than it was.
	if !dc.asJSON && !dc.quiet {
		for _, w := range a.df.Warnings {
			fmt.Fprintf(os.Stderr, "warning: %s: %s\n", positional[0], w)
		}
		for _, w := range b.df.Warnings {
			fmt.Fprintf(os.Stderr, "warning: %s: %s\n", positional[1], w)
		}
	}
	if len(entries) > 0 {
		return &ExitError{Code: 1}
	}
	return nil
}

// diffFile is a file opened for comparison.
type diffFile struct {
	f  *os.File
	df *filereader.DICOMFile
	// scope is the root scope of its elements: where a value left in the
	// file is read from.
	scope *displayScope
	// meta is the file meta group and data the data set, with the values
	// left in the file where they are bulk. A Dataset holds one element per
	// tag, so an element that a group repeats (PS3.5 7.1 allows each tag once;
	// the reader keeps every one) is in a layer of its own: layer 0 has the
	// first of each tag, layer 1 the second of those that have one, and so on.
	meta, data []diffLayer
}

// diffLayer is the n-th occurrence of every tag of a group of elements, as
// the elements the file was read into and as a Dataset.
type diffLayer struct {
	elems []*filereader.DataElementValue
	ds    *dataset.Dataset
}

// occurrenceLayers splits the elements of a group into layers by occurrence
// of the tag, in the order they are in the file.
func occurrenceLayers(elems []*filereader.DataElementValue) [][]*filereader.DataElementValue {
	seen := map[tag.Tag]int{}
	var layers [][]*filereader.DataElementValue
	for _, e := range elems {
		n := seen[e.Tag]
		seen[e.Tag]++
		if n == len(layers) {
			layers = append(layers, nil)
		}
		layers[n] = append(layers[n], e)
	}
	if len(layers) == 0 {
		layers = [][]*filereader.DataElementValue{nil}
	}
	return layers
}

func (f *diffFile) close() { _ = f.f.Close() }

// openDiffFile reads the structure of a file, leaving its bulk values in it.
func openDiffFile(path string) (*diffFile, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("cannot open %s: %v", path, err)
	}
	df, err := filereader.ReadDICOMFileWithOptions(filebase.NewFileReader(f),
		filereader.ReadOptions{SkipBulkData: true, BulkDataThreshold: shownBytes})
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("failed to read %s: %v", path, err)
	}
	// As show does: a file that yielded nothing is a mistyped name, and
	// would compare equal to any other.
	if len(df.MetaElements)+len(df.DataElements) == 0 {
		_ = f.Close()
		return nil, fmt.Errorf("%s does not look like a DICOM file: no data elements could be read from it", path)
	}
	root := &displayScope{deciding: dataset.NewDataset(), source: df.ValueSource(f), bigEndian: !df.IsLittleEndian && !df.Deflated}
	out := &diffFile{f: f, df: df, scope: root}
	for _, elems := range occurrenceLayers(df.MetaElements) {
		out.meta = append(out.meta, diffLayer{elems: elems, ds: metaDataset(elems)})
	}
	for _, elems := range occurrenceLayers(df.DataElements) {
		layer := *df
		layer.DataElements = elems
		ds, _, err := layer.GetDatasetWithValuesIn(f)
		if err != nil {
			_ = f.Close()
			return nil, fmt.Errorf("failed to read %s: %v", path, err)
		}
		restoreCharsetDeclarations(ds, elems)
		// A file with no file meta group is read as Implicit VR Little
		// Endian, which states no VR to compare.
		if ds.TransferSyntaxUID() == "" && !df.ExplicitVR {
			ds.SetTransferSyntaxUID("1.2.840.10008.1.2")
		}
		out.data = append(out.data, diffLayer{elems: elems, ds: ds})
	}
	return out, nil
}

// diffDocument is what `diff --json` prints.
type diffDocument struct {
	SchemaVersion int `json:"schemaVersion"`
	// A and B are the two files as they were named.
	A string `json:"a"`
	B string `json:"b"`
	// Equal is true when there are no differences.
	Equal bool `json:"equal"`
	// Warnings are what the reader noticed in each file: a truncated file
	// is compared as far as it could be read, and says so here.
	Warnings    diffWarnings `json:"warnings"`
	IgnoredTags []string     `json:"ignoredTags"`
	IgnoredMeta bool         `json:"ignoredFileMeta"`
	IgnoredPriv bool         `json:"ignoredPrivate"`
	Differences []diffEntry  `json:"differences"`
}

// diffWarnings are the warnings of reading each file.
type diffWarnings struct {
	A []string `json:"a"`
	B []string `json:"b"`
}

// diffEntry is one difference: an element or an item present in only one
// file, or an element present in both whose VR or value differ.
type diffEntry struct {
	// Path locates the element: the tags of the sequences it is inside,
	// each followed by the index of its item, then its own tag, as in
	// (0008,1140)[0]/(0008,1150).
	Path    string `json:"path"`
	Tag     string `json:"tag"`
	Keyword string `json:"keyword,omitempty"`
	Name    string `json:"name,omitempty"`
	// Kind is "onlyInA", "onlyInB" or "changed".
	Kind string `json:"kind"`
	// Item is the index of the item, for a whole item present in one
	// sequence and not the other; Path then ends in it.
	Item *int `json:"item,omitempty"`
	// Differs says what differs in a changed element: "vr" and/or "value".
	Differs []string `json:"differs,omitempty"`
	// A and B describe the element in each file, where it is there.
	A *diffValue `json:"a,omitempty"`
	B *diffValue `json:"b,omitempty"`
	// FirstDifference is the offset, in bytes of the value, of the first
	// byte that differs in a bulk or binary value.
	FirstDifference *int64 `json:"firstDifference,omitempty"`
	// Detail is a sentence for a difference the other fields do not say,
	// such as which fragment of encapsulated pixel data differs.
	Detail string `json:"detail,omitempty"`
}

// diffValue is an element as one file has it.
type diffValue struct {
	VR string `json:"vr"`
	// Value is the value as text, absent for bulk and binary values.
	Value *string `json:"value,omitempty"`
	// Length is the bytes of the value in the file.
	Length int64 `json:"length"`
	// Items is how many items a sequence has, or the number of elements of
	// an item that is the whole difference.
	Items *int `json:"items,omitempty"`
	// Fragments is how many items encapsulated pixel data has, the Basic
	// Offset Table first.
	Fragments *int `json:"fragments,omitempty"`
}

// compareFiles compares two opened files with dataset.Diff and describes
// what it found as the entries the report prints: the file meta group first,
// unless left out, then the data set. A group with repeated tags is compared
// a layer at a time, and what is found is put in the order of the tags, each
// tag's occurrences in the order of the file.
func compareFiles(a, b *diffFile, opts dataset.DiffOptions, ignoreMeta bool) ([]diffEntry, error) {
	var entries []diffEntry
	group := func(layersA, layersB []diffLayer) error {
		type found struct {
			x      dataset.Difference
			ea, eb []*filereader.DataElementValue
		}
		var all []found
		o := opts
		o.SourceA, o.SourceB = a.scope.source, b.scope.source
		o.BigEndianA, o.BigEndianB = a.scope.bigEndian, b.scope.bigEndian
		for n := range max(len(layersA), len(layersB)) {
			la, lb := layerAt(layersA, n), layerAt(layersB, n)
			for _, x := range dataset.Diff(la.ds, lb.ds, o) {
				if x.Err != nil {
					return x.Err
				}
				all = append(all, found{x, la.elems, lb.elems})
			}
		}
		slices.SortStableFunc(all, func(p, q found) int { return cmp.Compare(p.x.Steps[0].Tag, q.x.Steps[0].Tag) })
		for _, f := range all {
			entries = append(entries, describeDifference(f.x, a, b, f.ea, f.eb))
		}
		return nil
	}
	if !ignoreMeta {
		if err := group(a.meta, b.meta); err != nil {
			return nil, err
		}
	}
	if err := group(a.data, b.data); err != nil {
		return nil, err
	}
	return entries, nil
}

// layerAt is layer n of a file, or an empty one where the file has no more
// repeats of its tags.
func layerAt(layers []diffLayer, n int) diffLayer {
	if n < len(layers) {
		return layers[n]
	}
	return diffLayer{ds: dataset.NewDataset()}
}

// restoreCharsetDeclarations puts back the Specific Character Set each data set
// of the file declared. Reading decodes the text and declares UTF-8 for it, so
// the data set no longer says what the file did, and the declaration is an
// element of the file that a comparison of its elements reports.
func restoreCharsetDeclarations(ds *dataset.Dataset, elems []*filereader.DataElementValue) {
	for _, e := range elems {
		if e.Tag == specificCharacterSet {
			_ = ds.Add(dataelem.NewDataElement(e.Tag, dataelem.VR(e.VR), e.Value))
			break
		}
	}
	if !slices.ContainsFunc(elems, func(e *filereader.DataElementValue) bool { return e.Tag == specificCharacterSet }) {
		ds.Remove(specificCharacterSet)
	}
	for _, e := range elems {
		if len(e.Items) == 0 {
			continue
		}
		seq, err := ds.GetSequence(e.Tag)
		if err != nil {
			continue
		}
		for i, item := range e.Items {
			if i >= seq.Length() {
				break
			}
			if child, err := seq.Get(i); err == nil {
				if cds, ok := child.(*dataset.Dataset); ok {
					restoreCharsetDeclarations(cds, item.Elements)
				}
			}
		}
	}
}

// metaDataset holds the elements of the file meta group as they were read.
// The group is not part of the data set filereader builds.
func metaDataset(elems []*filereader.DataElementValue) *dataset.Dataset {
	ds := dataset.NewDataset()
	for _, e := range elems {
		_ = ds.Add(dataelem.NewDataElement(e.Tag, dataelem.VR(e.VR), e.Value))
	}
	return ds
}

// locate finds the element a difference is at in the elements a file was read
// into, and the scope of the data set it is in. An item the difference is
// about is returned as well.
func locate(steps []dataset.PathStep, elems []*filereader.DataElementValue, root *displayScope) (*filereader.DataElementValue, *displayScope, *filereader.SequenceItemValue) {
	scope := newDisplayScope(elems, root)
	for i, step := range steps {
		var found *filereader.DataElementValue
		for _, e := range elems {
			if e.Tag == step.Tag {
				found = e
				break
			}
		}
		if found == nil {
			return nil, scope, nil
		}
		if i == len(steps)-1 {
			if step.Item >= 0 && step.Item < len(found.Items) {
				return found, scope, found.Items[step.Item]
			}
			return found, scope, nil
		}
		elems = found.Items[step.Item].Elements
		scope = newDisplayScope(elems, scope)
	}
	return nil, scope, nil
}

// describeDifference is a difference as the report states it, the elements
// described as the files hold them.
func describeDifference(x dataset.Difference, fa, fb *diffFile, elemsA, elemsB []*filereader.DataElementValue) diffEntry {
	entry := diffEntry{
		Path: diffPath(x.Steps), Tag: x.Tag.String(), Keyword: x.Tag.GetKeyword(), Name: x.Tag.GetName(),
	}
	ea, scopeA, itemA := locate(x.Steps, elemsA, fa.scope)
	eb, scopeB, itemB := locate(x.Steps, elemsB, fb.scope)
	describe := func(e *filereader.DataElementValue, scope *displayScope, item *filereader.SequenceItemValue) *diffValue {
		if x.Item != nil {
			n := len(item.Elements)
			return &diffValue{VR: "SQ", Items: &n}
		}
		v := describeValue(e, scope)
		return &v
	}
	switch x.Kind {
	case dataset.DiffRemoved:
		entry.Kind = "onlyInA"
		entry.Item = x.Item
		entry.A = describe(ea, scopeA, itemA)
	case dataset.DiffAdded:
		entry.Kind = "onlyInB"
		entry.Item = x.Item
		entry.B = describe(eb, scopeB, itemB)
	default:
		entry.Kind = "changed"
		if x.VRChanged {
			entry.Differs = append(entry.Differs, "vr")
		}
		if x.ValueChanged {
			entry.Differs = append(entry.Differs, "value")
			entry.Detail = x.Detail
		}
		entry.A, entry.B = describe(ea, scopeA, nil), describe(eb, scopeB, nil)
		// Where a binary value first differs. A value that is shown as text
		// was compared as text, and has no byte to point at.
		if x.ValueChanged && x.FirstDifference >= 0 && (entry.A.Value == nil || entry.B.Value == nil) {
			at := x.FirstDifference
			entry.FirstDifference = &at
		}
	}
	return entry
}

// diffPath writes where a difference is: the tags of the sequences it is
// inside, each followed by the index of its item, then its own tag, as in
// (0008,1140)[0]/(0008,1150).
func diffPath(steps []dataset.PathStep) string {
	var b strings.Builder
	for i, s := range steps {
		if i > 0 {
			b.WriteByte('/')
		}
		b.WriteString(s.Tag.String())
		if s.Item >= 0 {
			fmt.Fprintf(&b, "[%d]", s.Item)
		}
	}
	return b.String()
}

// isSequence reports whether an element is a sequence.
func isSequence(e *filereader.DataElementValue) bool {
	return e.VR == "SQ" || e.Items != nil
}

// describeElement is an element as its file has it.
func describeValue(e *filereader.DataElementValue, scope *displayScope) diffValue {
	vr := scope.vr(e)
	if isSequence(e) {
		n := len(e.Items)
		return diffValue{VR: "SQ", Items: &n}
	}
	if e.ValueSkipped && e.Position.Fragments != nil {
		n := len(e.Position.Fragments)
		var total int64
		for _, f := range e.Position.Fragments {
			total += f.End - f.ValueOffset
		}
		return diffValue{VR: vr, Length: total, Fragments: &n}
	}
	v := diffValue{VR: vr, Length: int64(valueBytes(e))}
	if !e.ValueSkipped {
		if text, _, ok := displayValue(vr, e.Value, scope.encodings); ok {
			v.Value = &text
		}
	}
	return v
}

// writeDiffText prints the differences in a form that reads as a diff: a
// line for where, then the element as each file has it, - for the first
// and + for the second.
func writeDiffText(out io.Writer, a, b string, entries []diffEntry) {
	fmt.Fprintf(out, "--- %s\n+++ %s\n", a, b)
	for _, e := range entries {
		head := e.Path
		if e.Name != "" {
			head += " " + e.Name
		}
		switch e.Kind {
		case "onlyInA":
			fmt.Fprintf(out, "%s\n- %s\n", head, e.A.text(nil))
		case "onlyInB":
			fmt.Fprintf(out, "%s\n+ %s\n", head, e.B.text(nil))
		default:
			fmt.Fprintf(out, "%s\n- %s\n", head, e.A.text(e.B.Value))
			fmt.Fprintf(out, "+ %s\n", e.B.text(e.A.Value))
			if e.FirstDifference != nil {
				fmt.Fprintf(out, "  first difference at byte %d\n", *e.FirstDifference)
			}
			if e.Detail != "" {
				fmt.Fprintf(out, "  %s\n", e.Detail)
			}
		}
	}
}

// excerptRunes is the longest text printed whole.
const excerptRunes = 120

// text is a value as one line: its VR and its text or its size. other is
// the same value in the other file, so that a long text is cut around
// where the two differ and not at its start.
func (v *diffValue) text(other *string) string {
	switch {
	case v.Items != nil && v.VR == "SQ":
		return fmt.Sprintf("SQ <%d items>", *v.Items)
	case v.Fragments != nil:
		return fmt.Sprintf("%s <encapsulated, %d fragments, %d bytes>", v.VR, *v.Fragments, v.Length)
	case v.Value == nil:
		return fmt.Sprintf("%s <%d bytes>", v.VR, v.Length)
	}
	s := []rune(*v.Value)
	if len(s) <= excerptRunes {
		return strings.TrimRight(fmt.Sprintf("%s %s", v.VR, *v.Value), " ")
	}
	at := 0
	if other != nil {
		o := []rune(*other)
		for at < len(s) && at < len(o) && s[at] == o[at] {
			at++
		}
	}
	start := max(0, at-30)
	end := min(len(s), start+excerptRunes)
	cut := string(s[start:end])
	if start > 0 {
		cut = "..." + cut
	}
	if end < len(s) {
		cut += "..."
	}
	return fmt.Sprintf("%s %s (%d characters, from character %d)", v.VR, cut, len(s), start+1)
}

// showHelp displays help information for the diff command.
func (dc *DiffCommand) showHelp() {
	printHelp(`COMMAND: diff - Compare two DICOM files element by element

USAGE:
  go-dicom diff <a> <b> [options]

DESCRIPTION:
  Compare the elements of two files, into sequences and items, the file
  meta group included. It reports the elements only one file has, and those
  both have whose VR or value differ, and prints nothing when there is no
  difference.

  Elements are matched by tag, and the items of a sequence by position. A
  value is compared as what it means: the padding of a text value, the
  character set a text is in and the byte order of a number do not make
  files differ. Bulk values, Pixel Data above all, are read from the two
  files in chunks and never held whole; encapsulated Pixel Data is compared
  fragment by fragment. A VR is compared where both files state one: an
  implicit VR file states none. The File Meta Information Group Length
  (0002,0000) is not compared: it counts the bytes of the group, which a
  writer works out.

  Each difference is printed as a path, then the element in the first file
  after a minus and in the second after a plus. A path is the tags of the
  sequences an element is in, each with its item's index:
  (0008,1140)[0]/(0008,1150).

EXIT STATUS:
  0  the files are equal
  1  the files differ
  2  the comparison could not be made: a file is missing or is not DICOM,
     or the arguments are wrong

OPTIONS:
  -h, --help        Show help for this command
  --json            Print the differences as JSON, with "schemaVersion" 1,
                    each with its path, tag, kind (onlyInA, onlyInB or
                    changed), what differs ("vr", "value") and the element
                    as each file has it. The document is printed whether
                    or not the files differ; "equal" says which.
  -q, --quiet       Print nothing; the exit status is the answer
  --ignore <tag>    Leave an element out, at every depth. A tag as
                    (0010,0010), 0010,0010 or 00100010, or a keyword such
                    as PatientName. Repeat the option, or separate tags
                    with commas.
  --ignore-meta     Leave the file meta group (0002) out
  --ignore-private  Leave private elements out

EXAMPLES:
  go-dicom diff original.dcm anonymized.dcm
  go-dicom diff a.dcm b.dcm --ignore-meta --ignore SOPInstanceUID,StudyDate
  go-dicom diff a.dcm b.dcm --json
  go-dicom diff -q a.dcm b.dcm && echo same
  go-dicom diff -h
`)
}
