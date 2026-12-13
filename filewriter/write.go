package filewriter

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/internal/atomicfile"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
)

// Write writes ds to w as a Part 10 file: the preamble, "DICM", the File Meta
// Information meta describes and the data set in meta.TransferSyntaxUID
// (PS3.10 7.1). It is ElementsFromDatasetWithOptions and DICOMFileWriter in
// one call, and writes the bytes they write.
//
// ctx can end the write: the writer looks at it every 256 elements and every
// megabyte of value bytes, a value being copied a megabyte at a time, and
// once ctx is done returns its error (context.Canceled or
// context.DeadlineExceeded) with what was written so far left in w. A value
// supplied as a dataelem.ValueSource is copied from it in the same pieces,
// so a Pixel Data larger than memory is written in a few megabytes.
//
// A nil meta is made from ds: its SOP Class and SOP Instance UIDs, and the
// syntax StorageTransferSyntax gives, or with opts.Preserve the syntax ds
// was read in. Values ds left in its file are copied from opts.Source. To
// write a file read back with its meta, give MetaFromFile's.
func Write(ctx context.Context, w io.Writer, meta *FileMetaInfo, ds *dataset.Dataset, opts WriteOptions) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if meta == nil {
		meta = metaFor(ds, opts.Preserve)
	}
	// Bytes are kept only in the syntax they were read in.
	if opts.Preserve && ds != nil {
		read, ok := ds.SourceEncoding()
		opts.Preserve = ok && read.TransferSyntaxUID == meta.TransferSyntaxUID
	}
	elements, err := elementsFromDatasetContext(ctx, ds, opts)
	if err != nil {
		return err
	}
	// The writer writes a tag, a VR and a length as writes of their own;
	// buffered, they are not a system call each.
	buffered := bufio.NewWriterSize(w, 64<<10)
	dfw := NewDICOMFileWriter(filebase.NewFileWriter(&streamSink{w: buffered}))
	dfw.SetFileMetaInfo(meta)
	if explicitVR, littleEndian, ok := encodingReadUnder(ds, meta.TransferSyntaxUID); ok {
		dfw.writer.SetExplicitVR(explicitVR)
		dfw.writer.SetLittleEndian(littleEndian)
	}
	if plainPixelDataUnderUnknownSyntax(elements, meta.TransferSyntaxUID) {
		dfw.writer.SetEncapsulated(false)
	}
	if opts.Source != nil {
		dfw.SetValueSource(opts.Source, !opts.SourceBigEndian)
	}
	if err := dfw.AddDataElements(elements); err != nil {
		return err
	}
	if err := dfw.WriteContext(ctx); err != nil {
		// What was written so far is left in w, as the doc says: the buffer
		// holds up to 64 KiB of it, which a return without a flush lost.
		_ = buffered.Flush()
		return err
	}
	return buffered.Flush()
}

// WriteFile writes ds to the file at path as Write writes it, and replaces
// the file whole: what is written goes to a temporary file in the same
// directory, which is renamed to path only once it is complete and synced.
// A reader of path sees the file that was there or the new one, never part
// of one, and a write that fails or is canceled leaves path as it was and
// removes the temporary file. A file already at path keeps its permissions;
// a new one is made readable by all and writable by its owner (0644).
func WriteFile(ctx context.Context, path string, meta *FileMetaInfo, ds *dataset.Dataset, opts WriteOptions) error {
	if ctx == nil {
		ctx = context.Background()
	}
	mode := atomicfile.Mode(path, 0o644)
	return atomicfile.Write(ctx, path, "."+filepath.Base(path)+".*.tmp", mode, func(f *os.File) error {
		return Write(ctx, f, meta, ds, opts)
	})
}

// encodingReadUnder is the encoding ds was read in, when syntax is one PS3.6
// does not define and ds was read under it: a private syntax, or a Transfer
// Syntax UID that is not a UID. The writer cannot know what such a syntax
// encodes, and the reader found the data set's encoding from its first
// element; written in another, a reader that also looks finds that one,
// under elements kept as they were read in the first, and loses the file.
// A data set built in memory, or read under another syntax, has none, and
// the writer falls back as it does for any syntax it does not know.
func encodingReadUnder(ds *dataset.Dataset, syntax string) (explicitVR, littleEndian, ok bool) {
	if ds == nil || syntax == "" || uid.IsTransferSyntax(syntax) {
		return false, false, false
	}
	read, ok := ds.SourceEncoding()
	if !ok || read.TransferSyntaxUID != syntax || !uid.IsTransferSyntax(read.Encoding) {
		return false, false, false
	}
	explicitVR, littleEndian = determineTransferSyntax(read.Encoding)
	return explicitVR, littleEndian, true
}

// plainPixelDataUnderUnknownSyntax says elements hold Pixel Data that is a
// plain value, in a file that names a transfer syntax PS3.6 does not define.
//
// Such a syntax is taken to encapsulate Pixel Data, as a private compressed
// syntax does (compress.IsEncapsulated), and the writer then writes the value
// it holds as the fragments, closed by a Sequence Delimitation Item (PS3.5
// A.4). Fragments begin with an Item tag; a value that does not is the
// samples of a file that was read with a length, which wrapped in an
// undefined length value could not be read back.
func plainPixelDataUnderUnknownSyntax(elements []*DataElement, syntax string) bool {
	if syntax == "" || uid.IsTransferSyntax(syntax) {
		return false
	}
	for _, e := range elements {
		if e != nil && e.Tag == pixelDataTag {
			return e.Items == nil && e.InFile == nil && e.Stream == nil && e.Source == nil &&
				e.Length != undefinedLength && len(e.Value) > 0 && !beginsWithItem(e.Value)
		}
	}
	return false
}

// beginsWithItem reports whether value begins with the Item tag (FFFE,E000),
// little endian, as Pixel Data's fragments do (PS3.5 A.4).
func beginsWithItem(value []byte) bool {
	return bytes.HasPrefix(value, tag.ItemTag.ToBytes(true))
}

// metaFor is the File Meta Information for ds when none is given: in the
// syntax ds was read in when it is to be preserved.
func metaFor(ds *dataset.Dataset, preserve bool) *FileMetaInfo {
	text := func(t tag.Tag) string {
		if ds == nil {
			return ""
		}
		elem, ok := ds.Get(t)
		if !ok {
			return ""
		}
		b, _ := elem.Bytes()
		return strings.TrimRight(string(b), " \x00")
	}
	syntax := StorageTransferSyntax(ds)
	if preserve && ds != nil {
		if read, ok := ds.SourceEncoding(); ok && read.TransferSyntaxUID != "" {
			syntax = read.TransferSyntaxUID
		}
	}
	return &FileMetaInfo{
		MediaStorageSOPClassUID:    text(tag.New(0x0008, 0x0016)),
		MediaStorageSOPInstanceUID: text(tag.New(0x0008, 0x0018)),
		TransferSyntaxUID:          syntax,
	}
}
