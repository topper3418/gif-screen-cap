package main

import (
	"errors"
	"fmt"
	"image"
	"image/color/palette"
	"image/draw"
	"image/gif"
	"math"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"
	"github.com/kbinani/screenshot"
	"golang.design/x/hotkey"
)

type recordingSession struct {
	mu      sync.Mutex
	frames  []image.Image
	times   []time.Duration
	delay   int
	fps     int
	started time.Time
	running bool
	stopCh  chan struct{}
	doneCh  chan struct{}
	rect    image.Rectangle
}

func (r *recordingSession) start(rect image.Rectangle, fps int) error {
	if fps < 1 || fps > 60 {
		return errors.New("fps must be between 1 and 60")
	}
	if rect.Empty() {
		return errors.New("capture area is empty")
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.running {
		return errors.New("recording is already in progress")
	}

	r.frames = nil
	r.times = nil
	r.fps = fps
	r.delay = max(1, int(math.Round(100.0/float64(fps))))
	r.started = time.Now()
	r.running = true
	r.stopCh = make(chan struct{})
	r.doneCh = make(chan struct{})
	r.rect = rect

	interval := time.Second / time.Duration(fps)
	go r.captureLoop(interval)
	return nil
}

func (r *recordingSession) captureLoop(interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	defer close(r.doneCh)

	captureAndAppend := func() {
		r.mu.Lock()
		rect := r.rect
		started := r.started
		r.mu.Unlock()

		img, err := screenshot.CaptureRect(rect)
		if err != nil {
			return
		}
		ts := time.Since(started)

		r.mu.Lock()
		r.frames = append(r.frames, img)
		r.times = append(r.times, ts)
		r.mu.Unlock()
	}

	captureAndAppend()
	for {
		select {
		case <-r.stopCh:
			return
		case <-ticker.C:
			captureAndAppend()
		}
	}
}

func (r *recordingSession) stop() {
	r.mu.Lock()
	if !r.running {
		r.mu.Unlock()
		return
	}
	r.running = false
	stopCh := r.stopCh
	doneCh := r.doneCh
	r.mu.Unlock()

	close(stopCh)
	<-doneCh
}

func (r *recordingSession) isRunning() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.running
}

func (r *recordingSession) trimmedGIF(trimStartSec, trimEndSec float64) (*gif.GIF, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if len(r.frames) == 0 {
		return nil, errors.New("no recording is available yet")
	}
	if trimStartSec < 0 {
		return nil, errors.New("trim start must be >= 0")
	}

	durationSec := r.times[len(r.times)-1].Seconds()
	if trimEndSec <= 0 || trimEndSec > durationSec {
		trimEndSec = durationSec
	}
	if trimStartSec >= trimEndSec {
		return nil, errors.New("trim start must be less than trim end")
	}

	trimmed := &gif.GIF{}
	for i := range r.frames {
		sec := r.times[i].Seconds()
		if sec < trimStartSec || sec > trimEndSec {
			continue
		}
		trimmed.Image = append(trimmed.Image, toPaletted(r.frames[i]))
		trimmed.Delay = append(trimmed.Delay, r.delay)
	}

	if len(trimmed.Image) == 0 {
		return nil, errors.New("trim range produced zero frames")
	}
	return trimmed, nil
}

func (r *recordingSession) duration() time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.times) == 0 {
		return 0
	}
	return r.times[len(r.times)-1]
}

// trimmedRaw returns shallow copies of frames and per-frame delays within the
// trim range. The lock is held only briefly, so heavy work can happen outside.
func (r *recordingSession) trimmedRaw(trimStartSec, trimEndSec float64) ([]image.Image, []int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if len(r.frames) == 0 {
		return nil, nil, errors.New("no recording is available yet")
	}

	durationSec := r.times[len(r.times)-1].Seconds()
	if trimEndSec <= 0 || trimEndSec > durationSec {
		trimEndSec = durationSec
	}
	if trimStartSec >= trimEndSec {
		return nil, nil, errors.New("trim start must be less than trim end")
	}

	var frames []image.Image
	var delays []int
	for i, t := range r.times {
		sec := t.Seconds()
		if sec < trimStartSec || sec > trimEndSec {
			continue
		}
		frames = append(frames, r.frames[i])
		delays = append(delays, r.delay)
	}
	if len(frames) == 0 {
		return nil, nil, errors.New("trim range produced zero frames")
	}
	return frames, delays, nil
}

func toPaletted(src image.Image) *image.Paletted {
	bounds := src.Bounds()
	dst := image.NewPaletted(bounds, palette.Plan9)
	draw.FloydSteinberg.Draw(dst, bounds, src, bounds.Min)
	return dst
}

func cropPaletted(src *image.Paletted, crop image.Rectangle) (*image.Paletted, error) {
	bounds := src.Bounds()
	actualCrop := crop.Intersect(bounds)
	if actualCrop.Empty() {
		return nil, errors.New("crop area does not intersect captured frames")
	}

	dst := image.NewPaletted(image.Rect(0, 0, actualCrop.Dx(), actualCrop.Dy()), src.Palette)
	draw.Draw(dst, dst.Bounds(), src, actualCrop.Min, draw.Src)
	return dst, nil
}

func parseCropRect(xText, yText, wText, hText string, frameBounds image.Rectangle) (image.Rectangle, bool, error) {
	x, err := strconv.Atoi(xText)
	if err != nil {
		return image.Rectangle{}, false, errors.New("crop x must be a whole number")
	}
	y, err := strconv.Atoi(yText)
	if err != nil {
		return image.Rectangle{}, false, errors.New("crop y must be a whole number")
	}
	w, err := strconv.Atoi(wText)
	if err != nil {
		return image.Rectangle{}, false, errors.New("crop width must be a whole number")
	}
	h, err := strconv.Atoi(hText)
	if err != nil {
		return image.Rectangle{}, false, errors.New("crop height must be a whole number")
	}

	if x == 0 && y == 0 && w == 0 && h == 0 {
		return image.Rectangle{}, false, nil
	}
	if x < 0 || y < 0 || w <= 0 || h <= 0 {
		return image.Rectangle{}, false, errors.New("crop values must be non-negative and width/height must be > 0")
	}

	maxW := frameBounds.Dx()
	maxH := frameBounds.Dy()
	if x >= maxW || y >= maxH {
		return image.Rectangle{}, false, errors.New("crop x/y must be within recorded frame size")
	}

	x2 := min(maxW, x+w)
	y2 := min(maxH, y+h)
	if x2 <= x || y2 <= y {
		return image.Rectangle{}, false, errors.New("crop area is empty after clamping to frame")
	}

	return image.Rect(x, y, x2, y2), true, nil
}

func main() {
	a := app.NewWithID("gif.screen.cap")
	w := a.NewWindow("GIF Screen Capture")
	mainSize := fyne.NewSize(560, 360)
	editorSize := fyne.NewSize(980, 760)
	w.Resize(mainSize)

	session := &recordingSession{}

	status := widget.NewLabel("Press Start Recording to capture the full primary display.")
	rectLabel := widget.NewLabel("Capture area: full primary display")
	hotkeyLabel := widget.NewLabel("Stop hotkey while hidden: Ctrl + Shift + S")
	editLabel := widget.NewLabel("Editor: no recording loaded")

	fpsEntry := widget.NewEntry()
	fpsEntry.SetText("10")

	trimStartSec := 0.0
	trimEndSec := 0.0
	useCrop := false
	cropRect := image.Rectangle{}
	var lastSnapshot *recordingSnapshot
	var mainContent fyne.CanvasObject
	var previewStop chan struct{}

	startButton := widget.NewButton("Start Recording", nil)
	stopButton := widget.NewButton("Stop Recording", nil)
	stopButton.Disable()
	editButton := widget.NewButton("Open Editor", nil)
	previewLabel := widget.NewLabel("Export Preview: none yet")
	previewImage := canvas.NewImageFromImage(nil)
	previewImage.FillMode = canvas.ImageFillContain
	previewImage.SetMinSize(fyne.NewSize(520, 180))

	stopPreview := func() {
		if previewStop != nil {
			close(previewStop)
			previewStop = nil
		}
	}

	startPreview := func(gifData *gif.GIF) {
		stopPreview()
		if gifData == nil || len(gifData.Image) == 0 {
			previewImage.Image = nil
			previewImage.Refresh()
			previewLabel.SetText("Export Preview: none yet")
			return
		}
		previewImage.Image = gifData.Image[0]
		previewImage.Refresh()
		w.Content().Refresh() // force container re-layout so image becomes visible
		previewLabel.SetText(fmt.Sprintf("Export Preview: %d frames, %dx%d", len(gifData.Image), gifData.Image[0].Bounds().Dx(), gifData.Image[0].Bounds().Dy()))

		previewStop = make(chan struct{})
		go func(stopCh chan struct{}) {
			index := 0
			for {
				delayCentis := 10
				if index < len(gifData.Delay) && gifData.Delay[index] > 0 {
					delayCentis = gifData.Delay[index]
				}
				select {
				case <-stopCh:
					return
				case <-time.After(time.Duration(delayCentis) * 10 * time.Millisecond):
					index = (index + 1) % len(gifData.Image)
					previewImage.Image = gifData.Image[index]
					previewImage.Refresh()
				}
			}
		}(previewStop)
	}

	applyEditor := func(startSec, endSec float64, crop image.Rectangle, use bool) {
		trimStartSec = startSec
		trimEndSec = endSec
		cropRect = crop
		useCrop = use
		if use {
			editLabel.SetText(fmt.Sprintf("Editor: trim %.2fs-%.2fs, crop x=%d y=%d w=%d h=%d", startSec, endSec, crop.Min.X, crop.Min.Y, crop.Dx(), crop.Dy()))
		} else {
			editLabel.SetText(fmt.Sprintf("Editor: trim %.2fs-%.2fs, crop full frame", startSec, endSec))
		}
		status.SetText("Edits applied from timeline/crop editor.")
	}

	openEditor := func() {
		if lastSnapshot == nil {
			dialog.ShowError(errors.New("record first, then edit"), w)
			return
		}
		w.Resize(editorSize)
		showEditorInWindow(w, lastSnapshot, trimStartSec, trimEndSec, cropRect, useCrop, applyEditor, func() {
			w.Resize(mainSize)
			w.SetContent(mainContent)
		})
	}

	setStoppedUI := func() {
		snap, snapErr := session.snapshot()
		framesText := ""
		if snapErr == nil {
			framesText = fmt.Sprintf(" (%d frames)", len(snap.frames))
		}
		startButton.Enable()
		stopButton.SetText("Stop Recording")
		stopButton.Disable()
		status.SetText(fmt.Sprintf("Recording stopped. Captured %.2fs%s.", session.duration().Seconds(), framesText))
	}

	stopRecordingAndOpenEditor := func() {
		if !session.isRunning() {
			status.SetText("Recording is not running.")
			return
		}
		stopButton.SetText("Stopping...")
		stopButton.Disable()
		status.SetText("Stopping recording...")
		go func() {
			session.stop()
			snap, snapErr := session.snapshot()
			if snapErr == nil {
				lastSnapshot = snap
				openEditor()
			}
			setStoppedUI()
		}()
	}

	var exportButton *widget.Button
	exportButton = widget.NewButton("Export Trimmed GIF", func() {
		if session.isRunning() {
			dialog.ShowError(errors.New("stop recording before exporting"), w)
			return
		}
		exportButton.Disable()
		status.SetText("Gathering frames...")
		go func() {
			// Step 1: grab raw frame references (lock held only briefly)
			rawFrames, delays, err := session.trimmedRaw(trimStartSec, trimEndSec)
			if err != nil {
				exportButton.Enable()
				dialog.ShowError(err, w)
				status.SetText("Export failed: " + err.Error())
				return
			}

			// Step 2: convert frames to paletted in parallel across all CPU cores
			total := len(rawFrames)
			paletted := make([]*image.Paletted, total)
			var converted int64
			workCh := make(chan int, total)
			for i := range rawFrames {
				workCh <- i
			}
			close(workCh)
			var wg sync.WaitGroup
			numWorkers := runtime.NumCPU()
			for range numWorkers {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for idx := range workCh {
						paletted[idx] = toPaletted(rawFrames[idx])
						n := atomic.AddInt64(&converted, 1)
						status.SetText(fmt.Sprintf("Converting frame %d / %d...", n, total))
					}
				}()
			}
			wg.Wait()

			// Step 3: apply crop if set
			if useCrop {
				status.SetText("Applying crop...")
				for i := range paletted {
					cropped, cropErr := cropPaletted(paletted[i], cropRect)
					if cropErr != nil {
						exportButton.Enable()
						dialog.ShowError(cropErr, w)
						status.SetText("Export failed during crop.")
						return
					}
					paletted[i] = cropped
				}
			}

			// Step 4: show animated preview
			gifData := &gif.GIF{Image: paletted, Delay: delays}
			startPreview(gifData)
			exportButton.Enable()
			status.SetText(fmt.Sprintf("Preview ready (%d frames). Choose where to save.", total))

			// Step 5: save dialog (runs on its own, encode also off-thread)
			dialog.NewFileSave(func(writer fyne.URIWriteCloser, saveErr error) {
				if saveErr != nil {
					dialog.ShowError(saveErr, w)
					status.SetText("Export failed to open save dialog.")
					return
				}
				if writer == nil {
					status.SetText("Export canceled. Preview remains below.")
					return
				}
				status.SetText("Encoding and writing GIF...")
				exportButton.Disable()
				go func() {
					defer writer.Close()
					defer exportButton.Enable()
					if encodeErr := gif.EncodeAll(writer, gifData); encodeErr != nil {
						dialog.ShowError(encodeErr, w)
						status.SetText("Export failed while encoding GIF.")
						return
					}
					status.SetText(fmt.Sprintf("Saved! %d frames, %.2fs recorded.", len(gifData.Image), session.duration().Seconds()))
				}()
			}, w).Show()
		}()
	})

	stopHotkey := hotkey.New([]hotkey.Modifier{hotkey.ModCtrl, hotkey.ModShift}, hotkey.KeyS)
	hotkeyEnabled := true
	if err := stopHotkey.Register(); err != nil {
		hotkeyEnabled = false
		hotkeyLabel.SetText("Stop hotkey unavailable; keep app visible to stop.")
	} else {
		defer stopHotkey.Unregister()
	}

	if hotkeyEnabled {
		go func() {
			for range stopHotkey.Keydown() {
				if !session.isRunning() {
					continue
				}
				stopRecordingAndOpenEditor()
			}
		}()
	}

	editButton.OnTapped = func() {
		if session.isRunning() {
			dialog.ShowError(errors.New("stop recording before opening editor"), w)
			return
		}
		openEditor()
	}

	stopButton.OnTapped = func() {
		stopRecordingAndOpenEditor()
	}

	startButton.OnTapped = func() {
		displays := screenshot.NumActiveDisplays()
		if displays == 0 {
			dialog.ShowError(errors.New("no active display found"), w)
			return
		}
		captureRect := screenshot.GetDisplayBounds(0)
		rectLabel.SetText(fmt.Sprintf("Capture area: full primary display (%dx%d)", captureRect.Dx(), captureRect.Dy()))
		fps, err := strconv.Atoi(fpsEntry.Text)
		if err != nil {
			dialog.ShowError(errors.New("fps must be a whole number"), w)
			return
		}
		if err := session.start(captureRect, fps); err != nil {
			dialog.ShowError(err, w)
			return
		}
		trimStartSec = 0
		trimEndSec = 0
		useCrop = false
		cropRect = image.Rectangle{}
		lastSnapshot = nil
		stopPreview()
		previewImage.Image = nil
		previewImage.Refresh()
		previewLabel.SetText("Export Preview: none yet")
		editLabel.SetText("Editor: recording in progress")
		startButton.Disable()
		stopButton.SetText("Stop Recording")
		stopButton.Enable()
		status.SetText("Recording... click Stop Recording or press Ctrl+Shift+S to stop. Minimize window if desired.")
	}

	content := container.NewVBox(
		widget.NewLabelWithStyle("GIF Screen Capture", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		rectLabel,
		hotkeyLabel,
		editLabel,
		status,
		container.NewGridWithColumns(2,
			widget.NewLabel("Frame Capture Rate (FPS)"), fpsEntry,
		),
		container.NewGridWithColumns(4, startButton, stopButton, editButton, exportButton),
		widget.NewSeparator(),
		previewLabel,
		previewImage,
	)
	mainContent = container.NewPadded(content)
	w.SetContent(mainContent)
	w.ShowAndRun()
}
