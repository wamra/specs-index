package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/wamra/specs-index/internal/api"
)

// cmdLedger exports and imports the identity ledger: the file in the index
// directory that keeps requirement identities across edits and rebuilds.
func cmdLedger(args []string, out, errw io.Writer) int {
	if len(args) == 0 {
		return usageErr(errw, "ledger: give a subcommand: export [--out FILE] or import FILE")
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "export":
		return ledgerExport(rest, out, errw)
	case "import":
		return ledgerImport(rest, out, errw)
	}
	return usageErr(errw, "ledger: unknown subcommand %q (want export or import)", sub)
}

func ledgerExport(args []string, out, errw io.Writer) int {
	var c common
	var to string
	fs := newFlags("ledger export", errw, &c)
	fs.StringVar(&to, "out", "", "write the ledger to this file (default: standard output)")
	pos, code := parseInterspersed(fs, args)
	if code >= 0 {
		return code
	}
	if len(pos) != 0 {
		return usageErr(errw, "ledger export takes no arguments")
	}
	root, err := c.resolveRoot()
	if err != nil {
		return fail(errw, err)
	}
	b, err := api.LedgerExport(root)
	if err != nil {
		return fail(errw, err)
	}
	if to == "" {
		_, err = out.Write(b)
		if err != nil {
			return fail(errw, err)
		}
		return 0
	}
	if err := writeFileAtomic(to, b); err != nil {
		return fail(errw, err)
	}
	if c.json {
		return printJSON(out, map[string]any{"out": to, "bytes": len(b)})
	}
	fmt.Fprintf(out, "wrote %s (%d bytes)\n", to, len(b))
	return 0
}

func ledgerImport(args []string, out, errw io.Writer) int {
	var c common
	fs := newFlags("ledger import", errw, &c)
	pos, code := parseInterspersed(fs, args)
	if code >= 0 {
		return code
	}
	if len(pos) != 1 {
		return usageErr(errw, "ledger import: give exactly one FILE")
	}
	data, err := os.ReadFile(pos[0])
	if err != nil {
		return fail(errw, err)
	}
	root, err := c.resolveRoot()
	if err != nil {
		return fail(errw, err)
	}
	rep, err := api.LedgerImport(context.Background(), root, data, errw)
	if err != nil {
		return fail(errw, err)
	}
	if c.json {
		printJSON(out, rep)
	} else {
		fmt.Fprintf(out, "added %d, unchanged %d, conflicts %d\n", len(rep.Added), len(rep.Unchanged), len(rep.Conflicts))
		for _, cf := range rep.Conflicts {
			fmt.Fprintf(out, "  conflict %s: %s (kept the existing entry)\n", cf.ID, cf.Reason)
		}
		if len(rep.Added) > 0 {
			fmt.Fprintln(out, "run `specs-index index` so the next run matches requirements against the imported identities")
		}
	}
	if len(rep.Conflicts) > 0 {
		return 1
	}
	return 0
}

// writeFileAtomic writes b to path through a temporary file in the same
// directory and a rename.
func writeFileAtomic(path string, b []byte) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".ledger-export-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, werr := f.Write(b)
	if werr == nil {
		werr = f.Sync()
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		os.Remove(tmp)
		return werr
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}
