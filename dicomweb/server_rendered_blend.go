package dicomweb

import (
	"context"
	"errors"
	"fmt"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/pstate"
)

// errNotHeld is a series or instance a blending state names that the
// server does not hold: the state is then answered with 501, as one this
// server cannot draw.
var errNotHeld = errors.New("the server does not hold it")

// archiveFailure is an error of the backend met while a blend reads its
// series: the archive's fault, answered with 500, not the state's.
type archiveFailure struct{ err error }

func (a *archiveFailure) Error() string { return a.err.Error() }
func (a *archiveFailure) Unwrap() error { return a.err }

// failed marks an error of the backend as the archive's.
func failed(err error) error {
	if err == nil {
		return nil
	}
	return &archiveFailure{err}
}

// blending says whether the state is one pstate.RenderBlend draws.
func blending(state *pstate.PresentationState) bool {
	return state.Kind == pstate.Blending || state.Kind == pstate.AdvancedBlending
}

// blendStore gives pstate.RenderBlend the series and registrations a
// blending state names, from the backend, as it asks for them: a series as
// headers read without their bulk data, an instance whole.
type blendStore struct {
	s   *Server
	ctx context.Context
}

func (b *blendStore) Series(study, series string) ([]*dataset.Dataset, error) {
	uids, err := b.s.backend.Locate(b.ctx, study, series, "")
	if err != nil {
		return nil, failed(err)
	}
	if len(uids) == 0 {
		return nil, fmt.Errorf("series %s of study %s: %w", series, study, errNotHeld)
	}
	// Each instance's header is read for the geometry, so a series is
	// held to the parts a rendered response may have before any is opened.
	if len(uids) > b.s.renderFrames {
		return nil, b.s.tooMany("series a blending state names")
	}
	var out []*dataset.Dataset
	for _, uid := range uids {
		if err := b.ctx.Err(); err != nil {
			return nil, failed(err)
		}
		file, err := b.s.backend.Open(b.ctx, uid)
		if err != nil {
			return nil, failed(err)
		}
		parsed, err := readHeader(file)
		_ = file.Close()
		if err != nil {
			return nil, failed(err)
		}
		// Only the series asked for, whatever else Locate names.
		if attrs := parsed.GetDataset(); attrs.TextOrEmpty(tagSeriesInstanceUID) == series {
			out = append(out, attrs)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("series %s of study %s: %w", series, study, errNotHeld)
	}
	return out, nil
}

func (b *blendStore) Instance(study, series, uid string) (*dataset.Dataset, error) {
	if study != "" {
		uids, err := b.s.backend.Locate(b.ctx, study, series, uid)
		if err != nil {
			return nil, failed(err)
		}
		if len(uids) == 0 {
			return nil, fmt.Errorf("instance %s: %w", uid, errNotHeld)
		}
	}
	// A Spatial Registration is named by its SOP Instance UID alone, so it
	// is asked of the backend by that.
	file, err := b.s.backend.Open(b.ctx, uid)
	if err != nil {
		if study == "" {
			return nil, fmt.Errorf("instance %s: %w (%v)", uid, errNotHeld, err)
		}
		return nil, failed(err)
	}
	defer func() { _ = file.Close() }()
	parsed, err := filereader.ReadDICOMFile(filebase.NewFileReader(file))
	if err != nil {
		return nil, failed(err)
	}
	return parsed.GetDataset(), nil
}
