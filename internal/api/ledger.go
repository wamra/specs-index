package api

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/wamra/specs-index/internal/ledger"
	"github.com/wamra/specs-index/internal/workspace"
)

// LedgerInfo describes the identity ledger of a project: the file
// <index dir>/ledger.json that owns requirement identity.
type LedgerInfo struct {
	Path    string `json:"path"`
	Present bool   `json:"present"`
	Active  int    `json:"active"`
	Retired int    `json:"retired"`
	// FromBackup is true when the main file was unreadable and the backup was
	// read; Lost when both were unreadable. Reason says why.
	FromBackup bool   `json:"from_backup"`
	Lost       bool   `json:"lost"`
	Reason     string `json:"reason"`
}

func ledgerStore(root string) *ledger.Store {
	return ledger.Open(filepath.Dir(workspace.DBPath(root)), nil)
}

// LedgerStatus reads the ledger of root (nothing is created or changed).
func LedgerStatus(root string) (LedgerInfo, error) {
	p := filepath.Join(filepath.Dir(workspace.DBPath(root)), ledger.FileName)
	info := LedgerInfo{Path: DisplayPath(root, p)}
	if _, err := os.Stat(p); err == nil {
		info.Present = true
	}
	l, rec, err := ledgerStore(root).Load()
	if err != nil {
		return info, err
	}
	info.FromBackup, info.Lost, info.Reason = rec.FromBackup, rec.Lost, rec.Reason
	for _, e := range l.Entries {
		if e.Status == ledger.Retired {
			info.Retired++
		} else {
			info.Active++
		}
	}
	return info, nil
}

// LedgerExport returns the ledger of root as a file (the ledger's own format).
func LedgerExport(root string) ([]byte, error) {
	l, _, err := ledgerStore(root).Load()
	if err != nil {
		return nil, err
	}
	return l.Export()
}

// LedgerImport merges an exported ledger into the ledger of root under the
// index lock. The same ID with the same text is a no-op; an ID that exists
// with other text is reported as a conflict and left as it is. A malformed
// file is refused and nothing changes.
func LedgerImport(ctx context.Context, root string, data []byte, note io.Writer) (ledger.MergeReport, error) {
	other, err := ledger.Parse(data, nil)
	if err != nil {
		return ledger.MergeReport{}, fmt.Errorf("%w: ledger file: %v", ErrInvalidArgument, err)
	}
	release, err := LockIndex(ctx, root, note)
	if err != nil {
		return ledger.MergeReport{}, err
	}
	defer release()
	var rep ledger.MergeReport
	_, err = ledgerStore(root).Update(func(l *ledger.Ledger) error {
		rep = l.Merge(other)
		return nil
	})
	return rep, err
}
