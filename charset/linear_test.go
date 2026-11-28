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

// TestEncodeMixedTextIsLinear: 64 KB of text that needs several character
// sets encoded in well under a second. Searching for the longest encodable
// prefix by encoding every prefix took 83 s for it.
func TestEncodeMixedTextIsLinear(t *testing.T) {
	// The long single-set stretch is the worst case: every prefix of it
	// encodes.
	text := "Müller^" + strings.Repeat("山田太郎", 2500) + mixedText(32<<10, 1) + strings.Repeat("Дельта", 1500)
	start := time.Now()
	out, err := charset.EncodeString(text, multiSets)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	if elapsed > time.Second {
		t.Errorf("encoding %d bytes in several sets took %v", len(text), elapsed)
	}
	_ = out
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
	if limit := 5 * time.Second; best(large) > limit {
		t.Errorf("decoding %d bytes took %v", len(large), best(large))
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
