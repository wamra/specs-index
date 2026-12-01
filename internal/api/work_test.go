package api

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/wamra/specs-index/internal/config"
	"github.com/wamra/specs-index/internal/filelock"
	"github.com/wamra/specs-index/internal/store"
	"github.com/wamra/specs-index/internal/workspace"
)

func TestWorkRunsAgainWhenARequestArrivesDuringARun(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	st, err := OpenForWrite(root)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	db := workspace.DBPath(root)
	runs := 0
	steps["probe"] = func(ctx context.Context, st *store.Store, root string, cfg config.Config) (string, string) {
		runs++
		if runs == 1 {
			RequestWork(db) // an edit lands while the step runs
		}
		return StepOK, "done"
	}
	steps["broken"] = func(ctx context.Context, st *store.Store, root string, cfg config.Config) (string, string) {
		return StepFailed, "boom"
	}
	t.Cleanup(func() { delete(steps, "probe"); delete(steps, "broken") })
	RequestWork(db)
	var seen []StepResult
	if err := Work(context.Background(), root, config.Config{}, []string{"broken", "probe"}, func(s StepResult) { seen = append(seen, s) }); err != nil {
		t.Fatal(err)
	}
	if runs != 2 {
		t.Errorf("the step ran %d times, want 2 (once more for the request that arrived meanwhile)", runs)
	}
	if len(seen) != 4 || seen[0].Outcome != StepFailed || seen[1].Outcome != StepOK {
		t.Errorf("a failed step stopped the ones after it: %+v", seen)
	}
	if ws, ok := ReadWorkState(db); !ok || len(ws.Steps) != 2 || ws.FinishedMS == 0 {
		t.Errorf("work state = %+v, %v", ws, ok)
	}
	// a second worker returns at once while one holds the lock
	l, err := filelock.Try(WorkLockPath(db))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Release()
	if err := Work(context.Background(), root, config.Config{}, []string{"probe"}, func(StepResult) {}); err != nil || runs != 2 {
		t.Errorf("a second worker ran: %d runs, %v", runs, err)
	}
	// a project without an index is not an error
	if err := Work(context.Background(), t.TempDir(), config.Config{}, []string{"probe"}, func(StepResult) {}); err != nil {
		t.Errorf("no index: %v", err)
	}
}
