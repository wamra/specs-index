package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// PeersEnv is the environment variable that replaces paths.peers: entries
// separated by the OS path-list separator.
const PeersEnv = "SPECS_INDEX_PEERS"

// SplitPeers splits a SPECS_INDEX_PEERS value at the OS path-list separator and
// drops empty entries.
func SplitPeers(v string) []string {
	var out []string
	for _, e := range filepath.SplitList(v) {
		if e != "" {
			out = append(out, e)
		}
	}
	return out
}

// isHomePath reports whether p starts with "~/" (or "~\").
func isHomePath(p string) bool { return strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) }

// ExpandPeer turns a paths.peers entry into a cleaned absolute root: "~/x" is
// under home, an absolute path is kept. Anything else (a relative path, a bare
// "~") is an error, so that a config file means the same from every working
// directory.
func ExpandPeer(p, home string) (string, error) {
	switch {
	case isHomePath(p):
		if home == "" {
			return "", fmt.Errorf("peer %q: the home directory is unknown", p)
		}
		return filepath.Clean(filepath.Join(home, p[2:])), nil
	case filepath.IsAbs(p):
		return filepath.Clean(p), nil
	}
	return "", fmt.Errorf("peer %q must be an absolute path or start with ~/", p)
}

// ExpandPeerArg turns a --peer value into a cleaned absolute root: "~" and
// "~/x" are under the home directory, a relative path is relative to the
// working directory.
func ExpandPeerArg(p string) (string, error) {
	home, _ := os.UserHomeDir()
	if p == "~" {
		if home == "" {
			return "", fmt.Errorf("peer %q: the home directory is unknown", p)
		}
		return filepath.Clean(home), nil
	}
	if r, err := ExpandPeer(p, home); err == nil {
		return r, nil
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", fmt.Errorf("peer %q: %w", p, err)
	}
	return filepath.Clean(abs), nil
}

// validatePeers checks the shape of a peers list; prefix names the enclosing entry.
func validatePeers(prefix string, peers []string) error {
	for _, p := range peers {
		if _, err := ExpandPeer(p, "x"); err != nil {
			return fmt.Errorf("%speers: %w", prefix, err)
		}
	}
	return nil
}

// PeerRoots expands c.Paths.Peers against the home directory, dropping
// duplicates (the first spelling wins). It returns the first malformed entry as an error.
func (c Config) PeerRoots() ([]string, error) {
	home, _ := os.UserHomeDir()
	var out []string
	seen := map[string]bool{}
	for _, p := range c.Paths.Peers {
		r, err := ExpandPeer(p, home)
		if err != nil {
			return nil, fmt.Errorf("paths.peers: %w", err)
		}
		if k := canonical(r); !seen[k] {
			seen[k] = true
			out = append(out, r)
		}
	}
	return out, nil
}

// CanonPath is p made comparable: absolute, symlinks resolved when the path
// exists, and cleaned.
func CanonPath(p string) string { return canonical(p) }
