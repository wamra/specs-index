package api

import (
	"encoding/json"
	"os"
	"strconv"
	"time"
)

// AutoState is <db>.auto.json: what the last automatic run (index --hook)
// did. It is the debounce state shared by every process that works on the
// project, and what status reports.
type AutoState struct {
	StartedMS  int64  `json:"started_ms"`
	FinishedMS int64  `json:"finished_ms"`
	Event      string `json:"event,omitempty"`
	Outcome    string `json:"outcome"` // running, ok, partial, skipped, deadline, failed
	Summary    string `json:"summary,omitempty"`
}

// AutoStatePath and AutoLockPath name the state and lock files of the
// automatic runs. They are named after the database, so two projects whose
// databases share a directory do not collide.
func AutoStatePath(dbPath string) string { return dbPath + ".auto.json" }
func AutoLockPath(dbPath string) string  { return dbPath + ".auto.lock" }

// ReadAutoState returns the recorded state, if any.
func ReadAutoState(dbPath string) (AutoState, bool) {
	var s AutoState
	b, err := os.ReadFile(AutoStatePath(dbPath))
	if err != nil || json.Unmarshal(b, &s) != nil {
		return AutoState{}, false
	}
	return s, true
}

// WriteAutoState replaces the state file.
func WriteAutoState(dbPath string, s AutoState) error {
	b, _ := json.Marshal(s)
	p := AutoStatePath(dbPath)
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// AutoReqPath names the file a hook writes to ask for a text pass: a run that
// is already working sees the change and makes one more pass.
func AutoReqPath(dbPath string) string { return dbPath + ".auto.req" }

// RequestAuto records that the text index should be brought up to date.
func RequestAuto(dbPath string) error {
	return os.WriteFile(AutoReqPath(dbPath), []byte(strconv.FormatInt(time.Now().UnixNano(), 10)+"\n"), 0o600)
}

// AutoRequest returns the current request token, "" when there is none.
func AutoRequest(dbPath string) string {
	b, _ := os.ReadFile(AutoReqPath(dbPath))
	return string(b)
}
