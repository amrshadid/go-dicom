package dcmstore

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/fileutil"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/internal/atomicfile"
	"github.com/amrshadid/go-dicom/internal/attrmatch"
	"github.com/amrshadid/go-dicom/tag"
)

// indexFileName holds the index between runs, so a restart does not have to read
// every file to answer a query.
const indexFileName = "index.json"

// Instance is one stored SOP instance and the attributes it can be queried by.
type Instance struct {
	SOPClassUID    string `json:"sopClassUID"`
	SOPInstanceUID string `json:"sopInstanceUID"`

	// TransferSyntaxUID is the transfer syntax of the instance's file, which
	// a retrieval sends its bytes in. An index written before it was kept
	// has it empty, and a retrieval then reads it from the file.
	TransferSyntaxUID string `json:"transferSyntaxUID,omitempty"`

	// Path is relative to the store's root, so the store survives being moved.
	Path string `json:"path"`

	// Keys holds the query attributes, by tag, with the VR each was stored with.
	// The VR decides which matching rule applies, so it has to be kept rather
	// than looked up: a private or non-conformant element may not have the VR the
	// dictionary expects, and matching it by the dictionary's would be wrong.
	Keys map[string]IndexedValue `json:"keys"`

	// Sequences holds the indexed sequences, by sequence tag, one map of
	// attributes per item. Only the sequences in indexedSequences are here —
	// indexing every nested attribute of every instance would put the whole data
	// set back in memory, which is what writing the files was meant to avoid.
	//
	// Omitted from the index file when empty, which is the common case: most
	// instances carry none of them.
	Sequences map[string][]map[string]IndexedValue `json:"sequences,omitempty"`
}

// IndexedValue is one indexed attribute value.
type IndexedValue struct {
	VR    string `json:"vr"`
	Value string `json:"value"`
}

// value returns an indexed attribute's value alone.
func (i *Instance) value(t tag.Tag) string {
	return i.Keys[t.String()].Value
}

// Store is an on-disk collection of DICOM instances with an index that can
// answer the hierarchical queries a C-FIND asks.
//
// It is safe for concurrent use: an SCP handles each association in its own
// goroutine, so a store behind one is written and read concurrently by
// construction.
type Store struct {
	root string

	mu        sync.RWMutex
	instances map[string]*Instance // by SOP Instance UID

	// ops is held shared by Store and Remove and exclusively by Rebuild, which
	// replaces the index with what it read from disk and so cannot have
	// either change the store under it.
	ops sync.RWMutex
	// uidLocks serialize the writers of one SOP Instance UID, so its file and
	// its index entry are always the same copy.
	uidLocks [64]sync.Mutex
	// journal serializes appends to the index journal, and guards seq, the
	// last begin record's number, and records, how many the journal holds.
	journal sync.Mutex
	seq     uint64
	records int

	// generation counts the changes to the index, and views keeps the
	// Query/Retrieve Views made of it (view.go) for the generation they
	// were made from.
	generation atomic.Uint64
	views      viewCache

	// lockFile holds the lock of the directory (lock.go) until Close, and
	// closed refuses changes after it.
	lockFile *os.File
	closed   atomic.Bool
}

// lockUID locks the writers of one SOP Instance UID and returns the unlock.
func (s *Store) lockUID(uid string) func() {
	h := fnv.New32a()
	_, _ = h.Write([]byte(uid))
	m := &s.uidLocks[h.Sum32()%uint32(len(s.uidLocks))]
	m.Lock()
	return m.Unlock
}

// Open returns the store rooted at dir, creating the directory if it does not
// exist.
//
// The index is loaded from dir if it is there. If it is missing or unreadable the
// tree is walked and the index rebuilt, so a store remains usable after the index
// is lost — losing an index should cost a slow start, not the archive.
//
// Open locks the directory (a file named .lock in it), so that one Store at a
// time keeps it: a second Open of the directory, in this process or another,
// fails with a *LockedError, which matches ErrLocked, until the first Store is
// closed or its process ends. Close the Store when done with it. The lock is
// the operating system's (flock on Unix, LockFileEx on Windows), so a process
// that crashes leaves none behind; where the standard library has no file
// lock (Plan 9, WebAssembly, AIX, Solaris), none is taken.
//
// The index is held in memory, for each instance its path and the attributes
// it is queried by, so the memory a Store uses grows with the number of
// instances it holds.
func Open(dir string) (*Store, error) {
	if dir == "" {
		return nil, fmt.Errorf("the store directory is empty")
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, fmt.Errorf("creating the store directory %q: %w", dir, err)
	}

	s := &Store{root: dir, instances: make(map[string]*Instance)}
	if err := s.lock(); err != nil {
		return nil, err
	}

	if err := s.loadIndex(); err == nil {
		return s, nil
	}

	// No usable index. Rebuild from the files themselves.
	if err := s.Rebuild(context.Background()); err != nil {
		_ = s.Close()
		return nil, fmt.Errorf("rebuilding the index for %q: %w", dir, err)
	}
	return s, nil
}

// syncDir makes the entry of a file just renamed into dir durable: a rename
// is a change to the directory, which a crash can lose after the file's own
// contents were synced, leaving the old file, or none, at the path. Windows
// cannot open a directory to sync it, and NTFS journals the rename itself,
// so it is skipped there. A failure is logged and not returned: the file is
// in place and indexed, and refusing the instance now would refuse one the
// store keeps.
func (s *Store) syncDir(ctx context.Context, dir string) {
	if runtime.GOOS == "windows" {
		return
	}
	if err := atomicfile.SyncDir(dir); err != nil {
		logf(ctx, slog.LevelWarn, "dcmstore: could not sync the directory %s after a rename: %v", dir, err)
	}
}

// Root returns the directory the store is rooted at.
func (s *Store) Root() string { return s.root }

// Count returns how many instances the store holds.
func (s *Store) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.instances)
}

// Store writes an instance and indexes it, returning what was stored.
//
// The data set must carry SOP Class UID (0008,0016) and SOP Instance UID
// (0008,0018): the first says what it is and the second names it, and a store
// cannot file an instance without either. Storing the same SOP Instance UID twice
// replaces the first, which is what a repeated C-STORE of one instance means.
func (s *Store) Store(ctx context.Context, ds *dataset.Dataset) (*Instance, error) {
	inst, err := s.store(ctx, ds)
	if err == nil {
		s.compactIfLong()
	}
	return inst, err
}

// store is Store, holding the store shared while it writes.
func (s *Store) store(ctx context.Context, ds *dataset.Dataset) (*Instance, error) {
	if ds == nil {
		return nil, fmt.Errorf("the data set is nil")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	sopClassUID := stringValue(ds, tagSOPClassUID)
	sopInstanceUID := stringValue(ds, tagSOPInstanceUID)
	if sopClassUID == "" {
		return nil, fmt.Errorf("the data set has no SOP Class UID (0008,0016)")
	}
	if sopInstanceUID == "" {
		return nil, fmt.Errorf("the data set has no SOP Instance UID (0008,0018)")
	}

	return s.put(ctx, sopClassUID, sopInstanceUID, filewriter.StorageTransferSyntax(ds), ds, func(path string) error {
		return writeInstance(path, sopClassUID, sopInstanceUID, ds)
	})
}

// put files an instance and indexes it: place puts its file at the path
// the instance belongs at, which the data set's study and series decide, and
// ds is what it is indexed by. syntax is the transfer syntax of the file.
func (s *Store) put(ctx context.Context, sopClassUID, sopInstanceUID, syntax string, ds *dataset.Dataset,
	place func(path string) error) (*Instance, error) {
	s.ops.RLock()
	defer s.ops.RUnlock()
	if s.closed.Load() {
		return nil, ErrClosed
	}
	defer s.lockUID(sopInstanceUID)()

	// The UID names a file, and it came from a peer. fileutil.InstanceFilePath
	// refuses anything that is not dotted decimal, so a UID carrying "../" cannot
	// place the file outside the store.
	dir, err := s.instanceDir(ds)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, fmt.Errorf("creating %q: %w", dir, err)
	}
	path, err := fileutil.InstanceFilePath(dir, sopInstanceUID)
	if err != nil {
		return nil, err
	}

	relative, err := filepath.Rel(s.root, path)
	if err != nil {
		return nil, fmt.Errorf("locating %q within %q: %w", path, s.root, err)
	}

	// Recorded, and synced, before the file is put in place: a crash
	// between the two is then found at the next Open, not lost. A store
	// whose journal cannot be written is refused, since it could not keep
	// that promise.
	seq, err := s.appendJournal(journalRecord{Op: recordBegin, UID: sopInstanceUID, Path: filepath.ToSlash(relative)}, true)
	if err != nil {
		return nil, err
	}
	if err := place(path); err != nil {
		return nil, err
	}
	s.syncDir(ctx, filepath.Dir(path))

	inst := &Instance{
		SOPClassUID:       sopClassUID,
		SOPInstanceUID:    sopInstanceUID,
		TransferSyntaxUID: syntax,
		Path:              filepath.ToSlash(relative),
		Keys:              indexKeys(ds),
		Sequences:         indexSequences(ds),
	}

	s.mu.Lock()
	previous := s.instances[sopInstanceUID]
	s.instances[sopInstanceUID] = inst
	s.generation.Add(1)
	s.mu.Unlock()

	// Stored again under another study or series, the instance has a new path.
	// The old file would otherwise stay, and Rebuild would find it: a removed
	// instance came back that way, as did an older copy of a replaced one.
	if previous != nil && previous.Path != inst.Path {
		old := filepath.Join(s.root, filepath.FromSlash(previous.Path))
		if err := os.Remove(old); err != nil && !os.IsNotExist(err) {
			logf(ctx, slog.LevelWarn, "dcmstore: could not remove the replaced copy %s: %v", old, err)
		}
	}

	// A put that is not recorded is not a failure to store: the instance is on
	// disk, its begin is in the journal, and the next Open indexes it from the
	// file. Reporting it would have the SCP refuse an instance it has kept.
	if _, err := s.appendJournal(journalRecord{Seq: seq, Op: recordPut, Instance: inst}, false); err != nil {
		logf(ctx, slog.LevelWarn, "dcmstore: could not record %s in the index journal; the next Open reads it from its file: %v",
			sopInstanceUID, err)
	}

	return inst, nil
}

// instanceDir returns the directory an instance belongs in, study over series, so
// that the tree mirrors the hierarchy a query walks.
//
// Both UIDs are validated as path components. An instance missing either is
// filed directly under the root rather than refused — the UIDs are type 1 for
// every composite instance, but a store that drops a non-conformant instance
// loses data an archive would have kept.
func (s *Store) instanceDir(ds *dataset.Dataset) (string, error) {
	dir := s.root

	for _, t := range []tag.Tag{tagStudyInstanceUID, tagSeriesInstanceUID} {
		value := stringValue(ds, t)
		if value == "" {
			continue
		}
		if err := fileutil.ValidateUIDForPath(value); err != nil {
			return "", fmt.Errorf("%s cannot be part of a path: %w", t.String(), err)
		}
		dir = filepath.Join(dir, value)
	}

	return dir, nil
}

// Instance returns a stored instance by its SOP Instance UID.
func (s *Store) Instance(sopInstanceUID string) (*Instance, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	inst, ok := s.instances[sopInstanceUID]
	return inst, ok
}

// Instances returns every stored instance, ordered by SOP Instance UID so that
// two calls agree.
func (s *Store) Instances() []*Instance {
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]*Instance, 0, len(s.instances))
	for _, inst := range s.instances {
		out = append(out, inst)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].SOPInstanceUID < out[j].SOPInstanceUID
	})
	return out
}

// Load reads an instance back off disk.
//
// The data set is read fresh each time rather than cached: a store holding every
// instance in memory would not survive an archive of any size, and the index is
// what makes that unnecessary.
func (s *Store) Load(ctx context.Context, inst *Instance) (*dataset.Dataset, error) {
	if inst == nil {
		return nil, fmt.Errorf("the instance is nil")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	path := filepath.Join(s.root, filepath.FromSlash(inst.Path))
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("opening %s: %w", inst.SOPInstanceUID, err)
	}
	defer func() { _ = file.Close() }()

	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(file))
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", inst.SOPInstanceUID, err)
	}

	return df.GetDataset(), nil
}

// Remove deletes an instance from the store and its index.
func (s *Store) Remove(sopInstanceUID string) error {
	err := s.remove(sopInstanceUID)
	if err == nil {
		s.compactIfLong()
	}
	return err
}

// remove is Remove, holding the store shared while it writes.
func (s *Store) remove(sopInstanceUID string) error {
	s.ops.RLock()
	defer s.ops.RUnlock()
	if s.closed.Load() {
		return ErrClosed
	}
	defer s.lockUID(sopInstanceUID)()

	inst, ok := s.Instance(sopInstanceUID)
	if !ok {
		return fmt.Errorf("no instance %q in the store", sopInstanceUID)
	}

	// Begun before the file goes, as a store is, so a crash between the
	// two is settled from the disk at the next Open.
	seq, err := s.appendJournal(journalRecord{Op: recordBegin, UID: sopInstanceUID, Path: inst.Path}, true)
	if err != nil {
		return err
	}
	path := filepath.Join(s.root, filepath.FromSlash(inst.Path))
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("removing %s: %w", path, err)
	}
	s.mu.Lock()
	delete(s.instances, sopInstanceUID)
	s.generation.Add(1)
	s.mu.Unlock()

	if _, err := s.appendJournal(journalRecord{Seq: seq, Op: recordRemove, UID: sopInstanceUID, Path: inst.Path}, false); err != nil {
		logf(context.Background(), slog.LevelWarn, "dcmstore: could not record the removal of %s; the next Open finds its file gone: %v",
			sopInstanceUID, err)
	}
	return nil
}

// Rebuild discards the index and reads it back from the files in the store.
//
// A file that cannot be read is skipped with a warning rather than failing the
// rebuild: one corrupt instance should not make the rest of an archive
// unqueryable.
func (s *Store) Rebuild(ctx context.Context) error {
	s.ops.Lock()
	defer s.ops.Unlock()
	if s.closed.Load() {
		return ErrClosed
	}

	rebuilt := make(map[string]*Instance)
	modified := make(map[string]int64) // by SOP Instance UID, for duplicates
	skipped := 0

	err := filepath.WalkDir(s.root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		// What a store interrupted mid-write leaves beside the file it was
		// replacing. Rebuild holds the store exclusively, so none is in use.
		if name := entry.Name(); strings.HasPrefix(name, ".") && strings.HasSuffix(name, ".tmp") {
			if err := os.Remove(path); err != nil {
				logf(ctx, slog.LevelWarn, "dcmstore: could not remove the interrupted write %s: %v", path, err)
			}
			return nil
		}
		if !strings.EqualFold(filepath.Ext(path), ".dcm") {
			return nil
		}

		inst, readErr := s.readInstance(path)
		if readErr != nil {
			skipped++
			logf(ctx, slog.LevelWarn, "dcmstore: skipping %s during the rebuild: %v", path, readErr)
			return nil
		}
		// Two files for one UID can only be left by a version that did not
		// remove the old copy when an instance moved. The newer is the one the
		// last C-STORE wrote.
		info, infoErr := entry.Info()
		if infoErr != nil {
			return infoErr
		}
		stamp := info.ModTime().UnixNano()
		if _, seen := rebuilt[inst.SOPInstanceUID]; seen {
			logf(ctx, slog.LevelWarn, "dcmstore: %s has more than one file; keeping the newer", inst.SOPInstanceUID)
			if stamp < modified[inst.SOPInstanceUID] {
				return nil
			}
		}
		rebuilt[inst.SOPInstanceUID] = inst
		modified[inst.SOPInstanceUID] = stamp
		return nil
	})
	if err != nil {
		return err
	}

	count := len(rebuilt)
	s.mu.Lock()
	s.instances = rebuilt
	s.generation.Add(1)
	s.mu.Unlock()

	if skipped > 0 {
		logf(ctx, slog.LevelWarn, "dcmstore: rebuilt the index of %s with %d instances, skipping %d unreadable file(s)",
			s.root, count, skipped)
	}

	return s.writeSnapshot()
}

// readInstance reads one file and derives its index entry.
func (s *Store) readInstance(path string) (*Instance, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()

	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(file))
	if err != nil {
		return nil, err
	}
	ds := df.GetDataset()

	sopClassUID := stringValue(ds, tagSOPClassUID)
	sopInstanceUID := stringValue(ds, tagSOPInstanceUID)
	if sopInstanceUID == "" {
		// Fall back to the file meta header, which carries the same UID and may
		// have survived where the data set element did not.
		if df.FileMetaInfo != nil {
			sopInstanceUID = df.FileMetaInfo.MediaStorageSOPInstanceUID
			if sopClassUID == "" {
				sopClassUID = df.FileMetaInfo.MediaStorageSOPClassUID
			}
		}
	}
	if sopInstanceUID == "" {
		return nil, fmt.Errorf("no SOP Instance UID in the data set or the file meta header")
	}

	relative, err := filepath.Rel(s.root, path)
	if err != nil {
		return nil, err
	}

	syntax := ""
	if df.FileMetaInfo != nil {
		syntax = df.FileMetaInfo.TransferSyntaxUID
	}
	return &Instance{
		SOPClassUID:       sopClassUID,
		SOPInstanceUID:    sopInstanceUID,
		TransferSyntaxUID: syntax,
		Path:              filepath.ToSlash(relative),
		Keys:              indexKeys(ds),
		Sequences:         indexSequences(ds),
	}, nil
}

// indexVersion is the form of the index file. It is raised when what the
// index holds for the same files changes, so that an index written before is
// rebuilt from the files and not read as if it were current.
//
// 2: text is UTF-8. Before, an instance indexed as it arrived held the bytes
// of whatever character set it declared (#297). That form had no version: the
// file was the instances alone, which is how it is told apart.
//
// 3: the index also holds the attributes a DICOMweb search returns: the size
// of an image, its frames, its timezone and when its procedure step began
// (#294). An index without them would answer as if no instance had any.
//
// 4: the entries of 3, and the changes since in index.log beside it. A
// version that reads 3 and not the journal would open such a store as it was
// at the last snapshot, so the version is raised to have it rebuild instead.
// A store of version 3 is read as it is and written as 4 when it is opened.
const indexVersion = 4

// indexVersionBeforeJournal is the version whose entries are those of 4,
// with no journal beside it.
const indexVersionBeforeJournal = 3

// indexFile is the index as it is written.
type indexFile struct {
	Version   int                  `json:"version"`
	Instances map[string]*Instance `json:"instances"`
}

// loadIndex reads the snapshot and replays the journal. An index of another
// version, or a journal that does not read, is an error, which Open answers
// by rebuilding.
func (s *Store) loadIndex() error {
	data, err := os.ReadFile(filepath.Join(s.root, indexFileName))
	if err != nil {
		return err
	}

	var file indexFile
	if err := json.Unmarshal(data, &file); err != nil {
		return err
	}
	if file.Version != indexVersion && file.Version != indexVersionBeforeJournal {
		return fmt.Errorf("the index is version %d and this store reads versions %d and %d",
			file.Version, indexVersionBeforeJournal, indexVersion)
	}
	loaded := file.Instances
	if loaded == nil {
		loaded = make(map[string]*Instance)
	}
	if file.Version == indexVersion {
		if err := s.replayJournal(loaded); err != nil {
			return err
		}
	}

	s.mu.Lock()
	s.instances = loaded
	s.generation.Add(1)
	s.mu.Unlock()

	// Written as 4 before anything is journaled, so that a version reading 3
	// never opens this store and misses what the journal holds.
	if file.Version == indexVersionBeforeJournal {
		if err := s.writeSnapshot(); err != nil {
			return err
		}
	}
	return nil
}

// writeInstance writes a data set as a Part 10 file.
//
// Uncompressed instances are written as Explicit VR Little Endian, whatever
// they arrived as, and compressed ones in the syntax they arrived in, which is
// the only record of their codec; filewriter.StorageTransferSyntax decides. Pixel
// data is never recompressed or decoded on the way in. Every instance was
// written as Explicit VR Little Endian once, compressed ones included, and those
// files hold fragments no reader can decode.
//
// The file is written beside its final path and renamed into place once it is
// complete, so a reader, Rebuild, or a crash never sees part of one. Writing
// into the final path truncated the previous copy first: a store killed midway
// left an empty or partial file where a good one had been.
func writeInstance(path, sopClassUID, sopInstanceUID string, ds *dataset.Dataset) error {
	// Not ending in .dcm, so Rebuild passes over one a crash leaves behind.
	// Readable by the owner alone: a stored instance holds patient data.
	file, err := atomicfile.Create(path, "."+filepath.Base(path)+".*.tmp", instanceFileMode)
	if err != nil {
		return fmt.Errorf("creating a file beside %q: %w", path, err)
	}
	defer file.Abort()
	if err := writePart10(file.File, file.Name(), sopClassUID, sopInstanceUID, ds); err != nil {
		return err
	}
	// Synced first, so the rename never puts a file in place whose contents
	// are not yet on disk.
	if err := file.Sync(); err != nil {
		return fmt.Errorf("syncing %q: %w", file.Name(), err)
	}
	if err := file.Rename(); err != nil {
		return fmt.Errorf("moving %q into place: %w", path, err)
	}
	return nil
}

// instanceFileMode is the permission a stored instance is written with:
// readable and writable by the store's owner alone, as os.CreateTemp made
// it when the store wrote through one directly.
const instanceFileMode os.FileMode = 0o600

// writePart10 writes the Part 10 file into file, which path names in an
// error, through filewriter.Write. What a data set read from a file did
// not change is kept as it was read (WriteOptions.Preserve) when the
// syntax it is stored in is the one it was read in.
//
// Store is given a data set, which holds no File Meta Information, so the
// meta is filewriter.MetaForDataset's for a data set with no file. An
// instance whose meta is to be kept as it came, AE titles and Private
// Information included, is stored through PutStream, which keeps the file
// as it was sent; the DIMSE handler stores that way (HandleCStoreStream),
// with the association's AE titles in the meta.
func writePart10(file *os.File, path, sopClassUID, sopInstanceUID string, ds *dataset.Dataset) error {
	meta := filewriter.MetaForDataset(nil, ds)
	meta.MediaStorageSOPClassUID, meta.MediaStorageSOPInstanceUID = sopClassUID, sopInstanceUID
	if err := filewriter.Write(context.Background(), file, meta, ds, filewriter.WriteOptions{Preserve: true}); err != nil {
		return fmt.Errorf("writing %q: %w", path, err)
	}
	return nil
}

// stringValue reads an element's value as the string form matching uses.
func stringValue(ds *dataset.Dataset, t tag.Tag) string {
	if ds == nil {
		return ""
	}
	elem, ok := ds.Get(t)
	if !ok {
		return ""
	}
	return elementString(elem)
}

// elementString renders an element's value as a string.
//
// Values reach a data set as []byte from a reader and as string, or a converted
// type, from code that built one by hand. Both have to read the same way here, or
// an instance stored from the network would index differently from the same
// instance read off disk. The conversion is internal/attrmatch's, which
// matching a data set directly uses too.
func elementString(elem *dataelem.DataElement) string {
	return attrmatch.ElementString(elem)
}
