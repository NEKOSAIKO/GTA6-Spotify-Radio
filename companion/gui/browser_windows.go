//go:build windows

package gui

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

// OpenAppWindow opens the local GUI in a clean standalone app window (Edge/Chrome --app mode),
// falling back to the default system browser if neither is found.
func OpenAppWindow(url string) {
	candidates := []string{
		filepath.Join(os.Getenv("ProgramFiles(x86)"), `Microsoft\Edge\Application\msedge.exe`),
		filepath.Join(os.Getenv("ProgramFiles"), `Microsoft\Edge\Application\msedge.exe`),
		filepath.Join(os.Getenv("ProgramFiles"), `Google\Chrome\Application\chrome.exe`),
		filepath.Join(os.Getenv("ProgramFiles(x86)"), `Google\Chrome\Application\chrome.exe`),
		filepath.Join(os.Getenv("LocalAppData"), `Google\Chrome\Application\chrome.exe`),
	}
	for _, bin := range candidates {
		if bin != "" {
			if _, err := os.Stat(bin); err == nil {
				cmd := exec.Command(bin, "--app="+url, "--window-size=980,760")
				cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
				if err := cmd.Start(); err == nil {
					return
				}
			}
		}
	}
	cmd := exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	_ = cmd.Start()
}

// OpenVolumeMixer opens Windows Settings -> Sound -> Volume Mixer so users can
// route Spotify to a silent/unused/virtual playback device in 2 clicks.
func OpenVolumeMixer() {
	cmd := exec.Command("rundll32", "url.dll,FileProtocolHandler", "ms-settings:apps-volume")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	_ = cmd.Start()
}
