package waveforms

import (
	"encoding/binary"
	"os/exec"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/internal/outsidetools"
)

// TestG711MatchesAudioop compares all 256 codes of both laws with Python's
// audioop.ulaw2lin and alaw2lin at width 2, the reference the standard's
// vectors in TestG711Vectors agree with. audioop is in the standard library up
// to Python 3.12; the test is skipped without it.
func TestG711MatchesAudioop(t *testing.T) {
	python := outsidetools.PythonWith(t, "audioop")
	script := `
import audioop, sys
b = bytes(range(256))
sys.stdout.write(audioop.ulaw2lin(b, 2).hex() + "\n" + audioop.alaw2lin(b, 2).hex() + "\n")
`
	out, err := exec.Command(python, "-I", "-c", script).Output()
	if err != nil {
		t.Skipf("python3 has no audioop: %v", err)
	}
	lines := strings.Fields(string(out))
	if len(lines) != 2 {
		t.Fatalf("unexpected output %q", out)
	}
	decode := func(hex string) []int16 {
		res := make([]int16, 256)
		for i := range res {
			var b [2]byte
			for j := range b {
				var v byte
				for _, c := range hex[(i*2+j)*2 : (i*2+j)*2+2] {
					v <<= 4
					switch {
					case c >= 'a':
						v |= byte(c-'a') + 10
					default:
						v |= byte(c - '0')
					}
				}
				b[j] = v
			}
			res[i] = int16(binary.LittleEndian.Uint16(b[:]))
		}
		return res
	}
	mu, al := decode(lines[0]), decode(lines[1])
	for c := 0; c < 256; c++ {
		if got := MuLawLinear(uint8(c)); got != mu[c] {
			t.Errorf("mu-law 0x%02X = %d, audioop %d", c, got, mu[c])
		}
		if got := ALawLinear(uint8(c)); got != al[c] {
			t.Errorf("A-law 0x%02X = %d, audioop %d", c, got, al[c])
		}
	}
}
