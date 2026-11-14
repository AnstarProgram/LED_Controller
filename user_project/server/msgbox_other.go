//go:build !windows

package main

import "log"

// showErrorBox — заглушка для не-Windows сборок.
func showErrorBox(title, text string) {
	log.Printf("[%s] %s", title, text)
}
