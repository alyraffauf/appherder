package appherder

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestJSONFeedSourceLatest(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest.json":
			if r.Method != http.MethodGet {
				t.Errorf("feed method = %s, want GET", r.Method)
			}
			fmt.Fprintf(w, `{"version":"1.2.3","downloadUrl":"%s/App.AppImage"}`, srv.URL)
		case "/App.AppImage":
			if r.Method != http.MethodHead {
				t.Errorf("artifact method = %s, want HEAD", r.Method)
			}
			w.Header().Set("Last-Modified", lastModified)
			w.Header().Set("Content-Length", "4096")
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	src, err := (SourceConfig{
		Type:       "json",
		URL:        srv.URL + "/latest.json",
		VersionKey: "version",
		URLKey:     "downloadUrl",
	}).ToSource()
	if err != nil {
		t.Fatal(err)
	}
	if src.Kind() != "json" {
		t.Fatalf("kind = %q", src.Kind())
	}

	rel, err := src.Latest(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if rel.Version != "1.2.3" {
		t.Fatalf("version = %q", rel.Version)
	}
	if rel.URL != srv.URL+"/App.AppImage" {
		t.Fatalf("url = %q", rel.URL)
	}
	if rel.Size != 4096 {
		t.Fatalf("size = %d", rel.Size)
	}
	if want, _ := http.ParseTime(lastModified); !rel.ModTime.Equal(want) {
		t.Fatalf("modTime = %v, want %v", rel.ModTime, want)
	}
	if rel.Version == lastModified {
		t.Fatal("version is the Last-Modified header, want the feed version")
	}
}

func TestJSONFeedSourceDefaultsEmptyKeys(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest.json":
			fmt.Fprintf(w, `{"version":"9.0","downloadUrl":"%s/App.AppImage"}`, srv.URL)
		case "/App.AppImage":
			w.Header().Set("Content-Length", "10")
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	src, err := (SourceConfig{Type: "json", URL: srv.URL + "/latest.json"}).ToSource()
	if err != nil {
		t.Fatal(err)
	}
	rel, err := src.Latest(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if rel.Version != "9.0" || rel.URL != srv.URL+"/App.AppImage" || rel.Size != 10 {
		t.Fatalf("release = %+v", rel)
	}
}

func TestJSONFeedSourceDottedPath(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest.json":
			fmt.Fprintf(w, `{"info":{"version":12},"assets":{"linux":{"url":"%s/App.AppImage"}}}`, srv.URL)
		case "/App.AppImage":
			w.Header().Set("Last-Modified", lastModified)
			w.Header().Set("Content-Length", "2048")
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	src := jsonFeedSource{
		url:        srv.URL + "/latest.json",
		versionKey: "info.version",
		urlKey:     "assets.linux.url",
	}
	rel, err := src.Latest(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if rel.Version != "12" {
		t.Fatalf("version = %q, want number converted to text", rel.Version)
	}
	if rel.URL != srv.URL+"/App.AppImage" {
		t.Fatalf("url = %q", rel.URL)
	}
	if rel.Size != 2048 {
		t.Fatalf("size = %d", rel.Size)
	}
}

func TestJSONFeedSourceSHA256SkipsProbe(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/latest.json" {
			t.Errorf("probed %s %s", r.Method, r.URL.Path)
			http.Error(w, "probed", http.StatusInternalServerError)
			return
		}
		fmt.Fprintf(w, `{"version":"1.0.0","downloadUrl":"%s/App.AppImage","sha256":"sha256:deadbeef"}`, srv.URL)
	}))
	defer srv.Close()

	src, err := (SourceConfig{
		Type:      "json",
		URL:       srv.URL + "/latest.json",
		SHA256Key: "sha256",
	}).ToSource()
	if err != nil {
		t.Fatal(err)
	}
	rel, err := src.Latest(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if rel.SHA256 != "deadbeef" {
		t.Fatalf("sha256 = %q, want digest with sha256: prefix stripped", rel.SHA256)
	}
	if rel.Version != "1.0.0" {
		t.Fatalf("version = %q", rel.Version)
	}
	if rel.Size != 0 || !rel.ModTime.IsZero() {
		t.Fatalf("probed release: size %d modtime %v", rel.Size, rel.ModTime)
	}
}

func TestJSONFeedSourceMissingDownloadField(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"version":"1.0.0"}`))
	}))
	defer srv.Close()

	src := jsonFeedSource{url: srv.URL}
	_, err := src.Latest(context.Background())
	if err == nil || !strings.Contains(err.Error(), "downloadUrl") {
		t.Fatalf("err = %v, want missing download field", err)
	}
}

func TestJSONFeedSourceRejectsNonURL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"version":"1.0.0","downloadUrl":"not-a-url"}`))
	}))
	defer srv.Close()

	src := jsonFeedSource{url: srv.URL}
	_, err := src.Latest(context.Background())
	if err == nil || !strings.Contains(err.Error(), "not-a-url") {
		t.Fatalf("err = %v, want non-URL download value", err)
	}
}

func TestJSONFeedSourceErrorsOnHTTPStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer srv.Close()

	src := jsonFeedSource{url: srv.URL}
	_, err := src.Latest(context.Background())
	if err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("err = %v, want HTTP error", err)
	}
}

func TestJSONFeedSourceRejectsEmptyPathSegment(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"version":"1.0.0","assets":{"linux":{"url":"https://example.com/App.AppImage"}}}`))
	}))
	defer srv.Close()

	src := jsonFeedSource{url: srv.URL, versionKey: "version", urlKey: "assets..url"}
	_, err := src.Latest(context.Background())
	if err == nil || !strings.Contains(err.Error(), "empty") {
		t.Fatalf("err = %v, want empty path segment", err)
	}
}

func TestJSONFeedSourceErrorsWithoutFreshness(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest.json":
			fmt.Fprintf(w, `{"version":"1.0.0","downloadUrl":"%s/App.AppImage"}`, srv.URL)
		case "/App.AppImage":
			w.Header().Set("Content-Length", "0")
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	src := jsonFeedSource{url: srv.URL + "/latest.json"}
	_, err := src.Latest(context.Background())
	if err == nil {
		t.Fatal("expected error when Last-Modified and Content-Length are unusable")
	}
}

func TestJSONFeedSourceLocalMatchesModTime(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest.json":
			fmt.Fprintf(w, `{"version":"1.2.3","downloadUrl":"%s/App.AppImage"}`, srv.URL)
		case "/App.AppImage":
			w.Header().Set("Last-Modified", lastModified)
			w.Header().Set("Content-Length", "4096")
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	rel, err := (jsonFeedSource{url: srv.URL + "/latest.json"}).Latest(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	file := filepath.Join(t.TempDir(), "app.AppImage")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	chtime := func(mtime time.Time) {
		if err := os.Chtimes(file, mtime, mtime); err != nil {
			t.Fatal(err)
		}
	}

	// Installed after the server's copy: current.
	chtime(rel.ModTime.Add(time.Hour))
	if ok, err := rel.localMatches(file); err != nil || !ok {
		t.Fatalf("newer install: matches = %v, %v; want true", ok, err)
	}

	// Server published something newer: stale.
	chtime(rel.ModTime.Add(-time.Hour))
	if ok, _ := rel.localMatches(file); ok {
		t.Fatal("older install: matches = true, want false")
	}
}

func TestJSONSourceConfigTOML(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	body := `
[sources.app]
type = "json"
url = "https://example.com/latest.json"
version_key = "info.version"
url_key = "assets.linux.url"
sha256_key = "checksum.sha256"
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := readConfigFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sc := cfg.Sources["app"]
	if sc.Type != "json" || sc.URL != "https://example.com/latest.json" {
		t.Fatalf("source = %+v", sc)
	}
	if sc.VersionKey != "info.version" || sc.URLKey != "assets.linux.url" || sc.SHA256Key != "checksum.sha256" {
		t.Fatalf("keys = %+v", sc)
	}
	src, err := sc.ToSource()
	if err != nil {
		t.Fatal(err)
	}
	feed, ok := src.(jsonFeedSource)
	if !ok {
		t.Fatalf("got %T, want jsonFeedSource", src)
	}
	if feed.versionKey != "info.version" || feed.urlKey != "assets.linux.url" || feed.sha256Key != "checksum.sha256" {
		t.Fatalf("feed = %+v", feed)
	}
}

func TestToSourceUnknownMentionsJSON(t *testing.T) {
	_, err := (SourceConfig{Type: "nope"}).ToSource()
	if err == nil || !strings.Contains(err.Error(), "json") {
		t.Fatalf("err = %v, want json among known source types", err)
	}
}
