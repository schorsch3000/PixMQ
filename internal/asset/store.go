package asset

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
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

// Put checks that data is a PNG, JPEG or GIF image and stores it.
func (s *Store) Put(data []byte) (id string, err error) {
	if len(data) > maxSize {
		return "", fmt.Errorf("larger than %d bytes", maxSize)
	}
	if _, _, err := image.DecodeConfig(bytes.NewReader(data)); err != nil {
		return "", fmt.Errorf("not a PNG, JPEG or GIF image: %w", err)
	}
	sum := sha256.Sum256(data)
	id = hex.EncodeToString(sum[:16])
	path := filepath.Join(s.dir, id)
	if _, err := os.Stat(path); err == nil {
		return id, nil // already there
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return "", err
	}
	return id, os.Rename(tmp, path)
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
