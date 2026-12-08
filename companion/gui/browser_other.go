//go:build !windows

package gui

import "os/exec"

func OpenAppWindow(url string) {
	_ = exec.Command("xdg-open", url).Start()
}

func OpenVolumeMixer() {}
