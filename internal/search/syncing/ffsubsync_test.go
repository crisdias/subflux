package syncing

import (
	"bytes"
	"slices"
	"testing"
	"time"

	"github.com/cplieger/subflux/internal/subsync"
)

func ffSubsyncFixture() []subsync.Cue {
	return []subsync.Cue{
		{Start: 71 * time.Second, End: 72 * time.Second, Text: "Olá!"},
		{Start: 74 * time.Second, End: 76 * time.Second, Text: "<i>Bom dia.</i>\nTudo bem?"},
		{Start: 78 * time.Second, End: 79 * time.Second, Text: "Até amanhã."},
		{Start: 82 * time.Second, End: 83 * time.Second, Text: "Até logo."},
		{Start: 85 * time.Second, End: 86 * time.Second, Text: "Tchau."},
	}
}

func encodeFFSubsyncFixture(t *testing.T, cues []subsync.Cue) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := subsync.WriteSRT(&buf, cues); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func shiftedFFSubsyncFixture(offset time.Duration) []subsync.Cue {
	cues := ffSubsyncFixture()
	for i := range cues {
		cues[i].Start += offset
		cues[i].End += offset
	}
	return cues
}

func TestValidateFFSubsyncOutput_preserves_cues_and_checks_the_offset(t *testing.T) {
	t.Parallel()
	for _, offset := range []time.Duration{-maxFFSubsyncOffset, -8030 * time.Millisecond, 0, 3400 * time.Millisecond, maxFFSubsyncOffset} {
		t.Run(offset.String(), func(t *testing.T) {
			t.Parallel()
			want := shiftedFFSubsyncFixture(offset)
			out, err := validateFFSubsyncOutput(ffSubsyncFixture(), encodeFFSubsyncFixture(t, want))
			if err != nil {
				t.Fatal(err)
			}
			if out.Method != subsync.MethodFFSubsync || out.Offset != offset.Milliseconds() || out.Confidence != 0 {
				t.Fatalf("unexpected result: %+v", out)
			}
			if out.ShouldApply() != (offset != 0) {
				t.Fatalf("ShouldApply() = %t for offset %s", out.ShouldApply(), offset)
			}
			if offset != 0 && !slices.Equal(out.Cues, want) {
				t.Errorf("cues = %+v, want %+v", out.Cues, want)
			}
		})
	}
}

func TestValidateFFSubsyncOutput_rejects_unsafe_changes(t *testing.T) {
	t.Parallel()
	input := ffSubsyncFixture()
	valid := shiftedFFSubsyncFixture(5 * time.Second)
	reworded := slices.Clone(valid)
	reworded[2].Text = "New text"
	drift := slices.Clone(valid)
	drift[1].End += time.Millisecond
	malformed := append([]byte("unexpected header\n"), encodeFFSubsyncFixture(t, valid)...)

	for name, data := range map[string][]byte{
		"dropped cue":       encodeFFSubsyncFixture(t, valid[1:]),
		"drift":             encodeFFSubsyncFixture(t, drift),
		"edited text":       encodeFFSubsyncFixture(t, reworded),
		"empty file":        nil,
		"malformed file":    malformed,
		"invalid UTF-8":     {0xff},
		"offset above +60s": encodeFFSubsyncFixture(t, shiftedFFSubsyncFixture(maxFFSubsyncOffset+time.Millisecond)),
		"offset below -60s": encodeFFSubsyncFixture(t, shiftedFFSubsyncFixture(-maxFFSubsyncOffset-time.Millisecond)),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			out, err := validateFFSubsyncOutput(input, data)
			if err == nil || out.Cues != nil || out.Applied() || out.ShouldApply() {
				t.Fatalf("unsafe result accepted: %+v, error: %v", out, err)
			}
		})
	}
}
