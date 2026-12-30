// Package plexrefresh asks Plex to refresh a single indexed item after a
// subtitle download saves a sidecar next to that item's video.
package plexrefresh

import (
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path"
	"strings"
)

// FromEnv reads process-level Plex settings. A nil client with no error means
// the integration is disabled. Configuration errors never include raw values.
func FromEnv() (*Client, error) {
	address := strings.TrimSpace(os.Getenv("SUBFLUX_PLEX_URL"))
	if address == "" {
		return nil, nil
	}
	base, err := url.Parse(address)
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") ||
		base.Hostname() == "" || base.User != nil || base.RawQuery != "" || base.ForceQuery || base.Fragment != "" {
		return nil, errors.New("SUBFLUX_PLEX_URL must be an HTTP(S) URL without credentials, query or fragment")
	}

	token := strings.TrimSpace(os.Getenv("SUBFLUX_PLEX_TOKEN"))
	if file := strings.TrimSpace(os.Getenv("SUBFLUX_PLEX_TOKEN_FILE")); file != "" {
		data, err := os.ReadFile(file)
		if err != nil {
			return nil, errors.New("could not read SUBFLUX_PLEX_TOKEN_FILE")
		}
		token = strings.TrimSpace(string(data))
	}
	if token == "" || strings.ContainsFunc(token, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return nil, errors.New("SUBFLUX_PLEX_TOKEN or SUBFLUX_PLEX_TOKEN_FILE must provide a valid token")
	}

	roots, err := parseRoots(os.Getenv("SUBFLUX_PLEX_PATH_MAP"))
	if err != nil {
		return nil, err
	}
	return newClient(base, token, roots), nil
}

func parseRoots(value string) (map[string]string, error) {
	if strings.TrimSpace(value) == "" {
		return nil, nil
	}
	var input map[string]string
	if err := json.Unmarshal([]byte(value), &input); err != nil || input == nil {
		return nil, errors.New("SUBFLUX_PLEX_PATH_MAP must be a JSON object mapping absolute paths")
	}
	roots := make(map[string]string, len(input))
	for from, to := range input {
		if !path.IsAbs(from) || !path.IsAbs(to) || strings.ContainsRune(from, 0) || strings.ContainsRune(to, 0) {
			return nil, errors.New("SUBFLUX_PLEX_PATH_MAP roots must be absolute paths")
		}
		from = path.Clean(from)
		if _, exists := roots[from]; exists {
			return nil, errors.New("SUBFLUX_PLEX_PATH_MAP has duplicate source roots")
		}
		roots[from] = path.Clean(to)
	}
	return roots, nil
}

func mapPath(video string, roots map[string]string) string {
	video = path.Clean(video)
	var match string
	for root := range roots {
		if len(root) > len(match) && underRoot(video, root) {
			match = root
		}
	}
	if match != "" {
		return path.Join(roots[match], strings.TrimPrefix(video, match))
	}
	return video
}

func underRoot(file, root string) bool {
	return file == root || strings.HasPrefix(file, strings.TrimSuffix(root, "/")+"/")
}
