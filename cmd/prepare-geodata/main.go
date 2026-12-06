// Command prepare-geodata builds Windows release packages (portable ZIP and NSIS
// installer) with the verified geodata bundle, and optionally generates & signs
// the Ed25519 Viva update feed (latest.json + latest.json.sig) and SHA256SUMS.txt.
package main

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/png"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/vivaui/viva/update"

	"shine/internal/appupdate"
	"shine/internal/geodata"
	"shine/internal/sys"
)

type packageOptions struct {
	out          string
	arch         string
	format       string
	skipGeodata  bool
	geodataDir   string
	feedBaseURL  string
	feedNotes    string
	feedKey      string
	feedChannel  string
	feedValidFor string
	writeSums    bool
}

func main() {
	opts := packageOptions{}
	writeIcon := flag.Bool("write-icon", false, "regenerate assets/icon.png (256x256) and exit")
	verifyUpdateKey := flag.Bool("verify-update-key", false, "verify VIVA_UPDATE_KEY (or -feed-key) matches internal/appupdate/public_keys.txt and exit")
	printPublicKey := flag.Bool("print-public-key", false, "derive and print the base64 Ed25519 public key from VIVA_UPDATE_KEY (or -feed-key) and exit")

	flag.StringVar(&opts.out, "out", "build", "output directory (on the same volume as build/)")
	flag.StringVar(&opts.arch, "arch", "amd64", "target Windows architecture (amd64 or arm64)")
	flag.StringVar(&opts.format, "format", "zip,nsis", "comma-separated Windows package formats (zip, nsis)")
	flag.BoolVar(&opts.skipGeodata, "skip-geodata", false, "skip downloading geodata (for offline packaging smoke tests)")
	flag.StringVar(&opts.geodataDir, "geodata-dir", "", "use pre-downloaded geodata files from this directory instead of fetching online")
	flag.StringVar(&opts.feedBaseURL, "feed-base-url", "", "HTTPS base URL where release archives are hosted; when set, runs viva feed")
	flag.StringVar(&opts.feedNotes, "feed-notes", "", "optional HTTPS release notes URL for viva feed")
	flag.StringVar(&opts.feedKey, "feed-key", "", "Ed25519 private key file for viva feed (default $VIVA_UPDATE_KEY)")
	flag.StringVar(&opts.feedChannel, "feed-channel", "stable", "update feed channel")
	flag.StringVar(&opts.feedValidFor, "feed-valid-for", "2160h", "update feed validity duration (e.g. 2160h = 90 days)")
	flag.BoolVar(&opts.writeSums, "checksums", true, "write SHA256SUMS.txt beside packaged artifacts")
	flag.Parse()
	if flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}

	if *writeIcon {
		if err := generateIcon(filepath.Join("assets", "icon.png"), 256); err != nil {
			fmt.Fprintln(os.Stderr, "write-icon:", err)
			os.Exit(1)
		}
		fmt.Println("Wrote assets/icon.png")
		return
	}
	if *printPublicKey {
		pub, err := derivePublicKey(opts.feedKey)
		if err != nil {
			fmt.Fprintln(os.Stderr, "print-public-key:", err)
			os.Exit(1)
		}
		fmt.Println(base64.StdEncoding.EncodeToString(pub))
		return
	}
	if *verifyUpdateKey {
		if err := checkEmbeddedPublicKey(opts.feedKey); err != nil {
			fmt.Fprintln(os.Stderr, "verify-update-key:", err)
			os.Exit(1)
		}
		fmt.Println("OK: VIVA_UPDATE_KEY matches embedded internal/appupdate/public_keys.txt")
		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := packageWindows(ctx, opts); err != nil {
		fmt.Fprintln(os.Stderr, "package-windows:", err)
		os.Exit(1)
	}
}

func generateIcon(outPath string, size int) error {
	rgba := sys.RenderShineIcon(size)
	img := &image.NRGBA{Pix: rgba, Stride: size * 4, Rect: image.Rect(0, 0, size, size)}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	f, err := os.Create(outPath)
	if err != nil {
		return err
	}
	if err := png.Encode(f, img); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func readPrivateKey(keyFile string) (ed25519.PrivateKey, error) {
	var raw string
	if strings.TrimSpace(keyFile) != "" {
		b, err := os.ReadFile(keyFile)
		if err != nil {
			return nil, fmt.Errorf("read private key %s: %w", keyFile, err)
		}
		raw = string(b)
	} else {
		raw = os.Getenv("VIVA_UPDATE_KEY")
		if strings.TrimSpace(raw) == "" {
			return nil, errors.New("VIVA_UPDATE_KEY is not set and -feed-key was not provided")
		}
	}
	return update.ParsePrivateKey(raw)
}

func derivePublicKey(keyFile string) (ed25519.PublicKey, error) {
	priv, err := readPrivateKey(keyFile)
	if err != nil {
		return nil, err
	}
	pub, ok := priv.Public().(ed25519.PublicKey)
	if !ok {
		return nil, errors.New("derived key is not Ed25519 public key")
	}
	return pub, nil
}

func checkEmbeddedPublicKey(keyFile string) error {
	pub, err := derivePublicKey(keyFile)
	if err != nil {
		return err
	}
	b, err := os.ReadFile(filepath.Join("internal", "appupdate", "public_keys.txt"))
	if err != nil {
		return err
	}
	trusted, err := appupdate.ParsePublicKeyList(string(b))
	if err != nil {
		return err
	}
	for _, k := range trusted {
		if pub.Equal(k) {
			return nil
		}
	}
	return fmt.Errorf("signing key public half (%s) is not listed in internal/appupdate/public_keys.txt",
		base64.StdEncoding.EncodeToString(pub))
}

func parseFormats(raw string) ([]string, bool, bool, error) {
	var out []string
	var wantZip, wantNSIS bool
	for _, part := range strings.Split(raw, ",") {
		f := strings.ToLower(strings.TrimSpace(part))
		switch f {
		case "":
			continue
		case "zip":
			if !wantZip {
				wantZip = true
				out = append(out, "zip")
			}
		case "nsis":
			if !wantNSIS {
				wantNSIS = true
				out = append(out, "nsis")
			}
		default:
			return nil, false, false, fmt.Errorf("unsupported Windows format %q (expected zip, nsis)", f)
		}
	}
	if len(out) == 0 {
		return nil, false, false, errors.New("at least one format (zip or nsis) is required")
	}
	return out, wantZip, wantNSIS, nil
}

func packageWindows(ctx context.Context, opts packageOptions) error {
	formats, wantZip, wantNSIS, err := parseFormats(opts.format)
	if err != nil {
		return err
	}
	if wantNSIS {
		if _, err := findMakensis(); err != nil {
			return fmt.Errorf("format includes nsis, but makensis was not found in PATH or NSIS_HOME: install NSIS (e.g. choco install nsis) or pass -format zip (%w)", err)
		}
	}
	if err := os.MkdirAll("build", 0o755); err != nil {
		return err
	}
	stage, err := os.MkdirTemp("build", "package-windows-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)

	var geoFiles []string
	switch {
	case opts.geodataDir != "":
		entries, err := os.ReadDir(opts.geodataDir)
		if err != nil {
			return fmt.Errorf("read geodata dir %s: %w", opts.geodataDir, err)
		}
		for _, e := range entries {
			if e.Type().IsRegular() {
				geoFiles = append(geoFiles, filepath.Join(opts.geodataDir, e.Name()))
			}
		}
	case !opts.skipGeodata:
		fmt.Fprintln(os.Stderr, "Downloading and verifying release geodata")
		geoFiles, err = geodata.DownloadLatest(ctx, stage)
		if err != nil {
			return err
		}
	}

	pkgDir := filepath.Join(stage, "pkg")
	args := []string{
		"tool", "viva", "package",
		"--target", "windows",
		"--arch", opts.arch,
		"--format", strings.Join(formats, ","),
		"--out", pkgDir,
	}
	for _, file := range geoFiles {
		args = append(args, "--file", file+"="+path.Join(geodata.BundleDir, filepath.Base(file)))
	}
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("viva package: %w", err)
	}

	// Verify expected artifacts exist in pkgDir.
	entries, err := os.ReadDir(pkgDir)
	if err != nil {
		return fmt.Errorf("read staged package: %w", err)
	}
	var gotZip, gotNSIS bool
	var outputs []string
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		name := e.Name()
		if strings.HasSuffix(name, "-windows-"+opts.arch+".zip") {
			gotZip = true
			outputs = append(outputs, name)
		} else if strings.HasSuffix(name, "-windows-"+opts.arch+"-setup.exe") {
			gotNSIS = true
			outputs = append(outputs, name)
		}
	}
	if wantZip && !gotZip {
		return fmt.Errorf("expected Windows %s portable ZIP in %s", opts.arch, pkgDir)
	}
	if wantNSIS && !gotNSIS {
		return fmt.Errorf("expected Windows %s NSIS installer in %s", opts.arch, pkgDir)
	}

	// Optionally generate and sign latest.json + latest.json.sig using viva feed.
	if strings.TrimSpace(opts.feedBaseURL) != "" {
		feedArgs := []string{
			"tool", "viva", "feed",
			"-dir", pkgDir,
			"-base-url", opts.feedBaseURL,
			"-channel", opts.feedChannel,
		}
		if opts.feedNotes != "" {
			feedArgs = append(feedArgs, "-notes", opts.feedNotes)
		}
		if opts.feedKey != "" {
			feedArgs = append(feedArgs, "-key", opts.feedKey)
		}
		if opts.feedValidFor != "" {
			feedArgs = append(feedArgs, "-valid-for", opts.feedValidFor)
		}
		feedCmd := exec.CommandContext(ctx, "go", feedArgs...)
		feedCmd.Stdout, feedCmd.Stderr = os.Stdout, os.Stderr
		if err := feedCmd.Run(); err != nil {
			return fmt.Errorf("viva feed: %w", err)
		}
		outputs = append(outputs, "latest.json", "latest.json.sig")
	}

	if opts.writeSums {
		if err := writeSHA256Sums(pkgDir, outputs); err != nil {
			return err
		}
		outputs = append(outputs, "SHA256SUMS.txt")
	}

	if err := os.MkdirAll(opts.out, 0o755); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	sort.Strings(outputs)
	for _, name := range outputs {
		src := filepath.Join(pkgDir, name)
		dst := filepath.Join(opts.out, name)
		if err := replaceFile(src, dst); err != nil {
			return fmt.Errorf("publish %s: %w", name, err)
		}
		fmt.Println("Ready:", dst)
	}
	return nil
}

func writeSHA256Sums(dir string, files []string) error {
	sorted := append([]string(nil), files...)
	sort.Strings(sorted)
	var b strings.Builder
	for _, name := range sorted {
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		h := sha256.New()
		_, copyErr := io.Copy(h, f)
		closeErr := f.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		fmt.Fprintf(&b, "%s  %s\n", hex.EncodeToString(h.Sum(nil)), name)
	}
	return os.WriteFile(filepath.Join(dir, "SHA256SUMS.txt"), []byte(b.String()), 0o644)
}

func findMakensis() (string, error) {
	if p, err := exec.LookPath("makensis"); err == nil {
		return p, nil
	}
	var candidates []string
	if home := strings.TrimSpace(os.Getenv("NSIS_HOME")); home != "" {
		candidates = append(candidates, filepath.Join(home, "makensis.exe"), filepath.Join(home, "Bin", "makensis.exe"))
	}
	candidates = append(candidates, `C:\Program Files (x86)\NSIS\makensis.exe`, `C:\Program Files\NSIS\makensis.exe`)
	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && info.Mode().IsRegular() {
			return c, nil
		}
	}
	return "", errors.New("makensis not found")
}

func replaceFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	// On Windows os.Rename fails when dst exists or src/dst are on different volumes.
	// Stage into a temp file on the destination volume and swap into place.
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	tmp, err := os.CreateTemp(filepath.Dir(dst), "."+filepath.Base(dst)+"-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	_ = in.Close()
	if err := os.Rename(tmpPath, dst); err != nil {
		_ = os.Remove(dst)
		if err2 := os.Rename(tmpPath, dst); err2 != nil {
			_ = os.Remove(tmpPath)
			return err2
		}
	}
	_ = os.Remove(src)
	return nil
}
