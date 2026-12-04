// Package cloud reads the picture library of the official iDotMatrix app:
// animations and images by category and panel size. The interface was
// taken from the Android app (version 2.1.1): requests are signed with an
// MD5 over the sorted parameters and a fixed app key, request and response
// bodies are AES-CBC encrypted with that key, and the files are base64,
// reversed, URL-encoded and wrapped in 32 characters on each side.
//
// The pictures belong to the app's maker; they are fetched for the
// user's own displays and never shipped with PixMQ.
package cloud

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	appID   = "140"
	appKey  = "Jy47rzJAgKMfrcc92PamyyukQqB7wmFu"
	aesIV   = "0000000000000000"
	listURL = "https://manage.heaton.com.cn/api/rm/getMaterialUnderCategory"
	// the app's HTTP client; the file server answers others with 403
	userAgent = "okhttp/4.12.0"
)

// Types of pictures.
const (
	Animation = "animation"
	Image     = "image"
)

// Categories as the app shows them, with the names the server knows.
var Categories = []Category{
	{"everyday", "Everyday", "日常"},
	{"festival", "Festival", "节日"},
	{"expression", "Expressions", "表情"},
	{"creative", "Creative", "创意"},
	{"business", "Business", "商业"},
}

// Category is a group of the library.
type Category struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	server string
}

// Device identifies the kind of display the pictures are for: the vendor
// and product IDs from its advertisement (see DeviceFromAdvertisement).
type Device struct {
	Vendor  int
	Product int
}

// DefaultDevice is the 32x32 panel PixMQ was developed with.
var DefaultDevice = Device{Vendor: 1, Product: 4}

// DeviceFromAdvertisement reads vendor and product from the manufacturer
// data of an advertisement, e.g. "007003040f000104": vendor 0x0001,
// product 0x04.
func DeviceFromAdvertisement(hexData string) (Device, bool) {
	b, err := hex.DecodeString(hexData)
	if err != nil || len(b) < 8 {
		return Device{}, false
	}
	return Device{Vendor: int(b[5])<<8 | int(b[6]), Product: int(b[7])}, true
}

// Item is a picture of the library.
type Item struct {
	ID       int    `json:"id"`
	URL      string `json:"url"`
	Format   string `json:"format"` // gif, png, jpg
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	Category string `json:"category"`
	Type     string `json:"type"`
}

// Page is a part of a category.
type Page struct {
	Total int    `json:"total"`
	Pages int    `json:"pages"`
	Page  int    `json:"page"`
	Items []Item `json:"items"`
}

// Client talks to the library. The server is far away: a TLS handshake
// alone takes many seconds, so connections are kept open.
type Client struct {
	HTTP    *http.Client
	ListURL string // the catalog interface, changed by tests
}

// NewClient creates a client.
func NewClient() *Client {
	return &Client{
		HTTP: &http.Client{Timeout: 3 * time.Minute, Transport: &http.Transport{
			TLSHandshakeTimeout: time.Minute, MaxIdleConnsPerHost: 8, IdleConnTimeout: 5 * time.Minute,
		}},
		ListURL: listURL,
	}
}

// List returns a page (from 1) of a category for a panel of width x height.
func (c *Client) List(ctx context.Context, d Device, typ, category string, width, height, page, count int) (*Page, error) {
	cat, ok := findCategory(category)
	if !ok {
		return nil, fmt.Errorf("unknown category %q", category)
	}
	serverType := "图片"
	if typ == Animation {
		serverType = "动画"
	} else if typ != Image {
		return nil, fmt.Errorf("unknown type %q", typ)
	}
	tag := fmt.Sprintf("%04d%02d", d.Vendor, d.Product)
	params := map[string]string{
		"appid": appID, "sort": "1",
		"page": strconv.Itoa(page), "count": strconv.Itoa(count),
		"category_name": categoryName(cat.server, typ, width, height),
		"type":          serverType,
		"label":         "ALL," + tag,
		"width":         strconv.Itoa(width), "height": strconv.Itoa(height),
		"filter_tags": "IDM_" + tag,
		"file_lang":   "none,en",
	}
	body, err := c.call(ctx, params)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Status int    `json:"status"`
		Msg    string `json:"msg"`
		Data   struct {
			TotalCount int `json:"totalCount"`
			TotalPage  int `json:"totalPage"`
			PageNo     int `json:"pageNo"`
			Records    []struct {
				FileID   int    `json:"file_id"`
				FilePath string `json:"file_path"`
				Format   string `json:"format"`
				Width    int    `json:"imagewidth"`
				Height   int    `json:"imageheight"`
			} `json:"records"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("library answer: %w", err)
	}
	if resp.Status != 0 {
		return nil, fmt.Errorf("library: %s (status %d)", resp.Msg, resp.Status)
	}
	p := &Page{Total: resp.Data.TotalCount, Pages: resp.Data.TotalPage, Page: resp.Data.PageNo, Items: []Item{}}
	for _, r := range resp.Data.Records {
		p.Items = append(p.Items, Item{ID: r.FileID, URL: r.FilePath, Format: r.Format, Width: r.Width, Height: r.Height, Category: cat.ID, Type: typ})
	}
	return p, nil
}

// categoryName is how the app names a category on the server: most sizes
// have their own "_IDM" categories, the others share one.
func categoryName(name, typ string, w, h int) string {
	switch {
	case w == 16 && h == 16, w == 32 && h == 32:
		return name + "_IDM"
	case typ == Animation && (w == 64 && h == 64 || w == 32 && h == 8 || w == 64 && h == 16 || w == 32 && h == 16 || w == 48 && h == 24):
		return name + "_IDM"
	}
	return "iDotMatrix"
}

func findCategory(id string) (Category, bool) {
	for _, c := range Categories {
		if c.ID == id {
			return c, true
		}
	}
	return Category{}, false
}

// call sends a signed, encrypted request and returns the decrypted answer.
func (c *Client) call(ctx context.Context, params map[string]string) ([]byte, error) {
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	random := randomString(8)
	signed := map[string]string{"random": random, "timestamp": ts, "app_key": appKey}
	for k, v := range params {
		signed[k] = v
	}
	sum := md5.Sum([]byte(javaURLEncode(sortedQuery(signed))))
	u := c.ListURL + "?sign=" + hex.EncodeToString(sum[:]) + "&timestamp=" + ts + "&random=" + random
	body, err := encrypt(javaURLEncode(sortedQuery(params)))
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "text/plain; charset=utf-8")
	req.Header.Set("User-Agent", userAgent)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("library: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("library: HTTP %d", resp.StatusCode)
	}
	plain, err := decrypt(string(data))
	if err != nil {
		return nil, fmt.Errorf("library answer: %w", err)
	}
	return plain, nil
}

// Download fetches a picture and returns the image file (GIF, PNG, JPEG).
func (c *Client) Download(ctx context.Context, fileURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fileURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("download: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download: HTTP %d", resp.StatusCode)
	}
	return DecodeFile(string(data))
}

// DecodeFile turns a downloaded file into the picture: 32 characters of
// padding on each side, URL-encoded, reversed base64.
func DecodeFile(s string) ([]byte, error) {
	if len(s) <= 64 {
		return nil, errors.New("download: too short")
	}
	inner, err := url.QueryUnescape(s[32 : len(s)-32])
	if err != nil {
		return nil, fmt.Errorf("download: %w", err)
	}
	r := []rune(inner)
	for i, j := 0, len(r)-1; i < j; i, j = i+1, j-1 {
		r[i], r[j] = r[j], r[i]
	}
	b64 := strings.NewReplacer("\r", "", "\n", "", " ", "").Replace(strings.TrimSpace(string(r)))
	if m := len(b64) % 4; m != 0 {
		b64 += strings.Repeat("=", 4-m)
	}
	return base64.StdEncoding.DecodeString(b64)
}

// sortedQuery joins the parameters sorted by key: "a=1&b=2".
func sortedQuery(m map[string]string) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = k + "=" + m[k]
	}
	return strings.Join(parts, "&")
}

// javaURLEncode does what the app does: java.net.URLEncoder, with &, = and
// ? left as they are.
func javaURLEncode(s string) string {
	e := url.QueryEscape(s)
	return strings.NewReplacer("%2A", "*", "~", "%7E", "%26", "&", "%3D", "=", "%3F", "?").Replace(e)
}

func randomString(n int) string {
	const letters = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, n)
	for i := range b {
		k, _ := rand.Int(rand.Reader, big.NewInt(int64(len(letters))))
		b[i] = letters[k.Int64()]
	}
	return string(b)
}

func encrypt(s string) (string, error) {
	block, err := aes.NewCipher([]byte(appKey))
	if err != nil {
		return "", err
	}
	p := []byte(s)
	pad := aes.BlockSize - len(p)%aes.BlockSize
	p = append(p, bytes.Repeat([]byte{byte(pad)}, pad)...)
	out := make([]byte, len(p))
	cipher.NewCBCEncrypter(block, []byte(aesIV)).CryptBlocks(out, p)
	return base64.StdEncoding.EncodeToString(out), nil
}

func decrypt(s string) ([]byte, error) {
	data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	if err != nil {
		return nil, fmt.Errorf("not encrypted: %.80q", s)
	}
	if len(data) == 0 || len(data)%aes.BlockSize != 0 {
		return nil, errors.New("bad length")
	}
	block, err := aes.NewCipher([]byte(appKey))
	if err != nil {
		return nil, err
	}
	out := make([]byte, len(data))
	cipher.NewCBCDecrypter(block, []byte(aesIV)).CryptBlocks(out, data)
	pad := int(out[len(out)-1])
	if pad < 1 || pad > aes.BlockSize || pad > len(out) {
		return nil, errors.New("bad padding")
	}
	return out[:len(out)-pad], nil
}
