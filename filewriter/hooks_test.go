package filewriter_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/hooks"
	"github.com/amrshadid/go-dicom/tag"
)

// hookedWriter is a DCMFileWriter onto a buffer.
func hookedWriter() (*filewriter.DCMFileWriter, *bytes.Buffer) {
	buf := &bytes.Buffer{}
	return filewriter.NewDCMFileWriter(filebase.NewFileWriter(&readWriteSeeker{Buffer: buf})), buf
}

func hookElements() []*filewriter.DataElement {
	return []*filewriter.DataElement{
		{Tag: tag.New(0x0010, 0x0010), VR: "PN", Value: []byte("Doe^Jane"), Length: 8},
		{Tag: tag.New(0x0010, 0x1010), VR: "AS", Value: []byte("042Y"), Length: 4},
		{Tag: tag.New(0x0040, 0xA730), VR: "SQ", Items: []*filewriter.SequenceItem{{Elements: []*filewriter.DataElement{
			{Tag: tag.New(0x0010, 0x1010), VR: "AS", Value: []byte("041Y"), Length: 4},
			{Tag: tag.New(0x0040, 0xA160), VR: "UT", Value: []byte("text"), Length: 4},
		}}}},
	}
}

func elementTag(elem *dataelem.DataElement) tag.Tag {
	t, _ := elem.Tag()
	return t
}

// TestWriterRunsItsHooks: hooks registered on a DCMFileWriter run as the
// element is written: PreSerialization ones before, their result written,
// an element a filter drops not written, at the top level and in sequence
// items; PostSerialization ones after; an error stops the write.
func TestWriterRunsItsHooks(t *testing.T) {
	w, buf := hookedWriter()
	upper := hooks.TransformingHookFunc(func(e *dataelem.DataElement) (*dataelem.DataElement, error) {
		if elementTag(e) == tag.New(0x0010, 0x0010) {
			return dataelem.NewDataElement(uint32(0x00100010), dataelem.PN, []byte("DOE^JANE")), nil
		}
		return e, nil
	})
	noAge := hooks.FilteringHookFunc(func(e *dataelem.DataElement) bool {
		return elementTag(e) != tag.New(0x0010, 0x1010)
	})
	var after []tag.Tag
	seen := hooks.ValidatingHookFunc(func(e *dataelem.DataElement) error {
		after = append(after, elementTag(e))
		return nil
	})
	for level, fn := range map[hooks.HookLevel][]hooks.AdvancedHookFunc{
		hooks.PreSerialization:  {upper, noAge},
		hooks.PostSerialization: {seen},
	} {
		for _, f := range fn {
			if err := w.RegisterHook(level, f); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := w.WriteDataElements(hookElements()); err != nil {
		t.Fatalf("write: %v", err)
	}
	out := buf.Bytes()
	if !bytes.Contains(out, []byte("DOE^JANE")) || bytes.Contains(out, []byte("Doe^Jane")) {
		t.Error("the PreSerialization transform was not written")
	}
	if bytes.Contains(out, []byte("042Y")) || bytes.Contains(out, []byte("041Y")) {
		t.Error("an element the filter dropped was written")
	}
	if !bytes.Contains(out, []byte("text")) {
		t.Error("an element in a sequence item the filter kept was not written")
	}
	want := []tag.Tag{tag.New(0x0010, 0x0010), tag.New(0x0040, 0xA160), tag.New(0x0040, 0xA730)}
	if len(after) != len(want) {
		t.Fatalf("PostSerialization saw %v, want %v", after, want)
	}
	for i := range want {
		if after[i] != want[i] {
			t.Errorf("PostSerialization saw %v, want %v", after, want)
			break
		}
	}

	refusing, _ := hookedWriter()
	boom := errors.New("refused")
	_ = refusing.RegisterHook(hooks.PreSerialization, hooks.ValidatingHookFunc(func(*dataelem.DataElement) error { return boom }))
	if err := refusing.WriteDataElements(hookElements()); !errors.Is(err, boom) {
		t.Errorf("a refusing hook: %v, want its error", err)
	}
}

// TestGroupLengthCountsTheGroupAsTheHooksWriteIt: a group length is the
// length of its group as written (PS3.5 7.2), so it is measured after the
// PreSerialization hooks: an element a hook drops is not counted, one it
// changes is counted at its new length, in sequence items too. Each hook
// still runs once per element.
func TestGroupLengthCountsTheGroupAsTheHooksWriteIt(t *testing.T) {
	w, buf := hookedWriter()
	longer := hooks.TransformingHookFunc(func(e *dataelem.DataElement) (*dataelem.DataElement, error) {
		if elementTag(e) == tag.New(0x0010, 0x0010) {
			return dataelem.NewDataElement(uint32(0x00100010), dataelem.PN, []byte("DOE^JANE^MARIE^")), nil
		}
		return e, nil
	})
	noAge := hooks.FilteringHookFunc(func(e *dataelem.DataElement) bool {
		return elementTag(e) != tag.New(0x0010, 0x1010)
	})
	calls := map[tag.Tag]int{}
	count := hooks.ValidatingHookFunc(func(e *dataelem.DataElement) error {
		calls[elementTag(e)]++
		return nil
	})
	for _, f := range []hooks.AdvancedHookFunc{count, longer, noAge} {
		if err := w.RegisterHook(hooks.PreSerialization, f); err != nil {
			t.Fatal(err)
		}
	}
	elements := []*filewriter.DataElement{
		{Tag: tag.New(0x0010, 0x0000), VR: "UL", Value: []byte{0, 0, 0, 0}, Length: 4},
		{Tag: tag.New(0x0010, 0x0010), VR: "PN", Value: []byte("Doe^Jane"), Length: 8},
		{Tag: tag.New(0x0010, 0x1002), VR: "SQ", Items: []*filewriter.SequenceItem{{Elements: []*filewriter.DataElement{
			{Tag: tag.New(0x0010, 0x1010), VR: "AS", Value: []byte("041Y"), Length: 4},
			{Tag: tag.New(0x0010, 0x0020), VR: "LO", Value: []byte("ID01"), Length: 4},
		}}}},
		{Tag: tag.New(0x0010, 0x1010), VR: "AS", Value: []byte("042Y"), Length: 4},
	}
	if err := w.WriteDataElements(elements); err != nil {
		t.Fatalf("write: %v", err)
	}
	out := buf.Bytes()
	if len(out) < 12 {
		t.Fatalf("wrote %d bytes", len(out))
	}
	// The group length element is 12 bytes whether the VR is explicit or
	// not, and every element after it is in group 0010.
	if got, want := binary.LittleEndian.Uint32(out[8:12]), uint32(len(out)-12); got != want {
		t.Errorf("group length is %d, the group as written is %d bytes", got, want)
	}
	for _, tg := range []tag.Tag{tag.New(0x0010, 0x0010), tag.New(0x0010, 0x0020), tag.New(0x0010, 0x1002)} {
		if calls[tg] != 1 {
			t.Errorf("the hook ran %d times for %s, want once", calls[tg], tg)
		}
	}
	if calls[tag.New(0x0010, 0x1010)] != 2 {
		t.Errorf("the hook ran %d times for the two Patient's Age, want twice", calls[tag.New(0x0010, 0x1010)])
	}
}

// onceSource is a value that can be opened once, as a pipe can be read once.
type onceSource struct {
	value  []byte
	opened int
}

func (s *onceSource) Len() int64 { return int64(len(s.value)) }

func (s *onceSource) Open() (io.ReadCloser, error) {
	s.opened++
	if s.opened > 1 {
		return nil, errors.New("opened again")
	}
	return io.NopCloser(bytes.NewReader(s.value)), nil
}

// TestGroupLengthReadsNoValueToMeasureIt: a value read as it is written (a
// ValueSource) or made as it is written (a StreamedValue), in a group with a
// group length, is counted from its length and read or made once, when it
// is written. A 4 GB Pixel Data is not read twice, and a source that can be
// read only once is still written.
func TestGroupLengthReadsNoValueToMeasureIt(t *testing.T) {
	w, buf := hookedWriter()
	source := &onceSource{value: []byte("odd")}
	made := 0
	stream := &dataelem.StreamedValue{Length: 5, WriteValue: func(_ io.ReaderAt, _ bool, out io.Writer) error {
		made++
		_, err := out.Write([]byte("abcde"))
		return err
	}}
	elements := []*filewriter.DataElement{
		{Tag: tag.New(0x0009, 0x0000), VR: "UL", Value: []byte{0, 0, 0, 0}, Length: 4},
		{Tag: tag.New(0x0009, 0x0010), VR: "LO", Value: []byte("ACME"), Length: 4},
		{Tag: tag.New(0x0009, 0x1001), VR: "OB", Source: source},
		{Tag: tag.New(0x0009, 0x1002), VR: "OB", Stream: stream},
	}
	if err := w.WriteDataElements(elements); err != nil {
		t.Fatalf("write: %v", err)
	}
	if source.opened != 1 || made != 1 {
		t.Errorf("the source was opened %d times and the stream made %d times, want once each", source.opened, made)
	}
	out := buf.Bytes()
	if got, want := binary.LittleEndian.Uint32(out[8:12]), uint32(len(out)-12); got != want {
		t.Errorf("group length is %d, the group as written is %d bytes", got, want)
	}
}

// TestWriterWithoutHooksIsUnchanged: with no hooks registered, or hooks at
// levels the writer does not run, the bytes are what they were.
func TestWriterWithoutHooksIsUnchanged(t *testing.T) {
	plain, plainBuf := hookedWriter()
	if err := plain.WriteDataElements(hookElements()); err != nil {
		t.Fatal(err)
	}
	other, otherBuf := hookedWriter()
	_ = other.RegisterHook(hooks.PreValidation, hooks.ValidatingHookFunc(func(*dataelem.DataElement) error {
		return errors.New("not run by the writer")
	}))
	if err := other.WriteDataElements(hookElements()); err != nil {
		t.Fatalf("a hook at a level the writer does not run: %v", err)
	}
	if !bytes.Equal(plainBuf.Bytes(), otherBuf.Bytes()) {
		t.Error("the bytes differ")
	}
}
