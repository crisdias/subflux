package legendasnet

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cplieger/subflux/internal/langcode"
	"github.com/cplieger/subflux/internal/subflux"
)

const (
	testEmail    = "account@example.test"
	testPassword = "example-password"
	srt          = "1\n00:00:01,000 --> 00:00:02,000\nLegenda de teste.\n\n"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func testSource(t *testing.T, handler roundTripFunc) *source {
	t.Helper()
	p, err := Factory(t.Context(), map[string]any{"username": testEmail, "password": testPassword})
	if err != nil {
		t.Fatal(err)
	}
	src := p.(*source)
	src.client.Transport = handler
	return src
}

func reply(status int, body string) (*http.Response, error) {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestMovieSearchAndManualDownload(t *testing.T) {
	t.Parallel()

	const id = "/api/v1/download/movie/603/14/Test%20Film.srt?movie_id=603&legenda_id=14"
	loginCalls := 0
	p := testSource(t, func(req *http.Request) (*http.Response, error) {
		if req.URL.Scheme != "https" || req.URL.Host != "legendas.net" {
			t.Errorf("unexpected API origin: %s", req.URL)
		}
		switch req.URL.Path {
		case "/api/v1/login":
			loginCalls++
			var body map[string]string
			err := json.NewDecoder(req.Body).Decode(&body)
			if err != nil || body["email"] != testEmail || body["password"] != testPassword ||
				req.Method != http.MethodPost || req.Header.Get("Authorization") != "" ||
				req.Header.Get("Content-Type") != "application/json" {
				t.Errorf("invalid login request, decode error: %v", err)
			}
			return reply(200, `{"access_token":"first-token"}`)
		case "/api/v1/search/movie":
			q := req.URL.Query()
			if q.Get("tmdb_id") != "603" || q.Has("imdb_id") || q.Has("name") ||
				req.Method != http.MethodGet || req.Header.Get("Authorization") != "Bearer first-token" {
				t.Errorf("unexpected movie query: %s", req.URL)
			}
			return reply(200, `{"movies":[{"id":13,"path":"https://example.test/api/v1/download/movie/603/13"},
				{"id":14,"path":"`+id+`","tmdb_id":603,"name":"Test Film","release_name":"Test.Film.SDH","comment":"forced"}]}`)
		case "/api/v1/download/movie/603/14/Test Film.srt":
			if req.URL.RequestURI() != id || req.Header.Get("Authorization") != "Bearer first-token" {
				t.Errorf("unexpected download request: %s", req.URL)
			}
			return reply(200, srt)
		default:
			return nil, fmt.Errorf("unexpected request: %s", req.URL)
		}
	})

	if err := p.CheckCredentials(t.Context()); err != nil {
		t.Fatal(err)
	}
	subs, err := p.Search(t.Context(), &subflux.SearchRequest{
		MediaType: subflux.MediaTypeMovie, TmdbID: 603, ImdbID: "tt0133093", Title: "Test Film",
		Languages: []string{langcode.BrazilianPortuguese},
	})
	if err != nil || len(subs) != 1 {
		t.Fatalf("movie search returned %v, %v", subs, err)
	}
	sub := subs[0]
	if sub.ID != id || sub.DownloadURL != origin+id || sub.Provider != subflux.ProviderNameLegendasNet ||
		sub.Title != "Test Film" || sub.ReleaseName != "Test.Film.SDH" || sub.Language != langcode.BrazilianPortuguese ||
		sub.MatchedBy != subflux.MatchByTMDB || !sub.Forced || !sub.HearingImp {
		t.Errorf("incorrect result: %+v", sub)
	}
	data, err := p.Download(t.Context(), &subflux.Subtitle{ID: sub.ID, DownloadURL: sub.ID})
	if err != nil || string(data) != srt || loginCalls != 1 {
		t.Fatalf("manual download got %d bytes, error %v, %d logins", len(data), err, loginCalls)
	}
}

func TestEpisodeSearchRefreshAndArchive(t *testing.T) {
	t.Parallel()

	var archive bytes.Buffer
	zw := zip.NewWriter(&archive)
	for i, name := range []string{"Series.S01E03.srt", "Series.S01E04.srt"} {
		f, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fmt.Fprintf(f, "%s", strings.ReplaceAll(srt, "de teste", fmt.Sprintf("%d", i))); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}

	loginCalls := 0
	p := testSource(t, func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/api/v1/login":
			loginCalls++
			return reply(200, fmt.Sprintf(`{"access_token":"token-%d"}`, loginCalls))
		case "/api/v1/search/tv":
			q := req.URL.Query()
			if q.Get("tv_season") != "1" || q.Get("tv_episode") != "4" {
				t.Errorf("wrong TV numbering: %s", req.URL)
			}
			if req.Header.Get("Authorization") == "Bearer token-1" {
				return reply(401, `{"msg":"Token has expired"}`)
			}
			if q.Get("tmdb_id") == "190" && !q.Has("name") {
				return reply(200, `{"tv_shows":[]}`)
			}
			if q.Get("name") != "Series + Now" || q.Has("tmdb_id") {
				t.Errorf("wrong title fallback: %s", req.URL)
			}
			return reply(200, `{"tv_shows":[
				{"id":1,"tmdb_id":190,"season":1,"episode":3,"path":"/api/v1/download/tv/190_1_3/1"},
				{"id":2,"tmdb_id":191,"season":1,"episode":4,"path":"/api/v1/download/tv/191_1_4/2"},
				{"id":3,"tmdb_id":190,"season":1,"episode":4,"name":"Series + Now","path":"/api/v1/download/tv/190_1_4/3"}]}`)
		case "/api/v1/download/tv/190_1_4/3":
			return reply(200, archive.String())
		default:
			return nil, fmt.Errorf("unexpected request: %s", req.URL)
		}
	})

	req := subflux.SearchRequest{
		MediaType: subflux.MediaTypeEpisode, SeriesTmdbID: 190, Title: "Series + Now", Season: 1, Episode: 4,
		Languages: []string{"pt"},
	}
	if subs, err := p.Search(t.Context(), &req); err != nil || len(subs) != 0 || loginCalls != 0 {
		t.Fatalf("European Portuguese search got %v, %v, %d logins", subs, err, loginCalls)
	}
	req.Languages = []string{langcode.BrazilianPortuguese}
	subs, err := p.Search(t.Context(), &req)
	if err != nil || len(subs) != 1 {
		t.Fatalf("episode search returned %v, %v", subs, err)
	}
	if subs[0].MatchedBy != subflux.MatchByTitle || subs[0].Season != 1 || subs[0].Episode != 4 {
		t.Fatalf("incorrect episode metadata: %+v", subs[0])
	}
	data, err := p.Download(t.Context(), &subs[0])
	if err != nil || string(data) != strings.ReplaceAll(srt, "de teste", "1") || loginCalls != 2 {
		t.Fatalf("got %q, error %v, %d logins", data, err, loginCalls)
	}
}

func TestDownloadRefusesUnsafePathsAndRedirect(t *testing.T) {
	t.Parallel()

	p := testSource(t, func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/api/v1/login" {
			return reply(200, `{"access_token":"secret-token"}`)
		}
		if req.URL.Host != "legendas.net" || req.URL.Path != "/api/v1/download/movie/1/2" {
			t.Errorf("unexpected request: %s", req.URL)
		}
		resp, _ := reply(307, "")
		resp.Header = http.Header{"Location": {"https://other.example/api/v1/download/movie/1/2"}}
		return resp, nil
	})

	for _, raw := range []string{
		"//legendas.net/api/v1/download/movie/1/2", "http://legendas.net/api/v1/download/movie/1/2",
		"https://legendas.net.example/api/v1/download/movie/1/2", "https://user@legendas.net/api/v1/download/movie/1/2",
		"/api/v1/download/movie/%2e%2e/%2e%2e/login", "/api/v1/login", "/api/v1/download/movie/1/2#fragment",
	} {
		if _, err := p.Download(t.Context(), &subflux.Subtitle{ID: raw}); err == nil {
			t.Errorf("accepted unsafe path %q", raw)
		}
	}
	if p.cachedToken() != nil {
		t.Fatal("contacted the API for an unsafe path")
	}
	if _, err := p.Download(t.Context(), &subflux.Subtitle{ID: "/api/v1/download/movie/1/2"}); err == nil {
		t.Fatal("accepted redirect")
	}
}

func TestDownloadFailures(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		status  int
		body    string
		isQuota bool
	}{
		{name: "absent", status: 404},
		{name: "daily quota", status: 200, body: `{"message":"Daily download limit reached for account@example.test"}`, isQuota: true},
		{name: "minute quota", status: 429, isQuota: true},
		{name: "unexpected JSON", status: 200, body: `{"message":"internal error"}`},
		{name: "HTML", status: 200, body: "<html>Service unavailable</html>"},
		{name: "oversize", status: 200, body: strings.Repeat("x", (10<<20)+1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			p := testSource(t, func(req *http.Request) (*http.Response, error) {
				if req.URL.Path == "/api/v1/login" {
					return reply(200, `{"access_token":"test-token"}`)
				}
				resp, err := reply(tc.status, tc.body)
				resp.Header = http.Header{"Retry-After": {"60"}}
				return resp, err
			})
			data, err := p.Download(t.Context(), &subflux.Subtitle{ID: "/api/v1/download/movie/1/2"})
			if err == nil || data != nil || strings.Contains(err.Error(), testEmail) {
				t.Fatalf("got %d bytes, error %v", len(data), err)
			}
			rateLimit, isRateLimited := errors.AsType[*subflux.RateLimitError](err)
			if isRateLimited != tc.isQuota || (tc.status == 429 && rateLimit.RetryAfter != time.Minute) {
				t.Errorf("incorrect rate-limit classification: %v", err)
			}
			if errors.Is(err, subflux.ErrSubtitleAbsent) != (tc.status == 404) {
				t.Errorf("incorrect missing-subtitle classification: %v", err)
			}
		})
	}
}
