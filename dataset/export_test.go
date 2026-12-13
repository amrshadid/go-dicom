package dataset

// AnnotationText is the lines AnnotatePicture draws in each corner: top
// left, top right, bottom left, bottom right.
func (ds *Dataset) AnnotationText(f int, which Annotation, opts *RenderOptions) [4][]string {
	return ds.annotationText(f, which, opts)
}

// SetRenderBandBytes makes the bands RenderFramesFrom reads about n bytes,
// so that a test can cut a small image into bands of a row or two, and
// returns what puts the size back.
func SetRenderBandBytes(n int) (restore func()) {
	was := renderBandBytes
	renderBandBytes = n
	return func() { renderBandBytes = was }
}

// SetRecodeStep has step called at each step of a frame's recoding in
// RecompressRedactingRegionsWith, and returns what puts it back.
func SetRecodeStep(step func()) (restore func()) {
	was := recodeStep
	recodeStep = step
	return func() { recodeStep = was }
}
