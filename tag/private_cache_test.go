package tag

import (
	"os"
	"regexp"
	"sort"
	"strconv"
	"sync"
	"testing"
)

// TestPrivateTagsTotalIsTheTable checks the count against the table. It was
// a constant, 6883, written by hand for a table that has since been
// regenerated from GDCM's with 8858 entries, while doc.go said 8,858.
func TestPrivateTagsTotalIsTheTable(t *testing.T) {
	n := 0
	for _, entries := range privateDictionary {
		n += len(entries)
	}
	if PrivateTagsTotal != n {
		t.Errorf("PrivateTagsTotal = %d, the table has %d", PrivateTagsTotal, n)
	}
	if got := CountPrivateTags(); got != n {
		t.Errorf("CountPrivateTags() = %d, the table has %d", got, n)
	}

	// The generator writes the total in the file's header too.
	src, err := os.ReadFile("gen_private_dictionary.go")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`Total: (\d+) creators, (\d+) tags\.`).FindSubmatch(src)
	if m == nil {
		t.Fatal("the generated file states no total")
	}
	creators, _ := strconv.Atoi(string(m[1]))
	tags, _ := strconv.Atoi(string(m[2]))
	if creators != len(privateDictionary) || tags != n {
		t.Errorf("the header says %d creators, %d tags; the table has %d, %d",
			creators, tags, len(privateDictionary), n)
	}
}

// TestPrivateVendorListIsSafeConcurrently calls every exported function over
// the private dictionary from 64 goroutines at once. The vendor list was
// built lazily behind a plain bool, so two first callers raced, and one could
// see the flag set before the list was published; go test -race reported it.
func TestPrivateVendorListIsSafeConcurrently(t *testing.T) {
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if len(GetAllPrivateVendors()) != len(privateDictionary) {
				t.Error("GetAllPrivateVendors lost a vendor")
			}
			_ = CountPrivateTags()
			_ = GetPrivateTagsByVendor("GEMS_PARM_01")
			_ = New(0x0043, 0x1002).GetPrivateTagInfo("GEMS_PARM_01")
			_ = FindPrivateTagVendor(New(0x0043, 0x1002))
			_ = FindPrivateTagVendors(New(0x0043, 0x1002))
			_ = SearchPrivateTags("gradient")
			_ = PrivateTagsByVR("SS")
			_ = CountPrivateTagsByVendor()
		}()
	}
	wg.Wait()
}

// TestFindPrivateTagVendorIsDeterministic takes a tag that several
// creators' dictionaries hold. The lookup ranged over a map, so which of them
// it named changed from run to run, and from call to call.
func TestFindPrivateTagVendorIsDeterministic(t *testing.T) {
	// The tag held by the most creators.
	holders := map[uint32][]string{}
	for creator, entries := range privateDictionary {
		for key := range entries {
			holders[key] = append(holders[key], creator)
		}
	}
	var shared uint32
	for key, creators := range holders {
		if len(creators) > len(holders[shared]) || (len(creators) == len(holders[shared]) && key < shared) {
			shared = key
		}
	}
	want := holders[shared]
	if len(want) < 2 {
		t.Fatal("no tag is in two creators' dictionaries")
	}
	sort.Strings(want)

	got := FindPrivateTagVendors(Tag(shared))
	if len(got) != len(want) {
		t.Fatalf("FindPrivateTagVendors(%s) = %d creators, want %d", Tag(shared), len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("FindPrivateTagVendors(%s)[%d] = %q, want %q (sorted)", Tag(shared), i, got[i], want[i])
		}
	}
	for i := 0; i < 1000; i++ {
		if v := FindPrivateTagVendor(Tag(shared)); v != want[0] {
			t.Fatalf("call %d: FindPrivateTagVendor(%s) = %q, want %q", i, Tag(shared), v, want[0])
		}
	}

	// The block is the file's choice (PS3.5 7.8.1): the same attribute in
	// block 0x42 has the same creators.
	moved := New(Tag(shared).Group(), 0x4200|Tag(shared).Element()&0x00FF)
	if v := FindPrivateTagVendor(moved); v != want[0] {
		t.Errorf("FindPrivateTagVendor(%s) = %q, want %q", moved, v, want[0])
	}
	if v := FindPrivateTagVendor(New(0x0010, 0x0010)); v != "" {
		t.Errorf("a public tag has vendor %q", v)
	}
}
