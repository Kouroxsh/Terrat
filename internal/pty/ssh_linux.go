package pty

import (
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

// ForegroundSSH reports only the destination requested by a direct OpenSSH
// client. Never trust title escape sequences sent by a remote process.
func (p *TerminalPTY) ForegroundSSH() string {
	if p == nil {
		return ""
	}
	p.mu.Lock()
	if p.file == nil || p.fileClosed {
		p.mu.Unlock()
		return ""
	}
	pid, err := unix.IoctlGetInt(int(p.file.Fd()), unix.TIOCGPGRP)
	p.mu.Unlock()
	if err != nil || pid <= 0 {
		return ""
	}
	path := fmt.Sprintf("/proc/%d/", pid)
	comm, err := os.ReadFile(path + "comm")
	if err != nil || string(comm) != "ssh\n" {
		return ""
	}
	data, err := os.ReadFile(path + "cmdline")
	if err != nil {
		return ""
	}
	args := strings.Split(strings.TrimRight(string(data), "\x00"), "\x00")
	return sshDestination(args[1:])
}

func sshDestination(args []string) string {
	user := ""
	options := true
	for i := 0; i < len(args); i++ {
		a := args[i]
		if options && a == "--" {
			options = false
			continue
		}
		if options && strings.HasPrefix(a, "-") {
			for j := 1; j < len(a); j++ {
				if strings.ContainsRune("BbcDEeFIiJLlmOoPpQRSWw", rune(a[j])) {
					val := a[j+1:]
					if val == "" {
						i++
						if i >= len(args) {
							return ""
						}
						val = args[i]
					}
					if a[j] == 'l' {
						user = val
					}
					break
				}
				if !strings.ContainsRune("46AaCfGgKkMNnqsTtVvXxYy", rune(a[j])) {
					return ""
				}
			}
			continue
		}
		a = strings.TrimPrefix(a, "ssh://")
		if user != "" && !strings.Contains(a, "@") {
			a = user + "@" + a
		}
		if len(a) > 320 || strings.Count(a, "@") > 1 {
			return ""
		}
		for _, r := range a {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._@-:[]%", r)) {
				return ""
			}
		}
		return a
	}
	return ""
}
