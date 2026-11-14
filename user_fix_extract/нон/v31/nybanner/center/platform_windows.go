//go:build windows

package main

import (
	"os/exec"
	"syscall"
	"unsafe"
)

// hideWindow запускает дочерний процесс без окна консоли.
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x08000000, // CREATE_NO_WINDOW
	}
}

// openURL открывает адрес в браузере по умолчанию.
func openURL(url string) {
	c := exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	_ = c.Start()
}

// openFolder открывает папку в Проводнике.
func openFolder(path string) {
	c := exec.Command("explorer", path)
	_ = c.Start()
}

// hasConsole сообщает, запущено ли приложение из консоли.
func hasConsole() bool {
	k32 := syscall.NewLazyDLL("kernel32.dll")
	proc := k32.NewProc("GetConsoleWindow")
	h, _, _ := proc.Call()
	return h != 0
}

// showErrorBox показывает системное окно с ошибкой.
func showErrorBox(title, text string) {
	u32 := syscall.NewLazyDLL("user32.dll")
	proc := u32.NewProc("MessageBoxW")

	t, _ := syscall.UTF16PtrFromString(text)
	c, _ := syscall.UTF16PtrFromString(title)

	// MB_OK | MB_ICONERROR = 0x10
	proc.Call(0,
		uintptr(unsafe.Pointer(t)),
		uintptr(unsafe.Pointer(c)),
		uintptr(0x10))
}
