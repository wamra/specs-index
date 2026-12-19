package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/wamra/specs-index/internal/api"
	"github.com/wamra/specs-index/internal/filelock"
)

func runningOf(t *testing.T, root string) []api.RunningJob {
	t.Helper()
	out := mustOK(t, "status", "--root", root, "--json")
	var doc struct {
		Indexes []struct {
			Running json.RawMessage `json:"running"`
		}
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil || len(doc.Indexes) != 1 {
		t.Fatalf("status --json: %v", err)
	}
	if string(doc.Indexes[0].Running) == "null" || len(doc.Indexes[0].Running) == 0 {
		t.Fatalf("running is %s, want a list", doc.Indexes[0].Running)
	}
	var jobs []api.RunningJob
	if err := json.Unmarshal(doc.Indexes[0].Running, &jobs); err != nil {
		t.Fatal(err)
	}
	return jobs
}

func TestStatusRunningIsEmptyWhenIdleAndCreatesNothing(t *testing.T) {
	root := indexed(t)
	for _, suffix := range []string{".auto.lock", ".work.lock"} {
		os.Remove(dbFile(t) + suffix)
	}
	if jobs := runningOf(t, root); len(jobs) != 0 {
		t.Errorf("idle index reports %+v", jobs)
	}
	for _, suffix := range []string{".auto.lock", ".work.lock"} {
		if _, err := os.Stat(dbFile(t) + suffix); err == nil {
			t.Errorf("status created %s", suffix)
		}
	}
	if !strings.Contains(mustOK(t, "status", "--root", root, "--json"), `"running": []`) {
		t.Error(`idle status does not print "running": []`)
	}
}

func TestStatusRunningSeesHeldLocks(t *testing.T) {
	root := indexed(t)
	db := dbFile(t)

	w, err := filelock.Try(db + ".work.lock")
	if err != nil {
		t.Fatal(err)
	}
	jobs := runningOf(t, root)
	w.Release()
	if len(jobs) != 1 || jobs[0].Job != "work" {
		t.Errorf("worker lock held: %+v", jobs)
	}

	// an automatic run holds auto.lock and index.lock; auto.json says since when
	started := time.Now().Add(-90 * time.Second).UTC().Truncate(time.Second)
	if err := api.WriteAutoState(db, api.AutoState{StartedMS: started.UnixMilli(), Outcome: "running"}); err != nil {
		t.Fatal(err)
	}
	a, _ := filelock.Try(db + ".auto.lock")
	i, _ := filelock.Try(db + ".lock")
	jobs = runningOf(t, root)
	a.Release()
	i.Release()
	if len(jobs) != 1 || jobs[0].Job != "auto" || jobs[0].Since != started.Format(time.RFC3339) {
		t.Errorf("automatic run: %+v, want one auto job since %s", jobs, started.Format(time.RFC3339))
	}

	// a manual index run holds only index.lock
	i, _ = filelock.Try(db + ".lock")
	jobs = runningOf(t, root)
	i.Release()
	if len(jobs) != 1 || jobs[0].Job != "index" {
		t.Errorf("manual run: %+v", jobs)
	}

	// a state file that says running without a lock held is not a running job
	if jobs := runningOf(t, root); len(jobs) != 0 {
		t.Errorf("a stale state file reports %+v", jobs)
	}
}
