package gitmeta

import (
	"os"
	"os/exec"
	"strings"
)

func Collect(path string) (branch string, commit string, lastUpdated int64) {
	branch = "-"
	commit = "-"
	lastUpdated = 0

	if info, err := os.Stat(path); err == nil {
		lastUpdated = info.ModTime().Unix()
	}

	if out, err := exec.Command("git", "-C", path, "rev-parse", "--abbrev-ref", "HEAD").Output(); err == nil {
		value := strings.TrimSpace(string(out))
		if value != "" {
			branch = value
		}
	}

	if out, err := exec.Command("git", "-C", path, "rev-parse", "--short", "HEAD").Output(); err == nil {
		value := strings.TrimSpace(string(out))
		if value != "" {
			commit = value
		}
	}

	return branch, commit, lastUpdated
}
