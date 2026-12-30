// Package legendasnet implements the Legendas.net API for Brazilian Portuguese subtitles.
package legendasnet

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"

	"github.com/cplieger/httpx/v5"
	"github.com/cplieger/subflux/internal/httpwire"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/subflux"
	"github.com/cplieger/subflux/internal/subsync"
	"github.com/cplieger/subflux/internal/subtitleenc"
	"golang.org/x/sync/singleflight"
)

const (
	origin              = "https://legendas.net"
	apiPath             = "/api/v1"
	movieDownloadPrefix = apiPath + "/download/movie/"
	tvDownloadPrefix    = apiPath + "/download/tv/"
)

// Factory creates a Legendas.net provider. Authentication is deferred until use.
func Factory(_ context.Context, settings map[string]any) (provider.Provider, error) {
	ps := provider.FromMap(settings)
	email := strings.TrimSpace(ps.Username)
	if email == "" || ps.Password == "" {
		return nil, errors.New("legendasnet: account email and password are required")
	}

	client := provider.NewHTTPClient(provider.HTTPTimeoutExtended)
	// Login and downloads are served directly by the documented origin. A
	// redirect must never replay the login body or forward the bearer token.
	client.CheckRedirect = httpx.RefuseAllRedirects
	return &source{client: client, email: email, password: ps.Password}, nil
}

type source struct {
	client   *http.Client
	email    string
	password string
	tokenMu  sync.Mutex
	token    *loginToken
	logins   singleflight.Group
}

func (*source) Name() subflux.ProviderID { return subflux.ProviderNameLegendasNet }

// downloadID converts a path returned by search into an origin-relative
// reference. The API uses both bare download paths and paths that include
// a filename and query parameters. Retain the escaping and the query as sent.
func downloadID(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Opaque != "" || u.User != nil || strings.Contains(raw, "#") {
		return "", errors.New("legendasnet: invalid subtitle download path")
	}
	if u.IsAbs() || u.Host != "" {
		if u.Scheme != "https" || !strings.EqualFold(u.Host, "legendas.net") {
			return "", errors.New("legendasnet: invalid subtitle download origin")
		}
	}
	if path.Clean(u.Path) != u.Path || strings.Contains(u.Path, "\\") ||
		(!strings.HasPrefix(u.Path, movieDownloadPrefix) && !strings.HasPrefix(u.Path, tvDownloadPrefix)) {
		return "", errors.New("legendasnet: invalid subtitle download path")
	}
	return u.RequestURI(), nil
}

// Download fetches a subtitle by its validated provider ID and extracts it
// from an archive when needed.
func (p *source) Download(ctx context.Context, sub *subflux.Subtitle) ([]byte, error) {
	id, err := downloadID(sub.ID)
	if err != nil {
		return nil, err
	}
	resp, err := p.get(ctx, id, "text/plain, application/json, */*")
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusNotFound {
		resp.Body.Close()
		return nil, fmt.Errorf("legendasnet: %w", subflux.ErrSubtitleAbsent)
	}
	data, err := readResponse(resp, httpwire.MaxDownloadBytes)
	if err != nil {
		return nil, fmt.Errorf("legendasnet download: %w", err)
	}
	if err := checkDownloadJSON(data); err != nil {
		return nil, err
	}
	result, err := provider.ExtractAndValidate(data, provider.TargetOf(sub))
	if err != nil {
		return nil, fmt.Errorf("legendasnet download: %w", err)
	}
	cues, err := subsync.ParseSRT(bytes.NewReader(subtitleenc.TextView(result)))
	if err != nil || len(cues) == 0 {
		return nil, errors.New("legendasnet: download does not contain SRT cues")
	}
	return result, nil
}

// The provider reports the daily quota as an HTTP 200 JSON message. The
// original message includes the account email and must stay out of errors.
func checkDownloadJSON(data []byte) error {
	if !bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) {
		return nil
	}
	var reply struct {
		Message string `json:"message"`
	}
	if !json.Valid(data) {
		return nil
	}
	if json.Unmarshal(data, &reply) == nil && strings.HasPrefix(strings.ToLower(strings.TrimSpace(reply.Message)), "daily download limit reached") {
		return &subflux.RateLimitError{Msg: "legendasnet: daily download quota reached"}
	}
	return errors.New("legendasnet: download returned an unexpected JSON response")
}

func readResponse(resp *http.Response, limit int64) ([]byte, error) {
	if err := httpwire.CheckHTTPStatus(resp); err != nil {
		resp.Body.Close()
		return nil, err
	}
	return httpx.ReadLimitedBody(resp.Body, limit)
}
