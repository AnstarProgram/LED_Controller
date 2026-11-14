//go:build !windows

package main

// hasConsole на не-Windows всегда считаем true: приложение консольное.
func hasConsole() bool { return true }

// openBrowser — заглушка, браузер на сервере не открываем.
func openBrowser(url string) {}
