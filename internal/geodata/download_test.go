package geodata

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

const fixtureReleasePath = "/repos/MetaCubeX/meta-rules-dat/releases/tags/latest"

type assetFixture struct {
	metadata releaseAsset
	local    string
	body     string
	status   int
	chunked  bool
}

func (a *assetFixture) setBody(body string) {
	a.body = body
	a.metadata.Size = int64(len(body))
	a.metadata.Digest = fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(body)))
}

type releaseFixture struct {
	assets []assetFixture
	status int
	raw    string
}

func newReleaseFixture() releaseFixture {
	fixture := releaseFixture{assets: []assetFixture{
		{metadata: releaseAsset{Name: "country-lite.mmdb"}, local: "country.mmdb", body: "country\xab\xcd\xefMaxMind.com\xe1\x41k\x41v"},
		{metadata: releaseAsset{Name: "geoip.metadb"}, local: "geoip.metadb", body: "meta\xab\xcd\xefMaxMind.com\xe1\x41k\x41v"},
		{metadata: releaseAsset{Name: "geosite.dat"}, local: "geosite.dat", body: "\x0a\x07\x0a\x02CN\x12\x01x"},
		{metadata: releaseAsset{Name: "geoip.dat"}, local: "geoip.dat", body: "\x0a\x07\x0a\x02US\x12\x01y"},
		{metadata: releaseAsset{Name: "GeoLite2-ASN.mmdb"}, local: "ASN.mmdb", body: "asn\xab\xcd\xefMaxMind.com\xe1\x41k\x41v"},
		{metadata: releaseAsset{Name: "BundleMRS.7z"}, local: "BundleMRS.7z", body: "7z\xbc\xaf\x27\x1c\x00\x04" + strings.Repeat("\x00", 24)},
	}}
	for i := range fixture.assets {
		fixture.assets[i].setBody(fixture.assets[i].body)
	}
	return fixture
}

func (f releaseFixture) serve(t *testing.T) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("got HTTP method %s", r.Method)
		}
		if r.URL.Path == fixtureReleasePath {
			if accept := r.Header.Get("Accept"); accept != "application/vnd.github+json" {
				t.Errorf("metadata Accept = %q", accept)
			}
			switch {
			case f.status != 0:
				w.WriteHeader(f.status)
			case f.raw != "":
				io.WriteString(w, f.raw)
			default:
				var entries []releaseAsset
				for _, asset := range f.assets {
					entry := asset.metadata
					entry.URL = "http://" + r.Host + "/assets/" + entry.Name
					entries = append(entries, entry)
				}
				slices.Reverse(entries)
				// The release also contains assets outside the portable bundle.
				entries = append(entries, releaseAsset{Name: "unrelated.dat"})
				json.NewEncoder(w).Encode(map[string][]releaseAsset{"assets": entries})
			}
			return
		}
		if name, ok := strings.CutPrefix(r.URL.Path, "/assets/"); ok {
			requests.Add(1)
			if accept := r.Header.Get("Accept"); accept != "application/octet-stream" {
				t.Errorf("asset Accept = %q", accept)
			}
			// GitHub browser download URLs redirect to a signed asset URL.
			http.Redirect(w, r, "/cdn/"+name, http.StatusFound)
			return
		}
		for _, asset := range f.assets {
			if r.URL.Path == "/cdn/"+asset.metadata.Name {
				if asset.status != 0 {
					w.WriteHeader(asset.status)
					return
				}
				if asset.chunked {
					w.(http.Flusher).Flush()
				}
				io.WriteString(w, asset.body)
				return
			}
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(server.Close)
	return server, &requests
}

func TestDownloadLatest(t *testing.T) {
	fixture := newReleaseFixture()
	server, requests := fixture.serve(t)
	parent := t.TempDir()
	paths, err := downloadLatest(t.Context(), server.Client(), server.URL+fixtureReleasePath, parent)
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != len(fixture.assets) || int(requests.Load()) != len(paths) {
		t.Fatalf("got %d finished files and %d download requests, want %d each", len(paths), requests.Load(), len(fixture.assets))
	}
	dir := filepath.Dir(paths[0])
	if filepath.Dir(dir) != parent {
		t.Fatalf("the download directory %s is not staged in %s", dir, parent)
	}
	for _, asset := range fixture.assets {
		name := filepath.Join(dir, asset.local)
		if !slices.Contains(paths, name) {
			t.Errorf("missing staged file %s", name)
			continue
		}
		data, err := os.ReadFile(name)
		if err != nil || string(data) != asset.body {
			t.Errorf("%s: got %q, error %v", name, data, err)
		}
	}
}

func TestDownloadLatestFailureCleansStaging(t *testing.T) {
	cases := []struct {
		name        string
		mutate      func(*releaseFixture)
		wantError   string
		wantRequest bool
	}{
		{"metadata status", func(f *releaseFixture) { f.status = http.StatusForbidden }, "403 Forbidden", false},
		{"metadata limit", func(f *releaseFixture) { f.raw = strings.Repeat(" ", maxReleaseSize+1) }, "release metadata exceeds", false},
		{"metadata JSON", func(f *releaseFixture) { f.raw = "not JSON" }, "invalid character", false},
		{"missing asset", func(f *releaseFixture) { f.assets = f.assets[:5] }, "missing asset BundleMRS.7z", false},
		{"duplicate asset", func(f *releaseFixture) { f.assets = append(f.assets, f.assets[5]) }, "duplicate asset BundleMRS.7z", false},
		{"empty asset", func(f *releaseFixture) { f.assets[5].metadata.Size = 0 }, "invalid size", false},
		{"asset limit", func(f *releaseFixture) { f.assets[5].metadata.Size = maxAssetSize + 1 }, "invalid size", false},
		{"missing digest", func(f *releaseFixture) { f.assets[5].metadata.Digest = "" }, "missing or invalid SHA-256 digest", false},
		{"bad digest syntax", func(f *releaseFixture) { f.assets[5].metadata.Digest = "sha256:" + strings.Repeat("g", 64) }, "missing or invalid SHA-256 digest", false},
		{"asset status", func(f *releaseFixture) { f.assets[5].status = http.StatusBadGateway }, "502 Bad Gateway", true},
		{"content length mismatch", func(f *releaseFixture) { f.assets[5].metadata.Size++ }, "HTTP Content-Length", true},
		{"short response", func(f *releaseFixture) { f.assets[5].chunked = true; f.assets[5].metadata.Size++ }, "size mismatch", true},
		{"long response", func(f *releaseFixture) { f.assets[5].chunked = true; f.assets[5].body += "xx" }, "size mismatch", true},
		{"wrong digest", func(f *releaseFixture) { f.assets[5].metadata.Digest = "sha256:" + strings.Repeat("0", 64) }, "SHA-256 digest mismatch", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newReleaseFixture()
			tc.mutate(&fixture)
			server, requests := fixture.serve(t)
			parent := t.TempDir()
			previous := filepath.Join(parent, "previous")
			if err := os.WriteFile(previous, []byte("existing output"), 0o644); err != nil {
				t.Fatal(err)
			}
			paths, err := downloadLatest(t.Context(), server.Client(), server.URL+fixtureReleasePath, parent)
			if paths != nil || err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("got paths %v and error %v, want no paths and error containing %q", paths, err, tc.wantError)
			}
			if got := requests.Load(); (got > 0) != tc.wantRequest {
				t.Errorf("got %d asset requests, want requests: %v", got, tc.wantRequest)
			}
			entries, err := os.ReadDir(parent)
			if err != nil || len(entries) != 1 || entries[0].Name() != "previous" {
				t.Fatalf("failed download changed the staging parent: %v, error %v", entries, err)
			}
			data, err := os.ReadFile(previous)
			if err != nil || string(data) != "existing output" {
				t.Fatalf("failed download changed the existing output: %q, error %v", data, err)
			}
		})
	}
}
