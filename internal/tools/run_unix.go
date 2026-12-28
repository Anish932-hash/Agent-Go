//go:build unix

package tools

import (
	"os/exec"
	"syscall"
	"time"
)

// configureCommandProcess puts the child in its own process group and kills
// the whole group on context cancellation, so grandchildren spawned by an
// allowlisted program (e.g. a test binary under `go test`) cannot outlive a
// timed-out run. WaitDelay bounds how long Run waits for output pipes to
// drain after the process exits or is killed.
func configureCommandProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil {
			return cmd.Process.Kill()
		}
		return nil
	}
	cmd.WaitDelay = 10 * time.Second
}
