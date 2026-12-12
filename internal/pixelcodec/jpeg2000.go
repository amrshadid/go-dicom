package pixelcodec

import (
	"bytes"
	"fmt"
)

// StartsCodestream reports whether a fragment opens a JPEG 2000 codestream:
// SOC followed by SIZ (T.800 A.3), which nothing inside one can be.
func StartsCodestream(fragment []byte) bool {
	return len(fragment) >= 4 && fragment[0] == 0xFF && fragment[1] == 0x4F &&
		fragment[2] == 0xFF && fragment[3] == 0x51
}

// Part2Codestreams groups fragments into the codestreams they hold: each
// starts with the fragment that opens one and runs to the next.
func Part2Codestreams(fragments [][]byte) ([][]byte, error) {
	var starts []int
	for i, fragment := range fragments {
		if StartsCodestream(fragment) {
			starts = append(starts, i)
		} else if len(starts) == 0 {
			return nil, fmt.Errorf("JPEG 2000 Part 2 fragment %d does not begin a codestream and follows none", i)
		}
	}
	streams := make([][]byte, len(starts))
	for k, first := range starts {
		end := len(fragments)
		if k+1 < len(starts) {
			end = starts[k+1]
		}
		if end-first == 1 {
			streams[k] = fragments[first]
		} else {
			streams[k] = bytes.Join(fragments[first:end], nil)
		}
	}
	return streams, nil
}
