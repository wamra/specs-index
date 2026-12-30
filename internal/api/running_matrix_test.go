package api

import (
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/wamra/specs-index/internal/filelock"
	"github.com/wamra/specs-index/internal/matrixtest"
)

// runningOracle follows the doc comments of RunningJob, lockHeld and
// RunningJobs: a job runs while its lock file is held by another handle; a
// lock file that exists but is free, a path that is not a regular file (a
// directory here) or no file at all is no job; a hook run holds the auto lock
// and the index lock and is one job, auto; Since comes from a state file that
// says the auto run is running and when it started, and is left out when it
// does not say when.
func runningOracle(c matrixtest.Combo, started time.Time) []RunningJob {
	out := []RunningJob{}
	if auto := c.Get("auto"); strings.HasPrefix(auto, "held") {
		j := RunningJob{Job: "auto"}
		if auto == "held_running" {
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

// Pairwise over the three lock files: the auto lock with the state of the
// automatic run it may hold (none, running with and without a start time,
// finished), and the index and work locks (absent, present and free, a
// directory, held). Every pair of levels of two locks occurs.
func TestRunningJobsMatrix(t *testing.T) {
	lock := []string{"absent", "free", "directory", "held"}
	m := matrixtest.Matrix{
		Name: "api-running-jobs",
		Dims: []matrixtest.Dim{
			{Name: "auto", Levels: []string{"absent", "free", "directory", "held_no_state", "held_running", "held_running_no_start", "held_finished"}},
			{Name: "index", Levels: lock},
			{Name: "work", Levels: lock},
		},
		Strategy: matrixtest.Pairwise,
	}
	started := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
	matrixtest.Run(t, m, func(t *testing.T, c matrixtest.Combo) {
		db := tempRoot(t) + "/index.db"
		auto := c.Get("auto")
		givenLockFile(t, AutoLockPath(db), strings.SplitN(auto, "_", 2)[0])
		givenLockFile(t, db+".lock", c.Get("index"))
		givenLockFile(t, WorkLockPath(db), c.Get("work"))
		switch auto {
		case "held_running":
			givenAutoState(t, db, AutoState{StartedMS: started.UnixMilli(), Outcome: "running"})
		case "held_running_no_start":
			givenAutoState(t, db, AutoState{Outcome: "running"})
		case "held_finished":
			givenAutoState(t, db, AutoState{StartedMS: started.UnixMilli(), FinishedMS: started.Add(time.Minute).UnixMilli(), Outcome: "ok"})
		}
		got := RunningJobs(db)
		if want := runningOracle(c, started); !reflect.DeepEqual(got, want) {
			t.Errorf("running jobs = %+v, want %+v", got, want)
		}
		// the probe creates no file and leaves every lock as it was
		for p, level := range map[string]string{AutoLockPath(db): auto, db + ".lock": c.Get("index"), WorkLockPath(db): c.Get("work")} {
			fi, err := os.Lstat(p)
			switch {
			case level == "absent" && err == nil:
				t.Errorf("%s was created by the probe", p)
			case level != "absent" && err != nil:
				t.Errorf("%s is gone after the probe: %v", p, err)
			case level == "directory" && err == nil && !fi.IsDir():
				t.Errorf("%s is no longer a directory", p)
			}
		}
		if again := RunningJobs(db); !reflect.DeepEqual(again, got) {
			t.Errorf("a second probe = %+v, want %+v", again, got)
		}
	})
}

func givenAutoState(t *testing.T, db string, s AutoState) {
	t.Helper()
	if err := WriteAutoState(db, s); err != nil {
		t.Fatal(err)
	}
}

// givenLockFile makes the lock file at path absent, present and free, a
// directory, or held by a handle of its own until the test ends.
func givenLockFile(t *testing.T, path, level string) {
	t.Helper()
	switch level {
	case "free":
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	case "directory":
		if err := os.Mkdir(path, 0o700); err != nil {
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
