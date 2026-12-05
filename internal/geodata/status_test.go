package geodata

import (
	"os"
	"path/filepath"
	"testing"
)

func TestInspectStatus(t *testing.T) {
	dir := t.TempDir()

	// Empty dir: all entries exist=false with no error.
	empty := InspectStatus(dir)
	if len(empty) != 5 {
		t.Fatalf("expected 5 geo resources, got %d", len(empty))
	}
	for _, item := range empty {
		if item.Exists || item.Err != "" {
			t.Fatalf("unexpected non-missing item in empty dir: %+v", item)
		}
	}

	// Create GeoIP, GeoSite, fallback Country.mmdb, and a directory in place of ASN.mmdb.
	if err := os.WriteFile(filepath.Join(dir, "geoip.dat"), []byte("geoip-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "geosite.dat"), []byte("geosite-123456"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Country.mmdb"), []byte("mmdb"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "ASN.mmdb"), 0o755); err != nil {
		t.Fatal(err)
	}

	byKey := map[string]ResourceStatus{}
	for _, item := range InspectStatus(dir) {
		byKey[item.Key] = item
	}
	if got := byKey["geoip"]; !got.Exists || got.Size != int64(len("geoip-bytes")) || got.ModTime.IsZero() {
		t.Fatalf("geoip status = %+v", got)
	}
	if got := byKey["geosite"]; !got.Exists || got.Size != int64(len("geosite-123456")) {
		t.Fatalf("geosite status = %+v", got)
	}
	if got := byKey["geolite"]; !got.Exists || got.Size != 4 {
		t.Fatalf("geolite fallback status = %+v", got)
	}
	if got := byKey["geoip-metadb"]; got.Exists || got.Err != "" {
		t.Fatalf("geoip-metadb should still be missing: %+v", got)
	}
	if got := byKey["asn"]; got.Exists || got.Err == "" {
		t.Fatalf("asn directory should report error, got %+v", got)
	}
}
