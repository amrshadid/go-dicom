package cli

import (
	"fmt"
	"image"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/pstate"
	"github.com/amrshadid/go-dicom/tag"
)

// stateOptions are what convert --pstate takes besides imageOptions.
type stateOptions struct {
	// state is the presentation state file.
	state string
	// viewport is "width,height", the box the displayed area is shown in;
	// empty for none.
	viewport string
	// pitch is the size of a display pixel in millimeters, for TRUE SIZE;
	// empty for none.
	pitch string
}

// parseViewport reads "width,height", two whole numbers above 0.
func parseViewport(value string) (w, h int, err error) {
	if value == "" {
		return 0, 0, nil
	}
	parts := strings.Split(value, ",")
	if len(parts) == 2 {
		w, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
		h, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
		if err1 == nil && err2 == nil && w > 0 && h > 0 {
			return w, h, nil
		}
	}
	return 0, 0, fmt.Errorf("--viewport is %q; it is width,height in pixels, such as 512,512", value)
}

// writePresentation applies a presentation state to the frames of an image
// opts asks for and writes them, as convertToImages writes frames.
func writePresentation(input, output string, opts imageOptions, so stateOptions) ([]string, error) {
	switch {
	case opts.window != "" || opts.voi != "":
		return nil, fmt.Errorf("--pstate gives the window; --window and --voi do not go with it")
	case opts.overlays != "" && opts.overlays != "none":
		return nil, fmt.Errorf("--pstate says which overlays are shown; --overlays does not go with it")
	case opts.annotate != "":
		return nil, fmt.Errorf("--annotate does not go with --pstate, whose annotations are drawn")
	}
	if err := opts.check(); err != nil {
		return nil, err
	}
	width, height, err := parseViewport(so.viewport)
	if err != nil {
		return nil, err
	}
	render := pstate.RenderOptions{Width: width, Height: height, ColorSpace: opts.colorSpace,
		Warn: func(m string) { fmt.Fprintf(os.Stderr, "warning: %s\n", m) }}
	if so.pitch != "" {
		mm, err := strconv.ParseFloat(so.pitch, 64)
		if err != nil || !(mm > 0) || mm > 100 {
			return nil, fmt.Errorf("--pixel-pitch is %q; it is the size of a display pixel in millimeters, such as 0.25", so.pitch)
		}
		render.DisplayPixelSpacing = &[2]float64{mm, mm}
	}
	psSet, err := readImageDataset(so.state)
	if err != nil {
		return nil, err
	}
	state, err := pstate.Read(psSet)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", so.state, err)
	}
	img, err := readImageDataset(input)
	if err != nil {
		return nil, err
	}
	info, err := img.GetPixelDataInfo()
	if err != nil {
		return nil, fmt.Errorf("the instance has no image to convert: %w", err)
	}
	instance := img.TextOrEmpty(tag.New(0x0008, 0x0018))
	frames := state.Frames(instance, info.NumberOfFrames)
	if len(frames) == 0 {
		return nil, fmt.Errorf("the presentation state %s does not refer to %s (SOP Instance UID %s)", so.state, input, instance)
	}
	list := frames
	if opts.frame != "all" {
		n := frames[0]
		if opts.frame != "" {
			if n, err = strconv.Atoi(opts.frame); err != nil {
				return nil, fmt.Errorf("--frame is %q; it is a frame number or all", opts.frame)
			}
		}
		if !state.Applies(instance, n) || n > info.NumberOfFrames {
			return nil, fmt.Errorf("--frame is %d; the presentation state is for frames %v", n, frames)
		}
		list = []int{n}
	}

	var pending imageFiles
	defer pending.discard()
	pending.space = opts.colorSpace
	if pending.space == "" && (state.Kind == pstate.Color || state.Kind == pstate.PseudoColor) && len(state.ICCProfile) > 0 {
		// Render converts a color state's colors into sRGB.
		pending.space = dataset.RenderSRGB
	}
	ext := filepath.Ext(output)
	stem := strings.TrimSuffix(output, ext)
	for _, n := range list {
		pic, err := pstate.Render(state, img, n, render)
		if err != nil {
			return nil, err
		}
		name := output
		if opts.frame == "all" {
			name = fmt.Sprintf("%s-%04d%s", stem, n, ext)
		}
		if err := pending.write(name, grayIfGray(pic), n, opts); err != nil {
			return nil, err
		}
		runtime.GC()
	}
	return pending.keep()
}

// grayIfGray is the picture as an *image.Gray when every pixel is a gray,
// so a grayscale state's picture is written as one.
func grayIfGray(pic *image.RGBA) image.Image {
	for i := 0; i+3 < len(pic.Pix); i += 4 {
		if pic.Pix[i] != pic.Pix[i+1] || pic.Pix[i] != pic.Pix[i+2] {
			return pic
		}
	}
	gray := image.NewGray(pic.Rect)
	for i := range gray.Pix {
		gray.Pix[i] = pic.Pix[4*i]
	}
	return gray
}
