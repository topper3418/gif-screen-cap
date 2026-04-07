package main

import (
	"errors"
	"image"
	"image/color"
	"math"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/widget"
)

type recordingSnapshot struct {
	frames   []image.Image
	times    []time.Duration
	delay    int
	duration time.Duration
	bounds   image.Rectangle
}

func (r *recordingSession) snapshot() (*recordingSnapshot, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if len(r.frames) == 0 {
		return nil, errors.New("no recording is available yet")
	}

	frames := make([]image.Image, len(r.frames))
	copy(frames, r.frames)
	timesCopy := make([]time.Duration, len(r.times))
	copy(timesCopy, r.times)

	return &recordingSnapshot{
		frames:   frames,
		times:    timesCopy,
		delay:    r.delay,
		duration: r.times[len(r.times)-1],
		bounds:   r.rect,
	}, nil
}

func indexAtOrAfter(times []time.Duration, sec float64) int {
	for i := range times {
		if times[i].Seconds() >= sec {
			return i
		}
	}
	return len(times) - 1
}

func clampInt(v, low, high int) int {
	if v < low {
		return low
	}
	if v > high {
		return high
	}
	return v
}

type trimTimeline struct {
	widget.BaseWidget
	total     int
	start     int
	end       int
	current   int
	active    string
	onChanged func(start, end, current int)
}

func newTrimTimeline(total int, onChanged func(start, end, current int)) *trimTimeline {
	t := &trimTimeline{total: total, onChanged: onChanged}
	if total > 0 {
		t.start = 0
		t.end = total - 1
		t.current = 0
	}
	t.ExtendBaseWidget(t)
	return t
}

func (t *trimTimeline) SetSelection(start, end int) {
	if t.total < 2 {
		return
	}
	start = clampInt(start, 0, t.total-2)
	end = clampInt(end, start+1, t.total-1)
	t.start = start
	t.end = end
	t.current = clampInt(t.current, t.start, t.end)
	t.Refresh()
}

func (t *trimTimeline) SetCurrentIndex(current int) {
	if t.total == 0 {
		return
	}
	t.current = clampInt(current, t.start, t.end)
	t.Refresh()
}

func (t *trimTimeline) Selection() (int, int, int) {
	return t.start, t.end, t.current
}

func (t *trimTimeline) MouseDown(ev *desktop.MouseEvent) {
	if t.total < 2 {
		return
	}
	t.active = t.activeModeForX(ev.Position.X)
	t.updateFromX(ev.Position.X)
}

func (t *trimTimeline) MouseMoved(ev *desktop.MouseEvent) {
	if t.active == "" {
		return
	}
	t.updateFromX(ev.Position.X)
}

func (t *trimTimeline) MouseUp(ev *desktop.MouseEvent) {
	if t.active == "" {
		return
	}
	t.updateFromX(ev.Position.X)
	t.active = ""
}

func (t *trimTimeline) MouseIn(*desktop.MouseEvent) {}
func (t *trimTimeline) MouseOut()                   {}

func (t *trimTimeline) Tapped(ev *fyne.PointEvent) {
	if t.total < 2 {
		return
	}
	t.active = "scrub"
	t.updateFromX(ev.Position.X)
	t.active = ""
}

func (t *trimTimeline) Dragged(ev *fyne.DragEvent) {
	if t.total < 2 {
		return
	}
	if t.active == "" {
		t.active = t.activeModeForX(ev.Position.X)
	}
	t.updateFromX(ev.Position.X)
}

func (t *trimTimeline) DragEnd() {
	t.active = ""
}

func (t *trimTimeline) activeModeForX(x float32) string {
	sx := t.xForIndex(t.start)
	ex := t.xForIndex(t.end)
	cx := t.xForIndex(t.current)

	best := "scrub"
	bestDist := float32(math.Abs(float64(x - cx)))
	startDist := float32(math.Abs(float64(x - sx)))
	endDist := float32(math.Abs(float64(x - ex)))
	if startDist < bestDist {
		best = "start"
		bestDist = startDist
	}
	if endDist < bestDist {
		best = "end"
		bestDist = endDist
	}
	if bestDist > 16 {
		best = "scrub"
	}
	return best
}

func (t *trimTimeline) updateFromX(x float32) {
	index := t.indexForX(x)
	switch t.active {
	case "start":
		t.start = clampInt(index, 0, t.end-1)
		t.current = clampInt(t.current, t.start, t.end)
	case "end":
		t.end = clampInt(index, t.start+1, t.total-1)
		t.current = clampInt(t.current, t.start, t.end)
	default:
		t.current = clampInt(index, t.start, t.end)
	}
	if t.onChanged != nil {
		t.onChanged(t.start, t.end, t.current)
	}
	t.Refresh()
}

func (t *trimTimeline) xForIndex(index int) float32 {
	w := t.Size().Width
	left := float32(18)
	right := float32(18)
	trackWidth := w - left - right
	if t.total <= 1 || trackWidth <= 0 {
		return left
	}
	return left + (float32(index)/float32(t.total-1))*trackWidth
}

func (t *trimTimeline) indexForX(x float32) int {
	left := float32(18)
	right := float32(18)
	w := t.Size().Width
	trackWidth := w - left - right
	if t.total <= 1 || trackWidth <= 0 {
		return 0
	}
	p := (x - left) / trackWidth
	if p < 0 {
		p = 0
	}
	if p > 1 {
		p = 1
	}
	return int(math.Round(float64(p * float32(t.total-1))))
}

func (t *trimTimeline) CreateRenderer() fyne.WidgetRenderer {
	track := canvas.NewRectangle(color.NRGBA{R: 88, G: 88, B: 88, A: 255})
	selection := canvas.NewRectangle(color.NRGBA{R: 20, G: 160, B: 255, A: 170})
	startHandle := canvas.NewRectangle(color.NRGBA{R: 255, G: 255, B: 255, A: 255})
	endHandle := canvas.NewRectangle(color.NRGBA{R: 255, G: 255, B: 255, A: 255})
	scrub := canvas.NewRectangle(color.NRGBA{R: 255, G: 220, B: 80, A: 255})

	r := &trimTimelineRenderer{timeline: t, track: track, selection: selection, startHandle: startHandle, endHandle: endHandle, scrub: scrub}
	r.Layout(t.Size())
	return r
}

type trimTimelineRenderer struct {
	timeline    *trimTimeline
	track       *canvas.Rectangle
	selection   *canvas.Rectangle
	startHandle *canvas.Rectangle
	endHandle   *canvas.Rectangle
	scrub       *canvas.Rectangle
}

func (r *trimTimelineRenderer) Layout(size fyne.Size) {
	y := size.Height / 2
	left := float32(18)
	right := float32(18)
	trackHeight := float32(6)
	r.track.Move(fyne.NewPos(left, y-trackHeight/2))
	r.track.Resize(fyne.NewSize(max(1, size.Width-left-right), trackHeight))

	sx := r.timeline.xForIndex(r.timeline.start)
	ex := r.timeline.xForIndex(r.timeline.end)
	r.selection.Move(fyne.NewPos(sx, y-trackHeight/2-1))
	r.selection.Resize(fyne.NewSize(max(1, ex-sx), trackHeight+2))

	handleW := float32(8)
	handleH := float32(20)
	r.startHandle.Move(fyne.NewPos(sx-handleW/2, y-handleH/2))
	r.startHandle.Resize(fyne.NewSize(handleW, handleH))
	r.endHandle.Move(fyne.NewPos(ex-handleW/2, y-handleH/2))
	r.endHandle.Resize(fyne.NewSize(handleW, handleH))

	cx := r.timeline.xForIndex(r.timeline.current)
	r.scrub.Move(fyne.NewPos(cx-1, y-13))
	r.scrub.Resize(fyne.NewSize(2, 26))
}

func (r *trimTimelineRenderer) MinSize() fyne.Size {
	return fyne.NewSize(360, 54)
}

func (r *trimTimelineRenderer) Refresh() {
	r.Layout(r.timeline.Size())
	canvas.Refresh(r.track)
	canvas.Refresh(r.selection)
	canvas.Refresh(r.startHandle)
	canvas.Refresh(r.endHandle)
	canvas.Refresh(r.scrub)
}

func (r *trimTimelineRenderer) Objects() []fyne.CanvasObject {
	return []fyne.CanvasObject{r.track, r.selection, r.startHandle, r.endHandle, r.scrub}
}

func (r *trimTimelineRenderer) Destroy() {}

type cropPreview struct {
	widget.BaseWidget
	getFrame     func() image.Image
	fullBounds   image.Rectangle
	hasPending   bool
	pendingRect  image.Rectangle
	hasAccepted  bool
	acceptedRect image.Rectangle
	zoomAccepted bool
	dragging     bool
	dragStartPos fyne.Position
}

func newCropPreview(getFrame func() image.Image, fullBounds image.Rectangle) *cropPreview {
	p := &cropPreview{getFrame: getFrame, fullBounds: fullBounds}
	p.ExtendBaseWidget(p)
	return p
}

func (p *cropPreview) imageDisplayRect() (fyne.Position, fyne.Size, bool) {
	size := p.Size()
	src := p.currentSourceRect()
	if size.Width <= 0 || size.Height <= 0 || src.Empty() {
		return fyne.Position{}, fyne.Size{}, false
	}

	srcAspect := float32(src.Dx()) / float32(src.Dy())
	boxAspect := size.Width / size.Height

	drawW := size.Width
	drawH := size.Height
	if srcAspect > boxAspect {
		drawH = drawW / srcAspect
	} else {
		drawW = drawH * srcAspect
	}

	offsetX := (size.Width - drawW) / 2
	offsetY := (size.Height - drawH) / 2
	return fyne.NewPos(offsetX, offsetY), fyne.NewSize(drawW, drawH), true
}

func (p *cropPreview) currentSourceRect() image.Rectangle {
	if p.zoomAccepted && p.hasAccepted {
		return p.acceptedRect
	}
	return p.fullBounds
}

func (p *cropPreview) currentDisplayImage() image.Image {
	src := p.getFrame()
	if src == nil {
		return nil
	}
	if p.zoomAccepted && p.hasAccepted {
		if subber, ok := src.(interface {
			SubImage(image.Rectangle) image.Image
		}); ok {
			return subber.SubImage(p.acceptedRect)
		}
	}
	return src
}

func (p *cropPreview) SetZoomAccepted(v bool) {
	p.zoomAccepted = v
	p.Refresh()
}

func (p *cropPreview) AcceptCrop() {
	if !p.hasPending {
		return
	}
	p.acceptedRect = p.pendingRect
	p.hasAccepted = true
	p.hasPending = false
	p.zoomAccepted = true
	p.Refresh()
}

func (p *cropPreview) CancelCrop() {
	p.hasPending = false
	p.zoomAccepted = false
	p.hasAccepted = false
	p.Refresh()
}

func (p *cropPreview) SelectedCrop() (image.Rectangle, bool) {
	if p.hasAccepted {
		return p.acceptedRect, true
	}
	return image.Rectangle{}, false
}

func (p *cropPreview) sourcePoint(pos fyne.Position) (int, int, bool) {
	drawPos, drawSize, okRect := p.imageDisplayRect()
	if !okRect || drawSize.Width <= 0 || drawSize.Height <= 0 {
		return 0, 0, false
	}

	localX := pos.X - drawPos.X
	localY := pos.Y - drawPos.Y
	xNorm := float64(localX / drawSize.Width)
	yNorm := float64(localY / drawSize.Height)
	if xNorm < 0 || xNorm > 1 || yNorm < 0 || yNorm > 1 {
		return 0, 0, false
	}
	src := p.currentSourceRect()
	x := src.Min.X + int(math.Round(xNorm*float64(src.Dx()-1)))
	y := src.Min.Y + int(math.Round(yNorm*float64(src.Dy()-1)))
	return x, y, true
}

func (p *cropPreview) updatePendingCrop(curr fyne.Position) {
	sx, sy, okStart := p.sourcePoint(p.dragStartPos)
	ex, ey, okEnd := p.sourcePoint(curr)
	if !okStart || !okEnd {
		return
	}

	if math.Abs(float64(ex-sx)) < 4 || math.Abs(float64(ey-sy)) < 4 {
		p.hasPending = false
		p.Refresh()
		return
	}

	x1 := min(sx, ex)
	x2 := max(sx, ex)
	y1 := min(sy, ey)
	y2 := max(sy, ey)
	src := p.currentSourceRect()
	rect := image.Rect(x1, y1, x2, y2).Intersect(src)
	if rect.Empty() {
		p.hasPending = false
		p.Refresh()
		return
	}

	p.pendingRect = rect
	p.hasPending = true
	p.Refresh()
}

func (p *cropPreview) MouseDown(ev *desktop.MouseEvent) {
	p.dragging = true
	p.dragStartPos = ev.Position
	p.updatePendingCrop(ev.Position)
}

func (p *cropPreview) MouseMoved(ev *desktop.MouseEvent) {
	if !p.dragging {
		return
	}
	p.updatePendingCrop(ev.Position)
}

func (p *cropPreview) MouseUp(ev *desktop.MouseEvent) {
	if !p.dragging {
		return
	}
	p.dragging = false
	p.updatePendingCrop(ev.Position)
}

func (p *cropPreview) MouseIn(*desktop.MouseEvent) {}
func (p *cropPreview) MouseOut()                   {}

func (p *cropPreview) Tapped(*fyne.PointEvent) {}

func (p *cropPreview) Dragged(ev *fyne.DragEvent) {
	if !p.dragging {
		p.dragging = true
		p.dragStartPos = fyne.NewPos(ev.Position.X-ev.Dragged.DX, ev.Position.Y-ev.Dragged.DY)
	}
	p.updatePendingCrop(ev.Position)
}

func (p *cropPreview) DragEnd() {
	p.dragging = false
}

func (p *cropPreview) CreateRenderer() fyne.WidgetRenderer {
	img := canvas.NewImageFromImage(nil)
	img.FillMode = canvas.ImageFillContain
	overlay := canvas.NewRectangle(color.NRGBA{R: 20, G: 180, B: 80, A: 60})
	overlay.StrokeColor = color.NRGBA{R: 20, G: 255, B: 100, A: 255}
	overlay.StrokeWidth = 2

	r := &cropPreviewRenderer{preview: p, image: img, overlay: overlay}
	r.Refresh()
	return r
}

type cropPreviewRenderer struct {
	preview *cropPreview
	image   *canvas.Image
	overlay *canvas.Rectangle
}

func (r *cropPreviewRenderer) Layout(size fyne.Size) {
	drawPos, drawSize, okRect := r.preview.imageDisplayRect()
	if okRect {
		r.image.Move(drawPos)
		r.image.Resize(drawSize)
	} else {
		r.image.Move(fyne.NewPos(0, 0))
		r.image.Resize(size)
	}
	r.overlay.Hide()
	if !r.preview.hasPending {
		return
	}

	src := r.preview.currentSourceRect()
	if src.Empty() {
		return
	}
	rect := r.preview.pendingRect.Intersect(src)
	if rect.Empty() {
		return
	}

	if !okRect || drawSize.Width <= 0 || drawSize.Height <= 0 {
		return
	}
	xScale := drawSize.Width / float32(src.Dx())
	yScale := drawSize.Height / float32(src.Dy())
	x := drawPos.X + float32(rect.Min.X-src.Min.X)*xScale
	y := drawPos.Y + float32(rect.Min.Y-src.Min.Y)*yScale
	w := float32(rect.Dx()) * xScale
	h := float32(rect.Dy()) * yScale
	r.overlay.Move(fyne.NewPos(x, y))
	r.overlay.Resize(fyne.NewSize(max(1, w), max(1, h)))
	r.overlay.Show()
}

func (r *cropPreviewRenderer) MinSize() fyne.Size {
	return fyne.NewSize(600, 340)
}

func (r *cropPreviewRenderer) Refresh() {
	r.image.Image = r.preview.currentDisplayImage()
	r.image.Refresh()
	r.Layout(r.preview.Size())
	canvas.Refresh(r.overlay)
}

func (r *cropPreviewRenderer) Objects() []fyne.CanvasObject {
	return []fyne.CanvasObject{r.image, r.overlay}
}

func (r *cropPreviewRenderer) Destroy() {}

func showEditorInWindow(parent fyne.Window, snap *recordingSnapshot, initTrimStart, initTrimEnd float64, initCrop image.Rectangle, initUseCrop bool, onApply func(trimStart, trimEnd float64, crop image.Rectangle, useCrop bool), onDone func()) {
	if snap == nil || len(snap.frames) == 0 {
		dialog.ShowError(errors.New("no recording available to edit"), parent)
		return
	}

	startIndex := indexAtOrAfter(snap.times, initTrimStart)
	endIndex := indexAtOrAfter(snap.times, initTrimEnd)
	if initTrimEnd <= 0 || endIndex <= startIndex {
		endIndex = len(snap.frames) - 1
	}
	currentIndex := startIndex

	preview := newCropPreview(func() image.Image {
		return snap.frames[currentIndex]
	}, snap.frames[0].Bounds())
	if initUseCrop {
		preview.acceptedRect = initCrop
		preview.hasAccepted = true
		preview.zoomAccepted = true
	}

	timeLabel := widget.NewLabel("")
	updateTimeLabel := func(start, end, current int) {
		timeLabel.SetText(
			"Start: " + snap.times[start].Round(10*time.Millisecond).String() +
				"  End: " + snap.times[end].Round(10*time.Millisecond).String() +
				"  Current: " + snap.times[current].Round(10*time.Millisecond).String(),
		)
	}

	timeline := newTrimTimeline(len(snap.frames), func(start, end, current int) {
		currentIndex = current
		preview.Refresh()
		updateTimeLabel(start, end, current)
	})
	timeline.SetSelection(startIndex, endIndex)
	timeline.SetCurrentIndex(currentIndex)
	updateTimeLabel(startIndex, endIndex, currentIndex)

	playButton := widget.NewButton("Play", nil)
	playing := false
	var playStop chan struct{}
	stopPlayback := func() {
		if !playing {
			return
		}
		playing = false
		close(playStop)
		playButton.SetText("Play")
	}

	playButton.OnTapped = func() {
		if playing {
			stopPlayback()
			return
		}
		playing = true
		playStop = make(chan struct{})
		playButton.SetText("Pause")
		_, _, playIndex := timeline.Selection()

		delay := time.Duration(max(1, snap.delay)) * 10 * time.Millisecond
		go func(stopCh chan struct{}) {
			ticker := time.NewTicker(delay)
			defer ticker.Stop()
			for {
				select {
				case <-stopCh:
					return
				case <-ticker.C:
					start, end, _ := timeline.Selection()
					if playIndex < start || playIndex > end {
						playIndex = start
					}
					playIndex++
					if playIndex > end {
						playIndex = start
					}
					currentIndex = playIndex
					timeline.SetCurrentIndex(playIndex)
					preview.Refresh()
					updateTimeLabel(start, end, playIndex)
				}
			}
		}(playStop)
	}

	acceptCropBtn := widget.NewButton("Accept Crop", func() {
		preview.AcceptCrop()
	})
	cancelCropBtn := widget.NewButton("Cancel", func() {
		preview.CancelCrop()
	})

	applyBtn := widget.NewButton("Apply Edits", func() {
		stopPlayback()
		start, end, _ := timeline.Selection()
		trimStart := snap.times[start].Seconds()
		trimEnd := snap.times[end].Seconds()
		cropRect, useCrop := preview.SelectedCrop()
		onApply(trimStart, trimEnd, cropRect, useCrop)
		onDone()
	})

	backBtn := widget.NewButton("Back", func() {
		stopPlayback()
		onDone()
	})

	header := widget.NewLabel("Timeline: drag handles to trim, drag yellow playhead to scrub. Draw any rectangle on frame to crop.")
	controls := container.NewHBox(playButton, layout.NewSpacer(), acceptCropBtn, cancelCropBtn, backBtn, applyBtn)
	editorContent := container.NewBorder(header, container.NewVBox(timeLabel, timeline, controls), nil, nil, preview)
	parent.SetContent(container.NewPadded(editorContent))
}
