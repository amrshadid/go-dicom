package dcmstore

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/matching"
	"github.com/amrshadid/go-dicom/multiframe"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
)

// The models that are not Patient Root, Study Root or Patient/Study Only:
// the non-patient models (Hanging Protocol, Color Palette, the Implant
// Templates, Defined Procedure Protocol and Protocol Approval: PS3.4 Annexes
// U, X, BB, HH and II), Composite Instance Root Retrieve (Annex Y) and
// Composite Instance Retrieve Without Bulk Data (Annex Z).
//
// A non-patient C-FIND reads each stored instance of the model's storage
// classes and matches it whole, rather than through the index: these
// objects are few and small next to images, and matching what the file
// holds answers any key of the model's tables, sequences included, with no
// second index to keep in step with the files.

// skipLevel leaves Query/Retrieve Level out of the keys: the non-patient
// models have none (PS3.4 U.4.1), and one sent anyway is not a key.
func skipLevel(parent tag.Tag, elem *dataelem.DataElement) bool {
	t, _ := elem.Tag()
	return parent == 0 && t == tagQueryRetrieveLevel
}

// QueryNonPatient answers a query on a non-patient model, by C-FIND (PS3.4
// Annexes U, X, BB, HH, II) or by the Non-Patient Instance search of
// DICOMweb (PS3.18 12.6): the stored instances of the SOP classes given
// that identifier matches, each as the identifier's keys with the
// instance's values. Each instance is read and matched whole, so any
// attribute is a key, sequences included. A Query/Retrieve Level in the
// identifier is not a key. opts are matching's; their Skip is called after
// that rule. The order is the store's, by SOP Instance UID. An instance that
// cannot be read is passed over.
func (s *Store) QueryNonPatient(ctx context.Context, sopClasses []string, identifier *dataset.Dataset,
	opts matching.Options) ([]*dataset.Dataset, error) {
	var out []*dataset.Dataset
	err := s.eachNonPatient(ctx, sopClasses, identifier, opts, func(match *dataset.Dataset) error {
		out = append(out, match)
		return nil
	})
	return out, err
}

// eachNonPatient is QueryNonPatient, calling fn with each match as it is
// found.
func (s *Store) eachNonPatient(ctx context.Context, sopClasses []string, identifier *dataset.Dataset,
	opts matching.Options, fn func(*dataset.Dataset) error) error {
	if identifier == nil {
		return nil
	}
	skip := opts.Skip
	opts.Skip = func(parent tag.Tag, elem *dataelem.DataElement) bool {
		return skipLevel(parent, elem) || (skip != nil && skip(parent, elem))
	}
	id, err := matching.Compile(identifier, opts)
	if err != nil {
		return &network.StatusError{Status: network.StatusQRIdentifierNotMatch, Comment: err.Error()}
	}
	for _, inst := range s.Instances() {
		if !slices.Contains(sopClasses, inst.SOPClassUID) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		ds, err := s.Load(ctx, inst)
		if err != nil {
			logf(ctx, slog.LevelWarn, "dcmstore: skipping %s in a query: %v", inst.SOPInstanceUID, err)
			continue
		}
		if !id.MatchDataset(ds) {
			continue
		}
		answer, err := matching.Response(identifier, ds, opts)
		if err != nil {
			return err
		}
		if err := fn(answer); err != nil {
			return err
		}
	}
	return nil
}

// findNonPatient answers a C-FIND on a non-patient model whose instances
// are of the storage classes given.
func (h *Handler) findNonPatient(ctx context.Context, query *dataset.Dataset, storage []string,
	fn func(*dataset.Dataset) error) error {
	return h.store.eachNonPatient(ctx, storage, query, matching.Options{}, fn)
}

// retrievalSet is what a C-MOVE or C-GET sends: stored instances, as stored
// or each made into something else.
type retrievalSet struct {
	instances []*Instance
	// derive, when set, makes what is sent of an instance from its data
	// set, with sopInstanceUID as the SOP Instance UID of what it makes
	// when it makes a new instance.
	derive func(ds *dataset.Dataset, sopInstanceUID string) (*dataset.Dataset, error)
	// newInstance is set when what derive makes is a new instance, with a
	// new SOP Instance UID: a FRAME level retrieval.
	newInstance bool
	// syntax is the transfer syntax what derive makes is sent in, given
	// the syntax the instance is stored in.
	syntax func(stored string) string
	// view, when the retrieval is in a Query/Retrieve View, holds the
	// instances it made, by SOP Instance UID: each made when it is sent,
	// not read from a file.
	view *storeView
}

// madeIn is how to make an instance of the retrieval that a view made.
func (set *retrievalSet) madeIn(inst *Instance) (*madeInstance, bool) {
	if set.view == nil {
		return nil, false
	}
	m, ok := set.view.made[inst.SOPInstanceUID]
	return m, ok
}

// retrieveIn resolves a C-MOVE or C-GET in the Query/Retrieve View its
// identifier names, when its association agreed one (extended is the
// service-class application information agreed). A view applies to the
// Patient Root, Study Root and Patient/Study Only models.
func (h *Handler) retrieveIn(ctx context.Context, sopClass string, query *dataset.Dataset,
	extended []byte) (*retrievalSet, error) {
	if _, ok := matching.ModelOf(sopClass); !ok {
		return h.retrieve(ctx, sopClass, query)
	}
	view, err := retrieveView(ctx, extended, query)
	if err != nil || view == multiframe.DefaultView {
		if err != nil {
			return nil, err
		}
		return h.retrieve(ctx, sopClass, query)
	}
	population, err := h.store.population(ctx, view, query, network.StatusQRRefusedOutOfResourcesMove)
	if err != nil {
		return nil, err
	}
	matched, err := h.retrieval(ctx, sopClass, query, population)
	return &retrievalSet{instances: matched, view: population}, err
}

// syntaxIn is the transfer syntax an instance of a retrieval is held in.
func (h *Handler) syntaxIn(set *retrievalSet, inst *Instance) (string, error) {
	if _, ok := set.madeIn(inst); ok {
		return inst.TransferSyntaxUID, nil
	}
	return h.store.syntaxOf(inst)
}

// madeItem is the RetrieveItem of an instance a view made, made when it is
// about to be sent.
func (h *Handler) madeItem(set *retrievalSet, inst *Instance, m *madeInstance, syntax string) network.RetrieveItem {
	return network.RetrieveItem{
		Request: network.StoreStreamRequest{
			SOPClassUID:       inst.SOPClassUID,
			SOPInstanceUID:    inst.SOPInstanceUID,
			TransferSyntaxUID: syntax,
		},
		Open: func(ctx context.Context) (io.ReadCloser, error) {
			ds, err := h.store.fullDataSet(ctx, set.view, m, inst.SOPInstanceUID)
			if err != nil {
				return nil, err
			}
			b, err := network.EncodeDataset(ds, syntax)
			if err != nil {
				return nil, err
			}
			return io.NopCloser(bytes.NewReader(b)), nil
		},
	}
}

// retrieve resolves a C-MOVE or C-GET of a SOP class to what it sends.
func (h *Handler) retrieve(ctx context.Context, sopClass string, query *dataset.Dataset) (*retrievalSet, error) {
	if storage, ok := network.NonPatientStorageSOPClasses(sopClass); ok {
		instances, err := h.byInstanceUID(query, storage)
		return &retrievalSet{instances: instances}, err
	}
	switch sopClass {
	case network.CompositeInstanceRootRetrieveMoveUID, network.CompositeInstanceRootRetrieveGetUID:
		return h.instanceRoot(query)
	case network.CompositeInstanceRetrieveWithoutBulkDataUID:
		if level := levelOf(query); level != "" && level != "IMAGE" {
			return nil, identifierError("Composite Instance Retrieve Without Bulk Data has the IMAGE level alone (PS3.4 Z.6.1.1.3), not %s", level)
		}
		instances, err := h.byInstanceUID(query, nil)
		return &retrievalSet{instances: instances, syntax: withoutBulkDataSyntax,
			derive: func(ds *dataset.Dataset, _ string) (*dataset.Dataset, error) {
				return network.WithoutBulkData(ds), nil
			}}, err
	}
	matched, err := h.retrieval(ctx, sopClass, query, nil)
	return &retrievalSet{instances: matched}, err
}

// withoutBulkDataSyntax is the syntax an instance retrieved without bulk
// data is sent in: its own, or, when that encapsulates pixel data it no
// longer has, Explicit VR Little Endian.
func withoutBulkDataSyntax(stored string) string {
	if compress.IsEncapsulated(stored) {
		return network.ExplicitVRLittleEndianUID
	}
	return stored
}

// instanceRoot resolves a Composite Instance Root retrieval: IMAGE level
// names instances by SOP Instance UID, one or a list; FRAME level names one
// and a Frame Range Key, and sends the new instance of those frames (PS3.4
// Y.4.1.3.1, Y.4.2.3.1). The model has no other level (Table Y.6.1-1).
func (h *Handler) instanceRoot(query *dataset.Dataset) (*retrievalSet, error) {
	switch level := levelOf(query); level {
	case "IMAGE":
		instances, err := h.byInstanceUID(query, nil)
		return &retrievalSet{instances: instances}, err
	case "FRAME":
		if n := len(instanceUIDs(query)); n != 1 {
			return nil, identifierError("a FRAME level retrieval names one SOP Instance UID (PS3.4 Y.4.2.2.1), not %d", n)
		}
		frames, err := multiframe.FrameRangeOf(query)
		if err != nil {
			return nil, identifierError("%v", err)
		}
		instances, err := h.byInstanceUID(query, nil)
		return &retrievalSet{instances: instances, newInstance: true,
			syntax: func(stored string) string { return stored },
			derive: func(ds *dataset.Dataset, sopInstanceUID string) (*dataset.Dataset, error) {
				return multiframe.ExtractFrames(ds, frames, multiframe.Options{SOPInstanceUID: sopInstanceUID})
			}}, err
	default:
		return nil, identifierError("Composite Instance Root Retrieve has the levels IMAGE and FRAME (PS3.4 Table Y.6.1-1), not %q", level)
	}
}

// byInstanceUID returns the stored instances an identifier names by SOP
// Instance UID, those of the storage classes given when there are any. One
// the store does not hold is not an error: it is not sent.
func (h *Handler) byInstanceUID(query *dataset.Dataset, storage []string) ([]*Instance, error) {
	uids := instanceUIDs(query)
	if len(uids) == 0 {
		return nil, identifierError("the identifier names no SOP Instance UID, the unique key of this model")
	}
	var out []*Instance
	seen := map[string]bool{}
	for _, u := range uids {
		inst, ok := h.store.Instance(u)
		if !ok || seen[u] || (storage != nil && !slices.Contains(storage, inst.SOPClassUID)) {
			continue
		}
		seen[u] = true
		out = append(out, inst)
	}
	return out, nil
}

// instanceUIDs are the SOP Instance UIDs of an identifier.
func instanceUIDs(query *dataset.Dataset) []string {
	var out []string
	for _, v := range strings.Split(stringValue(query, tagSOPInstanceUID), `\`) {
		if v = strings.TrimSpace(strings.TrimRight(v, "\x00")); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// levelOf is the Query/Retrieve Level of an identifier, or "".
func levelOf(query *dataset.Dataset) string {
	return strings.ToUpper(strings.TrimSpace(stringValue(query, tagQueryRetrieveLevel)))
}

// identifierError is A900, Identifier does not match SOP Class, with a
// comment that says why.
func identifierError(format string, args ...any) error {
	return &network.StatusError{Status: network.StatusQRIdentifierNotMatch, Comment: fmt.Sprintf(format, args...)}
}

// load reads what a retrieval sends of one instance.
func (h *Handler) load(ctx context.Context, set *retrievalSet, inst *Instance) (*dataset.Dataset, error) {
	if m, ok := set.madeIn(inst); ok {
		return h.store.fullDataSet(ctx, set.view, m, inst.SOPInstanceUID)
	}
	ds, err := h.store.Load(ctx, inst)
	if err != nil || set.derive == nil {
		return ds, err
	}
	newUID := inst.SOPInstanceUID
	if set.newInstance {
		newUID = uid.Generate()
	}
	return set.derive(ds, newUID)
}

// derivedItem is the RetrieveItem of what a retrieval makes of an instance:
// it is made when it is about to be sent, so a failure fails its
// sub-operation alone, and is counted (PS3.4 Y.4.1.3.1).
func (h *Handler) derivedItem(set *retrievalSet, inst *Instance, stored string) network.RetrieveItem {
	newUID := inst.SOPInstanceUID
	if set.newInstance {
		newUID = uid.Generate()
	}
	syntax := set.syntax(stored)
	return network.RetrieveItem{
		Request: network.StoreStreamRequest{
			SOPClassUID:       inst.SOPClassUID,
			SOPInstanceUID:    newUID,
			TransferSyntaxUID: syntax,
		},
		Open: func(ctx context.Context) (io.ReadCloser, error) {
			ds, err := h.store.Load(ctx, inst)
			if err != nil {
				return nil, err
			}
			out, err := set.derive(ds, newUID)
			if err != nil {
				return nil, err
			}
			b, err := network.EncodeDataset(out, syntax)
			if err != nil {
				return nil, err
			}
			return io.NopCloser(bytes.NewReader(b)), nil
		},
	}
}
