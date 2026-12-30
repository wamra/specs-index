package api

import (
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/wamra/specs-index/internal/filelock"
	"github.com/wamra/specs-index/internal/matrixtest"
)

// runningOracle follows the doc comments of RunningJob, lockHeld and
// RunningJobs: a job runs while its lock file is held by another handle; a
// lock file that exists but is free, or no file at all, is no job; a hook run
// holds the auto lock and the index lock and is one job, auto; Since comes
// from a state file that says the auto run is running and when it started.
func runningOracle(c matrixtest.Combo, started time.Time) []RunningJob {
	out := []RunningJob{}
	if c.Is("auto", "held") {
		j := RunningJob{Job: "auto"}
		if c.Is("state", "running") {
			j.Since = started.UTC().Format(time.RFC3339)
		}
		out = append(out, j)
	} else if c.Is("index", "held") {
		out = append(out, RunningJob{Job: "index"})
	}
	if c.Is("work", "held") {
		out = append(out, RunningJob{Job: "work"})
	}
	return out
}

// Full: 3 x 3 x 3 x 3 = 81 combinations of the three lock files (absent,
// present and free, held) and the state file of the automatic run.
func TestRunningJobsMatrix(t *testing.T) {
	lock := []string{"absent", "free", "held"}
	m := matrixtest.Matrix{
		Name: "api-running-jobs",
		Dims: []matrixtest.Dim{
			{Name: "auto", Levels: lock},
			{Name: "index", Levels: lock},
			{Name: "work", Levels: lock},
			{Name: "state", Levels: []string{"none", "running", "finished"}},
		},
		Strategy: matrixtest.Full,
	}
	started := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
	matrixtest.Run(t, m, func(t *testing.T, c matrixtest.Combo) {
		db := tempRoot(t) + "/index.db"
		givenLockFile(t, AutoLockPath(db), c.Get("auto"))
		givenLockFile(t, db+".lock", c.Get("index"))
		givenLockFile(t, WorkLockPath(db), c.Get("work"))
		switch c.Get("state") {
		case "running":
			if err := WriteAutoState(db, AutoState{StartedMS: started.UnixMilli(), Outcome: "running"}); err != nil {
				t.Fatal(err)
			}
		case "finished":
			if err := WriteAutoState(db, AutoState{StartedMS: started.UnixMilli(), FinishedMS: started.Add(time.Minute).UnixMilli(), Outcome: "ok"}); err != nil {
				t.Fatal(err)
			}
		}
		got := RunningJobs(db)
		if want := runningOracle(c, started); !reflect.DeepEqual(got, want) {
			t.Errorf("running jobs = %+v, want %+v", got, want)
		}
		// the probe creates no file and leaves every lock as it was
		for _, p := range []string{AutoLockPath(db), db + ".lock", WorkLockPath(db)} {
			if _, err := os.Lstat(p); err == nil != (lockLevel(c, p, db) != "absent") {
				t.Errorf("%s exists = %v after the probe", p, err == nil)
			}
		}
		if again := RunningJobs(db); !reflect.DeepEqual(again, got) {
			t.Errorf("a second probe = %+v, want %+v", again, got)
		}
	})
}

func lockLevel(c matrixtest.Combo, p, db string) string {
	switch p {
	case AutoLockPath(db):
		return c.Get("auto")
	case WorkLockPath(db):
		return c.Get("work")
	}
	return c.Get("index")
}

// givenLockFile makes the lock file at path absent, present and free, or held
// by a handle of its own until the test ends.
func givenLockFile(t *testing.T, path, level string) {
	t.Helper()
	switch level {
	case "free":
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	case "held":
		l, err := filelock.Try(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(l.Release)
	}
}
