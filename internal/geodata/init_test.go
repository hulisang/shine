package geodata

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInitFilesSeedsMissingResources(t *testing.T) {
	bundleDir, workDir := t.TempDir(), t.TempDir()
	want := map[string]string{
		"country.mmdb": "local version",
		"geoip.metadb": "",
		"geoip.dat":    "bundled geoip.dat",
		"geosite.dat":  "bundled geosite.dat",
		"ASN.mmdb":     "bundled ASN.mmdb",
		"BundleMRS.7z": "bundled BundleMRS.7z",
	}
	for name := range want {
		if err := os.WriteFile(filepath.Join(bundleDir, name), []byte("bundled "+name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"country.mmdb", "geoip.metadb"} {
		if err := os.WriteFile(filepath.Join(workDir, name), []byte(want[name]), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := initFiles(bundleDir, workDir); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(workDir)
	if err != nil || len(entries) != len(want) {
		t.Fatalf("work entries = %v, err = %v", entries, err)
	}
	for name, expected := range want {
		b, err := os.ReadFile(filepath.Join(workDir, name))
		if err != nil || string(b) != expected {
			t.Errorf("%s = %q, err = %v, want %q", name, b, err, expected)
		}
	}
}

func TestInitFilesReportsCopyErrorAndSeedsOtherResources(t *testing.T) {
	bundleDir, workDir := t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(bundleDir, "geoip.dat"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundleDir, "geosite.dat"), []byte("geosite"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := initFiles(bundleDir, workDir); err == nil || !strings.Contains(err.Error(), "geoip.dat") {
		t.Fatalf("initFiles error = %v, want geoip.dat copy error", err)
	}
	entries, err := os.ReadDir(workDir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "geosite.dat" {
		t.Fatalf("work entries = %v, err = %v, want only geosite.dat", entries, err)
	}
}

func TestInitFilesWithoutBundle(t *testing.T) {
	if err := initFiles(filepath.Join(t.TempDir(), "missing"), t.TempDir()); err != nil {
		t.Fatal(err)
	}
}

func TestPublishMissingPreservesFileCreatedDuringCopy(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "staged"), filepath.Join(dir, "ASN.mmdb")
	for name, content := range map[string]string{src: "bundled", dst: "local"} {
		if err := os.WriteFile(name, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := publishMissing(src, dst); !errors.Is(err, os.ErrExist) {
		t.Fatalf("publishMissing error = %v, want ErrExist", err)
	}
	if b, err := os.ReadFile(dst); err != nil || string(b) != "local" {
		t.Fatalf("target = %q, err = %v, want local", b, err)
	}
}
