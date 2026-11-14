//go:build !windows

package main

import (
	"os"
	"os/exec"
)

func hideWindow(cmd *exec.Cmd) {}

func openURL(url string) { _ = exec.Command("xdg-open", url).Start() }

func openFolder(path string) { _ = exec.Command("xdg-open", path).Start() }

func hasConsole() bool { return true }

func showErrorBox(title, text string) {
	os.Stderr.WriteString("[" + title + "] " + text + "\n")
}
