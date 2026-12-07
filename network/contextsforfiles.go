package network

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/tag"
)

// ErrTooManyContexts is returned, wrapped, by ContextsForFiles for files that
// need more presentation contexts than one association carries: 128, since a
// context ID is an odd number from 1 to 255 (PS3.8 9.3.2.2).
var ErrTooManyContexts = errors.New("network: more presentation contexts than one association carries")

// ContextOfFile returns the SOP class and transfer syntax a Part 10 file is
// sent as: those its File Meta Information names, read without the data set,
// so a directory of large images is cheap to plan. A file with no meta
// header, or one that names no class or syntax, is read whole, and its SOP
// Class UID (0008,0016) and the syntax its data set was found in are taken.
// A private class, a retired one and a private syntax are returned as the
// file holds them.
func ContextOfFile(path string) (RetrieveContext, error) {
	f, err := os.Open(path)
	if err != nil {
		return RetrieveContext{}, err
	}
	r := filereader.NewDCMFileReader(filebase.NewFileReader(f))
	if r.ReadPreamble() == nil && r.ReadDICMPrefix() == nil {
		if meta, err := r.ReadFileMetaInfo(); err == nil &&
			meta.MediaStorageSOPClassUID != "" && meta.TransferSyntaxUID != "" {
			_ = f.Close()
			return RetrieveContext{SOPClassUID: meta.MediaStorageSOPClassUID, TransferSyntaxUID: meta.TransferSyntaxUID}, nil
		}
	}
	_ = f.Close()

	f, err = os.Open(path)
	if err != nil {
		return RetrieveContext{}, err
	}
	defer func() { _ = f.Close() }()
	df, err := filereader.ReadDICOMFileWithOptions(filebase.NewFileReader(f), filereader.ReadOptions{SkipBulkData: true})
	if err != nil {
		return RetrieveContext{}, err
	}
	ds := df.GetDataset()
	class, _ := ds.GetTextValue(tag.New(0x0008, 0x0016))
	class = strings.TrimRight(class, " \x00")
	if class == "" {
		return RetrieveContext{}, errors.New("network: no SOP Class UID (0008,0016), so there is nothing to propose it as")
	}
	syntax := ds.TransferSyntaxUID()
	if syntax == "" {
		// No meta header names it: the encoding the reader found the data
		// set in is the uncompressed syntax it is.
		switch {
		case !df.ExplicitVR:
			syntax = ImplicitVRLittleEndianUID
		case df.IsLittleEndian:
			syntax = ExplicitVRLittleEndianUID
		default:
			syntax = ExplicitVRBigEndianUID
		}
	}
	return RetrieveContext{SOPClassUID: class, TransferSyntaxUID: syntax}, nil
}

// ContextsForFiles proposes exactly the presentation contexts a set of files
// needs: one for each distinct pair of SOP class and transfer syntax among
// them (ContextOfFile), in the order the files first give them, offering the
// file's own syntax first and then each of extraSyntaxes, in order, that is
// not it. IDs are 1, 3, 5 and so on. A private or retired class, and a
// private syntax, is proposed as the file holds it, so a peer that accepts it
// can be sent it; SCU.Store and SCU.StoreStream send each file on the context
// of its own class and syntax.
//
// Passing ExplicitVRLittleEndianUID and ImplicitVRLittleEndianUID as
// extraSyntaxes lets a peer that refuses a compressed syntax accept the
// instance decoded, as storescu does.
//
// A file that cannot be read is an error naming it. Files that need more
// than 128 contexts are an error wrapping ErrTooManyContexts, with no
// contexts: split them over associations, as storescu does.
func ContextsForFiles(paths []string, extraSyntaxes ...string) ([]PresentationContextItem, error) {
	var pairs []RetrieveContext
	seen := map[RetrieveContext]bool{}
	for _, path := range paths {
		c, err := ContextOfFile(path)
		if err != nil {
			return nil, fmt.Errorf("network: reading %s: %w", path, err)
		}
		if !seen[c] {
			seen[c] = true
			pairs = append(pairs, c)
		}
	}
	if len(pairs) > maxPresentationContexts {
		return nil, fmt.Errorf("%w: %d pairs of SOP class and transfer syntax, at most %d",
			ErrTooManyContexts, len(pairs), maxPresentationContexts)
	}
	contexts := make([]PresentationContextItem, len(pairs))
	for i, c := range pairs {
		syntaxes := []string{c.TransferSyntaxUID}
		for _, s := range extraSyntaxes {
			if !slices.Contains(syntaxes, s) {
				syntaxes = append(syntaxes, s)
			}
		}
		contexts[i] = PresentationContextItem{ID: byte(2*i + 1), AbstractSyntax: c.SOPClassUID, TransferSyntaxes: syntaxes}
	}
	return contexts, nil
}
