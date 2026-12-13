package dcmstore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/internal/atomicfile"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/uid"
)

// Storing as received, and retrieving the bytes stored.
//
// The Handler takes each C-STORE as the bytes the peer sent
// (network.CStoreStreamer) and writes them to the file untouched, after File
// Meta Information made from the command, so what the store holds is what
// was sent, in the transfer syntax it was sent in: a private class, a
// private or unknown transfer syntax, an encoding this library would have
// written otherwise. It answers C-GET and C-MOVE with those bytes
// (network.CGetStoredSender, network.CMoveStoredSender).

// maxHeaderBytes bounds what reading a received instance's header for the
// index may hold: its attributes, with Pixel Data and other bulk values left
// in the file.
const maxHeaderBytes = 256 << 20

// errDataSetMismatch is a received data set whose own SOP Class or Instance
// UID is not its command's.
var errDataSetMismatch = errors.New("the data set's SOP Class or Instance UID is not the command's")

// errUnreadable is a received data set that does not parse in the transfer
// syntax it arrived in, one the library knows.
var errUnreadable = errors.New("the data set cannot be read in its transfer syntax")

// HandleCStoreStream stores a C-STORE as the bytes the peer sent, in the
// transfer syntax it arrived in, and indexes it from its header. The SCP
// calls it in place of HandleCStore.
//
// The data set is spooled to a file in the store's directory as it arrives,
// so memory does not grow with the instance, synced, and renamed into place
// once its header says where it belongs; a store that fails leaves nothing.
// The header is read with bulk values left in the file. A data set whose
// SOP Class UID or SOP Instance UID is not the command's, in a transfer
// syntax the library knows, is refused with A900, Data Set does not match
// SOP Class, as DCMTK's storescp refuses it: the file would name one
// instance and hold another. One that does not parse in such a syntax is
// refused with C000, cannot understand (PS3.4 B.2.3), and not kept: kept
// and answered Success, it would be committed by Storage Commitment while
// no query could find it. An instance the library cannot read, in a
// private syntax with an encoding it cannot judge, is still kept, filed and
// indexed by the command's SOP Class and Instance UIDs alone: it is
// retrieved by its SOP Instance UID, and a query by any other attribute
// does not find it.
func (h *Handler) HandleCStoreStream(ctx context.Context, req *network.CStoreRequest, transferSyntax string,
	data io.Reader) (*network.CStoreResponse, error) {
	response := &network.CStoreResponse{
		MessageIDRespondedTo: req.MessageID,
		AffectedSOPClass:     req.AffectedSOPClass,
		AffectedSOPInstance:  req.AffectedSOPInstance,
		Status:               network.StatusSuccess,
	}
	inst, err := h.store.storeStream(ctx, req, transferSyntax, data)
	switch {
	case err == nil:
	case errors.Is(err, io.ErrUnexpectedEOF):
		// The data set did not arrive: the association is over, and no
		// response follows whatever is returned.
		return nil, err
	case errors.Is(err, network.ErrInvalidSOPInstanceUID):
		logf(ctx, slog.LevelError, "dcmstore: refused %s: %v", req.AffectedSOPInstance, err)
		response.Status = network.StatusInvalidObjectInstance
		return response, nil
	case errors.Is(err, errDataSetMismatch):
		logf(ctx, slog.LevelError, "dcmstore: refused %s: %v", req.AffectedSOPInstance, err)
		response.Status = network.StatusDataSetNotMatch
		return response, nil
	default:
		logf(ctx, slog.LevelError, "dcmstore: refused %s: %v", req.AffectedSOPInstance, err)
		response.Status = network.StatusUnableToProcess
		return response, nil
	}
	if h.OnStored != nil {
		if err := h.OnStored(ctx, inst); err != nil {
			logf(ctx, slog.LevelWarn, "dcmstore: the OnStored callback for %s failed: %v", inst.SOPInstanceUID, err)
		}
	}
	return response, nil
}

// storeStream spools a received data set, reads its header, and files it.
func (s *Store) storeStream(ctx context.Context, req *network.CStoreRequest, syntax string,
	data io.Reader) (*Instance, error) {
	if syntax == "" {
		syntax = network.ImplicitVRLittleEndianUID
	}
	return s.spoolInstance(ctx, func(file *os.File) error {
		_, err := network.WriteCStoreFile(ctx, file, req, syntax, data)
		return err
	}, func(file *os.File) (spooled, error) {
		ds, err := s.receivedIdentity(ctx, file, req, syntax)
		return spooled{class: req.AffectedSOPClass, instance: req.AffectedSOPInstance, syntax: syntax, ds: ds}, err
	})
}

// PutStream keeps an instance from its Part 10 file as it arrives, byte for
// byte: it is spooled to a file in the store's directory, synced, its
// header read with bulk values left in the file, and renamed into place,
// so memory does not grow with the instance and a store that fails leaves
// nothing. This makes a Store a dicomweb.StreamBackend, which a DICOMweb
// server stores through without reading a part whole. A file with no File
// Meta Information naming its transfer syntax, or no SOP Class or Instance
// UID, is refused.
func (s *Store) PutStream(ctx context.Context, data io.Reader) error {
	_, err := s.spoolInstance(ctx, func(file *os.File) error {
		_, err := io.Copy(file, data)
		return err
	}, func(file *os.File) (spooled, error) {
		header, err := readHeader(file)
		if err != nil {
			return spooled{}, fmt.Errorf("reading the header of the file: %w", err)
		}
		ds := header.GetDataset()
		got := spooled{class: stringValue(ds, tagSOPClassUID), instance: stringValue(ds, tagSOPInstanceUID), ds: ds}
		if header.FileMetaInfo != nil {
			got.syntax = header.FileMetaInfo.TransferSyntaxUID
		}
		switch {
		case got.syntax == "":
			return spooled{}, errors.New("the file has no File Meta Information naming its transfer syntax")
		case got.class == "" || got.instance == "":
			return spooled{}, errors.New("the file has no SOP Class UID or SOP Instance UID")
		}
		return got, nil
	})
	return err
}

// spooled is what an instance spooled to a file is filed and indexed by.
type spooled struct {
	class, instance, syntax string
	ds                      *dataset.Dataset
}

// spoolInstance writes an instance to a spool file with write, reads what
// to file it by with identify, syncs it, and renames it into place.
func (s *Store) spoolInstance(ctx context.Context, write func(*os.File) error,
	identify func(*os.File) (spooled, error)) (*Instance, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Named so that Rebuild passes over, and removes, one a crash leaves.
	spool, err := atomicfile.Create(filepath.Join(s.root, "spool"), ".spool.*.tmp", instanceFileMode)
	if err != nil {
		return nil, fmt.Errorf("creating a spool file in %q: %w", s.root, err)
	}
	defer spool.Abort()
	if err := write(spool.File); err != nil {
		return nil, err
	}
	got, err := identify(spool.File)
	if err != nil {
		return nil, err
	}
	if err := spool.Sync(); err != nil {
		return nil, fmt.Errorf("syncing %q: %w", spool.Name(), err)
	}
	inst, err := s.put(ctx, got.class, got.instance, got.syntax, got.ds, func(path string) error {
		if err := spool.RenameOnto(path); err != nil {
			return fmt.Errorf("moving %q into place: %w", path, err)
		}
		return nil
	})
	if err == nil {
		s.compactIfLong()
	}
	return inst, err
}

// receivedIdentity reads the header of a spooled instance and returns the
// data set to index it by. In a syntax the library knows, one whose UIDs
// contradict the command is errDataSetMismatch and one that cannot be read
// is errUnreadable. One the library could not read in a private syntax, or
// read there as another instance, is indexed by the command's UIDs alone.
func (s *Store) receivedIdentity(ctx context.Context, file *os.File, req *network.CStoreRequest, syntax string) (*dataset.Dataset, error) {
	header, err := readHeader(file)
	var ds *dataset.Dataset
	if err == nil && header.Truncated {
		// An element announced past the end: what was sent is not the data
		// set it began.
		err = errors.New("an element runs past the end of the data set")
	}
	if err == nil {
		ds = header.GetDataset()
	}
	class, instance := stringValue(ds, tagSOPClassUID), stringValue(ds, tagSOPInstanceUID)
	disagrees := (class != "" && class != req.AffectedSOPClass) ||
		(instance != "" && instance != req.AffectedSOPInstance)
	known := uid.IsTransferSyntax(syntax)
	switch {
	case disagrees && known:
		return nil, fmt.Errorf("%w: it holds %s of %s and the command names %s of %s", errDataSetMismatch,
			instance, class, req.AffectedSOPInstance, req.AffectedSOPClass)
	case err != nil && known:
		return nil, fmt.Errorf("%w: %v", errUnreadable, err)
	case err != nil:
		logf(ctx, slog.LevelWarn, "dcmstore: %s could not be read (%v); kept as received, indexed by its command",
			req.AffectedSOPInstance, err)
		ds = commandIdentity(dataset.NewDataset(), req)
	case disagrees:
		logf(ctx, slog.LevelWarn, "dcmstore: %s in %s, which this library does not know, read as %s; kept as received, indexed by its command",
			req.AffectedSOPInstance, syntax, instance)
		ds = commandIdentity(dataset.NewDataset(), req)
	case instance == "":
		logf(ctx, slog.LevelWarn, "dcmstore: %s has no SOP Instance UID of its own; kept as received, indexed by its command",
			req.AffectedSOPInstance)
		ds = commandIdentity(ds, req)
	}
	return ds, nil
}

// commandIdentity gives ds the command's SOP Class and Instance UIDs where it
// has none.
func commandIdentity(ds *dataset.Dataset, req *network.CStoreRequest) *dataset.Dataset {
	if stringValue(ds, tagSOPClassUID) == "" {
		_ = ds.Add(dataelem.NewDataElement(tagSOPClassUID, dataelem.UI, req.AffectedSOPClass))
	}
	if stringValue(ds, tagSOPInstanceUID) == "" {
		_ = ds.Add(dataelem.NewDataElement(tagSOPInstanceUID, dataelem.UI, req.AffectedSOPInstance))
	}
	return ds
}

// readHeader reads a Part 10 file for its File Meta Information and its
// attributes, leaving bulk values in the file.
func readHeader(file *os.File) (*filereader.DICOMFile, error) {
	return readHeaderWithin(file, maxHeaderBytes)
}

// readHeaderWithin is readHeader with limit as ReadOptions.MaxHeaderBytes.
func readHeaderWithin(file *os.File, limit int64) (*filereader.DICOMFile, error) {
	st, err := file.Stat()
	if err != nil {
		return nil, err
	}
	return filereader.ReadDICOMFileWithOptions(filebase.NewFileReader(io.NewSectionReader(file, 0, st.Size())),
		filereader.ReadOptions{SkipBulkData: true, MaxHeaderBytes: limit})
}

// storedDataSet locates the data set of an instance's file: the transfer
// syntax its File Meta Information names, and the offset at which the data
// set begins. Nothing of the data set is read, so a file in a syntax this
// library cannot read is located as well as any.
func storedDataSet(file *os.File) (syntax string, offset int64, err error) {
	st, err := file.Stat()
	if err != nil {
		return "", 0, err
	}
	df, err := filereader.ReadDICOMFileWithOptions(filebase.NewFileReader(io.NewSectionReader(file, 0, st.Size())),
		filereader.ReadOptions{SkipBulkData: true, Visit: func(filereader.Visit) (filereader.VisitAction, error) {
			return filereader.VisitDiscard, filereader.ErrStopVisit
		}})
	if err != nil {
		return "", 0, err
	}
	if !df.HasPreamble || df.FileMetaInfo == nil || df.FileMetaInfo.TransferSyntaxUID == "" || df.DataSetOffset <= 0 {
		return "", 0, errors.New("the file has no File Meta Information naming its transfer syntax")
	}
	if df.DataSetOffset > st.Size() {
		return "", 0, errors.New("the file ends inside its File Meta Information")
	}
	return df.FileMetaInfo.TransferSyntaxUID, df.DataSetOffset, nil
}

// syntaxOf is the transfer syntax an instance's file holds: from the index,
// or, for an entry indexed before the syntax was kept, from the file.
func (s *Store) syntaxOf(inst *Instance) (string, error) {
	if inst.TransferSyntaxUID != "" {
		return inst.TransferSyntaxUID, nil
	}
	file, err := os.Open(filepath.Join(s.root, filepath.FromSlash(inst.Path)))
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()
	syntax, _, err := storedDataSet(file)
	return syntax, err
}

// openDataSet opens the stored bytes of an instance's data set: what follows
// the File Meta Information of its file.
func (s *Store) openDataSet(inst *Instance) (io.ReadCloser, error) {
	file, err := os.Open(filepath.Join(s.root, filepath.FromSlash(inst.Path)))
	if err != nil {
		return nil, fmt.Errorf("opening %s: %w", inst.SOPInstanceUID, err)
	}
	_, offset, err := storedDataSet(file)
	if err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("reading %s: %w", inst.SOPInstanceUID, err)
	}
	st, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	return &sectionFile{SectionReader: io.NewSectionReader(file, offset, st.Size()-offset), file: file}, nil
}

// sectionFile reads part of a file and closes the file.
type sectionFile struct {
	*io.SectionReader
	file *os.File
}

func (f *sectionFile) Close() error { return f.file.Close() }

// PlanCGet says what a C-GET will send: the instances it names, and each
// pair of SOP class and transfer syntax they are stored in.
func (h *Handler) PlanCGet(ctx context.Context, req *network.CGetRequest) (*network.RetrievePlan, error) {
	return h.planStored(ctx, req.AffectedSOPClass, req.DataSet, req.ExtendedNegotiation)
}

// SendCGet emits each instance a C-GET names, as its file holds it.
func (h *Handler) SendCGet(ctx context.Context, req *network.CGetRequest, out chan<- network.RetrieveItem) error {
	return h.sendStored(ctx, req.AffectedSOPClass, req.DataSet, req.ExtendedNegotiation, out)
}

// PlanCMove says what a C-MOVE will send, as PlanCGet does for a C-GET.
func (h *Handler) PlanCMove(ctx context.Context, req *network.CMoveRequest) (*network.RetrievePlan, error) {
	return h.planStored(ctx, req.AffectedSOPClass, req.DataSet, req.ExtendedNegotiation)
}

// SendCMove emits each instance a C-MOVE names, as its file holds it.
func (h *Handler) SendCMove(ctx context.Context, req *network.CMoveRequest, out chan<- network.RetrieveItem) error {
	return h.sendStored(ctx, req.AffectedSOPClass, req.DataSet, req.ExtendedNegotiation, out)
}

// planStored plans the retrieval of what a query names.
func (h *Handler) planStored(ctx context.Context, sopClass string, query *dataset.Dataset,
	extended []byte) (*network.RetrievePlan, error) {
	set, err := h.retrieveIn(ctx, sopClass, query, extended)
	if err != nil {
		return nil, err
	}
	plan := &network.RetrievePlan{Count: len(set.instances), Transcode: !h.SendAsStored}
	seen := map[network.RetrieveContext]bool{}
	for _, inst := range set.instances {
		syntax, err := h.syntaxIn(set, inst)
		if err != nil {
			// Sent, it fails alone, and is counted.
			continue
		}
		if set.derive != nil {
			syntax = set.syntax(syntax)
		}
		c := network.RetrieveContext{SOPClassUID: inst.SOPClassUID, TransferSyntaxUID: syntax}
		if !seen[c] {
			seen[c] = true
			plan.Contexts = append(plan.Contexts, c)
		}
	}
	return plan, nil
}

// sendStored emits each instance a query names, its bytes opened when it is
// about to be sent.
func (h *Handler) sendStored(ctx context.Context, sopClass string, query *dataset.Dataset,
	extended []byte, out chan<- network.RetrieveItem) error {
	set, err := h.retrieveIn(ctx, sopClass, query, extended)
	if err != nil {
		return err
	}
	for _, inst := range set.instances {
		syntax, err := h.syntaxIn(set, inst)
		if err != nil {
			logf(ctx, slog.LevelWarn, "dcmstore: %s in a retrieval: %v", inst.SOPInstanceUID, err)
		}
		inst := inst
		if m, ok := set.madeIn(inst); ok {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case out <- h.madeItem(set, inst, m, syntax):
			}
			continue
		}
		if set.derive != nil {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case out <- h.derivedItem(set, inst, syntax):
			}
			continue
		}
		item := network.RetrieveItem{
			Request: network.StoreStreamRequest{
				SOPClassUID:       inst.SOPClassUID,
				SOPInstanceUID:    inst.SOPInstanceUID,
				TransferSyntaxUID: syntax,
			},
			Open: func(context.Context) (io.ReadCloser, error) { return h.store.openDataSet(inst) },
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case out <- item:
		}
	}
	return nil
}
