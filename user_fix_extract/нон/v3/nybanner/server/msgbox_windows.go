//go:build windows

package main

import (
	"syscall"
	"unsafe"
)

// showErrorBox показывает системное окно Windows с сообщением об ошибке.
// Нужно, чтобы приложение с скрытой консолью не «молчало» при сбое.
func showErrorBox(title, text string) {
	user32 := syscall.NewLazyDLL("user32.dll")
	proc := user32.NewProc("MessageBoxW")

	t, _ := syscall.UTF16PtrFromString(text)
	c, _ := syscall.UTF16PtrFromString(title)

	// MB_OK | MB_ICONERROR = 0x00000000 | 0x00000010
	proc.Call(0,
		uintptr(unsafe.Pointer(t)),
		uintptr(unsafe.Pointer(c)),
		uintptr(0x10))
}
