package api

import (
	"errors"
	"os"
	"time"

	"github.com/wamra/specs-index/internal/filelock"
)

// RunningJob is a job that holds one of the project's lock files right now.
// Job is index (a manual `index`), auto (an automatic run started by the
// hooks) or work (the background worker: convert, refine, embed). Since is
// RFC 3339 and is left out when no state file says when the job started.
type RunningJob struct {
	Job   string `json:"job"`
	Since string `json:"since,omitempty"`
}

// lockHeld probes the lock file at path without blocking: held when another
// handle has it. A file that does not exist, is a symbolic link or cannot be
// opened is not held, and no file is ever created. The probe takes the lock
// only for the instant it needs to find out.
func lockHeld(path string) bool {
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return false
	}
	l, err := filelock.Try(path)
	if errors.Is(err, filelock.ErrLocked) {
		return true
	}
	if err == nil {
		l.Release()
	}
	return false
}

// RunningJobs lists the jobs running on the index at dbPath, from the lock
// files <db>.lock, <db>.auto.lock and <db>.work.lock and the state file
// <db>.auto.json. It returns an empty, non-nil list when nothing runs.
func RunningJobs(dbPath string) []RunningJob {
	out := []RunningJob{}
	auto := lockHeld(AutoLockPath(dbPath))
	if auto {
		j := RunningJob{Job: "auto"}
		if s, ok := ReadAutoState(dbPath); ok && s.Outcome == "running" && s.StartedMS > 0 {
			j.Since = time.UnixMilli(s.StartedMS).UTC().Format(time.RFC3339)
		}
		out = append(out, j)
	}
	// a hook run holds both locks: it is one job
	if !auto && lockHeld(dbPath+".lock") {
		out = append(out, RunningJob{Job: "index"})
	}
	if lockHeld(WorkLockPath(dbPath)) {
		out = append(out, RunningJob{Job: "work"})
	}
	return out
}
