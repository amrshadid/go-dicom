package filereader_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/tag"
)

// TestVisitReadsAHeaderLargerThanTheBound: a sequence of a hundred thousand
// items costs far more than a 1 MiB MaxHeaderBytes, which refuses it whole.
// A Visit that discards what is inside the sequence reads it within the
// bound, sees every element with its path, and keeps the sequence, empty,
// and the element after it.
func TestVisitReadsAHeaderLargerThanTheBound(t *testing.T) {
	const items = 100_000
	raw := manyItems(items)
	if _, err := readWith(raw, filereader.ReadOptions{MaxHeaderBytes: 1 << 20}); !errors.Is(err, filereader.ErrHeaderTooLarge) {
		t.Fatalf("without Visit: %v, want ErrHeaderTooLarge", err)
	}

	seen, lastItem := 0, -1
	df, err := readWith(raw, filereader.ReadOptions{MaxHeaderBytes: 1 << 20,
		Visit: func(v filereader.Visit) (filereader.VisitAction, error) {
			if len(v.Path) == 0 {
				return filereader.VisitKeep, nil
			}
			seen++
			step := v.Path[0]
			if step.Sequence != tag.New(0x0008, 0x1140) || step.Item != lastItem+1 || v.Element.Tag != tag.New(0x0008, 0x1150) {
				t.Fatalf("visit %d: path %+v, element %s", seen, v.Path, v.Element.Tag)
			}
			lastItem = step.Item
			return filereader.VisitDiscard, nil
		}})
	if err != nil {
		t.Fatalf("with Visit: %v", err)
	}
	if seen != items {
		t.Errorf("Visit saw %d nested elements, want %d", seen, items)
	}
	if len(df.DataElements) != 2 || len(df.DataElements[0].Items) != 0 ||
		df.DataElements[1].Tag != tag.New(0x0010, 0x0020) {
		t.Errorf("kept %d elements, the sequence with %d items", len(df.DataElements), len(df.DataElements[0].Items))
	}
	if df.Stopped {
		t.Error("Stopped is set on a read Visit did not stop")
	}
}

// TestVisitStopsAndFails: ErrStopVisit ends the read with what was kept and
// Stopped set; any other error ends it with that error.
func TestVisitStopsAndFails(t *testing.T) {
	raw := manyItems(10)
	visits := 0
	df, err := readWith(raw, filereader.ReadOptions{Visit: func(filereader.Visit) (filereader.VisitAction, error) {
		if visits++; visits == 4 {
			return filereader.VisitKeep, filereader.ErrStopVisit
		}
		return filereader.VisitKeep, nil
	}})
	if err != nil || !df.Stopped || len(df.DataElements) != 0 {
		t.Errorf("stopped inside the sequence: %v, Stopped %v, %d elements", err, df != nil && df.Stopped, len(df.DataElements))
	}

	mine := errors.New("not this file")
	if _, err := readWith(raw, filereader.ReadOptions{Visit: func(v filereader.Visit) (filereader.VisitAction, error) {
		if len(v.Path) > 0 && v.Path[0].Item == 3 {
			return filereader.VisitKeep, mine
		}
		return filereader.VisitKeep, nil
	}}); !errors.Is(err, mine) {
		t.Errorf("a Visit error came back as %v", err)
	}
}

// TestVisitKeepingEverythingChangesNothing: across pydicom's test files, a
// Visit that keeps every element reads the same tree as no Visit, and sees
// every element of it once.
func TestVisitKeepingEverythingChangesNothing(t *testing.T) {
	dir := os.Getenv("GODICOM_PYDICOM_DATA")
	if dir == "" {
		dir = "/Users/amrshadid/anaconda3/lib/python3.11/site-packages/pydicom/data/test_files"
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.dcm"))
	if len(files) == 0 {
		t.Skip("pydicom's test files are not here")
	}
	read := 0
	for _, path := range files {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		plain, err := readWith(raw, filereader.ReadOptions{})
		if err != nil {
			continue
		}
		visits := 0
		visited, err := readWith(raw, filereader.ReadOptions{Visit: func(filereader.Visit) (filereader.VisitAction, error) {
			visits++
			return filereader.VisitKeep, nil
		}})
		if err != nil {
			t.Errorf("%s: %v", filepath.Base(path), err)
			continue
		}
		if a, b := countElements(plain.DataElements), countElements(visited.DataElements); a != b || visits != a {
			t.Errorf("%s: %d elements without Visit, %d with, %d visits", filepath.Base(path), a, b, visits)
		}
		read++
	}
	if read < 50 {
		t.Errorf("only %d files read", read)
	}
}

func countElements(elements []*filereader.DataElementValue) int {
	n := 0
	for _, e := range elements {
		n++
		for _, item := range e.Items {
			n += countElements(item.Elements)
		}
	}
	return n
}
