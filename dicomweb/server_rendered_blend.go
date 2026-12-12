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
		return nil, err
	}
	if len(uids) == 0 {
		return nil, fmt.Errorf("series %s of study %s: %w", series, study, errNotHeld)
	}
	var out []*dataset.Dataset
	for _, uid := range uids {
		if err := b.ctx.Err(); err != nil {
			return nil, err
		}
		file, err := b.s.backend.Open(b.ctx, uid)
		if err != nil {
			return nil, err
		}
		parsed, err := readHeader(file)
		_ = file.Close()
		if err != nil {
			return nil, err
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
			return nil, err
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
		return nil, err
	}
	defer func() { _ = file.Close() }()
	parsed, err := filereader.ReadDICOMFile(filebase.NewFileReader(file))
	if err != nil {
		return nil, err
	}
	return parsed.GetDataset(), nil
}
