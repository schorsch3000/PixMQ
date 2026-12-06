package juggler

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckDataDir(t *testing.T) {
	dir := t.TempDir()
	if err := checkDataDir(dir); err != nil {
		t.Fatal(err)
	}
	for _, sub := range []string{"assets", "library"} {
		if _, err := os.Stat(filepath.Join(dir, sub)); err != nil {
			t.Errorf("%s not created: %v", sub, err)
		}
	}
	if os.Getuid() == 0 {
		t.Skip("root can write anything")
	}
	assets := filepath.Join(dir, "assets")
	if err := os.Chmod(assets, 0o555); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(assets, 0o755)
	err := checkDataDir(dir)
	if err == nil || !strings.Contains(err.Error(), assets) || !strings.Contains(err.Error(), "chown") {
		t.Errorf("read-only assets: got %v", err)
	}
}
