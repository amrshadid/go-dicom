package uid

import "testing"

// A syntax PS3.6 Table A-1 lists that the facts table does not classify would
// be answered "not compressed, not lossless, one frame" by omission. The
// registry is the list, so the table must cover it, and name nothing else.
func TestEveryTransferSyntaxHasItsFacts(t *testing.T) {
	registry := 0
	for u, info := range generatedUIDs {
		if info.Type != "TransferSyntax" {
			continue
		}
		registry++
		f, ok := GetTransferSyntaxFacts(u)
		if !ok {
			t.Errorf("%s %s (%s) has no facts", u, info.Name, info.Keyword)
			continue
		}
		if f.Retired != info.IsRetired || f.Keyword != info.Keyword {
			t.Errorf("%s: facts %+v disagree with the registry", u, f)
		}
	}
	if got := len(AllTransferSyntaxFacts()); got != registry {
		t.Errorf("%d facts for %d transfer syntaxes", got, registry)
	}
	seen := map[string]bool{}
	for _, g := range transferSyntaxGroups {
		for _, k := range g.keywords {
			if seen[k] {
				t.Errorf("%s is in two groups", k)
			}
			seen[k] = true
		}
	}
}

// The functions were typed beside the registry and wrong against PS3.6 Table
// A-1 and PS3.5 Annex A: CompressedTransferSyntaxes had none of JPEG 2000
// Part 2, JPEG XL, HTJ2K, video, JPIP or Deflated, IsLossless missed .110, .201
// and .202, and SupportsMultipleFrames was true of anything in the registry.
func TestTransferSyntaxQuestionsAreAnsweredFromTheFacts(t *testing.T) {
	for _, c := range []struct {
		uid                              string
		compressed, lossless, multiFrame bool
	}{
		{"1.2.840.10008.1.2", false, true, true},
		{"1.2.840.10008.1.2.1", false, true, true},
		{"1.2.840.10008.1.2.1.98", false, true, true},   // encapsulated uncompressed
		{"1.2.840.10008.1.2.1.99", true, true, true},    // deflated data set
		{"1.2.840.10008.1.2.4.50", true, false, true},   // JPEG baseline
		{"1.2.840.10008.1.2.4.70", true, true, true},    // JPEG lossless SV1
		{"1.2.840.10008.1.2.4.81", true, false, true},   // JPEG-LS near-lossless
		{"1.2.840.10008.1.2.4.90", true, true, true},    // JPEG 2000 lossless
		{"1.2.840.10008.1.2.4.91", true, false, true},   // JPEG 2000
		{"1.2.840.10008.1.2.4.92", true, true, true},    // Part 2 lossless
		{"1.2.840.10008.1.2.4.93", true, false, true},   // Part 2
		{"1.2.840.10008.1.2.4.94", true, false, false},  // JPIP
		{"1.2.840.10008.1.2.4.102", true, false, true},  // H.264
		{"1.2.840.10008.1.2.4.110", true, true, true},   // JPEG XL lossless
		{"1.2.840.10008.1.2.4.111", true, false, true},  // JPEG XL recompression
		{"1.2.840.10008.1.2.4.112", true, false, true},  // JPEG XL
		{"1.2.840.10008.1.2.4.201", true, true, true},   // HTJ2K lossless
		{"1.2.840.10008.1.2.4.202", true, true, true},   // HTJ2K lossless RPCL
		{"1.2.840.10008.1.2.4.203", true, false, true},  // HTJ2K
		{"1.2.840.10008.1.2.5", true, true, true},       // RLE
		{"1.2.840.10008.1.2.8.1", true, true, true},     // deflated image frame
		{"1.2.840.10008.1.1", false, false, false},      // a SOP class
		{"1.2.3.4", false, false, false},                // unknown
		{"", false, false, false},                       // none
		{"1.2.840.10008.1.2.6.1", false, false, false},  // MIME encapsulation
		{"1.2.840.10008.1.2.7.3", false, true, false},   // PCM audio flow
		{"1.2.840.10008.1.2.4.204", true, false, false}, // JPIP HTJ2K
	} {
		u := New(c.uid)
		if got := IsCompressed(u); got != c.compressed {
			t.Errorf("IsCompressed(%q) = %v, want %v", c.uid, got, c.compressed)
		}
		if got := IsLossless(u); got != c.lossless {
			t.Errorf("IsLossless(%q) = %v, want %v", c.uid, got, c.lossless)
		}
		if got := SupportsMultipleFrames(u); got != c.multiFrame {
			t.Errorf("SupportsMultipleFrames(%q) = %v, want %v", c.uid, got, c.multiFrame)
		}
	}

	listed := map[string]bool{}
	for _, u := range CompressedTransferSyntaxes() {
		listed[u.String()] = true
		if !IsCompressed(u) {
			t.Errorf("%s is listed as compressed and IsCompressed says it is not", u)
		}
	}
	for _, f := range AllTransferSyntaxFacts() {
		if f.Compressed != listed[f.UID] {
			t.Errorf("%s (%s): Compressed %v, listed %v", f.UID, f.Keyword, f.Compressed, listed[f.UID])
		}
	}
	for _, uid := range []string{"1.2.840.10008.1.2.4.201", "1.2.840.10008.1.2.4.110", "1.2.840.10008.1.2.4.92",
		"1.2.840.10008.1.2.4.100", "1.2.840.10008.1.2.4.94", "1.2.840.10008.1.2.1.99"} {
		if !listed[uid] {
			t.Errorf("CompressedTransferSyntaxes omits %s", uid)
		}
	}
}
