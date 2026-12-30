//go:build !unix

package syncing

import "os/exec"

// Other platforms use exec.CommandContext's default cancellation.
func configureFFSubsyncProcess(*exec.Cmd) {}
