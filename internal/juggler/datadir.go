package juggler

import (
	"fmt"
	"os"
	"path/filepath"
)

// checkDataDir makes sure the Juggler can write the data directory and
// the parts of it it uses. A directory it cannot write would only show
// later, as failing uploads; better not to start at all.
func checkDataDir(dir string) error {
	for _, d := range []string{dir, filepath.Join(dir, "assets"), filepath.Join(dir, "library")} {
		if err := checkWritable(d); err != nil {
			return fmt.Errorf("data directory %s is not writable for this process (user %d, group %d): %w; "+
				"give it to that user, e.g. chown -R %d:%d on the host directory or volume mounted there",
				d, os.Getuid(), os.Getgid(), err, os.Getuid(), os.Getgid())
		}
	}
	return nil
}

// checkWritable creates dir if needed and writes and removes a file in it.
func checkWritable(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".write-check-*")
	if err != nil {
		return err
	}
	name := f.Name()
	err = f.Close()
	if rerr := os.Remove(name); err == nil {
		err = rerr
	}
	return err
}
