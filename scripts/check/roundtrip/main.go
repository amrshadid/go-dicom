// SPDX-License-Identifier: MIT

// Command roundtrip-check reads every DICOM file in a directory and writes it
// back out, so another toolkit can judge the result.
//
// It exists because writing was only ever checked by reading the output back
// with this library, which cannot catch a file that is self-consistent and
// non-conformant. dcmtk refused 34 of pydicom's 69 corpus files after a round
// trip through this writer — every compressed one, because encapsulated pixel
// data was written with an explicit length where the standard requires an
// undefined one.
//
// With -rle, -jpeg2000, -jpeg-lossless or -jpeg-lossless-sv1 the pixel data is
// re-encoded on the way out, as RLE Lossless, JPEG 2000 Lossless or lossless
// JPEG (.57 or .70), which exercises an encoder this library has. With
// -jpegls-near N it is coded as JPEG-LS Near-Lossless with an allowed error of
// N, with -jpeg-extended Q as JPEG Extended at quality Q, and with
// -jpeg2000-ratio R as lossy JPEG 2000 at R:1. Another toolkit
// reading the result is the only way to know the encoder is right rather than
// merely self-consistent.
//
// With -preserve the data set is written as it was read
// (filewriter.WriteOptions.Preserve), and each file is compared with its
// source byte for byte: the count of identical files is printed, and each
// one that differs with the offset of its first difference. The meta is the
// source's either way (filewriter.MetaFromFile). -preserve is not combined
// with a re-encoding: that decodes the data set and encodes it again, as a
// C-STORE in the new syntax does, and keeps none of the bytes it was read
// with. One option at most is taken, and a second is refused.
//
// Usage: roundtrip-check [-preserve|-rle|-jpeg2000|-jpeg-lossless|-jpeg-lossless-sv1|-jpegls-near N|-jpeg-extended Q|-jpeg2000-ratio R]
// <source dir> <output dir>
package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/filewriter"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/tag"
)

// usage is the command's synopsis.
const usage = "usage: roundtrip-check [-preserve|-rle|-jpeg2000|-jpeg-lossless|-jpeg-lossless-sv1|-jpegls-near N|-jpeg-extended Q|-jpeg2000-ratio R] " +
	"<source dir> <output dir>"

// parseArgs reads the one option and the two directories. Options come
// first, and one at most: -preserve keeps the bytes a file was read with,
// and every other option re-encodes the pixel data in another transfer
// syntax, which no byte of the source's encoding survives (the data set is
// decoded and encoded again, as a C-STORE in that syntax is). Given both,
// -preserve would have nothing to keep. An argument after the option that
// looks like one is refused, not taken for the source directory: "-preserve
// -rle a b" used to read the directory "-rle", find no file and report a
// clean run of none.
func parseArgs(args []string) (target string, preserveBytes bool, dirs []string, err error) {
	if len(args) > 0 {
		switch args[0] {
		case "-preserve":
			preserveBytes, args = true, args[1:]
		case "-rle":
			target, args = network.RLELosslessUID, args[1:]
		case "-jpeg2000":
			target, args = network.JPEG2000LosslessUID, args[1:]
		case "-jpeg-lossless":
			target, args = network.JPEGLosslessProcess14UID, args[1:]
		case "-jpeg-lossless-sv1":
			target, args = network.JPEGLosslessSV1UID, args[1:]
		case "-jpegls-near", "-jpeg-extended", "-jpeg2000-ratio":
			if len(args) < 2 {
				return "", false, nil, fmt.Errorf("%s needs a value", args[0])
			}
			switch args[0] {
			case "-jpegls-near":
				near, err = strconv.Atoi(args[1])
				target = network.JPEGLSNearLosslessUID
			case "-jpeg-extended":
				quality, err = strconv.Atoi(args[1])
				target = network.JPEGExtendedUID
			default:
				ratio, err = strconv.ParseFloat(args[1], 64)
				target = network.JPEG2000UID
			}
			if err != nil {
				return "", false, nil, fmt.Errorf("%s: %w", args[0], err)
			}
			args = args[2:]
		}
	}
	for _, a := range args {
		if len(a) > 1 && a[0] == '-' {
			if preserveBytes {
				return "", false, nil, fmt.Errorf("%s after -preserve: one option at most, and a re-encoding cannot keep the bytes -preserve keeps", a)
			}
			return "", false, nil, fmt.Errorf("%s: one option at most, before the directories", a)
		}
	}
	if len(args) != 2 {
		return "", false, nil, fmt.Errorf("want a source and an output directory")
	}
	return target, preserveBytes, args, nil
}

func main() {
	target, p, args, err := parseArgs(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "roundtrip-check:", err)
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	preserve = p
	corpus, out := args[0], args[1]
	// The output directory is made if it is not there, as each file in it is.
	if err := os.MkdirAll(out, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, "roundtrip-check:", err)
		os.Exit(1)
	}
	files, _ := filepath.Glob(filepath.Join(corpus, "*.dcm"))
	sort.Strings(files)

	var written, failed, identical int
	for _, path := range files {
		name := filepath.Base(path)
		if err := roundTrip(path, filepath.Join(out, name), target); err != nil {
			fmt.Printf("SKIP %s: %v\n", name, err)
			failed++
			continue
		}
		written++
		if preserve {
			if at, same := compareFiles(path, filepath.Join(out, name)); same {
				identical++
			} else {
				fmt.Printf("DIFFERS %s: first at byte %d\n", name, at)
			}
		}
	}
	fmt.Printf("wrote %d, skipped %d\n", written, failed)
	if preserve {
		fmt.Printf("byte-identical %d of %d\n", identical, len(files))
	}
}

// compareFiles reports whether two files hold the same bytes, and where they
// first differ when they do not.
func compareFiles(a, b string) (int, bool) {
	x, errX := os.ReadFile(a)
	y, errY := os.ReadFile(b)
	if errX != nil || errY != nil {
		return 0, false
	}
	for i := range min(len(x), len(y)) {
		if x[i] != y[i] {
			return i, false
		}
	}
	return min(len(x), len(y)), len(x) == len(y)
}

// near is the allowed error for -jpegls-near, quality the JPEG quality for
// -jpeg-extended, and ratio the compression ratio for -jpeg2000-ratio.
var (
	near    int
	quality int
	ratio   float64
)

// preserve is -preserve.
var preserve bool

func roundTrip(in, out, target string) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()

	f, err := os.Open(in)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()

	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(f))
	if err != nil {
		return fmt.Errorf("read: %w", err)
	}

	meta := filewriter.MetaFromFile(df)
	ts := meta.TransferSyntaxUID

	ds := df.GetDataset()
	if target == network.JPEGLSNearLosslessUID {
		// The data set's own method, which is what a send uses with
		// NetworkConfig.JPEGLSNear; EncodeDataset allows no error.
		if _, hasPixels := ds.Get(tag.New(0x7FE0, 0x0010)); hasPixels {
			if err := ds.CompressJPEGLSNearLosslessInPlace(near); err != nil {
				return fmt.Errorf("encode as %s: %w", target, err)
			}
			ts = target
		}
	} else if target == network.JPEGExtendedUID {
		// The data set's own method, which is what a send uses with
		// NetworkConfig.JPEGQuality; EncodeDataset accepts no loss.
		if _, hasPixels := ds.Get(tag.New(0x7FE0, 0x0010)); hasPixels {
			if err := ds.CompressJPEGExtendedInPlace(quality); err != nil {
				return fmt.Errorf("encode as %s: %w", target, err)
			}
			ts = target
		}
	} else if target == network.JPEG2000UID {
		// The data set's own method, which is what a send uses with
		// NetworkConfig.JPEG2000Rate; EncodeDataset accepts no loss.
		if _, hasPixels := ds.Get(tag.New(0x7FE0, 0x0010)); hasPixels {
			if err := ds.CompressJPEG2000InPlace(compress.JPEG2000Rate{Ratio: ratio}); err != nil {
				return fmt.Errorf("encode as %s: %w", target, err)
			}
			ts = target
		}
	} else if target != "" {
		// Re-encoding goes through the same path a C-STORE takes, so what is
		// written here is what a peer negotiating the syntax would receive.
		encoded, err := network.EncodeDataset(ds, target)
		if err != nil {
			return fmt.Errorf("encode as %s: %w", target, err)
		}
		recoded, err := network.DecodeDataset(encoded, target)
		if err != nil {
			return fmt.Errorf("decode re-encoded: %w", err)
		}
		ds = recoded
		// Only relabel the file when pixel data was actually encoded. A data set
		// with none is untouched by the encoder, and declaring a compressed
		// syntax over nothing describes the file wrongly.
		if _, hasPixels := ds.Get(tag.New(0x7FE0, 0x0010)); hasPixels {
			ts = target
		}
	}
	// The source's meta is kept, its implementation included, so the meta is
	// as long as it was. A DICOMDIR's record offsets count from the start of
	// the file, and a meta of another length moves every record away from
	// them.
	meta.TransferSyntaxUID = ts
	// Replaced whole, as every command's output is: a file that is part
	// written would pass for a round trip that failed.
	if err := filewriter.WriteFile(context.Background(), out, meta, ds, filewriter.WriteOptions{Preserve: preserve}); err != nil {
		return fmt.Errorf("write: %w", err)
	}
	return nil
}
