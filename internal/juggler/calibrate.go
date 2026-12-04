package juggler

import (
	"context"
	"encoding/json"
	"image"
	"image/color"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/schorsch3000/PixMQ/internal/idm"
	"github.com/schorsch3000/PixMQ/internal/render"
)

// Colour calibration: while the web interface adjusts a display's white
// balance, the display shows a test picture with the values being tried,
// and its screen pauses. Calibration ends on request, or calibrateIdle
// after the last change (e.g. when the browser was closed).

var calibrateIdle = 5 * time.Minute // shortened by tests

type calibrateRequest struct {
	WhiteBalance [3]int  `json:"white_balance"` // 0 to 255 per channel
	Gamma        float64 `json:"gamma"`         // 0: the display's
	URL          string  `json:"url"`           // a picture instead of the test card
}

// calibrating tells whether a display shows a calibration picture.
func (j *Juggler) calibrating(deviceID string) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	_, ok := j.calibrations[deviceID]
	return ok
}

func (j *Juggler) httpCalibrate(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req calibrateRequest
	body, err := io.ReadAll(r.Body)
	if err == nil {
		err = json.Unmarshal(body, &req)
	}
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	for _, v := range req.WhiteBalance {
		if v < 0 || v > 255 {
			httpError(w, http.StatusBadRequest, "white_balance: three values from 0 to 255")
			return
		}
	}
	d := j.bus.Device(id)
	if !d.Connected() {
		httpError(w, http.StatusConflict, "the display is not connected")
		return
	}

	j.mu.Lock()
	size := j.sizeLocked(id)
	t := j.targetLocked(id, size, size)
	_, already := j.calibrations[id]
	if timer := j.calibrations[id]; timer != nil {
		timer.Stop()
	}
	j.calibrations[id] = time.AfterFunc(calibrateIdle, func() { j.endCalibration(id) })
	j.mu.Unlock()
	if size == 0 {
		httpError(w, http.StatusConflict, "the panel size is not known yet")
		return
	}
	if !already {
		j.log.Info("calibration started", "device", id)
		j.kickDevice(id) // the screen lets go of the display
	}

	for i, v := range req.WhiteBalance {
		t.WhiteBalance[i] = float64(v) / 255
	}
	if req.Gamma > 0 {
		t.Gamma = req.Gamma
	}
	ctx, cancel := context.WithTimeout(r.Context(), previewTimeout)
	defer cancel()
	picture := &render.Media{Frames: []render.Frame{{Image: testCard(size)}}}
	if req.URL != "" {
		data, err := j.fetch(ctx, req.URL)
		if err == nil {
			picture, err = render.Decode(data)
		}
		if err == nil {
			picture, err = render.Scale(picture, size, size, render.Contain)
		}
		if err != nil {
			httpError(w, http.StatusUnprocessableEntity, err.Error())
			return
		}
		picture.Frames = picture.Frames[:1] // a still: quick to upload
	}
	picture, err = render.Rotate(picture, t.Rotation)
	if err != nil {
		httpError(w, http.StatusInternalServerError, err.Error())
		return
	}
	data, err := render.EncodePNG(t.Correct(picture))
	if err == nil {
		err = d.Upload(ctx, idm.TypeImage, data, idm.IndexShowNow, 0)
	}
	if err != nil {
		httpError(w, http.StatusBadGateway, err.Error())
		return
	}
	httpJSON(w, http.StatusOK, map[string]any{"ok": true, "ends_in_s": int(calibrateIdle.Seconds())})
}

func (j *Juggler) httpCalibrateEnd(w http.ResponseWriter, r *http.Request) {
	if !j.endCalibration(r.PathValue("id")) {
		httpError(w, http.StatusNotFound, "the display is not being calibrated")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// endCalibration gives the display back to its screen.
func (j *Juggler) endCalibration(id string) bool {
	j.mu.Lock()
	timer, ok := j.calibrations[id]
	delete(j.calibrations, id)
	j.mu.Unlock()
	if !ok {
		return false
	}
	timer.Stop()
	j.log.Info("calibration ended", "device", id)
	j.kickDevice(id)
	return true
}

// httpTestCard is the calibration test card, uncorrected, as PNG.
func (j *Juggler) httpTestCard(w http.ResponseWriter, r *http.Request) {
	size := 32
	if s := r.URL.Query().Get("size"); s != "" {
		var err error
		if size, err = strconv.Atoi(s); err != nil || size < 8 || size > 256 {
			httpError(w, http.StatusBadRequest, "size: 8 to 256")
			return
		}
	}
	data, err := render.EncodePNG(&render.Media{Frames: []render.Frame{{Image: testCard(size)}}})
	if err != nil {
		httpError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Write(data)
}

// testCard shows what white balance is judged by: white, greys, skin tones
// and the main colours. It is drawn on 32x32 and scaled to the panel.
func testCard(size int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	fill := func(x, y, w, h int, c color.RGBA) {
		for yy := y; yy < y+h; yy++ {
			for xx := x; xx < x+w; xx++ {
				img.SetRGBA(xx, yy, c)
			}
		}
	}
	rgb := func(r, g, b uint8) color.RGBA { return color.RGBA{r, g, b, 255} }
	// white and a light grey: the colour of white is what matters most
	fill(0, 0, 16, 8, rgb(255, 255, 255))
	fill(16, 0, 16, 8, rgb(190, 190, 190))
	// grey ramp
	for i := 0; i < 8; i++ {
		v := uint8(255 - i*32)
		fill(i*4, 8, 4, 4, rgb(v, v, v))
	}
	// skin tones, light to dark
	for i, c := range []color.RGBA{rgb(255, 219, 172), rgb(241, 194, 125), rgb(198, 134, 66), rgb(141, 85, 36)} {
		fill(i*8, 12, 8, 6, c)
	}
	// colours
	for i, c := range []color.RGBA{rgb(255, 0, 0), rgb(255, 128, 0), rgb(255, 255, 0), rgb(0, 200, 0),
		rgb(0, 255, 255), rgb(0, 0, 255), rgb(160, 0, 255), rgb(255, 0, 160)} {
		fill(i*4, 18, 4, 6, c)
	}
	// everyday colours: sky, grass, sunset, lavender
	for i, c := range []color.RGBA{rgb(135, 190, 235), rgb(90, 160, 60), rgb(250, 140, 80), rgb(190, 160, 220)} {
		fill(i*8, 24, 8, 8, c)
	}
	if size == 32 {
		return img
	}
	scaled, err := render.Scale(&render.Media{Frames: []render.Frame{{Image: img}}}, size, size, render.Stretch)
	if err != nil {
		return img
	}
	return scaled.Frames[0].Image
}
