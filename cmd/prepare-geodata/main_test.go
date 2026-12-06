package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseFormats(t *testing.T) {
	fmts, z, n, err := parseFormats("zip, nsis, zip")
	if err != nil || !z || !n || len(fmts) != 2 {
		t.Fatalf("parseFormats(zip,nsis) = (%v, %v, %v, %v)", fmts, z, n, err)
	}
	fmts, z, n, err = parseFormats("zip")
	if err != nil || !z || n || len(fmts) != 1 {
		t.Fatalf("parseFormats(zip) = (%v, %v, %v, %v)", fmts, z, n, err)
	}
	if _, _, _, err := parseFormats("dmg"); err == nil {
		t.Fatal("expected error for unsupported format dmg")
	}
	if _, _, _, err := parseFormats(" , "); err == nil {
		t.Fatal("expected error for empty format list")
	}
}

func TestWriteSHA256SumsAndDerivePublicKey(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.bin"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeSHA256Sums(dir, []string{"a.bin"}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "SHA256SUMS.txt"))
	if err != nil {
		t.Fatal(err)
	}
	wantHash := "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824  a.bin"
	if strings.TrimSpace(string(raw)) != wantHash {
		t.Fatalf("SHA256SUMS = %q, want %q", string(raw), wantHash)
	}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(dir, "update.key")
	if err := os.WriteFile(keyPath, []byte(base64.StdEncoding.EncodeToString(priv)), 0o600); err != nil {
		t.Fatal(err)
	}
	gotPub, err := derivePublicKey(keyPath)
	if err != nil || !pub.Equal(gotPub) {
		t.Fatalf("derivePublicKey mismatch: err=%v", err)
	}
}
