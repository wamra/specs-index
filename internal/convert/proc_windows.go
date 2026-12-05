package convert

import "os/exec"

// ownGroup does nothing on Windows: stopping the converter stops the process
// that was started, and WaitDelay ends the wait for any it leaves behind.
func ownGroup(*exec.Cmd) {}
