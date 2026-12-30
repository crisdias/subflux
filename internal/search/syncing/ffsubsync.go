package syncing

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/cplieger/atomicfile/v4"
	"github.com/cplieger/subflux/internal/httpwire"
	"github.com/cplieger/subflux/internal/subsync"
	"github.com/cplieger/subflux/internal/subtitleenc"
)

const maxFFSubsyncOffset = 60 * time.Second
const maxFFSubsyncRuntime = 15 * time.Minute

// SyncFromFFSubsync computes and validates a constant SRT timing correction.
// The subprocess reads a disposable copy and never opens the original subtitle.
func SyncFromFFSubsync(ctx context.Context, data []byte, videoPath, subtitlePath string) (subsync.SyncResult, error) {
	noChange := subsync.SyncResult{Method: subsync.MethodFFSubsync}
	if len(data) > httpwire.MaxDownloadBytes {
		return noChange, errors.New("ffsubsync: input subtitle exceeds size limit")
	}
	data = subtitleenc.Normalize(data)
	if (subtitlePath != "" && !strings.EqualFold(filepath.Ext(subtitlePath), ".srt")) || subsync.IsASSContent(data) {
		return noChange, errors.New("ffsubsync: only SRT subtitles are supported")
	}
	input, err := subsync.ParseSRT(bytes.NewReader(data))
	if err != nil {
		return noChange, fmt.Errorf("ffsubsync: parse input subtitle: %w", err)
	}
	if len(input) < subsync.MinCuesForSync {
		return noChange, nil
	}
	if videoPath == "" {
		return noChange, errors.New("ffsubsync: missing video path")
	}
	videoPath, err = filepath.Abs(videoPath)
	if err != nil {
		return noChange, fmt.Errorf("ffsubsync: resolve video path: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, maxFFSubsyncRuntime)
	defer cancel()
	output, err := runFFSubsync(ctx, data, videoPath)
	if err != nil {
		return noChange, err
	}
	return validateFFSubsyncOutput(input, output)
}

func runFFSubsync(ctx context.Context, data []byte, videoPath string) ([]byte, error) {
	dir, err := os.MkdirTemp("", "subflux-ffsubsync-")
	if err != nil {
		return nil, fmt.Errorf("ffsubsync: create temporary directory: %w", err)
	}
	defer os.RemoveAll(dir)
	input := filepath.Join(dir, "input.srt")
	output := filepath.Join(dir, "output.srt")
	if err := os.WriteFile(input, data, 0o600); err != nil {
		return nil, fmt.Errorf("ffsubsync: write input subtitle: %w", err)
	}

	// Search beyond the acceptance limit so a larger correction can be
	// rejected instead of forcing the closest match inside the limit.
	args := []string{videoPath, "-i", input, "-o", output,
		"--reference-stream", "0:a:0", "--vad", "webrtc",
		"--no-fix-framerate", "--skip-infer-framerate-ratio",
		"--max-offset-seconds", "120", "--skip-sync-on-low-quality", "--quality-max-offset-seconds", "120",
		"--encoding", "utf-8", "--strict"}
	cmd := exec.CommandContext(ctx, "ffsubsync", args...) //nolint:gosec // fixed executable, absolute input paths, no shell
	cmd.Dir = dir
	configureFFSubsyncProcess(cmd)
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("ffsubsync: %w", ctx.Err())
		}
		return nil, fmt.Errorf("ffsubsync: run: %w", err)
	}
	data, err = atomicfile.ReadBounded(ctx, output, httpwire.MaxDownloadBytes)
	if err != nil {
		return nil, fmt.Errorf("ffsubsync: read output subtitle: %w", err)
	}
	return data, nil
}

func validateFFSubsyncOutput(input []subsync.Cue, data []byte) (subsync.SyncResult, error) {
	result := subsync.SyncResult{Method: subsync.MethodFFSubsync}
	if !utf8.Valid(data) {
		return result, errors.New("ffsubsync: output subtitle is not UTF-8")
	}
	output, err := subsync.ParseSRT(bytes.NewReader(data))
	if err != nil {
		return result, fmt.Errorf("ffsubsync: parse output subtitle: %w", err)
	}
	if len(output) != len(input) || len(output) == 0 {
		return result, fmt.Errorf("ffsubsync: output has %d cues, input has %d", len(output), len(input))
	}
	// ParseSRT tolerates malformed timing lines and surrounding text. The
	// CLI writes canonical SRT, so verify that parsing retained all of it.
	var canonical bytes.Buffer
	if err := subsync.WriteSRT(&canonical, output); err != nil {
		return result, fmt.Errorf("ffsubsync: validate output subtitle: %w", err)
	}
	if !bytes.Equal(canonical.Bytes(), bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))) {
		return result, errors.New("ffsubsync: malformed output subtitle")
	}
	offset := output[0].Start - input[0].Start
	for i, cue := range output {
		original := input[i]
		if cue.Text != original.Text || cue.End <= cue.Start ||
			cue.Start-original.Start != offset || cue.End-original.End != offset {
			return result, fmt.Errorf("ffsubsync: output cue %d differs from a constant timing shift", i+1)
		}
	}
	if offset < -maxFFSubsyncOffset || offset > maxFFSubsyncOffset {
		return result, fmt.Errorf("ffsubsync: offset %s exceeds the %s limit", offset, maxFFSubsyncOffset)
	}
	if offset != 0 {
		result.Cues = output
		result.Offset = offset.Milliseconds()
		result.Rate = 1
	}
	return result, nil
}
