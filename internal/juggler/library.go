package juggler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/schorsch3000/PixMQ/internal/asset"
	"github.com/schorsch3000/PixMQ/internal/cloud"
	"github.com/schorsch3000/PixMQ/internal/render"
)

// The library of the official app (internal/cloud), browsable in the web
// interface. Pictures are imported into the asset store, named
// "library/<type>/<category>/<WxH>/<id>"; downloaded files are kept in
// <data>/library so thumbnails load once.

const (
	libraryListTTL   = time.Hour
	libraryPageSize  = 30
	libraryWorkers   = 4
	libraryFileHost  = "images.heaton.com.cn"
	libraryNameStart = "library/"
)

type library struct {
	client   *cloud.Client
	dir      string // file cache
	fileHost string // where the pictures come from (libraryFileHost; tests change it)

	mu    sync.Mutex
	pages map[string]libraryPage // list cache
	job   *libraryJob
	index map[string]string // library name -> asset ID; nil until loaded
}

type libraryPage struct {
	page *cloud.Page
	at   time.Time
}

// libraryJob is "download all".
type libraryJob struct {
	Running  bool      `json:"running"`
	Started  time.Time `json:"started"`
	Finished time.Time `json:"finished,omitzero"`
	Size     string    `json:"size"`
	Listed   bool      `json:"listed"` // the total is complete
	Total    int       `json:"total"`
	Done     int       `json:"done"` // imported now or before
	New      int       `json:"new"`  // imported by this job
	Failed   int       `json:"failed"`
	Error    string    `json:"error,omitempty"`
	Current  string    `json:"current,omitempty"`
	cancel   context.CancelFunc
}

func newLibrary(dataDir string) *library {
	l := &library{client: cloud.NewClient(), fileHost: libraryFileHost, pages: map[string]libraryPage{}}
	if dataDir != "" {
		l.dir = filepath.Join(dataDir, "library")
	}
	return l
}

// libraryTarget is the panel the pictures are listed for: ?device=<id>,
// else ?size=<w>x<h>, else 32x32 of the usual panel.
func (j *Juggler) libraryTarget(r *http.Request) (cloud.Device, int, int, error) {
	dev, w, h := cloud.DefaultDevice, 32, 32
	if id := r.URL.Query().Get("device"); id != "" {
		d := j.bus.Device(id)
		if ad, ok := cloud.DeviceFromAdvertisement(d.Info().ManufacturerData["5254"]); ok {
			dev = ad
		}
		j.mu.Lock()
		if s := j.sizeLocked(id); s > 0 {
			w, h = s, s
		}
		j.mu.Unlock()
	}
	if s := r.URL.Query().Get("size"); s != "" {
		ws, hs, _ := strings.Cut(s, "x")
		var err1, err2 error
		w, err1 = strconv.Atoi(ws)
		h, err2 = strconv.Atoi(hs)
		if err1 != nil || err2 != nil || w <= 0 || h <= 0 {
			return dev, 0, 0, errors.New("size: <width>x<height>")
		}
	}
	return dev, w, h, nil
}

func libraryAssetName(typ, category string, w, h, id int) string {
	return fmt.Sprintf("%s%s/%s/%dx%d/%d", libraryNameStart, typ, category, w, h, id)
}

// importedLibrary maps library names to the IDs of the assets that hold
// them (one asset may hold several: the store keeps an image once).
func (j *Juggler) importedLibrary() map[string]string {
	l := j.library
	l.mu.Lock()
	defer l.mu.Unlock()
	l.loadIndexLocked()
	out := map[string]string{}
	for name, id := range l.index {
		if j.uploads != nil {
			if _, err := j.uploads.Meta(id); err == nil {
				out[name] = id // still there
			}
		}
	}
	return out
}

func (l *library) loadIndexLocked() {
	if l.index != nil {
		return
	}
	l.index = map[string]string{}
	if l.dir != "" {
		if b, err := os.ReadFile(filepath.Join(l.dir, "index.json")); err == nil {
			json.Unmarshal(b, &l.index)
		}
	}
}

func (l *library) remember(name, assetID string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.loadIndexLocked()
	l.index[name] = assetID
	if l.dir == "" {
		return
	}
	b, _ := json.Marshal(l.index)
	path := filepath.Join(l.dir, "index.json")
	if os.MkdirAll(l.dir, 0o755) == nil && os.WriteFile(path+".tmp", b, 0o644) == nil {
		os.Rename(path+".tmp", path)
	}
}

func (j *Juggler) httpLibraryInfo(w http.ResponseWriter, r *http.Request) {
	job := j.library.jobStatus()
	httpJSON(w, http.StatusOK, map[string]any{
		"categories": cloud.Categories,
		"types":      []string{cloud.Animation, cloud.Image},
		"job":        job,
		"imported":   len(j.importedLibrary()),
	})
}

// listPage returns a page of the library, cached for a while.
func (j *Juggler) listPage(ctx context.Context, dev cloud.Device, typ, category string, w, h, page, count int) (*cloud.Page, error) {
	key := fmt.Sprint(dev, typ, category, w, h, page, count)
	l := j.library
	l.mu.Lock()
	cached, ok := l.pages[key]
	l.mu.Unlock()
	if ok && time.Since(cached.at) < libraryListTTL {
		return cached.page, nil
	}
	p, err := l.client.List(ctx, dev, typ, category, w, h, page, count)
	if err != nil {
		return nil, err
	}
	l.mu.Lock()
	l.pages[key] = libraryPage{p, time.Now()}
	l.mu.Unlock()
	return p, nil
}

type libraryItemView struct {
	cloud.Item
	Asset string `json:"asset,omitempty"` // asset ID once imported
}

func (j *Juggler) httpLibraryList(w http.ResponseWriter, r *http.Request) {
	typ, category := r.PathValue("type"), r.PathValue("category")
	dev, width, height, err := j.libraryTarget(r)
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	page = max(page, 1)
	p, err := j.listPage(r.Context(), dev, typ, category, width, height, page, libraryPageSize)
	if err != nil {
		httpError(w, http.StatusBadGateway, err.Error())
		return
	}
	imported := j.importedLibrary()
	items := make([]libraryItemView, 0, len(p.Items))
	for _, it := range p.Items {
		items = append(items, libraryItemView{it, imported[libraryAssetName(typ, category, width, height, it.ID)]})
	}
	httpJSON(w, http.StatusOK, map[string]any{
		"total": p.Total, "pages": p.Pages, "page": p.Page, "items": items, "width": width, "height": height,
	})
}

// libraryFile downloads a picture once and keeps it in the cache.
func (j *Juggler) libraryFile(ctx context.Context, id int, fileURL string) ([]byte, error) {
	l := j.library
	u, err := url.Parse(fileURL)
	if err != nil || u.Host != l.fileHost || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, fmt.Errorf("not a library file: %q", fileURL)
	}
	var path string
	if l.dir != "" {
		path = filepath.Join(l.dir, strconv.Itoa(id))
		if data, err := os.ReadFile(path); err == nil {
			return data, nil
		}
	}
	data, err := l.client.Download(ctx, fileURL)
	if err != nil {
		return nil, err
	}
	if path != "" {
		if err := os.MkdirAll(l.dir, 0o755); err == nil {
			os.WriteFile(path+".tmp", data, 0o644)
			os.Rename(path+".tmp", path)
		}
	}
	return data, nil
}

// httpLibraryFile serves a picture of the library (thumbnails).
func (j *Juggler) httpLibraryFile(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		httpError(w, http.StatusBadRequest, "id")
		return
	}
	data, err := j.libraryFile(r.Context(), id, r.URL.Query().Get("url"))
	if err != nil {
		httpError(w, http.StatusBadGateway, err.Error())
		return
	}
	w.Header().Set("Content-Type", http.DetectContentType(data))
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.Write(render.LoopForever(data)) // browsers play GIFs without a loop count once
}

type libraryImport struct {
	ID       int    `json:"id"`
	URL      string `json:"url"`
	Type     string `json:"type"`
	Category string `json:"category"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
}

func (j *Juggler) importLibraryItem(ctx context.Context, it libraryImport) (asset.Meta, error) {
	if j.uploads == nil {
		return asset.Meta{}, errors.New("importing needs a data directory (-data)")
	}
	data, err := j.libraryFile(ctx, it.ID, it.URL)
	if err != nil {
		return asset.Meta{}, err
	}
	name := libraryAssetName(it.Type, it.Category, it.Width, it.Height, it.ID)
	m, err := j.uploads.Put(data, name)
	if err == nil {
		j.library.remember(name, m.ID)
	}
	return m, err
}

// httpLibraryImport copies a picture into the image library.
func (j *Juggler) httpLibraryImport(w http.ResponseWriter, r *http.Request) {
	var it libraryImport
	body, err := io.ReadAll(r.Body)
	if err == nil {
		err = json.Unmarshal(body, &it)
	}
	if err != nil || it.ID == 0 || it.Type == "" || it.Category == "" || it.Width == 0 || it.Height == 0 {
		httpError(w, http.StatusBadRequest, "want id, url, type, category, width and height")
		return
	}
	m, err := j.importLibraryItem(r.Context(), it)
	if err != nil {
		httpError(w, http.StatusBadGateway, err.Error())
		return
	}
	httpJSON(w, http.StatusOK, assetView{Meta: m, URL: asset.Scheme + ":" + m.ID})
}

// httpLibraryDownloadAll starts importing the whole library for a panel.
func (j *Juggler) httpLibraryDownloadAll(w http.ResponseWriter, r *http.Request) {
	if j.uploads == nil {
		httpError(w, http.StatusServiceUnavailable, "importing needs a data directory (-data)")
		return
	}
	dev, width, height, err := j.libraryTarget(r)
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	l := j.library
	l.mu.Lock()
	if l.job != nil && l.job.Running {
		l.mu.Unlock()
		httpError(w, http.StatusConflict, "a download is already running")
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	job := &libraryJob{Running: true, Started: time.Now(), Size: fmt.Sprintf("%dx%d", width, height), cancel: cancel}
	l.job = job
	l.mu.Unlock()
	j.log.Info("library download started", "size", job.Size)
	go j.downloadAll(ctx, job, dev, width, height)
	httpJSON(w, http.StatusAccepted, l.jobStatus())
}

// jobStatus is a copy of the download job, nil if there was none.
func (l *library) jobStatus() *libraryJob {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.job == nil {
		return nil
	}
	c := *l.job
	return &c
}

func (j *Juggler) httpLibraryCancel(w http.ResponseWriter, r *http.Request) {
	l := j.library
	l.mu.Lock()
	job := l.job
	l.mu.Unlock()
	if job == nil || !job.Running {
		httpError(w, http.StatusNotFound, "no download running")
		return
	}
	job.cancel()
	w.WriteHeader(http.StatusNoContent)
}

func (j *Juggler) downloadAll(ctx context.Context, job *libraryJob, dev cloud.Device, w, h int) {
	l := j.library
	update := func(f func()) {
		l.mu.Lock()
		f()
		l.mu.Unlock()
	}
	defer func() {
		update(func() {
			job.Running, job.Finished, job.Current = false, time.Now(), ""
			if ctx.Err() != nil && job.Error == "" {
				job.Error = "cancelled"
			}
		})
		j.log.Info("library download ended", "new", job.New, "failed", job.Failed, "err", job.Error)
	}()

	// first the whole list, so the progress has a total
	var all []libraryImport
	for _, typ := range []string{cloud.Animation, cloud.Image} {
		for _, cat := range cloud.Categories {
			for page := 1; ; page++ {
				if ctx.Err() != nil {
					return
				}
				update(func() { job.Current = fmt.Sprintf("listing %s %s, page %d", cat.Name, typ, page) })
				p, err := j.listPage(ctx, dev, typ, cat.ID, w, h, page, 50)
				if err != nil {
					update(func() { job.Error = err.Error() })
					return
				}
				for _, it := range p.Items {
					all = append(all, libraryImport{ID: it.ID, URL: it.URL, Type: typ, Category: cat.ID, Width: w, Height: h})
				}
				update(func() { job.Total = len(all) })
				if page >= p.Pages || len(p.Items) == 0 {
					break
				}
			}
		}
	}
	update(func() { job.Listed = true })

	imported := j.importedLibrary()
	work := make(chan libraryImport)
	var wg sync.WaitGroup
	for range libraryWorkers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for it := range work {
				_, err := j.importLibraryItem(ctx, it)
				update(func() {
					job.Done++
					if err != nil {
						job.Failed++
						if ctx.Err() == nil {
							job.Error = fmt.Sprintf("%d: %v", it.ID, err)
						}
					} else {
						job.New++
					}
				})
			}
		}()
	}
	for _, it := range all {
		if imported[libraryAssetName(it.Type, it.Category, it.Width, it.Height, it.ID)] != "" {
			update(func() { job.Done++ })
			continue
		}
		update(func() { job.Current = fmt.Sprintf("%s %s #%d", it.Category, it.Type, it.ID) })
		select {
		case work <- it:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
	}
	close(work)
	wg.Wait()
}
