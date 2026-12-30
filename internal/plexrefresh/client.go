package plexrefresh

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"time"

	"github.com/cplieger/subflux/internal/logsafe"
	"github.com/cplieger/subflux/internal/subflux"
)

const (
	pageSize         = 500
	maxResponseBytes = 16 << 20
	refreshTimeout   = 8 * time.Second
)

// Client locates Plex media by its exact file path and issues item refreshes.
type Client struct {
	http  *http.Client
	base  *url.URL
	roots map[string]string
	token string
}

func newClient(base *url.URL, token string, roots map[string]string) *Client {
	return &Client{
		http: &http.Client{
			// Connect directly to the configured server and never forward its token.
			Transport: &http.Transport{ForceAttemptHTTP2: true},
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		base:  base,
		roots: roots,
		token: token,
	}
}

type library struct {
	Key       uint64 `xml:"key,attr"`
	Type      string `xml:"type,attr"`
	Locations []struct {
		Path string `xml:"path,attr"`
	} `xml:"Location"`
}

type libraries struct {
	XMLName  xml.Name  `xml:"MediaContainer"`
	Sections []library `xml:"Directory"`
}

type itemPage struct {
	XMLName   xml.Name `xml:"MediaContainer"`
	Offset    *int     `xml:"offset,attr"`
	TotalSize *int     `xml:"totalSize,attr"`
	Videos    []struct {
		Key   uint64 `xml:"ratingKey,attr"`
		Parts []struct {
			File string `xml:"file,attr"`
		} `xml:"Media>Part"`
	} `xml:"Video"`
}

// AfterSave makes a bounded, best-effort request. Plex availability does not
// change the result of saving the subtitle.
func (c *Client) AfterSave(ctx context.Context, mediaType subflux.MediaType, videoPath string) {
	ctx, cancel := context.WithTimeout(ctx, refreshTimeout)
	defer cancel()
	if err := c.refresh(ctx, mediaType, videoPath); err != nil {
		slog.Warn("Plex subtitle refresh failed", "video", logsafe.Field(videoPath), "error", err)
		return
	}
	slog.Info("Plex subtitle refresh requested", "video", logsafe.Field(videoPath))
}

func (c *Client) refresh(ctx context.Context, mediaType subflux.MediaType, videoPath string) error {
	var libraryType, itemType string
	switch mediaType {
	case subflux.MediaTypeMovie:
		libraryType, itemType = "movie", "1"
	case subflux.MediaTypeEpisode:
		libraryType, itemType = "show", "4"
	default:
		return errors.New("unsupported media type for Plex refresh")
	}
	if !path.IsAbs(videoPath) {
		return errors.New("Plex refresh requires an absolute video path")
	}
	video := mapPath(videoPath, c.roots)

	var libs libraries
	if err := c.request(ctx, http.MethodGet, c.base.JoinPath("library", "sections"), -1, &libs); err != nil {
		return fmt.Errorf("list Plex libraries: %w", err)
	}

	for _, section := range libs.Sections {
		if section.Type != libraryType || section.Key == 0 || !section.contains(video) {
			continue
		}
		key, err := c.findItem(ctx, section.Key, itemType, video)
		if err != nil {
			return fmt.Errorf("look up Plex video: %w", err)
		}
		if key != 0 {
			target := c.base.JoinPath("library", "metadata", strconv.FormatUint(key, 10), "refresh")
			target.RawQuery = "force=1"
			return c.request(ctx, http.MethodPut, target, -1, nil)
		}
	}
	return errors.New("video path was not found in Plex")
}

func (section library) contains(video string) bool {
	for _, location := range section.Locations {
		if path.IsAbs(location.Path) && underRoot(video, path.Clean(location.Path)) {
			return true
		}
	}
	return len(section.Locations) == 0
}

func (c *Client) findItem(ctx context.Context, sectionKey uint64, itemType, video string) (uint64, error) {
	target := c.base.JoinPath("library", "sections", strconv.FormatUint(sectionKey, 10), "all")
	target.RawQuery = "type=" + itemType
	var previousFirst uint64
	for start := 0; ; {
		var page itemPage
		if err := c.request(ctx, http.MethodGet, target, start, &page); err != nil {
			return 0, err
		}
		if page.Offset != nil && *page.Offset != start {
			return 0, errors.New("Plex returned an unexpected page offset")
		}
		if len(page.Videos) == 0 {
			return 0, nil
		}
		if start != 0 && page.Videos[0].Key == previousFirst {
			return 0, errors.New("Plex repeated a page of videos")
		}
		previousFirst = page.Videos[0].Key
		for _, item := range page.Videos {
			for _, part := range item.Parts {
				if item.Key != 0 && part.File == video {
					return item.Key, nil
				}
			}
		}
		start += len(page.Videos)
		if page.TotalSize != nil && start >= *page.TotalSize ||
			page.TotalSize == nil && len(page.Videos) < pageSize {
			return 0, nil
		}
	}
}

func (c *Client) request(ctx context.Context, method string, target *url.URL, start int, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, target.String(), nil)
	if err != nil {
		return errors.New("could not create Plex request")
	}
	req.Header.Set("Accept", "application/xml")
	req.Header.Set("X-Plex-Token", c.token)
	if start >= 0 {
		req.Header.Set("X-Plex-Container-Start", strconv.Itoa(start))
		req.Header.Set("X-Plex-Container-Size", strconv.Itoa(pageSize))
	}
	res, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("could not connect to configured Plex server")
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return fmt.Errorf("Plex returned HTTP %d", res.StatusCode)
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
		return nil
	}
	if err := xml.NewDecoder(io.LimitReader(res.Body, maxResponseBytes)).Decode(out); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("could not read Plex response")
	}
	return nil
}
