package juggler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/schorsch3000/PixMQ/internal/cloud"
	"github.com/schorsch3000/PixMQ/internal/testpattern"
)

func TestLibrary(t *testing.T) {
	e := start(t)
	srv := startHTTP(t, e, "")
	lib := cloud.TestServer(3, func(id int) []byte { return testpattern.GIF(8, 2, int64(id)) })
	t.Cleanup(lib.Close)
	u, _ := url.Parse(lib.URL)
	e.j.library.client.ListURL = lib.URL + "/list"
	e.j.library.fileHost = u.Host
	e.j.library.dir = t.TempDir()

	var page struct {
		Total int
		Items []struct {
			ID    int
			URL   string
			Asset string
		}
	}
	code, body := call(t, srv, "GET", "/api/v1/library/animation/festival", "", nil)
	json.Unmarshal([]byte(body), &page)
	if code != http.StatusOK || page.Total != 3 || len(page.Items) != 3 || page.Items[0].Asset != "" {
		t.Fatalf("list: %d %s", code, body)
	}
	first := page.Items[0]
	code, body = call(t, srv, "GET", fmt.Sprintf("/api/v1/library/file/%d?url=%s", first.ID, url.QueryEscape(first.URL)), "", nil)
	if code != http.StatusOK || !strings.HasPrefix(body, "GIF8") {
		t.Errorf("file: %d %.20q", code, body)
	}
	if code, _ := call(t, srv, "GET", "/api/v1/library/file/1?url=https%3A%2F%2Fexample.com%2Fx", "", nil); code != http.StatusBadGateway {
		t.Errorf("a file from elsewhere: %d", code)
	}

	imp, _ := json.Marshal(map[string]any{"id": first.ID, "url": first.URL, "type": "animation", "category": "festival", "width": 32, "height": 32})
	code, body = call(t, srv, "POST", "/api/v1/library/import", "", imp)
	if code != http.StatusOK || !strings.Contains(body, fmt.Sprintf(`"name":"library/animation/festival/32x32/%d"`, first.ID)) {
		t.Fatalf("import: %d %s", code, body)
	}
	_, body = call(t, srv, "GET", "/api/v1/library/animation/festival", "", nil)
	json.Unmarshal([]byte(body), &page)
	if page.Items[0].Asset == "" {
		t.Error("the list does not show the imported picture")
	}

	// everything: 5 categories, animations and images, 3 each
	if code, body := call(t, srv, "POST", "/api/v1/library/download-all", "", nil); code != http.StatusAccepted {
		t.Fatalf("download all: %d %s", code, body)
	}
	if code, _ := call(t, srv, "POST", "/api/v1/library/download-all", "", nil); code != http.StatusConflict {
		t.Errorf("a second download started: %d", code)
	}
	var info struct {
		Job struct {
			Running          bool
			Total, Done, New int
			Failed           int
			Error            string
		}
		Imported int
	}
	e.waitFor("the download to finish", func() bool {
		_, body := call(t, srv, "GET", "/api/v1/library", "", nil)
		json.Unmarshal([]byte(body), &info)
		return !info.Job.Running && info.Job.Total > 0
	})
	if info.Job.Total != 30 || info.Job.Done != 30 || info.Job.New != 29 || info.Job.Failed != 0 || info.Imported != 30 {
		t.Errorf("job %+v, imported %d", info.Job, info.Imported)
	}
}
