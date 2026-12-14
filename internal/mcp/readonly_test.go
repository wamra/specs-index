package mcp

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

// readTools are the tools that only read the index.
var readTools = []struct{ name, args string }{
	{"search", `{"query":"BRD-004"}`},
	{"show", `{"key":"BRD-004"}`},
	{"trace", `{"key":"BRD-001"}`},
	{"coverage", `{}`},
	{"status", `{}`},
}

func callReadTool(t *testing.T, root, name, args string) toolResult {
	t.Helper()
	return result(t, byID(t, serve(t, root, call(7, name, args)), "7"))
}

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

func TestReadToolsLeaveTheDatabaseByteIdentical(t *testing.T) {
	root := newRoot(t)
	indexed(t, root)
	db := configtest.Get(t, "paths.db")
	before, err := os.ReadFile(db)
	if err != nil {
		t.Fatal(err)
	}
	for _, rt := range readTools {
		if r := callReadTool(t, root, rt.name, rt.args); r.IsError {
			t.Fatalf("%s: %s", rt.name, r.Content[0].Text)
		}
		after, _ := os.ReadFile(db)
		if !bytes.Equal(before, after) {
			t.Fatalf("%s changed the database file", rt.name)
		}
	}
}

func TestReadToolsWorkWhileAWriterHoldsATransaction(t *testing.T) {
	root := newRoot(t)
	indexed(t, root)
	st, err := store.Open(configtest.Get(t, "paths.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	tx, err := st.DB().Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT OR REPLACE INTO meta(key, value) VALUES ('held', '1')`); err != nil {
		t.Fatal(err)
	}
	for _, rt := range readTools {
		if r := callReadTool(t, root, rt.name, rt.args); r.IsError {
			t.Errorf("%s while a write transaction is open: %s", rt.name, r.Content[0].Text)
		}
	}
}

func TestReadToolsWithoutIndexSayNoIndexAndCreateNothing(t *testing.T) {
	root := newRoot(t)
	configtest.Set(t, "paths.db", "") // the index would be .index/specs.db inside root
	beforeRoot := treeState(t, root)
	for _, rt := range readTools {
		r := callReadTool(t, root, rt.name, rt.args)
		if !r.IsError || !strings.Contains(r.Content[0].Text, "no index") {
			t.Errorf("%s: want an error that says \"no index\", got %+v", rt.name, r)
		}
		if got := treeState(t, root); got != beforeRoot {
			t.Errorf("%s created or changed files under the project:\n%s\n--- was\n%s", rt.name, got, beforeRoot)
		}
	}
}

func TestReadToolsOnAnOlderSchemaRefuseAndChangeNothing(t *testing.T) {
	root := newRoot(t)
	indexed(t, root)
	db := configtest.Get(t, "paths.db")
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
	for _, rt := range readTools {
		r := callReadTool(t, root, rt.name, rt.args)
		if !r.IsError || !strings.Contains(r.Content[0].Text, "specs-index index") || !strings.Contains(r.Content[0].Text, "older") {
			t.Errorf("%s: want an error that says to run `specs-index index`, got %+v", rt.name, r)
		}
		if after, _ := os.ReadFile(db); !bytes.Equal(before, after) {
			t.Fatalf("%s changed the database of an older schema", rt.name)
		}
	}
}
