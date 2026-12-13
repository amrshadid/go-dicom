package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/atomicfile"
	"github.com/amrshadid/go-dicom/valuerep"
)

// UPSMemoryStore is a UPSStore and UPSQueryStore held in memory: enough for
// a single-process SCP and for tests. Its steps are lost when the process
// ends. It is safe for concurrent use, and keeps copies, so a step given to
// it or taken from it can be changed without changing what it holds.
type UPSMemoryStore struct {
	mu    sync.RWMutex
	steps map[string]*UPSStep
	order []string
}

// NewUPSMemoryStore returns an empty in-memory UPS store.
func NewUPSMemoryStore() *UPSMemoryStore {
	return &UPSMemoryStore{steps: make(map[string]*UPSStep)}
}

// FindUPS returns a copy of the step.
func (m *UPSMemoryStore) FindUPS(_ context.Context, sopInstanceUID string) (*UPSStep, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	step, ok := m.steps[sopInstanceUID]
	if !ok {
		return nil, false, nil
	}
	return copyUPSStep(step), true, nil
}

// CreateUPS stores a copy of a new step. A step already held is an error.
func (m *UPSMemoryStore) CreateUPS(_ context.Context, step *UPSStep) error {
	if step == nil {
		return errors.New("ups store: the step is nil")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.steps[step.SOPInstanceUID]; ok {
		return fmt.Errorf("ups store: step %s already exists", step.SOPInstanceUID)
	}
	m.steps[step.SOPInstanceUID] = copyUPSStep(step)
	m.order = append(m.order, step.SOPInstanceUID)
	return nil
}

// UpdateUPS replaces a step with a copy of step. A step not held is an error.
func (m *UPSMemoryStore) UpdateUPS(_ context.Context, step *UPSStep) error {
	if step == nil {
		return errors.New("ups store: the step is nil")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.steps[step.SOPInstanceUID]; !ok {
		return fmt.Errorf("ups store: no step %s", step.SOPInstanceUID)
	}
	m.steps[step.SOPInstanceUID] = copyUPSStep(step)
	return nil
}

// EachUPS calls fn with a copy of every step, in the order they were
// created.
func (m *UPSMemoryStore) EachUPS(ctx context.Context, fn func(*UPSStep) bool) error {
	m.mu.RLock()
	steps := make([]*UPSStep, 0, len(m.order))
	for _, uid := range m.order {
		steps = append(steps, m.steps[uid])
	}
	m.mu.RUnlock()
	for _, step := range steps {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !fn(copyUPSStep(step)) {
			return nil
		}
	}
	return nil
}

// copyUPSStep copies a step and its attributes.
func copyUPSStep(step *UPSStep) *UPSStep {
	copied := *step
	if step.Attributes != nil {
		copied.Attributes = step.Attributes.Clone()
	}
	return &copied
}

// UPSFileStore is a UPSStore and UPSQueryStore that keeps each step in a
// file of its own in a directory, so steps outlive the process: the file is
// named for the step's SOP Instance UID with ".json", holds its state, its
// Transaction UID and its attributes in the DICOM JSON model (PS3.18 F.2),
// and is replaced whole by an atomic rename on each update. It is safe for
// concurrent use within one process; two processes must not share a
// directory.
type UPSFileStore struct {
	dir string
	mu  sync.RWMutex
}

// upsFile is the content of one step's file.
type upsFile struct {
	SOPInstanceUID string                              `json:"sopInstanceUID"`
	State          UPSState                            `json:"state"`
	TransactionUID string                              `json:"transactionUID,omitempty"`
	Attributes     map[string]dataset.DICOMJSONElement `json:"attributes"`
}

// NewUPSFileStore returns a store over dir, creating it if it does not
// exist. Steps already there are kept.
func NewUPSFileStore(dir string) (*UPSFileStore, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, fmt.Errorf("ups store: %w", err)
	}
	return &UPSFileStore{dir: dir}, nil
}

// path is the file of step uid. A SOP Instance UID is digits and dots
// (PS3.5 9.1), so a valid one names a file in the directory and nowhere
// else; anything else is refused.
func (f *UPSFileStore) path(uid string) (string, error) {
	if err := valuerep.ValidateUID(uid); err != nil {
		return "", fmt.Errorf("ups store: %q is not a SOP Instance UID: %w", uid, err)
	}
	return filepath.Join(f.dir, uid+".json"), nil
}

// FindUPS reads the step's file.
func (f *UPSFileStore) FindUPS(_ context.Context, sopInstanceUID string) (*UPSStep, bool, error) {
	path, err := f.path(sopInstanceUID)
	if err != nil {
		// No step can have such a UID, so none is found.
		return nil, false, nil //nolint:nilerr // an invalid UID names no step
	}
	f.mu.RLock()
	defer f.mu.RUnlock()
	step, err := readUPSFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return step, true, nil
}

// CreateUPS writes a new step's file. A step already there is an error.
func (f *UPSFileStore) CreateUPS(ctx context.Context, step *UPSStep) error {
	if step == nil {
		return errors.New("ups store: the step is nil")
	}
	path, err := f.path(step.SOPInstanceUID)
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("ups store: step %s already exists", step.SOPInstanceUID)
	}
	return writeUPSFile(ctx, path, step)
}

// UpdateUPS replaces a step's file. A step not there is an error.
func (f *UPSFileStore) UpdateUPS(ctx context.Context, step *UPSStep) error {
	if step == nil {
		return errors.New("ups store: the step is nil")
	}
	path, err := f.path(step.SOPInstanceUID)
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("ups store: no step %s: %w", step.SOPInstanceUID, err)
	}
	return writeUPSFile(ctx, path, step)
}

// EachUPS calls fn with every step, in the order of their SOP Instance UIDs.
// A file that cannot be read is an error, and ends the listing.
func (f *UPSFileStore) EachUPS(ctx context.Context, fn func(*UPSStep) bool) error {
	f.mu.RLock()
	entries, err := os.ReadDir(f.dir)
	f.mu.RUnlock()
	if err != nil {
		return fmt.Errorf("ups store: %w", err)
	}
	var uids []string
	for _, entry := range entries {
		uid, ok := strings.CutSuffix(entry.Name(), ".json")
		if !ok || entry.IsDir() || valuerep.ValidateUID(uid) != nil {
			continue
		}
		uids = append(uids, uid)
	}
	sort.Strings(uids)
	for _, uid := range uids {
		if err := ctx.Err(); err != nil {
			return err
		}
		step, found, err := f.FindUPS(ctx, uid)
		if err != nil {
			return err
		}
		if found && !fn(step) {
			return nil
		}
	}
	return nil
}

// readUPSFile reads one step's file.
func readUPSFile(path string) (*UPSStep, error) {
	data, err := os.ReadFile(path) //nolint:gosec // the path is a validated UID in the store's directory
	if err != nil {
		return nil, err
	}
	var file upsFile
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("ups store: %s: %w", filepath.Base(path), err)
	}
	attrs := dataset.NewDataset()
	if err := attrs.FromDICOMJSON(file.Attributes); err != nil {
		return nil, fmt.Errorf("ups store: %s: %w", filepath.Base(path), err)
	}
	return &UPSStep{
		SOPInstanceUID: file.SOPInstanceUID,
		State:          file.State,
		TransactionUID: file.TransactionUID,
		Attributes:     attrs,
	}, nil
}

// writeUPSFile writes one step's file whole, by an atomic rename.
func writeUPSFile(ctx context.Context, path string, step *UPSStep) error {
	file := upsFile{SOPInstanceUID: step.SOPInstanceUID, State: step.State, TransactionUID: step.TransactionUID,
		Attributes: map[string]dataset.DICOMJSONElement{}}
	if step.Attributes != nil {
		attrs, err := step.Attributes.ToDICOMJSON()
		if err != nil {
			return fmt.Errorf("ups store: step %s: %w", step.SOPInstanceUID, err)
		}
		file.Attributes = attrs
	}
	data, err := json.Marshal(file)
	if err != nil {
		return fmt.Errorf("ups store: step %s: %w", step.SOPInstanceUID, err)
	}
	return atomicfile.Write(ctx, path, ".ups-*", 0o640, func(out *os.File) error {
		_, err := out.Write(data)
		return err
	})
}
