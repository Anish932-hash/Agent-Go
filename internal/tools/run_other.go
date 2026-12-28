//go:build !unix

package tools

import (
	"os/exec"
	"time"
)

// configureCommandProcess on non-Unix platforms relies on the default
// context cancellation (killing the direct child only); WaitDelay still
// bounds pipe draining so a lingering grandchild holding stdout cannot hang
// the run indefinitely.
func configureCommandProcess(cmd *exec.Cmd) {
	cmd.WaitDelay = 10 * time.Second
}
