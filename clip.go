package mediaclean

import "context"

// processClip parses an MP4, refuses anything outside the clip rules, and
// returns the allow-listed rewrite. The video and audio bytes are copied
// unchanged: there is no re-encoding on the server.
func processClip(ctx context.Context, l Limits, data []byte) (Result, error) {
	c, err := parseClip(l, data)
	if err != nil {
		return Result{}, err
	}
	if err := checkCtx(ctx); err != nil {
		return Result{}, err
	}
	out, err := rewriteClip(c)
	if err != nil {
		return Result{}, err
	}
	if err := checkCtx(ctx); err != nil {
		return Result{}, err
	}
	w, h := videoSize(c)
	return Result{
		Data:        out,
		ContentType: "video/mp4",
		Width:       int32(w),
		Height:      int32(h),
		DurationMs:  int32(c.durationMs),
	}, nil
}

// videoSize returns the size the one video track is shown at.
func videoSize(c *clip) (uint32, uint32) {
	for _, t := range c.tracks {
		if t.video {
			return t.width, t.height
		}
	}
	return 0, 0
}
