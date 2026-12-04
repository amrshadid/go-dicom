package cli

import (
	"context"
	"os/exec"
	"strings"
	"sync"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/tag"
)

// TestFindscuAsksForTheUniqueKeyOfItsLevel: at SERIES and IMAGE level
// findscu asked for Study Instance UID alone, never the unique key of the
// level it queried (PS3.4 C.4.1.2.1): an SCP that answers only what is asked
// returned no SOP Instance UID at IMAGE level, and dcmtk's dcmqrscp refused
// the query with 0xC000 ("No UID Key found at level 2"). The identifier now
// carries Series Instance UID at SERIES level and Series and SOP Instance UID
// at IMAGE level, as universal matching keys, and a value the caller gives
// for one with -key is kept.
func TestFindscuAsksForTheUniqueKeyOfItsLevel(t *testing.T) {
	binary := buildCLI(t)

	var mu sync.Mutex
	var last *dataset.Dataset
	server, err := network.StartServer(context.Background(), network.SCPConfig{
		AETitle: "QR", Port: 0, BindAddress: "127.0.0.1",
	}, &network.QueryRetrieveHandler{
		OnFind: func(_ context.Context, _ string, query *dataset.Dataset) ([]*dataset.Dataset, error) {
			mu.Lock()
			last = query
			mu.Unlock()
			return nil, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Stop)

	series, instance := tag.New(0x0020, 0x000E), tag.New(0x0008, 0x0018)
	value := func(ds *dataset.Dataset, tg tag.Tag) (string, bool) {
		elem, ok := ds.Get(tg)
		if !ok {
			return "", false
		}
		raw, _ := elem.Bytes()
		return strings.TrimRight(string(raw), " \x00"), true
	}
	for _, c := range []struct {
		args []string
		want map[tag.Tag]string
		not  []tag.Tag
	}{
		{[]string{"-level", "STUDY"}, nil, []tag.Tag{series, instance}},
		{[]string{"-level", "SERIES"}, map[tag.Tag]string{series: ""}, []tag.Tag{instance}},
		{[]string{"-level", "IMAGE"}, map[tag.Tag]string{series: "", instance: ""}, nil},
		{[]string{"-level", "IMAGE", "-key", "0020,000E=1.2.3"}, map[tag.Tag]string{series: "1.2.3", instance: ""}, nil},
	} {
		cmd := append([]string{"findscu", "-aec", "QR", "-timeout", "10"}, c.args...)
		out, err := exec.Command(binary, append(cmd, server.Addr())...).CombinedOutput()
		if err != nil {
			t.Fatalf("findscu %s: %v\n%s", strings.Join(c.args, " "), err, out)
		}
		mu.Lock()
		query := last
		mu.Unlock()
		for tg, want := range c.want {
			got, ok := value(query, tg)
			if !ok {
				t.Errorf("findscu %s: the identifier has no %s", strings.Join(c.args, " "), tg)
			} else if got != want {
				t.Errorf("findscu %s: %s is %q, want %q", strings.Join(c.args, " "), tg, got, want)
			}
		}
		for _, tg := range c.not {
			if _, ok := query.Get(tg); ok {
				t.Errorf("findscu %s: the identifier asks for %s, below its level", strings.Join(c.args, " "), tg)
			}
		}
	}
}
