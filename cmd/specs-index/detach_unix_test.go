//go:build !windows

package main

import (
	"os/exec"
	"testing"
)

func TestDetachStartsTheWorkerInItsOwnSession(t *testing.T) {
	cmd := exec.Command("worker")
	detach(cmd)
	if cmd.SysProcAttr == nil || !cmd.SysProcAttr.Setsid {
		t.Errorf("SysProcAttr = %+v, want Setsid so the worker outlives the hook", cmd.SysProcAttr)
	}
}
