package updates

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGitHubReleaseSourceLatest(t *testing.T) {
	const body = `{
		"tag_name": "v1.2.3",
		"assets": [
			{"name": "MyApp-1.2.3-x86_64.AppImage", "browser_download_url": "https://example.com/MyApp.AppImage", "size": 1234, "digest": "sha256:deadbeef"},
			{"name": "MyApp-1.2.3-x86_64.AppImage.zsync", "browser_download_url": "https://example.com/MyApp.AppImage.zsync", "size": 99},
			{"name": "source.tar.gz", "browser_download_url": "https://example.com/src.tgz", "size": 5}
		]
	}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/myorg/myapp/releases/latest" {
			t.Errorf("path = %s, want /repos/myorg/myapp/releases/latest", r.URL.Path)
		}
		w.Write([]byte(body))
	}))
	defer srv.Close()

	src := githubReleaseSource{owner: "myorg", repo: "myapp", tag: "latest", pattern: "MyApp-*-x86_64.AppImage", api: srv.URL}
	rel, err := src.Latest(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if rel.Version != "v1.2.3" {
		t.Fatalf("version = %q", rel.Version)
	}
	if rel.URL != "https://example.com/MyApp.AppImage" {
		t.Fatalf("url = %q", rel.URL)
	}
	if rel.SHA256 != "deadbeef" {
		t.Fatalf("sha256 = %q, want digest with sha256: prefix stripped", rel.SHA256)
	}
	if rel.Size != 1234 {
		t.Fatalf("size = %d", rel.Size)
	}
}

func TestGitHubReleaseSourceUsesTagEndpoint(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/o/r/releases/tags/v9" {
			t.Errorf("path = %s, want /repos/o/r/releases/tags/v9", r.URL.Path)
		}
		w.Write([]byte(`{"tag_name":"v9","assets":[{"name":"a.AppImage","browser_download_url":"u","size":1,"digest":"sha256:ab"}]}`))
	}))
	defer srv.Close()

	src := githubReleaseSource{owner: "o", repo: "r", tag: "v9", pattern: "*.AppImage", api: srv.URL}
	if _, err := src.Latest(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestGitHubReleaseSourceErrorsOnNotFound(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer srv.Close()

	src := githubReleaseSource{owner: "o", repo: "r", tag: "latest", pattern: "*.AppImage", api: srv.URL}
	if _, err := src.Latest(context.Background()); err == nil {
		t.Fatal("expected error on 404")
	}
}

func TestDiscoveryPreservesVariantsAndArchitecture(t *testing.T) {
	const repo = "example/App"
	for _, tc := range []struct {
		name  string
		local string
		want  bool
	}{
		{"App-linux-amd64-v2.1.0.AppImage", "App-1.4.0-x86_64.AppImage", true},
		{"App-linux-arm64-v2.1.0.AppImage", "App-1.4.0-x86_64.AppImage", false},
		{"App-linux-amd64-v2.1.0.AppImage.zsync", "App.AppImage", false},
		{"AnotherApp-amd64.AppImage", "App.AppImage", false},
		{"App_ubuntu22.04-v2.1.0-20261208150728.AppImage", "App.AppImage", true},
		{"App_ubuntu24.04-v2.1.0.AppImage", "App_ubuntu22.04-v1.1.0.AppImage", false},
		{"App_ubuntu22.04-v2.1.0.AppImage", "App_ubuntu22.04-v1.1.0.AppImage", true},
		{"App-amd64.AppImage", "App-nightly-amd64.AppImage", false},
	} {
		t.Run(tc.local+"/"+tc.name, func(t *testing.T) {
			asset := ghAsset{Name: tc.name, URL: "https://github.com/" + repo + "/releases/download/v2/" + tc.name}
			_, got := matchingCandidate(repo, "v2", asset, AppImageFamily(tc.local), "x86_64")
			if got != tc.want {
				t.Fatalf("matchingCandidate(%q, %q) = %v, want %v", tc.local, tc.name, got, tc.want)
			}
		})
	}
}

func TestReviewedSourcesPreserveVariantsAcrossReleaseNames(t *testing.T) {
	for _, tc := range []struct {
		repo, local, reviewed, next, alternate string
	}{
		{"bambulab/BambuStudio", "BambuStudio_ubu24-v02.09.02.62-20261124164959.AppImage",
			"BambuStudio_ubuntu24.04-v02.09.02.65-20261208142859.AppImage",
			"BambuStudio_ubuntu24.04-v02.09.02.66-20261228142859.AppImage",
			"BambuStudio_ubuntu22.04-v02.09.02.65-20261208150728.AppImage"},
		{"pkgforge-dev/Audacity-AppImage", "Audacity-3.7.9-1-anylinux-x86_64.AppImage",
			"Audacity-3.7.9-2-anylinux-x86_64.AppImage", "Audacity-4.0.0-3-anylinux-x86_64.AppImage",
			"Audacity-4.0.0-3-anylinux-aarch64.AppImage"},
	} {
		t.Run(tc.repo, func(t *testing.T) {
			reviewed := ghAsset{Name: tc.reviewed, URL: "https://github.com/" + tc.repo + "/releases/download/v2/" + tc.reviewed}
			family := AppImageFamily(tc.local)
			candidate, ok := matchingCandidate(tc.repo, "v2", reviewed, family, "x86_64")
			if !ok {
				t.Fatalf("current asset failed to match local family %q", family)
			}
			alternate := ghAsset{Name: tc.alternate, URL: "https://github.com/" + tc.repo + "/releases/download/v2/" + tc.alternate}
			if _, ok := matchingCandidate(tc.repo, "v2", alternate, family, "x86_64"); ok {
				t.Fatal("different build passed discovery")
			}
			config, err := candidate.SourceConfig()
			if err != nil {
				t.Fatal(err)
			}
			source := githubReleaseSource{pattern: config.Pattern, assetFamily: config.AssetFamily}
			selected, err := source.selectAsset([]ghAsset{alternate, {Name: tc.next}})
			if err != nil || selected.Name != tc.next {
				t.Fatalf("next release selection = %q, %v (pattern %q)", selected.Name, err, config.Pattern)
			}
			if _, err := source.selectAsset([]ghAsset{reviewed, {Name: tc.next}}); err == nil {
				t.Fatal("two matching assets were accepted")
			}
		})
	}
}

func TestDiscoveryQueriesKeepPackagingOutOfAppName(t *testing.T) {
	for _, tc := range []struct{ file, query string }{
		{"BambuStudio_ubu24-v02.09.02.62-20261124164959.AppImage", "bambustudio in:name is:public"},
		{"Audacity-3.7.9-1-anylinux-x86_64.AppImage", "audacity appimage in:name is:public"},
	} {
		t.Run(tc.file, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if got := r.URL.Query().Get("q"); got != tc.query {
					t.Errorf("repository query = %q, want %q", got, tc.query)
				}
				w.Write([]byte(`{"items":[]}`))
			}))
			defer server.Close()
			if _, err := discoverGitHub(context.Background(), server.URL, AppImageFamily(tc.file), "x86_64"); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestReviewedPatternTracksDateAndDottedVersions(t *testing.T) {
	for _, tc := range []struct{ old, next string }{
		{"App-20261201.AppImage", "App-20261202.AppImage"},
		{"App-linux-20261201-x86_64.AppImage", "App-linux-20261202-x86_64.AppImage"},
		{"App.v1.2.3.AppImage", "App.v1.2.4.AppImage"},
		{"App.v1.2.3.x86_64.AppImage", "App.v1.2.4.x86_64.AppImage"},
		{"App.20261201.AppImage", "App.20261202.AppImage"},
		{"BambuStudio_ubu24-v02.09.02.62-20261124164959.AppImage", "BambuStudio_ubuntu24.04-v02.09.02.65-20261208142859.AppImage"},
	} {
		candidate := GitHubCandidate{Repository: "publisher/app", Asset: tc.old}
		cfg, err := candidate.SourceConfig()
		if err != nil {
			t.Fatal(err)
		}
		source := githubReleaseSource{pattern: cfg.Pattern, assetFamily: cfg.AssetFamily, assetArch: "x86_64"}
		otherArch := strings.TrimSuffix(strings.TrimSuffix(tc.next, ".AppImage"), ".x86_64") + "-aarch64.AppImage"
		if _, err := source.selectAsset([]ghAsset{{Name: otherArch}}); err == nil {
			t.Fatalf("accepted wrong architecture %s", otherArch)
		}
		if got, err := source.selectAsset([]ghAsset{{Name: tc.next}}); err != nil || got.Name != tc.next {
			t.Fatalf("%q: selected %q, %v", cfg.Pattern, got.Name, err)
		}
	}
}
