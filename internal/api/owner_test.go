package api

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/wamra/specs-index/internal/workspace"
)

func TestOneDatabaseServesOneProject(t *testing.T) {
	shared := filepath.Join(t.TempDir(), "all.db")
	old := workspace.Configured
	workspace.Configured = func(string) (string, error) { return shared, nil }
	t.Cleanup(func() { workspace.Configured = old })
	a, _ := filepath.EvalSymlinks(t.TempDir())
	b, _ := filepath.EvalSymlinks(t.TempDir())
	st, err := OpenForWrite(a)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	if st, err := OpenForWrite(a); err != nil {
		t.Fatalf("the owner was refused: %v", err)
	} else {
		st.Close()
	}
	if _, err := OpenForWrite(b); !errors.Is(err, ErrOtherProject) {
		t.Errorf("OpenForWrite from another project: %v, want ErrOtherProject", err)
	}
	if _, err := OpenExisting(b); !errors.Is(err, ErrOtherProject) {
		t.Errorf("OpenExisting from another project: %v, want ErrOtherProject", err)
	}
}

func TestDatabaseInsideProjectFollowsARename(t *testing.T) {
	parent, _ := filepath.EvalSymlinks(t.TempDir())
	a := filepath.Join(parent, "a")
	os.MkdirAll(a, 0o755)
	st, err := OpenForWrite(a)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	b := filepath.Join(parent, "b")
	if err := os.Rename(a, b); err != nil {
		t.Fatal(err)
	}
	if st, err := OpenExisting(b); err != nil {
		t.Fatalf("a renamed project lost its index: %v", err)
	} else {
		st.Close()
	}
}

func TestOpenExistingReadOnlyRefusesAnotherProjectAndClaimsNothing(t *testing.T) {
	shared := filepath.Join(t.TempDir(), "all.db")
	old := workspace.Configured
	workspace.Configured = func(string) (string, error) { return shared, nil }
	t.Cleanup(func() { workspace.Configured = old })
	a, _ := filepath.EvalSymlinks(t.TempDir())
	b, _ := filepath.EvalSymlinks(t.TempDir())
	st, err := OpenForWrite(a)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	if st, err := OpenExistingReadOnly(a); err != nil {
		t.Fatalf("the owner was refused: %v", err)
	} else {
		st.Close()
	}
	if _, err := OpenExistingReadOnly(b); !errors.Is(err, ErrOtherProject) {
		t.Errorf("OpenExistingReadOnly from another project: %v, want ErrOtherProject", err)
	}

	// an index with no recorded owner is not claimed by a read
	st, err = OpenForWrite(a)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(`DELETE FROM meta WHERE key = 'root'`); err != nil {
		t.Fatal(err)
	}
	st.Close()
	ro, err := OpenExistingReadOnly(a)
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := ro.Meta(metaRoot); v != "" {
		t.Errorf("a read recorded the owner %q", v)
	}
	ro.Close()
}
