package charset_test

import (
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/charset"
)

// mixedText is about n bytes of text that needs several sets of an ISO 2022
// value in turn: Latin, Greek, Cyrillic and Japanese runs of varied length,
// with a separator that returns a value to its initial state now and then,
// and each run repeated, so that the text is long stretches of one set.
func mixedText(n int, seed int64) string {
	runs := []string{
		"Smith^John", "Müller^Jürgen", "Παπαδόπουλος", "Иванов^Иван", "ヤマダ", "山田^太郎",
		"plain text, numbers 12345 and more of the same ", "Ωμέγα Дельта ñandú ",
	}
	r := rand.New(rand.NewSource(seed))
	var b strings.Builder
	for b.Len() < n {
		b.WriteString(strings.Repeat(runs[r.Intn(len(runs))], 1+r.Intn(300)))
		if r.Intn(400) == 0 {
			b.WriteString([]string{"^", "=", "\\", "\r\n"}[r.Intn(4)])
		}
	}
	return b.String()
}

// multiSets are the Go names of the sets a value declares as
// "\\ISO 2022 IR 100\\ISO 2022 IR 126\\ISO 2022 IR 144\\ISO 2022 IR 13\\ISO 2022 IR 87".
var multiSets = func() []string {
	sets, err := charset.ConvertEncodings([]string{"", "ISO 2022 IR 100", "ISO 2022 IR 126", "ISO 2022 IR 144", "ISO 2022 IR 13", "ISO 2022 IR 87"})
	if err != nil {
		panic(err)
	}
	return sets
}()

// TestEncodeMixedTextIsLinear: text that needs several character sets
// encodes in time that follows its length. Searching for the longest
// encodable prefix by encoding every prefix took 83 s for 64 KB; trying the
// rest of the text first for each run was still quadratic in the runs.
// What is compared is the growth, not a time, so a slow machine passes.
func TestEncodeMixedTextIsLinear(t *testing.T) {
	// A long single-set stretch, where every prefix encodes, and text that
	// changes set often, where the runs are many.
	text := func(n int) string {
		return "Müller^" + strings.Repeat("山田太郎", n/64) + mixedText(n/2, 1) + strings.Repeat("Дельта", n/96)
	}
	best := func(s string) time.Duration {
		fastest := time.Hour
		for range 3 {
			start := time.Now()
			if _, err := charset.EncodeString(s, multiSets); err != nil {
				t.Fatal(err)
			}
			fastest = min(fastest, time.Since(start))
		}
		return fastest
	}
	small, large := text(64<<10), text(512<<10)
	ratio := float64(best(large)) / float64(max(best(small), time.Microsecond))
	t.Logf("encode: %d bytes, then %d bytes took %.1f times as long", len(small), len(large), ratio)
	// Eight times the text: about 8 when linear, about 64 when quadratic.
	if ratio > 24 {
		t.Errorf("8 times the text took %.0f times as long; the encode is not linear", ratio)
	}
}

// TestDecodeMixedTextIsLinear: the same value decodes in time that follows
// its length.
func TestDecodeMixedTextIsLinear(t *testing.T) {
	encode := func(n int) []byte {
		out, err := charset.EncodeString(mixedText(n, 2), multiSets)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	small, large := encode(64<<10), encode(1<<20)
	best := func(data []byte) time.Duration {
		fastest := time.Hour
		for i := 0; i < 3; i++ {
			start := time.Now()
			if _, err := charset.DecodeBytes(data, multiSets, charset.DefaultTextDelimiters); err != nil {
				t.Fatal(err)
			}
			fastest = min(fastest, time.Since(start))
		}
		return fastest
	}
	// 16 times the bytes should cost nowhere near 16 times 16 the time.
	ratio := float64(best(large)) / float64(max(best(small), time.Microsecond))
	t.Logf("decode: %v for %d bytes, %v for %d bytes (ratio %.1f)", best(small), len(small), best(large), len(large), ratio)
	if ratio > 16*8 {
		t.Errorf("16 times the bytes took %.0f times as long; the decode is not linear", ratio)
	}
}

func BenchmarkEncodeMixed64KB(b *testing.B) {
	text := "Müller^" + strings.Repeat("山田太郎", 2500) + mixedText(32<<10, 1) + strings.Repeat("Дельта", 1500)
	b.SetBytes(int64(len(text)))
	for i := 0; i < b.N; i++ {
		if _, err := charset.EncodeString(text, multiSets); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkDecodeMixed1MB(b *testing.B) {
	out, err := charset.EncodeString(mixedText(1<<20, 2), multiSets)
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(out)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := charset.DecodeBytes(out, multiSets, charset.DefaultTextDelimiters); err != nil {
			b.Fatal(err)
		}
	}
}
