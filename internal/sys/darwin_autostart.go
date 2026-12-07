package sys

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const darwinLaunchAgentLabel = "dev.shine.mihomo"

// darwinLaunchAgent manages ~/Library/LaunchAgents/dev.shine.mihomo.plist.
type darwinLaunchAgent struct {
	agentsDir string
	exePath   func() (string, error)
}

func (a darwinLaunchAgent) plistPath() string {
	return filepath.Join(a.agentsDir, darwinLaunchAgentLabel+".plist")
}

func (a darwinLaunchAgent) Set(enabled bool) error {
	p := a.plistPath()
	if !enabled {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove LaunchAgent plist: %w", err)
		}
		return nil
	}
	if a.exePath == nil {
		return errors.New("executable path resolver is nil")
	}
	exe, err := a.exePath()
	if err != nil {
		return fmt.Errorf("resolve executable path: %w", err)
	}
	exe, err = filepath.Abs(exe)
	if err != nil {
		return err
	}
	content, err := renderLaunchAgentPlist(darwinLaunchAgentLabel, exe)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(a.agentsDir, 0o755); err != nil {
		return fmt.Errorf("create LaunchAgents dir: %w", err)
	}
	return writeFileStaged(p, content, 0o644)
}

func (a darwinLaunchAgent) Get() (bool, error) {
	raw, err := os.ReadFile(a.plistPath())
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return strings.Contains(string(raw), "<string>"+darwinLaunchAgentLabel+"</string>") &&
		strings.Contains(string(raw), "<key>RunAtLoad</key>"), nil
}

func renderLaunchAgentPlist(label, exePath string) ([]byte, error) {
	esc := func(s string) (string, error) {
		var buf bytes.Buffer
		if err := xml.EscapeText(&buf, []byte(s)); err != nil {
			return "", err
		}
		return buf.String(), nil
	}
	escLabel, err := esc(label)
	if err != nil {
		return nil, err
	}
	escExe, err := esc(exePath)
	if err != nil {
		return nil, err
	}
	plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>%s</string>
	<key>ProgramArguments</key>
	<array>
		<string>%s</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<false/>
	<key>ProcessType</key>
	<string>Interactive</string>
</dict>
</plist>
`, escLabel, escExe)
	return []byte(plist), nil
}
