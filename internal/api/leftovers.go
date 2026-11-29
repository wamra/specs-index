package api

import (
	"os"
	"path/filepath"
	"runtime"
)

// Leftovers looks, read-only, for copies that earlier install routes left
// behind: a specs-index binary installed by the removed scripts/install.sh
// and a specs-search skill copied out of a release archive. The plugin needs
// neither. It never writes, creates or removes anything; it only reports the
// commands that remove what it found. home is the user's home directory and
// claudeDir the Claude Code configuration directory.
func Leftovers(home, claudeDir string) []DoctorCheck {
	exe := "specs-index"
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	candidates := []struct{ path, detail, remove string }{
		{filepath.Join(home, ".local", "bin", exe), "a binary copy from the removed install script; the plugin bundles its own", "rm " + filepath.Join(home, ".local", "bin", exe)},
		{filepath.Join(claudeDir, "skills", "specs-search"), "a hand-copied skill that duplicates the plugin's specs-search skill", "rm -r " + filepath.Join(claudeDir, "skills", "specs-search")},
	}
	var out []DoctorCheck
	for _, c := range candidates {
		if _, err := os.Lstat(c.path); err == nil {
			out = append(out, DoctorCheck{Name: "leftover", Status: CheckWarn, Detail: c.path + ": " + c.detail + ". Remove it with: " + c.remove + " (skip this if you use the command line tool outside Claude Code)"})
		}
	}
	if len(out) == 0 {
		out = append(out, DoctorCheck{Name: "leftover", Status: CheckOK, Detail: "no copies from older install routes found"})
	}
	return out
}

// claudeConfigDir is the Claude Code configuration directory: CLAUDE_CONFIG_DIR, else ~/.claude.
func claudeConfigDir(home string) string {
	if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
		return d
	}
	return filepath.Join(home, ".claude")
}
