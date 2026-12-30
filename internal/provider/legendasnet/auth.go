package legendasnet

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/cplieger/httpx/v5"
	"github.com/cplieger/subflux/internal/httpwire"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/subflux"
)

const tokenLifetime = 55 * time.Minute // API tokens expire after one hour.

var _ provider.CredentialChecker = (*source)(nil)

type loginToken struct {
	value   string
	expires time.Time
}

// CheckCredentials uses the login endpoint to verify the account.
func (p *source) CheckCredentials(ctx context.Context) error {
	_, err := p.authenticate(ctx)
	return err
}

func (p *source) authenticate(ctx context.Context) (*loginToken, error) {
	if t := p.cachedToken(); t != nil {
		return t, nil
	}
	// Searches are concurrent and the login endpoint has a separate IP limit.
	result := p.logins.DoChan("login", func() (any, error) {
		if t := p.cachedToken(); t != nil {
			return t, nil
		}
		return p.login(ctx)
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case answer := <-result:
		if answer.Err != nil {
			return nil, answer.Err
		}
		return answer.Val.(*loginToken), nil
	}
}

func (p *source) cachedToken() *loginToken {
	p.tokenMu.Lock()
	defer p.tokenMu.Unlock()
	if p.token != nil && time.Now().Before(p.token.expires) {
		return p.token
	}
	return nil
}

func (p *source) rejectToken(rejected *loginToken) {
	p.tokenMu.Lock()
	defer p.tokenMu.Unlock()
	if p.token == rejected {
		p.token = nil
	}
}

func (p *source) login(ctx context.Context) (*loginToken, error) {
	payload, err := json.Marshal(map[string]string{"email": p.email, "password": p.password})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, origin+apiPath+"/login", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set(httpwire.HeaderContentType, httpwire.ContentTypeJSON)
	req.Header.Set("Accept", httpwire.ContentTypeJSON)
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, httpx.RedactSecret(httpx.RedactTransportError(err, "legendasnet login", httpx.Secret(p.password)), p.email)
	}
	if resp.StatusCode == http.StatusUnauthorized {
		resp.Body.Close()
		return nil, &subflux.AuthError{Msg: "legendasnet: invalid credentials or inactive account (401)"}
	}
	data, err := readResponse(resp, httpwire.MaxSearchResponseBytes)
	if err != nil {
		return nil, fmt.Errorf("legendasnet login: %w", err)
	}

	var body struct {
		Token string `json:"access_token"`
	}
	if json.Unmarshal(data, &body) != nil || body.Token == "" || strings.ContainsAny(body.Token, " \t\r\n") {
		return nil, errors.New("legendasnet: invalid login response")
	}
	t := &loginToken{value: body.Token, expires: time.Now().Add(tokenLifetime)}
	p.tokenMu.Lock()
	p.token = t
	p.tokenMu.Unlock()
	return t, nil
}

// get retries once with a fresh token on the API's expired-token response.
func (p *source) get(ctx context.Context, target, accept string) (*http.Response, error) {
	for range 2 {
		t, err := p.authenticate(ctx)
		if err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+target, http.NoBody)
		if err != nil {
			return nil, errors.New("legendasnet: invalid request URL")
		}
		req.Header.Set("Accept", accept)
		req.Header.Set("Authorization", "Bearer "+t.value)
		resp, err := p.client.Do(req)
		if err != nil {
			return nil, httpx.RedactTransportError(err, "legendasnet request", httpx.Secret(t.value))
		}
		if resp.StatusCode != http.StatusUnauthorized {
			return resp, nil
		}
		p.rejectToken(t)
		resp.Body.Close()
	}
	return nil, &subflux.AuthError{Msg: "legendasnet: API rejected the access token (401)"}
}
