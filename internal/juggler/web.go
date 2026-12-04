package juggler

import (
	"embed"
	"io/fs"
	"net/http"
	"os"
)

// The web interface: static files that use the HTTP API, served at "/".

//go:embed web
var webFiles embed.FS

// webHandler serves the embedded files, or those in dir (for working on
// the interface without rebuilding).
func webHandler(dir string) http.Handler {
	files, _ := fs.Sub(webFiles, "web")
	if dir != "" {
		files = os.DirFS(dir)
	}
	fileServer := http.FileServerFS(files)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache") // revalidate: new versions show up at once
		fileServer.ServeHTTP(w, r)
	})
}
