package cloud

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
)

// TestServer imitates the library for tests of packages that use it:
// perCategory items in every category and type, each a picture made by
// file(id). Point Client.ListURL at URL+"/list"; the items' file URLs point
// at the server too.
func TestServer(perCategory int, file func(id int) []byte) *httptest.Server {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if id, ok := strings.CutPrefix(r.URL.Path, "/file/"); ok {
			n, _ := strconv.Atoi(id)
			io.WriteString(w, strings.Repeat("x", 32)+url.QueryEscape(reverse(base64.StdEncoding.EncodeToString(file(n))))+strings.Repeat("y", 32))
			return
		}
		body, _ := io.ReadAll(r.Body)
		plain, err := decrypt(string(body))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		q, _ := url.ParseQuery(string(plain))
		page, _ := strconv.Atoi(q.Get("page"))
		count, _ := strconv.Atoi(q.Get("count"))
		base := 0
		for i, c := range Categories {
			if c.server+"_IDM" == q.Get("category_name") {
				base = (i + 1) * 1000
			}
		}
		if q.Get("type") == "图片" {
			base += 100000
		}
		var records []map[string]any
		for i := (page - 1) * count; i < min(page*count, perCategory); i++ {
			id := base + i + 1
			records = append(records, map[string]any{"file_id": id, "file_path": fmt.Sprintf("%s/file/%d", srv.URL, id),
				"format": "gif", "imagewidth": 32, "imageheight": 32})
		}
		answer, _ := json.Marshal(map[string]any{"status": 0, "msg": "ok", "data": map[string]any{
			"totalCount": perCategory, "totalPage": (perCategory + count - 1) / count, "pageNo": page, "records": records}})
		enc, _ := encrypt(string(answer))
		io.WriteString(w, enc)
	}))
	return srv
}

func reverse(s string) string {
	r := []rune(s)
	for i, j := 0, len(r)-1; i < j; i, j = i+1, j-1 {
		r[i], r[j] = r[j], r[i]
	}
	return string(r)
}
