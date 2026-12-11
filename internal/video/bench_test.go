package video

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// BenchmarkScan reads the containers and every header of the test streams.
func BenchmarkScan(b *testing.B) {
	for _, name := range []string{"avc.ts", "hevc.ts", "mpeg2.ts"} {
		data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "video", name))
		if err != nil {
			b.Fatal(err)
		}
		b.Run(name, func(b *testing.B) {
			b.SetBytes(int64(len(data)))
			b.ReportAllocs()
			for b.Loop() {
				if _, err := Scan(bytes.NewReader(data), int64(len(data))); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
