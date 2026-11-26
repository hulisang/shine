//go:build vivadev

package main

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"

	"shine/internal/config"
	"shine/internal/state"
	"shine/internal/sys"
	shineui "shine/internal/ui"
)

var errPreviewPlatform = errors.New("UI preview does not change system settings; use go run .")

type previewPlatform struct{ sys.Platform }

func (previewPlatform) ApplySysProxy(sys.SysProxySpec) error { return errPreviewPlatform }
func (previewPlatform) RecoverSysProxy() error               { return errPreviewPlatform }
func (previewPlatform) SetAutoStart(bool) error              { return errPreviewPlatform }

func main() {
	if err := runPreview(); err != nil {
		log.Fatal(err)
	}
}

func runPreview() error {
	parent := ""
	if os.Getenv("VIVA_RELOAD_ADDRESS") != "" {
		// Viva removes the worker's directory even if the worker is terminated.
		exe, err := os.Executable()
		if err != nil {
			return fmt.Errorf("find preview worker: %w", err)
		}
		parent = filepath.Dir(exe)
	}
	dir, err := os.MkdirTemp(parent, "shine-preview-")
	if err != nil {
		return fmt.Errorf("create preview data directory: %w", err)
	}
	defer os.RemoveAll(dir)

	store, err := config.OpenStore(dir)
	if err != nil {
		return fmt.Errorf("open preview config store: %w", err)
	}
	appState := state.NewPreview(store, previewPlatform{sys.Default()}, nil)
	defer appState.Shutdown()
	model := shineui.NewModel(appState)

	cfg := buildWindowConfig(model)
	cfg.Title = "Shine UI Preview"
	// The reload worker does not receive the native window's titlebar insets.
	cfg.WindowMode = app.WindowTitled
	cfg.TitlebarHeight = 0
	// Viva's reload wire forwards paints, not wake callbacks.
	cfg.OnWake = nil
	paint := cfg.Paint
	cfg.Paint = func(canvas *gfx.Canvas, size gfx.Size) {
		model.OnWake()
		paint(canvas, size)
	}
	return app.RunCanvas(cfg, new(gfx.Canvas))
}
