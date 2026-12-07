package tag

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
)

// PrivateEntry is a private attribute added to the dictionary at run time.
//
// A private attribute is named by its odd group, the private creator that
// reserves a block of that group, and its element within the block: the low
// byte of the tag once the block is chosen (PS3.5 7.8.1). The block itself is
// the file's choice, so it is not part of the entry: (0019,1002) and
// (0019,4302) are the same attribute when the creators of blocks 0x10 and
// 0x43 are the same.
type PrivateEntry struct {
	// Creator is the private creator's value, compared as written without
	// its trailing padding.
	Creator string
	// Group is the odd group of the data element.
	Group uint16
	// Element is the element within the creator's block, xx of (gggg,10xx).
	Element uint8
	// VR is the value representation, such as "LO" or "OB or OW".
	VR string
	// VM is the value multiplicity, such as "1" or "1-n".
	VM string
	// Name and Keyword describe the attribute.
	Name    string
	Keyword string
	// Retired marks an attribute the vendor no longer writes.
	Retired bool
	// Safe marks an attribute known not to identify the patient, which the
	// Retain Safe Private Option keeps alongside those PS3.15 Table E.3.10-1
	// lists (PS3.15 E.3.10 lets a de-identifier keep the private attributes
	// it knows to be safe, as a conformance statement may describe them).
	Safe bool
}

// overlay is what has been registered at run time, over the generated
// tables. A snapshot is never changed once published: a writer copies,
// changes the copy and swaps the pointer, so a reader does one atomic load
// and reads maps nobody writes.
type overlay struct {
	// private is the registered private entries by creator, each keyed by
	// its tag in block 0x10, as the generated table keys them.
	private map[string]map[uint32]PrivateEntry
	// public is the registered public entries by tag.
	public map[uint32]*TagInfo
	// keywords is the registered public entries by keyword.
	keywords map[string]uint32
	// vendors is the sorted union of the generated table's creators and the
	// registered ones.
	vendors []string
	// added counts the registered private entries the generated table does
	// not have.
	added int
	// copiedCreators lists, while a writer builds the snapshot, the
	// creators whose maps it has copied and may change. Nil once published.
	copiedCreators map[string]bool
}

var (
	// registry is the current snapshot, nil until something is registered,
	// so a program that registers nothing pays one atomic load and a nil
	// check per lookup.
	registry atomic.Pointer[overlay]
	// registryWriters serializes writers. Readers never take it.
	registryWriters sync.Mutex
)

// RegisterPrivate adds private attributes to the dictionary, or replaces
// those already there for the same creator, group and element, the
// generated table's included: one registers an entry to be used.
//
// The entries are used from then on by every lookup that knows the private
// creator: the VR of a private element read from an Implicit VR data set,
// the names the go-dicom command shows, and, for an entry marked Safe, the
// anonymizer's Retain Safe Private Option. A data set read before keeps the
// VRs it was given.
//
// Either every entry is added or, when one is not valid, none is and the
// error names it. A valid entry has a creator, an odd group (PS3.5 7.8) and
// a VR. Groups 0001 to 0007 are accepted although PS3.5 7.8.1 keeps them
// from new data: ACR-NEMA era files use them, and DCMTK's private.dic
// describes them.
//
// RegisterPrivate is safe to call from several goroutines, and while others
// look tags up.
func RegisterPrivate(entries ...PrivateEntry) error {
	prepared := make([]PrivateEntry, len(entries))
	for i, e := range entries {
		e.Creator = trimCreator(e.Creator)
		if err := checkPrivateEntry(e); err != nil {
			return fmt.Errorf("private entry %d: %w", i, err)
		}
		prepared[i] = e
	}
	update(func(o *overlay) {
		for _, e := range prepared {
			o.putPrivate(e)
		}
	})
	return nil
}

// ErrInEdition is returned by RegisterPublic for an entry whose tag the
// built-in edition of PS3.6 already defines.
var ErrInEdition = errors.New("the tag is in the built-in edition of PS3.6")

// RegisterPublic adds public attributes to the dictionary: attributes of an
// edition of PS3.6 newer than the built-in one, or a site's own.
//
// A tag the built-in edition already defines, directly or through a
// repeating group, is refused with ErrInEdition and nothing is registered;
// use OverridePublic to replace an entry of the standard. A tag registered
// before is replaced. Either every entry is added or none is.
//
// The entries are used from then on by every lookup: Tag.GetInfo, GetVR,
// GetName and the others, and GlobalDictionary().GetByKeyword.
func RegisterPublic(entries ...TagInfo) error {
	return registerPublic(entries, false)
}

// OverridePublic is RegisterPublic for entries that replace the built-in
// edition's: a tag the edition defines is not refused, and the entry is
// returned in place of the standard's from then on.
func OverridePublic(entries ...TagInfo) error {
	return registerPublic(entries, true)
}

func registerPublic(entries []TagInfo, override bool) error {
	for i, e := range entries {
		t := Tag(e.Tag)
		if t.IsPrivate() {
			return fmt.Errorf("public entry %d: %s is a private tag; register it with RegisterPrivate", i, t)
		}
		if !validDictionaryVR(e.VR) {
			return fmt.Errorf("public entry %d: %s: VR %q is not a value representation", i, t, e.VR)
		}
		if !override && builtinEntry(t) != nil {
			return fmt.Errorf("public entry %d: %s: %w", i, t, ErrInEdition)
		}
	}
	update(func(o *overlay) {
		for _, e := range entries {
			info := e
			if old, ok := o.public[info.Tag]; ok && old.Keyword != "" && o.keywords[old.Keyword] == info.Tag {
				delete(o.keywords, old.Keyword)
			}
			o.public[info.Tag] = &info
			if info.Keyword != "" {
				o.keywords[info.Keyword] = info.Tag
			}
		}
	})
	return nil
}

// RegisteredPrivate returns the entry RegisterPrivate (or LoadDictionary)
// added for a private attribute, named by its creator, group and element
// within the block, and false when none was. It does not consult the
// built-in table; Tag.GetPrivateTagInfo and LookupPrivateVR consult both.
func RegisteredPrivate(creator string, group uint16, element uint8) (PrivateEntry, bool) {
	if o := registry.Load(); o != nil {
		return o.registered(creator, group, element)
	}
	return PrivateEntry{}, false
}

// LookupPrivateVR returns the VR the dictionary gives a private attribute,
// named by its creator, its group and its element within the creator's
// block (PS3.5 7.8.1): a registered entry's, else the built-in table's.
// registered reports which, and found is false when neither has the
// attribute. Tag.GetPrivateTagInfo gives the whole entry.
//
// It is the lookup that settles the VR of every private element of an
// Implicit VR data set, so it returns no more than that: the entry by
// pointer cost an allocation, and by value a copy of the whole of it, each
// time.
func LookupPrivateVR(creator string, group uint16, element uint8) (vr string, registered, found bool) {
	creator = trimCreator(creator)
	key := privateBlockKey(group, element)
	if o := registry.Load(); o != nil {
		if e, ok := o.private[creator][key]; ok {
			return e.VR, true, true
		}
	}
	info, ok := privateDictionary[creator][key]
	return info.VR, false, ok
}

// trimCreator is a private creator's value without its padding: the
// trailing spaces of an LO value (PS3.5 6.2), and the NULs some writers pad
// with instead.
//
// A loop rather than strings.TrimRight, whose cutset is compiled on every
// call: on the path that settles the VR of every private element of an
// Implicit VR data set that was most of the time spent.
func trimCreator(s string) string {
	n := len(s)
	for n > 0 && (s[n-1] == ' ' || s[n-1] == 0) {
		n--
	}
	return s[:n]
}

// registered is RegisteredPrivate's lookup in a snapshot.
func (o *overlay) registered(creator string, group uint16, element uint8) (PrivateEntry, bool) {
	e, ok := o.private[trimCreator(creator)][privateBlockKey(group, element)]
	return e, ok
}

// privateInfo is Tag.GetPrivateTagInfo with something registered: the
// registered entry, else the generated table's.
func (o *overlay) privateInfo(vendorName string, key uint32) *TagInfo {
	if e, found := o.private[vendorName][key]; found {
		info := e.info()
		return &info
	}
	if info, found := privateDictionary[vendorName][key]; found {
		return &info
	}
	return nil
}

// update applies change to a copy of the current snapshot and publishes the
// copy.
func update(change func(*overlay)) {
	registryWriters.Lock()
	defer registryWriters.Unlock()

	next := &overlay{
		private:  map[string]map[uint32]PrivateEntry{},
		public:   map[uint32]*TagInfo{},
		keywords: map[string]uint32{},
	}
	if cur := registry.Load(); cur != nil {
		// The creators' maps are shared until a writer changes one, which
		// putPrivate copies first.
		for creator, entries := range cur.private {
			next.private[creator] = entries
		}
		for t, info := range cur.public {
			next.public[t] = info
		}
		for k, t := range cur.keywords {
			next.keywords[k] = t
		}
		next.added = cur.added
	}
	next.copiedCreators = map[string]bool{}
	change(next)
	next.copiedCreators = nil

	vendors := slices.Clone(builtinVendors())
	for creator := range next.private {
		if _, builtin := privateDictionary[creator]; !builtin {
			vendors = append(vendors, creator)
		}
	}
	sort.Strings(vendors)
	next.vendors = vendors
	registry.Store(next)
}

// putPrivate adds or replaces one private entry in a snapshot being built.
func (o *overlay) putPrivate(e PrivateEntry) {
	key := privateBlockKey(e.Group, e.Element)
	entries := o.private[e.Creator]
	if !o.copiedCreators[e.Creator] {
		fresh := make(map[uint32]PrivateEntry, len(entries)+1)
		for k, v := range entries {
			fresh[k] = v
		}
		entries = fresh
		o.private[e.Creator] = entries
		o.copiedCreators[e.Creator] = true
	}
	if _, replaced := entries[key]; !replaced {
		if _, builtin := privateDictionary[e.Creator][key]; !builtin {
			o.added++
		}
	}
	entries[key] = e
}

// privateBlockKey is a private attribute's tag in block 0x10, the form both
// the generated table and the registry key it by.
func privateBlockKey(group uint16, element uint8) uint32 {
	return uint32(New(group, 0x1000|uint16(element)))
}

// info is a registered private entry as the TagInfo of its tag in block
// 0x10.
func (e PrivateEntry) info() TagInfo {
	return TagInfo{
		Tag: privateBlockKey(e.Group, e.Element), VR: e.VR, VM: e.VM,
		Name: e.Name, Retired: e.Retired, Keyword: e.Keyword,
	}
}

// checkPrivateEntry reports what makes an entry unfit to register.
func checkPrivateEntry(e PrivateEntry) error {
	switch {
	case e.Creator == "":
		return errors.New("no private creator")
	case e.Group%2 == 0:
		return fmt.Errorf("group %04X is not odd, so not private (PS3.5 7.8)", e.Group)
	case !validDictionaryVR(e.VR):
		return fmt.Errorf("(%04X,\"%s\",%02X): VR %q is not a value representation", e.Group, e.Creator, e.Element, e.VR)
	}
	return nil
}

// dictionaryVRs are the value representations of PS3.5 Table 6.2-1.
//
// It copies the set internal/vr holds (vr.IsValid) because of an import cycle:
// internal/vr imports this package, so this package cannot import it.
// TestDictionaryVRsAreInternalVRs holds the two equal.
var dictionaryVRs = map[string]bool{
	"AE": true, "AS": true, "AT": true, "CS": true, "DA": true, "DS": true, "DT": true,
	"FD": true, "FL": true, "IS": true, "LO": true, "LT": true, "OB": true, "OD": true,
	"OF": true, "OL": true, "OV": true, "OW": true, "PN": true, "SH": true, "SL": true,
	"SQ": true, "SS": true, "ST": true, "SV": true, "TM": true, "UC": true, "UI": true,
	"UL": true, "UN": true, "UR": true, "US": true, "UT": true, "UV": true,
}

// validDictionaryVR reports whether a dictionary VR is a value
// representation, or a choice of them written as PS3.6 writes one ("US or
// SS", "US or SS or OW").
func validDictionaryVR(vr string) bool {
	if vr == "" {
		return false
	}
	for _, part := range strings.Split(vr, " or ") {
		if !dictionaryVRs[part] {
			return false
		}
	}
	return true
}

// builtinEntry is the built-in edition's entry for a public tag, directly
// or through a repeating group, without the registry.
func builtinEntry(t Tag) *TagInfo {
	return globalDict.getBuiltin(t)
}
