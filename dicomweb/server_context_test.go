package dicomweb

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

// countingContext cancels itself at its cancelAt'th look (a call of Err) and
// counts the looks, so a test can cancel a request part way through its
// decode on any machine.
type countingContext struct {
	context.Context
	cancel   context.CancelFunc
	cancelAt int64
	looks    atomic.Int64
}

func (c *countingContext) Err() error {
	if c.looks.Add(1) >= c.cancelAt {
		c.cancel()
	}
	return c.Context.Err()
}

// TestFrameAndRenderedRequestsStopWhenTheClientGoesAway serves a frame
// decoded, a frame encoded into another syntax, and a rendered frame, each
// once to the end under the request's context and once with that context
// canceled a quarter of the way through the looks a whole request makes, as
// it is when the client disconnects. The canceled request is not answered
// with 200 and stops looking, and so decoding, before a whole request would.
func TestFrameAndRenderedRequestsStopWhenTheClientGoesAway(t *testing.T) {
	file, err := os.ReadFile(filepath.Join("..", "dataset", "testdata", "htj2k", "htj2k_lossless_rpcl_16bit.dcm"))
	if err != nil {
		t.Fatal(err)
	}
	backend := &recorder{}
	backend.hold("1.2.3.7", file)
	for _, c := range []struct{ name, path, accept string }{
		{"frames, decoded", heldInstances + "1.2.3.7/frames/1", ""},
		{"frames, encoded", heldInstances + "1.2.3.7/frames/1", `multipart/related; type="image/jls"`},
		{"rendered", heldInstances + "1.2.3.7/frames/1/rendered", "image/png"},
	} {
		t.Run(c.name, func(t *testing.T) {
			serve := func(ctx context.Context) int {
				request := httptest.NewRequest(http.MethodGet, c.path, nil).WithContext(ctx)
				if c.accept != "" {
					request.Header.Set("Accept", c.accept)
				}
				recorded := httptest.NewRecorder()
				NewServer(backend).ServeHTTP(recorded, request)
				return recorded.Code
			}
			base, cancel := context.WithCancel(context.Background())
			defer cancel()
			whole := &countingContext{Context: base, cancel: cancel, cancelAt: math.MaxInt64}
			if code := serve(whole); code != http.StatusOK {
				t.Fatalf("status %d", code)
			}
			full := whole.looks.Load()
			if full < 8 {
				t.Fatalf("a whole request looked at its context %d times", full)
			}

			gone, goneNow := context.WithCancel(context.Background())
			defer goneNow()
			part := &countingContext{Context: gone, cancel: goneNow, cancelAt: full / 4}
			if code := serve(part); code == http.StatusOK {
				t.Errorf("canceled at look %d of %d, the request was answered with 200", full/4, full)
			}
			if looks := part.looks.Load(); looks >= full {
				t.Errorf("canceled at look %d of %d, it looked %d times", full/4, full, looks)
			}
		})
	}
}
