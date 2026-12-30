package plexrefresh

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cplieger/subflux/internal/subflux"
)

const testToken = "example-plex-token"

func TestRefreshEpisodeByExactMappedPath(t *testing.T) {
	t.Parallel()
	var calls []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Plex-Token") != testToken || strings.Contains(r.URL.String(), testToken) {
			t.Error("expected the Plex token in a request header only")
		}
		calls = append(calls, r.Method+" "+r.URL.RequestURI())
		switch r.URL.Path {
		case "/pms/library/sections":
			fmt.Fprint(w, `<MediaContainer>
				<Directory key="1" type="movie"><Location path="/tv"/></Directory>
				<Directory key="2" type="show"><Location path="/tv-2026"/></Directory>
				<Directory key="3" type="show"><Location path="/tv"/></Directory>
			</MediaContainer>`)
		case "/pms/library/sections/3/all":
			if r.Header.Get("X-Plex-Container-Size") == "" {
				t.Error("Plex listing was not paginated")
			}
			switch r.Header.Get("X-Plex-Container-Start") {
			case "0":
				fmt.Fprint(w, `<MediaContainer offset="0" size="1" totalSize="2">
					<Video ratingKey="20"><Media><Part file="/tv/Other/Show S01E01 &amp; Pilot.mkv"/></Media></Video>
				</MediaContainer>`)
			case "1":
				fmt.Fprint(w, `<MediaContainer offset="1" size="1" totalSize="2">
					<Video ratingKey="21">
						<Media><Part file="/tv/Show/Show S01E01 &amp; Pilot.mp4"/></Media>
						<Media><Part file="/tv/Show/Show S01E01 &amp; Pilot.mkv"/></Media>
					</Video>
				</MediaContainer>`)
			default:
				t.Errorf("unexpected start offset %q", r.Header.Get("X-Plex-Container-Start"))
				w.WriteHeader(http.StatusBadRequest)
			}
		case "/pms/library/metadata/21/refresh":
			w.WriteHeader(http.StatusOK)
		default:
			t.Errorf("unexpected Plex request %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)

	base, err := url.Parse(server.URL + "/pms")
	if err != nil {
		t.Fatal(err)
	}
	client := newClient(base, testToken, map[string]string{"/media": "/storage", "/media/watch": "/tv"})
	if err := client.refresh(t.Context(), subflux.MediaTypeEpisode, "/media/watch/Show/Show S01E01 & Pilot.mkv"); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"GET /pms/library/sections",
		"GET /pms/library/sections/3/all?type=4",
		"GET /pms/library/sections/3/all?type=4",
		"PUT /pms/library/metadata/21/refresh?force=1",
	}
	if !slices.Equal(calls, want) {
		t.Errorf("Plex requests = %q, want %q", calls, want)
	}
}

func TestRefreshMovieOnlyIfIndexed(t *testing.T) {
	t.Parallel()
	var refreshed []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.RequestURI() {
		case "GET /library/sections":
			fmt.Fprint(w, `<MediaContainer><Directory key="5" type="movie"><Location path="/movies"/></Directory></MediaContainer>`)
		case "GET /library/sections/5/all?type=1":
			fmt.Fprint(w, `<MediaContainer><Video ratingKey="11"><Media><Part file="/movies/release/movie.mkv"/></Media></Video></MediaContainer>`)
		case "PUT /library/metadata/11/refresh?force=1":
			refreshed = append(refreshed, r.URL.Path)
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected Plex request %s %s", r.Method, r.URL.RequestURI())
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	t.Cleanup(server.Close)
	base, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	client := newClient(base, testToken, nil)

	if err := client.refresh(t.Context(), subflux.MediaTypeMovie, "/movies/other/movie.mkv"); err == nil {
		t.Fatal("refresh succeeded for a different file with the same basename")
	}
	if len(refreshed) != 0 {
		t.Fatalf("refreshed %v after failing the lookup", refreshed)
	}
	if err := client.refresh(t.Context(), subflux.MediaTypeMovie, "/movies/release/movie.mkv"); err != nil {
		t.Fatal(err)
	}
	if len(refreshed) != 1 {
		t.Errorf("refreshed %v, want one item", refreshed)
	}
}

func TestRefreshRefusesRedirectAndHidesResponseBody(t *testing.T) {
	t.Parallel()
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("Plex request followed a redirect")
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(other.Close)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", other.URL)
		w.WriteHeader(http.StatusTemporaryRedirect)
		fmt.Fprint(w, testToken)
	}))
	t.Cleanup(server.Close)
	base, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	err = newClient(base, testToken, nil).refresh(t.Context(), subflux.MediaTypeMovie, "/media/movie.mkv")
	if err == nil || !strings.Contains(err.Error(), "307") || strings.Contains(err.Error(), testToken) {
		t.Errorf("expected status 307 with no secret in the error, got %v", err)
	}
}

func TestRefreshHonorsContextDeadline(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	t.Cleanup(server.Close)
	base, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	err = newClient(base, testToken, nil).refresh(ctx, subflux.MediaTypeMovie, "/media/movie.mkv")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("refresh error = %v, want deadline exceeded", err)
	}
}

func TestFromEnvUsesTokenFileAndValidatesSettings(t *testing.T) {
	t.Setenv("SUBFLUX_PLEX_URL", "")
	if client, err := FromEnv(); client != nil || err != nil {
		t.Fatalf("Plex should be disabled without a URL, got err %v", err)
	}
	t.Setenv("SUBFLUX_PLEX_URL", "http://plex:32400")
	t.Setenv("SUBFLUX_PLEX_TOKEN", "token-from-environment")
	tokenFile := filepath.Join(t.TempDir(), "plex-token")
	if err := os.WriteFile(tokenFile, []byte(testToken+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SUBFLUX_PLEX_TOKEN_FILE", tokenFile)
	t.Setenv("SUBFLUX_PLEX_PATH_MAP", "{\"/media\":\"/plex\"}")
	client, err := FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if client.token != testToken {
		t.Error("configured file token should take precedence")
	}
	if got := mapPath("/media-old/movie.mkv", client.roots); got != "/media-old/movie.mkv" {
		t.Errorf("path mapped outside a configured root: %q", got)
	}

	t.Setenv("SUBFLUX_PLEX_PATH_MAP", "{\"media\":\"/plex\"}")
	if _, err := FromEnv(); err == nil {
		t.Error("accepted a relative mapping root")
	}
	t.Setenv("SUBFLUX_PLEX_URL", "http://plex:32400/?X-Plex-Token="+testToken)
	if _, err := FromEnv(); err == nil || strings.Contains(err.Error(), testToken) {
		t.Errorf("expected URL validation error without the token, got %v", err)
	}
}
