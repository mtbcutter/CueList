package main

import "syscall"

// Windows-Konsole auf UTF-8 stellen, damit Umlaute richtig angezeigt werden.
func init() {
	syscall.NewLazyDLL("kernel32.dll").NewProc("SetConsoleOutputCP").Call(65001)
}
