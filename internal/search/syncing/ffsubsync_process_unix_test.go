//go:build unix

package syncing

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cplieger/subflux/internal/subsync"
)

func TestSyncFromFFSubsync_uses_a_disposable_copy_and_forces_audio(t *testing.T) {
	binDir := t.TempDir()
	workDir := t.TempDir()
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TMPDIR", workDir)
	fixture := filepath.Join(binDir, "shifted.srt")
	t.Setenv("FFSUBSYNC_TEST_FIXTURE", fixture)
	if err := os.WriteFile(fixture, encodeFFSubsyncFixture(t, shiftedFFSubsyncFixture(-8*time.Second)), 0o600); err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
set -eu
test "$1" = '/media/a name; with spaces.mkv'
test "$2" = '-i'
test "$3" = "$PWD/input.srt"
test -s "$3"
test "$4" = '-o'
test "$5" = "$PWD/output.srt"
output=$5
shift 5
test "$*" = '--reference-stream 0:a:0 --vad webrtc --no-fix-framerate --skip-infer-framerate-ratio --max-offset-seconds 120 --skip-sync-on-low-quality --quality-max-offset-seconds 120 --encoding utf-8 --strict'
cp "$FFSUBSYNC_TEST_FIXTURE" "$output"
`
	if err := os.WriteFile(filepath.Join(binDir, "ffsubsync"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	data := encodeFFSubsyncFixture(t, ffSubsyncFixture())
	out, err := SyncFromFFSubsync(t.Context(), data, "/media/a name; with spaces.mkv", "/media/original.pt-BR.srt")
	if err != nil || out.Method != subsync.MethodFFSubsync || out.Offset != -8000 || !out.ShouldApply() {
		t.Fatalf("unexpected result: %+v, error: %v", out, err)
	}
	leftovers, err := os.ReadDir(workDir)
	if err != nil || len(leftovers) != 0 {
		t.Fatalf("temporary files left behind: %v, error: %v", leftovers, err)
	}
}

func TestFFSubsyncCancellation_kills_the_subprocess_group(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	// Both processes hold the output descriptor. If the child survives,
	// Wait cannot finish reading it until WaitDelay fires.
	cmd := exec.CommandContext(ctx, "sh", "-c", `sleep 7 & echo ready; wait`)
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	cmd.Stdout = writer
	cmd.WaitDelay = 3 * time.Second
	configureFFSubsyncProcess(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, len("ready\n"))
	if _, err := io.ReadFull(reader, buf); err != nil || strings.TrimSpace(string(buf)) != "ready" {
		cancel()
		_ = cmd.Wait()
		t.Fatalf("process failed to start: %q, error: %v", buf, err)
	}
	start := time.Now()
	cancel()
	if err := cmd.Wait(); err == nil {
		t.Fatal("cancelled process succeeded")
	}
	if elapsed := time.Since(start); elapsed >= cmd.WaitDelay {
		t.Fatalf("child kept output pipe open for %s after cancellation", elapsed)
	}
}
