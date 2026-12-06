package filewriter

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/internal/ctxcheck"
	"github.com/amrshadid/go-dicom/tag"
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
// syntax StorageTransferSyntax gives. Values ds left in its file are copied
// from opts.Source.
func Write(ctx context.Context, w io.Writer, meta *FileMetaInfo, ds *dataset.Dataset, opts WriteOptions) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	elements, err := ElementsFromDatasetWithOptions(ds, opts)
	if err != nil {
		return err
	}
	if meta == nil {
		meta = metaFor(ds)
	}
	// The writer writes a tag, a VR and a length as writes of their own;
	// buffered, they are not a system call each.
	buffered := bufio.NewWriterSize(w, 64<<10)
	dfw := NewDICOMFileWriter(filebase.NewFileWriter(&streamSink{w: buffered}))
	check := ctxcheck.New(ctx)
	dfw.writer.check = check
	dfw.SetFileMetaInfo(meta)
	if opts.Source != nil {
		dfw.SetValueSource(opts.Source, !opts.SourceBigEndian)
	}
	if err := dfw.AddDataElements(elements); err != nil {
		return err
	}
	if err := dfw.Write(); err != nil {
		if canceled := check.Err(); canceled != nil {
			return canceled
		}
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
func WriteFile(ctx context.Context, path string, meta *FileMetaInfo, ds *dataset.Dataset, opts WriteOptions) (err error) {
	dir, base := filepath.Split(path)
	if dir == "" {
		dir = "."
	}
	mode := os.FileMode(0o644)
	if info, statErr := os.Stat(path); statErr == nil {
		mode = info.Mode().Perm()
	}
	tmp, err := os.CreateTemp(dir, "."+base+".*.tmp")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()
	if err := Write(ctx, tmp, meta, ds, opts); err != nil {
		return err
	}
	if err := tmp.Chmod(mode); err != nil && !errors.Is(err, errors.ErrUnsupported) {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	// The last chance to stop: once renamed, the file is written.
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// metaFor is the File Meta Information for ds when none is given.
func metaFor(ds *dataset.Dataset) *FileMetaInfo {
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
	return &FileMetaInfo{
		MediaStorageSOPClassUID:    text(tag.New(0x0008, 0x0016)),
		MediaStorageSOPInstanceUID: text(tag.New(0x0008, 0x0018)),
		TransferSyntaxUID:          StorageTransferSyntax(ds),
	}
}
