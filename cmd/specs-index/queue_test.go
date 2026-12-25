package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	jobs "github.com/wamra/wammy-jobs"

	"github.com/wamra/specs-index/internal/api"
	"github.com/wamra/specs-index/internal/config"
	"github.com/wamra/specs-index/internal/configtest"
	"github.com/wamra/specs-index/internal/workspace"
)

// queueRepo is hookRepo with the real request path: the hook adds a job to
// the project's queue. No worker process is started; the test runs the
// queue's worker itself with `work --queue`.
func queueRepo(t *testing.T) (root, db string) {
	t.Helper()
	root = hookRepo(t)
	t.Setenv("WAMMY_JOBS_HOME", t.TempDir())
	oldWorker, oldDirect := queueWorker, spawnDirect
	spawnWork = queueWork
	queueWorker = func(string) ([]string, error) { return nil, nil }
	spawnDirect = func(root, dbPath string) error {
		t.Errorf("the worker was started directly, not through the queue")
		return nil
	}
	t.Cleanup(func() { queueWorker, spawnDirect = oldWorker, oldDirect })
	return root, workspace.DBPath(root)
}

func queued(t *testing.T, db string) []jobs.Job {
	t.Helper()
	q, err := jobs.Open(api.WorkQueuePath(db), jobs.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	list, err := q.Jobs(context.Background(), jobs.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// S-queue-01
func TestHookQueuesARunAndTheQueueWorkerDoesIt(t *testing.T) {
	root, db := queueRepo(t)
	out, errw := hook(t, sessionStart(root))
	contains(t, out+errw, "follow-up steps started")
	list := queued(t, db)
	if len(list) != 1 || list[0].State != jobs.Queued || list[0].Kind != workKind {
		t.Fatalf("after the hook the queue holds %+v", list)
	}
	if _, ok := api.ReadWorkState(db); ok {
		t.Fatal("the steps ran before any worker did")
	}
	if code, _, errw := cli(t, "work", "--root", root, "--queue"); code != 0 {
		t.Fatalf("work --queue: exit %d: %s", code, errw)
	}
	state, ok := api.ReadWorkState(db)
	if !ok || len(state.Steps) == 0 || state.Request == "" || state.Request != api.WorkRequest(db) {
		t.Fatalf("the worker left %+v, request %q", state, api.WorkRequest(db))
	}
	if list := queued(t, db); len(list) != 1 || list[0].State != jobs.Done {
		t.Fatalf("after the worker the queue holds %+v", list)
	}
}

// S-queue-02
func TestRequestsBeforeTheWorkerRunsBecomeOneJob(t *testing.T) {
	root, db := queueRepo(t)
	hook(t, sessionStart(root))
	for range 3 {
		if err := queueWork(root, db); err != nil {
			t.Fatal(err)
		}
	}
	if list := queued(t, db); len(list) != 1 {
		t.Fatalf("%d jobs for one project, want 1", len(list))
	}
}

// S-queue-03 and S-queue-04
func TestAJobWithNoNewRequestDoesNotRunTheStepsAgain(t *testing.T) {
	root, db := queueRepo(t)
	hook(t, sessionStart(root))
	cli(t, "work", "--root", root, "--queue")
	before, ok := api.ReadWorkState(db)
	if !ok {
		t.Fatal("no first run")
	}
	// A second job arrives with the same request token, as when a worker
	// started directly already answered it.
	if err := queueWork(root, db); err != nil {
		t.Fatal(err)
	}
	cli(t, "work", "--root", root, "--queue")
	after, _ := api.ReadWorkState(db)
	if after.StartedMS != before.StartedMS || after.FinishedMS != before.FinishedMS {
		t.Fatalf("the steps ran again with nothing new: %+v then %+v", before, after)
	}
	// A new request runs them again.
	if err := api.RequestWork(db); err != nil {
		t.Fatal(err)
	}
	if err := queueWork(root, db); err != nil {
		t.Fatal(err)
	}
	cli(t, "work", "--root", root, "--queue")
	if again, _ := api.ReadWorkState(db); again.Request == before.Request {
		t.Fatal("a new request was not answered")
	}
}

// S-queue-05
func TestWorkerIsStartedDirectlyWhenTheQueueCannotBeUsed(t *testing.T) {
	root, db := queueRepo(t)
	hook(t, sessionStart(root)) // builds the index
	os.Remove(api.WorkQueuePath(db))
	os.Remove(api.WorkQueuePath(db) + "-wal")
	os.Remove(api.WorkQueuePath(db) + "-shm")
	if err := os.WriteFile(api.WorkQueuePath(db), []byte("this is not a database, it is a note\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	direct := 0
	spawnDirect = func(string, string) error { direct++; return nil }
	if err := queueWork(root, db); err != nil || direct != 1 {
		t.Fatalf("err %v, %d direct starts, want 1", err, direct)
	}
	// The queue's worker, started for an unusable queue, runs the steps itself.
	if err := api.RequestWork(db); err != nil {
		t.Fatal(err)
	}
	cli(t, "work", "--root", root, "--queue")
	if s, ok := api.ReadWorkState(db); !ok || s.Request != api.WorkRequest(db) {
		t.Fatalf("the steps did not run without the queue: %+v", s)
	}
}

// S-queue-08
func TestOnlyRunsThatMayUseALocalModelTakeTurns(t *testing.T) {
	local, hosted, none, compatible, automatic := config.Config{}, config.Config{}, config.Config{}, config.Config{}, config.Config{}
	none.Provider.Embed, none.Refine.Provider = config.None, config.RefineOff
	compatible.Provider.Embed = config.OpenAI
	automatic.Refine.Provider = config.RefineAuto
	local.Provider.Embed, local.Refine.Provider = config.Ollama, config.Ollama
	hosted.Provider.Embed, hosted.Refine.Provider = config.Bedrock, config.Bedrock
	for _, c := range []struct {
		cfg   config.Config
		steps []string
		want  bool
	}{
		{local, []string{config.StepConvert}, false},
		{local, []string{config.StepConvert, config.StepEmbed}, true},
		{local, []string{config.StepRefine}, true},
		{hosted, []string{config.StepConvert, config.StepRefine, config.StepEmbed}, false},
		{none, []string{config.StepConvert, config.StepRefine, config.StepEmbed}, false},
		{compatible, []string{config.StepEmbed}, true},
		{automatic, []string{config.StepRefine}, true},
	} {
		if got := usesLocalModel(c.cfg, c.steps); got != c.want {
			t.Errorf("steps %v, embed %q, refine %q: %v, want %v", c.steps, c.cfg.Provider.Embed, c.cfg.Refine.Provider, got, c.want)
		}
	}
}

// holdModel takes the shared model limit as another program would, and
// returns what frees it.
func holdModel(t *testing.T) (release func()) {
	t.Helper()
	other, err := jobs.Open(filepath.Join(t.TempDir(), "other.jobs"), jobs.Options{})
	if err != nil {
		t.Fatal(err)
	}
	held, free := make(chan struct{}), make(chan struct{})
	jobs.Handle(other, "hold", func(context.Context, *jobs.Run[struct{}]) error {
		close(held)
		<-free
		return nil
	}, jobs.Kind{Limit: modelLimit})
	if _, _, err := other.Add(context.Background(), "hold", struct{}{}); err != nil {
		t.Fatal(err)
	}
	finished := make(chan error)
	go func() { finished <- other.Work(context.Background(), jobs.WorkOptions{}) }()
	<-held
	return func() {
		close(free)
		if err := <-finished; err != nil {
			t.Error(err)
		}
		other.Close()
	}
}

// S-queue-06
func TestARunThatMayUseALocalModelWaitsItsTurn(t *testing.T) {
	root, db := queueRepo(t)
	configtest.Set(t, "provider", map[string]any{"embed": "ollama"})
	configtest.Set(t, "index.auto_steps", []string{"embed"})
	hook(t, sessionStart(root))
	release := holdModel(t)
	finished := make(chan int)
	go func() {
		code, _, _ := cli(t, "work", "--root", root, "--queue")
		finished <- code
	}()
	time.Sleep(time.Second)
	if _, ok := api.ReadWorkState(db); ok {
		t.Fatal("the steps ran while another program held the model")
	}
	release()
	if code := <-finished; code != 0 {
		t.Fatalf("work --queue: exit %d", code)
	}
	if _, ok := api.ReadWorkState(db); !ok {
		t.Fatal("the steps did not run once the model was free")
	}
}

// S-queue-07
func TestARunWithoutAModelDoesNotWait(t *testing.T) {
	root, db := queueRepo(t)
	// the embedder is off in this configuration: the step uses no model
	configtest.Set(t, "index.auto_steps", []string{"embed"})
	hook(t, sessionStart(root))
	release := holdModel(t)
	defer release()
	if code, _, errw := cli(t, "work", "--root", root, "--queue"); code != 0 {
		t.Fatalf("work --queue: exit %d: %s", code, errw)
	}
	if _, ok := api.ReadWorkState(db); !ok {
		t.Fatal("a run that uses no model waited for the model limit")
	}
}
