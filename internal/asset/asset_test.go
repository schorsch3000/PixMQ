package asset

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/schorsch3000/PixMQ/internal/testpattern"
)

func TestStore(t *testing.T) {
	s, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	png := testpattern.Solid(4, testpattern.Red)
	m, err := s.Put(png, "")
	if err != nil {
		t.Fatal(err)
	}
	id := m.ID
	if m.Format != "png" || m.Width != 4 || m.Size != len(png) {
		t.Errorf("meta %+v", m)
	}
	if again, _ := s.Put(png, "red.png"); again.ID != id || again.Name != "red.png" {
		t.Errorf("the same image again: %+v, want id %s named red.png", again, id)
	}
	if m, _ := s.Meta(id); m.Name != "red.png" {
		t.Errorf("name not kept: %+v", m)
	}
	if _, err := s.Put([]byte("not an image"), ""); err == nil {
		t.Error("stored something that is no image")
	}

	f := NewFetcher(time.Second)
	f.Store = s
	got, err := f.Get(context.Background(), "asset:"+id)
	if err != nil || string(got) != string(png) {
		t.Fatalf("fetch asset: %v", err)
	}
	if ids, _ := s.List(); len(ids) != 1 || ids[0] != id {
		t.Errorf("list %v", ids)
	}
	if err := s.Delete(id); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Get(context.Background(), "asset:"+id); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted asset: %v", err)
	}
	if _, err := s.Get("../../etc/passwd"); !errors.Is(err, ErrNotFound) {
		t.Errorf("path in id: %v", err)
	}
}

func TestFileRoot(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(dir+"/assets", 0o755)
	os.WriteFile(dir+"/assets/a.txt", []byte("hello"), 0o644)
	f := NewFetcher(time.Second)
	f.AllowFiles, f.FileRoot = true, dir
	if b, err := f.Get(context.Background(), "file:///assets/a.txt"); err != nil || string(b) != "hello" {
		t.Errorf("got %q, %v", b, err)
	}
	if _, err := f.Get(context.Background(), "file:///../../etc/passwd"); err == nil {
		t.Error("read outside the root")
	}
}
