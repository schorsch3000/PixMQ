package asset

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"  // decoders for the check of uploads
	_ "image/jpeg" //
	_ "image/png"  //
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"time"
)

// Scheme is the URL scheme of uploaded assets: "asset:<id>".
const Scheme = "asset"

// ErrNotFound means there is no asset with that id.
var ErrNotFound = errors.New("asset not found")

var idPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// Store keeps uploaded images in a directory, named by their content hash:
// the same image is stored once.
type Store struct {
	dir string
}

// NewStore uses dir for uploads, creating it if needed.
func NewStore(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return &Store{dir: dir}, nil
}

// Meta describes an asset. It is kept next to it in <id>.json.
type Meta struct {
	ID      string    `json:"id"`
	Name    string    `json:"name,omitempty"` // e.g. the uploaded file's name
	Format  string    `json:"format"`         // png, jpeg, gif
	Width   int       `json:"width"`
	Height  int       `json:"height"`
	Size    int       `json:"size"` // bytes
	Created time.Time `json:"created"`
}

// Put checks that data is a PNG, JPEG or GIF image and stores it. name is
// optional; the same image uploaded again gets it only if it has none.
func (s *Store) Put(data []byte, name string) (Meta, error) {
	if len(data) > maxSize {
		return Meta{}, fmt.Errorf("larger than %d bytes", maxSize)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return Meta{}, fmt.Errorf("not a PNG, JPEG or GIF image: %w", err)
	}
	sum := sha256.Sum256(data)
	id := hex.EncodeToString(sum[:16])
	path := filepath.Join(s.dir, id)
	if _, err := os.Stat(path); err == nil {
		m, err := s.Meta(id) // already there
		if err == nil && name != "" && m.Name == "" {
			m.Name = name
			err = s.writeMeta(m)
		}
		return m, err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return Meta{}, err
	}
	if err := os.Rename(tmp, path); err != nil {
		return Meta{}, err
	}
	m := Meta{ID: id, Name: name, Format: format, Width: cfg.Width, Height: cfg.Height, Size: len(data), Created: time.Now().UTC()}
	return m, s.writeMeta(m)
}

// Meta returns what is known about an asset. Assets stored before there
// was metadata get it from their content.
func (s *Store) Meta(id string) (Meta, error) {
	if !idPattern.MatchString(id) {
		return Meta{}, ErrNotFound
	}
	var m Meta
	if b, err := os.ReadFile(filepath.Join(s.dir, id+".json")); err == nil && json.Unmarshal(b, &m) == nil && m.ID == id {
		return m, nil
	}
	data, err := s.Get(id)
	if err != nil {
		return Meta{}, err
	}
	m = Meta{ID: id, Size: len(data)}
	if cfg, format, err := image.DecodeConfig(bytes.NewReader(data)); err == nil {
		m.Format, m.Width, m.Height = format, cfg.Width, cfg.Height
	}
	if fi, err := os.Stat(filepath.Join(s.dir, id)); err == nil {
		m.Created = fi.ModTime().UTC()
	}
	return m, nil
}

// Rename sets an asset's name.
func (s *Store) Rename(id, name string) (Meta, error) {
	m, err := s.Meta(id)
	if err != nil {
		return Meta{}, err
	}
	m.Name = name
	return m, s.writeMeta(m)
}

func (s *Store) writeMeta(m Meta) error {
	b, _ := json.Marshal(m)
	path := filepath.Join(s.dir, m.ID+".json")
	if err := os.WriteFile(path+".tmp", b, 0o644); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

// Get returns an asset's bytes.
func (s *Store) Get(id string) ([]byte, error) {
	if !idPattern.MatchString(id) {
		return nil, ErrNotFound
	}
	data, err := os.ReadFile(filepath.Join(s.dir, id))
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	}
	return data, err
}

// Delete removes an asset.
func (s *Store) Delete(id string) error {
	if !idPattern.MatchString(id) {
		return ErrNotFound
	}
	err := os.Remove(filepath.Join(s.dir, id))
	if errors.Is(err, os.ErrNotExist) {
		return ErrNotFound
	}
	os.Remove(filepath.Join(s.dir, id+".json"))
	return err
}

// List returns the ids of all assets.
func (s *Store) List() ([]string, error) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, e := range entries {
		if idPattern.MatchString(e.Name()) {
			ids = append(ids, e.Name())
		}
	}
	sort.Strings(ids)
	return ids, nil
}
