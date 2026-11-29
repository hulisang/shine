// Command prepare-geodata builds the Windows amd64 portable ZIP with the
// current verified geodata bundle. It is only run for release packaging.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path"
	"path/filepath"
	"strings"

	"shine/internal/geodata"
)

func main() {
	out := flag.String("out", "build", "output directory (on the same volume as build/)")
	flag.Parse()
	if flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := packageWindows(ctx, *out); err != nil {
		fmt.Fprintln(os.Stderr, "package-windows:", err)
		os.Exit(1)
	}
}

func packageWindows(ctx context.Context, out string) error {
	if err := os.MkdirAll("build", 0o755); err != nil {
		return err
	}
	stage, err := os.MkdirTemp("build", "package-windows-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)

	fmt.Fprintln(os.Stderr, "Downloading and verifying release geodata")
	files, err := geodata.DownloadLatest(ctx, stage)
	if err != nil {
		return err
	}
	zipDir := filepath.Join(stage, "zip")
	args := []string{"tool", "viva", "package", "--target", "windows", "--arch", "amd64", "--format", "zip", "--out", zipDir}
	for _, file := range files {
		args = append(args, "--file", file+"="+path.Join(geodata.BundleDir, filepath.Base(file)))
	}
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("viva package: %w", err)
	}
	entries, err := os.ReadDir(zipDir)
	if err != nil {
		return fmt.Errorf("read staged package: %w", err)
	}
	if len(entries) != 1 || !entries[0].Type().IsRegular() || !strings.HasSuffix(entries[0].Name(), "-windows-amd64.zip") {
		return fmt.Errorf("expected one Windows amd64 ZIP in %s", zipDir)
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	name := entries[0].Name()
	archive := filepath.Join(out, name)
	if err := ctx.Err(); err != nil {
		return err
	}
	// Never remove an existing archive first: replace it only with the complete ZIP.
	if err := os.Rename(filepath.Join(zipDir, name), archive); err != nil {
		return fmt.Errorf("move completed package into place: %w", err)
	}
	fmt.Println("Ready:", archive)
	return nil
}
