package dcmstore

import (
	"context"
	"log/slog"
	"slices"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/matching"
	"github.com/amrshadid/go-dicom/service"
	"github.com/amrshadid/go-dicom/tag"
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
		return &service.StatusError{Status: service.StatusQRIdentifierNotMatch, Comment: err.Error()}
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
