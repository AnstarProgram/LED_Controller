//go:build windows

package main

import (
	"os/exec"
	"syscall"
)

// hasConsole сообщает, запущено ли приложение из консоли.
// Если EXE запущен двойным щелчком (без консоли) — откроем браузер.
func hasConsole() bool {
	kernel32 := syscall.NewLazyDLL("kernel32.dll")
	proc := kernel32.NewProc("GetConsoleWindow")
	h, _, _ := proc.Call()
	return h != 0
}

// openBrowser открывает страницу управления в браузере по умолчанию.
func openBrowser(url string) {
	cmd := exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	_ = cmd.Start()
}
