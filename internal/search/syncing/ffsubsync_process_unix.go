//go:build unix

package syncing

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

func configureFFSubsyncProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		// ffsubsync runs ffmpeg and ffprobe as children. A cancelled job
		// stops the whole group before releasing the shared execution slot.
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
}
