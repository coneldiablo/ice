package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Only /copy touches the clipboard. The invitation goes through stdin, never
// a shell command, so other local users do not see it in the process list.
func copyLink(ctx context.Context, link string) bool {
	var tools []string
	switch runtime.GOOS {
	case "darwin":
		tools = []string{"/usr/bin/pbcopy"}
	case "windows":
		tools = []string{filepath.Join(os.Getenv("SystemRoot"), "System32", "clip.exe")}
	case "android":
		tools = []string{"termux-clipboard-set"}
	default:
		tools = []string{"wl-copy", "xclip", "xsel"}
	}
	for _, tool := range tools {
		path, err := exec.LookPath(tool)
		if err != nil {
			continue
		}
		var args []string
		switch tool {
		case "xclip":
			args = []string{"-selection", "clipboard"}
		case "xsel":
			args = []string{"--clipboard", "--input"}
		}
		deadline, cancel := context.WithTimeout(ctx, 2*time.Second)
		cmd := exec.CommandContext(deadline, path, args...)
		cmd.Stdin = strings.NewReader(link)
		err = cmd.Run()
		cancel()
		if err == nil {
			return true
		}
	}
	return false
}
