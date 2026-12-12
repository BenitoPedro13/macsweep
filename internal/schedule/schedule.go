// Package schedule installs a launchd agent that runs `macsweep auto` weekly.
package schedule

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const Label = "com.macsweep.auto"

func plistPath(home string) string {
	return filepath.Join(home, "Library", "LaunchAgents", Label+".plist")
}

func domain() string { return fmt.Sprintf("gui/%d", os.Getuid()) }

// Install writes the agent and loads it. weekday: 0 = Sunday … 6 = Saturday.
func Install(home, binary, logDir string, weekday, hour int) (string, error) {
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return "", err
	}
	log := filepath.Join(logDir, "auto.log")
	plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>%s</string>
  <key>ProgramArguments</key>
  <array><string>%s</string><string>auto</string></array>
  <key>StartCalendarInterval</key>
  <dict><key>Weekday</key><integer>%d</integer><key>Hour</key><integer>%d</integer><key>Minute</key><integer>0</integer></dict>
  <key>StandardOutPath</key><string>%s</string>
  <key>StandardErrorPath</key><string>%s</string>
  <key>ProcessType</key><string>Background</string>
  <key>LowPriorityIO</key><true/>
  <key>Nice</key><integer>10</integer>
</dict>
</plist>
`, Label, xmlEscape(binary), weekday, hour, xmlEscape(log), xmlEscape(log))
	p := plistPath(home)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(p, []byte(plist), 0o644); err != nil {
		return "", err
	}
	_ = exec.Command("launchctl", "bootout", domain()+"/"+Label).Run()
	if out, err := exec.Command("launchctl", "bootstrap", domain(), p).CombinedOutput(); err != nil {
		return p, fmt.Errorf("launchctl bootstrap: %v: %s", err, out)
	}
	return p, nil
}

func Uninstall(home string) error {
	_ = exec.Command("launchctl", "bootout", domain()+"/"+Label).Run()
	err := os.Remove(plistPath(home))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// Status reports whether the agent is loaded.
func Status(home string) string {
	if _, err := os.Stat(plistPath(home)); err != nil {
		return "não instalado"
	}
	if err := exec.Command("launchctl", "print", domain()+"/"+Label).Run(); err != nil {
		return "plist existe mas não está carregado (" + plistPath(home) + ")"
	}
	return "instalado e carregado (" + plistPath(home) + ")"
}

func xmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}
