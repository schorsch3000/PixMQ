// Package asset fetches images and animations by URL (http, https, file)
// and caches them.
package asset

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	// maxSize limits a download. A 64x64 GIF with 256 frames is about 1 MB.
	maxSize = 16 << 20

	// revalidateAfter is how long a cached asset is used without asking the
	// server whether it changed.
	revalidateAfter = 5 * time.Minute
)

// Fetcher downloads assets and keeps them in memory.
type Fetcher struct {
	// AllowFiles enables file URLs. Off by default: anyone who may write
	// the config could otherwise make the Juggler read local files.
	AllowFiles bool
	// FileRoot is the directory file URLs are read below: file:///a/b.png
	// is FileRoot/a/b.png. Empty: "/".
	FileRoot string

	// Store resolves "asset:<id>" URLs of uploaded images; nil: none.
	Store *Store

	client *http.Client

	mu    sync.Mutex
	cache map[string]*entry
}

type entry struct {
	data         []byte
	etag         string
	lastModified string
	checked      time.Time
}

// NewFetcher creates a fetcher with an HTTP timeout.
func NewFetcher(timeout time.Duration) *Fetcher {
	return &Fetcher{client: &http.Client{Timeout: timeout}, cache: map[string]*entry{}}
}

// Get returns the asset's bytes. Cached assets are revalidated with the
// server after a while; if the server cannot be reached, the cached copy
// is used.
func (f *Fetcher) Get(ctx context.Context, rawURL string) ([]byte, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	if u.Scheme == Scheme {
		if f.Store == nil {
			return nil, errors.New("no asset store (data directory) configured")
		}
		return f.Store.Get(u.Opaque)
	}
	if u.Scheme == "file" {
		if !f.AllowFiles {
			return nil, fmt.Errorf("file URLs are not enabled")
		}
		root := f.FileRoot
		if root == "" {
			root = "/"
		}
		return os.ReadFile(filepath.Join(root, filepath.Clean("/"+u.Path)))
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("unsupported URL scheme %q", u.Scheme)
	}

	f.mu.Lock()
	cached := f.cache[rawURL]
	f.mu.Unlock()
	if cached != nil && time.Since(cached.checked) < revalidateAfter {
		return cached.data, nil
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	if cached != nil {
		if cached.etag != "" {
			req.Header.Set("If-None-Match", cached.etag)
		}
		if cached.lastModified != "" {
			req.Header.Set("If-Modified-Since", cached.lastModified)
		}
	}
	resp, err := f.client.Do(req)
	if err != nil {
		if cached != nil {
			return cached.data, nil
		}
		return nil, err
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusNotModified && cached != nil:
		f.mu.Lock()
		cached.checked = time.Now()
		f.mu.Unlock()
		return cached.data, nil
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("%s: %s", rawURL, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxSize {
		return nil, fmt.Errorf("%s: larger than %d bytes", rawURL, maxSize)
	}
	f.mu.Lock()
	f.cache[rawURL] = &entry{
		data:         data,
		etag:         resp.Header.Get("ETag"),
		lastModified: resp.Header.Get("Last-Modified"),
		checked:      time.Now(),
	}
	f.mu.Unlock()
	return data, nil
}
