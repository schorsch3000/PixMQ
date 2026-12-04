package cloud

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/schorsch3000/PixMQ/internal/testpattern"
)

// obfuscate does what the file server does to a picture.
func obfuscate(data []byte) string {
	b64 := []rune(base64.StdEncoding.EncodeToString(data))
	for i, j := 0, len(b64)-1; i < j; i, j = i+1, j-1 {
		b64[i], b64[j] = b64[j], b64[i]
	}
	return strings.Repeat("x", 32) + url.QueryEscape(string(b64)) + strings.Repeat("y", 32)
}

func TestDecodeFile(t *testing.T) {
	gif := testpattern.GIF(8, 3, 1)
	got, err := DecodeFile(obfuscate(gif))
	if err != nil || !bytes.Equal(got, gif) {
		t.Fatalf("decoded %d bytes (%v), want the GIF", len(got), err)
	}
	if _, err := DecodeFile("short"); err == nil {
		t.Error("decoded garbage")
	}
}

func TestDeviceFromAdvertisement(t *testing.T) {
	if d, ok := DeviceFromAdvertisement("007003040f000104"); !ok || d != (Device{Vendor: 1, Product: 4}) {
		t.Errorf("got %+v %v", d, ok)
	}
}

// TestList runs a fake server that checks the signature and decrypts the
// request like the real one.
func TestList(t *testing.T) {
	var gotParams url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		plain, err := decrypt(string(body))
		if err != nil {
			t.Errorf("request body: %v", err)
		}
		params, _ := url.ParseQuery(string(plain))
		gotParams = params
		signed := map[string]string{"random": r.URL.Query().Get("random"), "timestamp": r.URL.Query().Get("timestamp"), "app_key": appKey}
		for k := range params {
			signed[k] = params.Get(k)
		}
		sum := md5.Sum([]byte(javaURLEncode(sortedQuery(signed))))
		if r.URL.Query().Get("sign") != hex.EncodeToString(sum[:]) {
			t.Error("bad signature")
		}
		answer, _ := json.Marshal(map[string]any{"status": 0, "msg": "ok", "data": map[string]any{
			"totalCount": 31, "totalPage": 4, "pageNo": 2,
			"records": []map[string]any{{"file_id": 7, "file_path": "https://example/f7", "format": "gif", "imagewidth": 32, "imageheight": 32}},
		}})
		enc, _ := encrypt(string(answer))
		io.WriteString(w, enc)
	}))
	defer srv.Close()
	c := NewClient()
	c.ListURL = srv.URL
	p, err := c.List(context.Background(), DefaultDevice, Animation, "festival", 32, 32, 2, 10)
	if err != nil {
		t.Fatal(err)
	}
	if p.Total != 31 || p.Pages != 4 || len(p.Items) != 1 || p.Items[0].ID != 7 || p.Items[0].Category != "festival" {
		t.Errorf("page %+v", p)
	}
	if gotParams.Get("category_name") != "节日_IDM" || gotParams.Get("type") != "动画" || gotParams.Get("label") != "ALL,000104" || gotParams.Get("page") != "2" {
		t.Errorf("params %v", gotParams)
	}
	if _, err := c.List(context.Background(), DefaultDevice, Animation, "nonsense", 32, 32, 1, 10); err == nil {
		t.Error("unknown category accepted")
	}
}
