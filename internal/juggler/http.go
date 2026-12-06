package juggler

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/schorsch3000/PixMQ/internal/asset"
	"github.com/schorsch3000/PixMQ/internal/canvas"
	"github.com/schorsch3000/PixMQ/internal/device"
	"github.com/schorsch3000/PixMQ/internal/render"
	"github.com/schorsch3000/PixMQ/internal/scene"
)

// The HTTP API does what the MQTT topics do, plus image uploads. Configs
// written through it go to MQTT like any other config. See README.md.

const (
	maxRequestBody = 16 << 20
	drawWait       = 30 * time.Second
)

var configKinds = []string{"device", "scene", "group", "screen", "variable"}

var httpOpID atomic.Int64

// rememberConfig keeps the documents of pixmq/config/<kind>/<id> for the
// HTTP API.
func (j *Juggler) rememberConfig(kind, id string, payload []byte) {
	j.mu.Lock()
	defer j.mu.Unlock()
	docs := j.configDocs[kind]
	if docs == nil {
		docs = map[string]json.RawMessage{}
		j.configDocs[kind] = docs
	}
	if len(payload) == 0 || !json.Valid(payload) {
		delete(docs, id)
		return
	}
	docs[id] = append(json.RawMessage(nil), payload...)
}

func (j *Juggler) httpHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/config/{kind}", j.httpConfigList)
	mux.HandleFunc("GET /api/v1/config/{kind}/{id}", j.httpConfigGet)
	mux.HandleFunc("PUT /api/v1/config/{kind}/{id}", j.httpConfigPut)
	mux.HandleFunc("DELETE /api/v1/config/{kind}/{id}", j.httpConfigDelete)
	mux.HandleFunc("GET /api/v1/devices", j.httpDevices)
	mux.HandleFunc("GET /api/v1/relays", j.httpRelays)
	mux.HandleFunc("GET /api/v1/library", j.httpLibraryInfo)
	mux.HandleFunc("GET /api/v1/library/{type}/{category}", j.httpLibraryList)
	mux.HandleFunc("GET /api/v1/library/file/{id}", j.httpLibraryFile)
	mux.HandleFunc("POST /api/v1/library/import", j.httpLibraryImport)
	mux.HandleFunc("POST /api/v1/library/download-all", j.httpLibraryDownloadAll)
	mux.HandleFunc("DELETE /api/v1/library/download-all", j.httpLibraryCancel)
	mux.HandleFunc("DELETE /api/v1/relays/{id}", j.httpRelayForget)
	mux.HandleFunc("POST /api/v1/devices/{id}/reconnect", j.httpReconnect)
	mux.HandleFunc("GET /api/v1/screens", j.httpScreens)
	mux.HandleFunc("GET /api/v1/screens/{id}", j.httpScreen)
	mux.HandleFunc("POST /api/v1/screens/{id}/cmd/{command}", j.httpCommand)
	mux.HandleFunc("POST /api/v1/screens/{id}/draw", j.httpDraw)
	mux.HandleFunc("GET /api/v1/assets", j.httpAssetList)
	mux.HandleFunc("POST /api/v1/assets", j.httpAssetPut)
	mux.HandleFunc("GET /api/v1/assets/{id}", j.httpAssetGet)
	mux.HandleFunc("DELETE /api/v1/assets/{id}", j.httpAssetDelete)
	mux.HandleFunc("GET /api/v1/screens/{id}/preview", j.httpScreenPreview)
	mux.HandleFunc("POST /api/v1/preview", j.httpPreview)
	mux.HandleFunc("GET /api/v1/grid", j.httpGrid)
	mux.HandleFunc("POST /api/v1/grid", j.httpGrid)
	mux.HandleFunc("GET /api/v1/info", j.httpInfo)
	mux.HandleFunc("GET /api/v1/media", j.httpMedia)
	mux.HandleFunc("GET /api/v1/testcard", j.httpTestCard)
	mux.HandleFunc("GET /api/v1/variables", j.httpVariables)
	mux.HandleFunc("GET /api/v1/variables/{name}", j.httpVariable)
	mux.HandleFunc("PUT /api/v1/variables/{name}", j.httpVariableSet)
	mux.HandleFunc("DELETE /api/v1/variables/{name}", j.httpVariableDelete)
	mux.HandleFunc("POST /api/v1/query", j.httpVariableQuery)
	mux.HandleFunc("POST /api/v1/devices/{id}/calibrate", j.httpCalibrate)
	mux.HandleFunc("DELETE /api/v1/devices/{id}/calibrate", j.httpCalibrateEnd)
	mux.HandleFunc("PUT /api/v1/assets/{id}/name", j.httpAssetRename)

	ui := webHandler(j.cfg.WebDir)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			ui.ServeHTTP(w, r) // the web interface asks for the token itself
			return
		}
		if j.cfg.HTTPToken != "" {
			want := "Bearer " + j.cfg.HTTPToken
			if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte(want)) != 1 {
				w.Header().Set("WWW-Authenticate", "Bearer")
				httpError(w, http.StatusUnauthorized, "missing or wrong token")
				return
			}
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxRequestBody)
		mux.ServeHTTP(w, r)
	})
}

func httpJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func httpError(w http.ResponseWriter, status int, msg string) {
	httpJSON(w, status, map[string]string{"error": msg})
}

func validKind(w http.ResponseWriter, kind string) bool {
	if !slices.Contains(configKinds, kind) {
		httpError(w, http.StatusNotFound, fmt.Sprintf("unknown config kind %q, want one of %v", kind, configKinds))
		return false
	}
	return true
}

func (j *Juggler) httpConfigList(w http.ResponseWriter, r *http.Request) {
	kind := r.PathValue("kind")
	if !validKind(w, kind) {
		return
	}
	j.mu.Lock()
	docs := map[string]json.RawMessage{}
	for id, doc := range j.configDocs[kind] {
		docs[id] = doc
	}
	j.mu.Unlock()
	httpJSON(w, http.StatusOK, docs)
}

func (j *Juggler) httpConfigGet(w http.ResponseWriter, r *http.Request) {
	kind, id := r.PathValue("kind"), r.PathValue("id")
	if !validKind(w, kind) {
		return
	}
	j.mu.Lock()
	doc, ok := j.configDocs[kind][id]
	j.mu.Unlock()
	if !ok {
		httpError(w, http.StatusNotFound, "no such config")
		return
	}
	httpJSON(w, http.StatusOK, doc)
}

// httpConfigPut checks a document and publishes it as the retained config.
func (j *Juggler) httpConfigPut(w http.ResponseWriter, r *http.Request) {
	kind, id := r.PathValue("kind"), r.PathValue("id")
	if !validKind(w, kind) {
		return
	}
	if strings.ContainsAny(id, "/+#") || id == "" {
		httpError(w, http.StatusBadRequest, "invalid id")
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := checkConfig(kind, body); err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := j.broker.Publish(j.topic("config", kind, id), true, body); err != nil {
		httpError(w, http.StatusBadGateway, "broker: "+err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func checkConfig(kind string, body []byte) error {
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		return fmt.Errorf("not a JSON object: %w", err)
	}
	switch kind {
	case "scene":
		_, err := scene.Parse(body)
		return err
	case "group":
		var g groupConfig
		if err := json.Unmarshal(body, &g); err != nil {
			return err
		}
		if g.Type != "mirror" && g.Type != "tiled" {
			return fmt.Errorf("unknown group type %q", g.Type)
		}
	case "screen":
		var s screenConfig
		return json.Unmarshal(body, &s)
	case "variable":
		return checkVariableConfig(body)
	}
	return nil
}

func (j *Juggler) httpConfigDelete(w http.ResponseWriter, r *http.Request) {
	kind, id := r.PathValue("kind"), r.PathValue("id")
	if !validKind(w, kind) {
		return
	}
	if err := j.broker.Publish(j.topic("config", kind, id), true, nil); err != nil {
		httpError(w, http.StatusBadGateway, "broker: "+err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type deviceView struct {
	ID       string          `json:"id"`
	Status   device.Status   `json:"status"`
	Info     device.Info     `json:"info"`
	Size     int             `json:"size,omitempty"`
	Activity device.Activity `json:"activity"`
	// the Juggler's side: which screen controls the display, whether it is
	// rendering for it, whether it is being calibrated
	Screen      string    `json:"screen,omitempty"`
	Preparing   time.Time `json:"preparing,omitzero"`
	Calibrating bool      `json:"calibrating,omitempty"`
}

func (j *Juggler) httpDevices(w http.ResponseWriter, r *http.Request) {
	var list []deviceView
	for _, d := range j.bus.Devices() {
		if d.Info().MAC == "" {
			continue // not a display a relay has seen
		}
		j.mu.Lock()
		v := deviceView{ID: d.ID, Status: d.Status(), Info: d.Info(), Size: j.sizeLocked(d.ID), Activity: d.Activity(),
			Preparing: j.preparing[d.ID], Calibrating: j.calibrations[d.ID] != nil}
		if s := j.ownerLocked(d.ID); s != "" && (j.screens[s] != screenConfig{}) {
			v.Screen = s
		}
		j.mu.Unlock()
		list = append(list, v)
	}
	slices.SortFunc(list, func(a, b deviceView) int { return strings.Compare(a.ID, b.ID) })
	httpJSON(w, http.StatusOK, list)
}

func (j *Juggler) httpScreens(w http.ResponseWriter, r *http.Request) {
	j.mu.Lock()
	states := map[string]screenState{}
	for id, s := range j.states {
		states[id] = s
	}
	j.mu.Unlock()
	httpJSON(w, http.StatusOK, states)
}

func (j *Juggler) httpScreen(w http.ResponseWriter, r *http.Request) {
	j.mu.Lock()
	s, ok := j.states[r.PathValue("id")]
	j.mu.Unlock()
	if !ok {
		httpError(w, http.StatusNotFound, "no such screen (or it has no screen config)")
		return
	}
	httpJSON(w, http.StatusOK, s)
}

func (j *Juggler) httpCommand(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	value := strings.Trim(strings.TrimSpace(string(body)), `"`)
	res := j.command(r.PathValue("id"), r.PathValue("command"), value)
	status := http.StatusOK
	if !res.OK {
		status = http.StatusBadRequest
	}
	httpJSON(w, status, res)
}

// httpDraw takes draw operations (JSON) or an image (image/* body, shown
// with the query parameters layer, rect "x,y,w,h", fit and alpha) and
// answers with the results once the operations ran.
func (j *Juggler) httpDraw(w http.ResponseWriter, r *http.Request) {
	screen := r.PathValue("id")
	body, err := io.ReadAll(r.Body)
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	var ops []canvas.Op
	if strings.HasPrefix(r.Header.Get("Content-Type"), "image/") {
		op, err := j.imageOp(body, r)
		if err != nil {
			httpError(w, http.StatusBadRequest, err.Error())
			return
		}
		ops = []canvas.Op{op}
	} else if ops, err = canvas.ParseOps(body); err != nil {
		httpError(w, http.StatusBadRequest, "invalid draw operation: "+err.Error())
		return
	}

	// wait for each operation's result, by id
	waits := make([]chan drawResult, len(ops))
	j.mu.Lock()
	for i := range ops {
		if ops[i].ID == "" {
			ops[i].ID = fmt.Sprintf("http-%d", httpOpID.Add(1))
		}
		waits[i] = make(chan drawResult, 1)
		j.waiters[screen+"/"+ops[i].ID] = waits[i]
	}
	j.mu.Unlock()
	defer func() {
		j.mu.Lock()
		for _, op := range ops {
			delete(j.waiters, screen+"/"+op.ID)
		}
		j.mu.Unlock()
	}()

	j.draw(screen, ops)
	results := make([]drawResult, len(ops))
	timeout := time.After(drawWait)
	status := http.StatusOK
	for i, ch := range waits {
		select {
		case results[i] = <-ch:
		case <-timeout:
			results[i] = drawResult{V: 1, ID: ops[i].ID, Error: "no result yet (no display ready?)"}
			status = http.StatusAccepted
			continue
		case <-r.Context().Done():
			return
		}
		if !results[i].OK && status == http.StatusOK {
			status = http.StatusBadRequest
		}
	}
	httpJSON(w, status, results)
}

// imageOp stores an uploaded image and makes an image operation of it.
func (j *Juggler) imageOp(body []byte, r *http.Request) (canvas.Op, error) {
	if j.uploads == nil {
		return canvas.Op{}, errors.New("image uploads need a data directory (-data)")
	}
	m, err := j.uploads.Put(body, r.URL.Query().Get("name"))
	if err != nil {
		return canvas.Op{}, err
	}
	id := m.ID
	q := r.URL.Query()
	op := canvas.Op{Op: "image", URL: asset.Scheme + ":" + id, Layer: q.Get("layer"), Fit: q.Get("fit"), ID: q.Get("id")}
	if s := q.Get("rect"); s != "" {
		for _, part := range strings.Split(s, ",") {
			v, err := strconv.Atoi(strings.TrimSpace(part))
			if err != nil {
				return canvas.Op{}, fmt.Errorf("rect: %q is not a number", part)
			}
			op.Rect = append(op.Rect, v)
		}
	}
	if s := q.Get("alpha"); s != "" {
		a, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return canvas.Op{}, fmt.Errorf("alpha: %q is not a number", s)
		}
		op.Alpha = &a
	}
	return op, nil
}

func (j *Juggler) httpAssetList(w http.ResponseWriter, r *http.Request) {
	if j.uploads == nil {
		httpError(w, http.StatusServiceUnavailable, "image uploads need a data directory (-data)")
		return
	}
	ids, err := j.uploads.List()
	if err != nil {
		httpError(w, http.StatusInternalServerError, err.Error())
		return
	}
	used := j.usedAssets()
	list := []assetView{}
	for _, id := range ids {
		if m, err := j.uploads.Meta(id); err == nil {
			list = append(list, assetView{Meta: m, URL: asset.Scheme + ":" + id, Used: used[id]})
		}
	}
	httpJSON(w, http.StatusOK, list)
}

func (j *Juggler) httpAssetPut(w http.ResponseWriter, r *http.Request) {
	if j.uploads == nil {
		httpError(w, http.StatusServiceUnavailable, "image uploads need a data directory (-data)")
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	m, err := j.uploads.Put(body, r.URL.Query().Get("name"))
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	httpJSON(w, http.StatusCreated, assetView{Meta: m, URL: asset.Scheme + ":" + m.ID})
}

// assetView is an asset in the API: its metadata, the URL to use, and
// whether a config or the layers of a screen use it.
type assetView struct {
	asset.Meta
	URL  string `json:"url"`
	Used bool   `json:"used"`
}

var assetRef = regexp.MustCompile(asset.Scheme + `:([0-9a-f]{32})`)

// usedAssets finds the assets the configs and the layers of interactive
// screens refer to.
func (j *Juggler) usedAssets() map[string]bool {
	j.mu.Lock()
	var docs []byte
	for _, kind := range j.configDocs {
		for _, doc := range kind {
			docs = append(docs, doc...)
		}
	}
	for _, l := range j.layerLogs {
		b, _ := json.Marshal(l.Ops)
		docs = append(docs, b...)
	}
	for _, ops := range j.drawQueue {
		b, _ := json.Marshal(ops)
		docs = append(docs, b...)
	}
	j.mu.Unlock()
	used := map[string]bool{}
	for _, m := range assetRef.FindAllSubmatch(docs, -1) {
		used[string(m[1])] = true
	}
	return used
}

// httpAssetRename sets an asset's name (the body, plain text).
func (j *Juggler) httpAssetRename(w http.ResponseWriter, r *http.Request) {
	if j.uploads == nil {
		httpError(w, http.StatusServiceUnavailable, "image uploads need a data directory (-data)")
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	m, err := j.uploads.Rename(r.PathValue("id"), strings.TrimSpace(string(body)))
	if errors.Is(err, asset.ErrNotFound) {
		httpError(w, http.StatusNotFound, err.Error())
		return
	} else if err != nil {
		httpError(w, http.StatusInternalServerError, err.Error())
		return
	}
	httpJSON(w, http.StatusOK, assetView{Meta: m, URL: asset.Scheme + ":" + m.ID, Used: j.usedAssets()[m.ID]})
}

func (j *Juggler) httpAssetGet(w http.ResponseWriter, r *http.Request) {
	if j.uploads == nil {
		httpError(w, http.StatusServiceUnavailable, "image uploads need a data directory (-data)")
		return
	}
	data, err := j.uploads.Get(r.PathValue("id"))
	if errors.Is(err, asset.ErrNotFound) {
		httpError(w, http.StatusNotFound, err.Error())
		return
	} else if err != nil {
		httpError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", http.DetectContentType(data))
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable") // content addressed
	w.Write(render.LoopForever(data))                                      // browsers play GIFs without a loop count once
}

func (j *Juggler) httpAssetDelete(w http.ResponseWriter, r *http.Request) {
	if j.uploads == nil {
		httpError(w, http.StatusServiceUnavailable, "image uploads need a data directory (-data)")
		return
	}
	err := j.uploads.Delete(r.PathValue("id"))
	if errors.Is(err, asset.ErrNotFound) {
		httpError(w, http.StatusNotFound, err.Error())
		return
	} else if err != nil {
		httpError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
