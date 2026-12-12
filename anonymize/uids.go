package anonymize

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/amrshadid/go-dicom/uid"
)

// UIDMapper gives the UID that replaces an original one, which PS3.15 E.1.1
// asks to be "internally consistent within a set of instances": the same
// original must always get the same replacement, and two originals never
// one replacement.
//
// MapUID is given one UID, without padding, never a list: an Anonymizer
// splits a value of several UIDs at the backslash and maps each. An error
// stops the de-identification of the data set; the original is never kept
// in its place.
//
// The package has two: [UIDMap], random UIDs kept in a map, and
// [NewKeyedUIDs], UIDs derived from a secret key. A caller whose mapping
// lives in a database implements it there.
type UIDMapper interface {
	MapUID(original string) (string, error)
}

// UIDMap is a [UIDMapper] that gives each original a new random UID
// ([uid.Generate]) and keeps the pair, so the original gets it again. It is
// what an Anonymizer uses unless [Config] names another mapper, and what it
// has always done. The zero value is ready to use, and a UIDMap is safe for
// concurrent use; one map given to several Anonymizers keeps them
// consistent with one another.
//
// The map is the link from the de-identified data back to the original: a
// caller that keeps it with [UIDMap.Save] keeps that link, and should keep
// it apart from the data.
type UIDMap struct {
	mu sync.Mutex
	m  map[string]string
}

// NewRandomUIDMap returns an empty [UIDMap].
func NewRandomUIDMap() *UIDMap {
	return &UIDMap{m: make(map[string]string)}
}

// MapUID returns the UID original was given, and gives it a new random one
// the first time. It is an error for original to be empty.
func (m *UIDMap) MapUID(original string) (string, error) {
	if original == "" {
		return "", errors.New("anonymize: an empty UID has no replacement")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if replacement, ok := m.m[original]; ok {
		return replacement, nil
	}
	if m.m == nil {
		m.m = make(map[string]string)
	}
	// A UID under the UUID-derived arc, with nothing taken from the original.
	// Keeping the original's first three components as a "root" kept every
	// UID of three components or fewer whole, 2.25 ones included, so the
	// original could be read off its replacement (#211).
	replacement := uid.Generate()
	m.m[original] = replacement
	return replacement, nil
}

// Seed adds pairs of original and replacement UIDs to the map, so that
// those originals get those replacements: the UIDs an earlier run gave, to
// keep a study that arrives in parts in one study.
//
// It refuses, and adds none of the pairs, when an original is empty or
// holds a backslash, when a replacement is not a valid UID (PS3.5 9.1),
// when two originals would share a replacement, or when an original the map
// already holds would get another one. A pair the map already holds is not
// a conflict. The originals are not checked further: they are whatever the
// files held, valid or not.
func (m *UIDMap) Seed(pairs map[string]string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	given := make(map[string]string, len(m.m)+len(pairs)) // replacement -> original
	for original, replacement := range m.m {
		given[replacement] = original
	}
	for original, replacement := range pairs {
		if original == "" || strings.Contains(original, `\`) {
			return fmt.Errorf("anonymize: seeding the UID map: %q is not one original UID", original)
		}
		if !uid.New(replacement).IsValid() {
			return fmt.Errorf("anonymize: seeding the UID map: %q, the replacement for %s, is not a valid UID", replacement, original)
		}
		if held, ok := m.m[original]; ok && held != replacement {
			return fmt.Errorf("anonymize: seeding the UID map: %s is already mapped to %s, not %s", original, held, replacement)
		}
		if other, ok := given[replacement]; ok && other != original {
			return fmt.Errorf("anonymize: seeding the UID map: %s would replace both %s and %s", replacement, other, original)
		}
		given[replacement] = original
	}
	if m.m == nil {
		m.m = make(map[string]string, len(pairs))
	}
	for original, replacement := range pairs {
		m.m[original] = replacement
	}
	return nil
}

// Load seeds the map ([UIDMap.Seed]) from a JSON object of original UIDs to
// replacements, the form [UIDMap.Save] and the command line's -uid-map
// write. It reads r to its end; anything after the object is an error.
func (m *UIDMap) Load(r io.Reader) error {
	dec := json.NewDecoder(r)
	var pairs map[string]string
	if err := dec.Decode(&pairs); err != nil {
		return fmt.Errorf("anonymize: reading the UID map: %w", err)
	}
	if pairs == nil {
		return errors.New("anonymize: reading the UID map: it is not an object of original UIDs to replacements")
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("anonymize: reading the UID map: more follows the object")
	}
	return m.Seed(pairs)
}

// Save writes the map to w as a JSON object of original UIDs to
// replacements, sorted by original, indented by two spaces and ended by a
// newline: the form [UIDMap.Load] reads.
func (m *UIDMap) Save(w io.Writer) error {
	data, err := json.MarshalIndent(m.mapping(), "", "  ")
	if err != nil {
		return err
	}
	_, err = w.Write(append(data, '\n'))
	return err
}

// mapping returns a copy of the pairs.
func (m *UIDMap) mapping() map[string]string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]string, len(m.m))
	for k, v := range m.m {
		out[k] = v
	}
	return out
}

// reset forgets every pair.
func (m *UIDMap) reset() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.m = make(map[string]string)
}

// minUIDKeyLength is the shortest key [NewKeyedUIDs] takes: 128 bits, which
// nobody guesses.
const minUIDKeyLength = 16

// keyedUIDs derives each replacement from a secret key and the original.
type keyedUIDs struct {
	key []byte
}

// NewKeyedUIDs returns a [UIDMapper] that derives each replacement from key
// and the original UID, and keeps nothing: the same key gives the same UID
// for an original in every run and every process, so the parts of a study
// de-identified apart stay one study with no map shared between them.
//
// The replacement is 2.25 and the decimal integer of an RFC 9562 version 8
// UUID ([uid.FromHash]) whose bytes are the first 16 of
// HMAC-SHA256(key, "go-dicom/uid\x00" + original). Without the key, finding
// the original of a replacement means breaking HMAC; a hash without a key,
// which PS3.15 E.1.1 says to avoid, could be undone by hashing every likely
// original. Anyone with the key can map a known original UID to its
// replacement, so it is as secret as a UID map: keep it apart from the data.
// A new key gives every original a new UID.
//
// The key must be at least 16 bytes long. It is copied.
func NewKeyedUIDs(key []byte) (UIDMapper, error) {
	if len(key) < minUIDKeyLength {
		return nil, fmt.Errorf("anonymize: a UID key must be at least %d bytes long, not %d", minUIDKeyLength, len(key))
	}
	return &keyedUIDs{key: append([]byte(nil), key...)}, nil
}

// MapUID returns the UID derived from the key and original. It is an error
// for original to be empty.
func (k *keyedUIDs) MapUID(original string) (string, error) {
	if original == "" {
		return "", errors.New("anonymize: an empty UID has no replacement")
	}
	return uid.FromHash(keyedMAC(k.key, "go-dicom/uid", original)), nil
}

// keyedMAC is HMAC-SHA256(key, domain + "\x00" + value), the one derivation
// the keyed UIDs and the keyed pseudonyms ([Pseudonym]) share. The domain
// keeps what one derives from ever being what the other derives.
func keyedMAC(key []byte, domain, value string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(domain))
	mac.Write([]byte{0})
	mac.Write([]byte(value))
	return mac.Sum(nil)
}

// uidMapper returns the mapper cfg names, or a new random map, and the map
// GetUIDMapping, ResetUIDMapping and SeedUIDMapping work on, if the mapper
// is one.
func (cfg Config) uidMapper() (UIDMapper, *UIDMap) {
	switch m := cfg.UIDs.(type) {
	case nil:
	case *UIDMap:
		if m != nil {
			return m, m
		}
	default:
		return m, nil
	}
	m := NewRandomUIDMap()
	return m, m
}

// remapUIDs returns value with each of its UIDs replaced by the mapper.
// value may hold several, separated by backslashes (PS3.5 6.4); each is
// mapped alone, so a list keeps its multiplicity and each value is the UID
// the instance it names was given. An empty value stays empty.
func (a *Anonymizer) remapUIDs(value string) (string, error) {
	values := strings.Split(value, `\`)
	for i, v := range values {
		v = strings.Trim(v, "\x00 ")
		if v == "" {
			values[i] = ""
			continue
		}
		replacement, err := a.uids.MapUID(v)
		if err != nil {
			return "", err
		}
		values[i] = replacement
	}
	return strings.Join(values, `\`), nil
}

// registeredUIDs reports whether every UID of a value is one the standard
// registers (PS3.6 Annex A).
func registeredUIDs(value string) bool {
	for _, v := range strings.Split(value, `\`) {
		if v = strings.Trim(v, "\x00 "); v != "" && uid.GetUIDInfo(v) == nil {
			return false
		}
	}
	return true
}

// SeedUIDMapping seeds the map the Anonymizer keeps its UIDs in, as
// [UIDMap.Seed] does. It is an error when the Anonymizer's mapper is not a
// [UIDMap], such as one from [NewKeyedUIDs], which has no map to seed.
func (a *Anonymizer) SeedUIDMapping(pairs map[string]string) error {
	if a.uidMap == nil {
		return errors.New("anonymize: the Anonymizer's UIDs are not kept in a map, so it cannot be seeded")
	}
	return a.uidMap.Seed(pairs)
}
