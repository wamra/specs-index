package main

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/configtest"
	"github.com/wamra/specs-index/internal/store"
)

// readCommands are the commands that only read the index.
var readCommands = [][]string{
	{"search", "BRD-004"},
	{"show", "BRD-004"},
	{"trace", "BRD-001"},
	{"coverage"},
	{"status"},
	{"sources"},
	{"doctor"},
}

func withRoot(args []string, root string) []string {
	return append([]string{args[0], "--root", root}, args[1:]...)
}

// treeState lists every path under dir with its size, so a test sees a file or
// directory that appeared, vanished or changed.
func treeState(t *testing.T, dir string) string {
	t.Helper()
	var lines []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		var size int64
		if fi, err := d.Info(); err == nil && !d.IsDir() {
			size = fi.Size()
		}
		lines = append(lines, fmt.Sprintf("%s %d", rel, size))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

func TestReadCommandsLeaveTheDatabaseByteIdentical(t *testing.T) {
	root := indexed(t)
	db := dbFile(t)
	before, err := os.ReadFile(db)
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range readCommands {
		code, out, errw := cli(t, withRoot(args, root)...)
		if code != 0 {
			t.Fatalf("%v: exit %d\n%s\n%s", args, code, out, errw)
		}
		after, err := os.ReadFile(db)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(before, after) {
			t.Fatalf("%v changed the database file", args)
		}
	}
	// no migration ran and no owner was claimed: the schema version is as it was
	st, err := store.OpenReadOnly(db)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
}

// dbFile is the index file the tests' config points at.
func dbFile(t *testing.T) string {
	t.Helper()
	return configtest.Get(t, "paths.db")
}

func TestReadCommandsWorkWhileAWriterHoldsATransaction(t *testing.T) {
	root := indexed(t)
	st, err := store.Open(dbFile(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	tx, err := st.DB().Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`INSERT OR REPLACE INTO meta(key, value) VALUES ('held', '1')`); err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for _, args := range readCommands {
		if code, out, errw := cli(t, withRoot(args, root)...); code != 0 {
			t.Errorf("%v while a write transaction is open: exit %d\n%s\n%s", args, code, out, errw)
		}
	}
}

func TestReadCommandsWithoutIndexSayNoIndexAndCreateNothing(t *testing.T) {
	root := newWorkspace(t)
	configtest.Set(t, "paths.db", "") // the index would be .index/specs.db inside root
	home := os.Getenv("HOME")
	beforeRoot, beforeHome := treeState(t, root), treeState(t, home)
	for _, args := range readCommands {
		if args[0] == "sources" {
			continue // lists the configured patterns: no index is not an error
		}
		code, out, errw := cli(t, withRoot(args, root)...)
		if code == 0 || !strings.Contains(out+errw, "no index") {
			t.Errorf("%v: exit %d, want a failure that says \"no index\"\n%s\n%s", args, code, out, errw)
		}
		if got := treeState(t, root); got != beforeRoot {
			t.Errorf("%v created or changed files under the project:\n%s\n--- was\n%s", args, got, beforeRoot)
		}
		if got := treeState(t, home); got != beforeHome {
			t.Errorf("%v created or changed files under the home:\n%s\n--- was\n%s", args, got, beforeHome)
		}
	}
	if _, err := os.Stat(filepath.Join(root, ".index")); !os.IsNotExist(err) {
		t.Errorf(".index exists after read commands: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, ".gitignore")); !os.IsNotExist(err) {
		t.Errorf(".gitignore exists after read commands: %v", err)
	}
}

func TestReadCommandsOnAnOlderSchemaRefuseAndChangeNothing(t *testing.T) {
	root := indexed(t)
	db := dbFile(t)
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetMeta("schema_version", "8"); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(db)
	for _, args := range readCommands {
		code, out, errw := cli(t, withRoot(args, root)...)
		all := out + errw
		if args[0] == "doctor" {
			if code == 0 {
				t.Errorf("doctor accepted an older schema")
			}
		} else if code == 0 {
			t.Errorf("%v: exit 0 on an older schema:\n%s", args, out)
		}
		if !strings.Contains(all, "specs-index index") || !strings.Contains(all, "older") {
			t.Errorf("%v: error does not say to run `specs-index index`:\n%s", args, all)
		}
		if after, _ := os.ReadFile(db); !bytes.Equal(before, after) {
			t.Fatalf("%v changed the database of an older schema", args)
		}
	}
	// `index` upgrades it, and reads work again
	mustOK(t, "index", "--root", root)
	mustOK(t, "status", "--root", root)
}
