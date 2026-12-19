package main

import (
	"golang.org/x/sys/windows"
	"os"
)

func enableANSI() func() {
	stdout := windows.Handle(os.Stdout.Fd())
	var mode uint32
	if windows.GetConsoleMode(stdout, &mode) != nil {
		return func() {}
	}
	windows.SetConsoleMode(stdout, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING)
	return func() { windows.SetConsoleMode(stdout, mode) }
}
