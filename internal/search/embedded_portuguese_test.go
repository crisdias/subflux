package search

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/cplieger/subflux/internal/embedded"
	"github.com/cplieger/subflux/internal/subflux"
)

func TestEmbeddedPortugueseCoverageAndSearch(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s unavailable", tool)
		}
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "input.srt")
	if err := os.WriteFile(src, []byte("1\n00:00:00,000 --> 00:00:01,000\nTeste\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		title, disposition string
		variant            subflux.Variant
	}{
		{"Portuguese (Brazilian)", "0", subflux.VariantStandard},
		{"Brazilian Forced", "0", subflux.VariantForced},
		{"Brazil", "forced", subflux.VariantForced},
		{"Brazil SDH", "0", subflux.VariantHI},
	} {
		t.Run(tc.title, func(t *testing.T) {
			video := filepath.Join(t.TempDir(), "movie.mkv")
			cmd := exec.CommandContext(t.Context(), "ffmpeg", "-v", "error", "-i", src,
				"-map", "0:s", "-map", "0:s", "-c", "copy", "-metadata:s:s", "language=por",
				"-metadata:s:s:0", "title=Portuguese (Iberian)", "-metadata:s:s:1", "title="+tc.title,
				"-disposition:s:1", tc.disposition, video)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("ffmpeg: %v: %s", err, out)
			}
			existing, err := detectExisting(t.Context(), video, embedded.Detector{}, nil)
			if err != nil {
				t.Fatal(err)
			}
			rows := existingToSubtitleFiles(existing)
			if len(rows) != 2 || rows[0].Language != "pt" || rows[0].Variant != subflux.VariantStandard ||
				rows[1].Language != "pb" || rows[1].Variant != tc.variant || rows[1].Source != subflux.SourceEmbedded {
				t.Fatalf("unexpected coverage: %+v", rows)
			}
			for _, variant := range []subflux.Variant{subflux.VariantStandard, subflux.VariantForced, subflux.VariantHI} {
				search, _, _ := decideTargetAction(t.Context(), &existing, &subflux.SearchConfig{}, &Engine{},
					subflux.MediaTypeMovie, "1", "pb", variant, "Movie", time.Time{}, false)
				if search != (variant != tc.variant) {
					t.Errorf("pb %s search = %t with embedded %s", variant, search, tc.variant)
				}
			}
		})
	}
}
