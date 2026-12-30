package legendasnet

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/cplieger/subflux/internal/httpwire"
	"github.com/cplieger/subflux/internal/langcode"
	"github.com/cplieger/subflux/internal/provider/classify"
	"github.com/cplieger/subflux/internal/subflux"
)

const (
	pageSize = 25
	maxPages = 3
)

type searchResult struct {
	Path        string `json:"path"`
	Name        string `json:"name"`
	ReleaseName string `json:"release_name"`
	Comment     string `json:"comment"`
	ID          int    `json:"id"`
	TmdbID      int    `json:"tmdb_id"`
	Season      *int   `json:"season"`
	Episode     *int   `json:"episode"`
}

type searchPage struct {
	Movies  *[]searchResult `json:"movies"`
	TVShows *[]searchResult `json:"tv_shows"`
	HasMore bool            `json:"has_more"`
}

// Search finds Legendas.net releases for a movie or a single TV episode.
func (p *source) Search(ctx context.Context, req *subflux.SearchRequest) ([]subflux.Subtitle, error) {
	if !slices.Contains(req.Languages, langcode.BrazilianPortuguese) || !req.MediaType.Valid() {
		return nil, nil
	}

	endpoint := apiPath + "/search/movie"
	tmdbID := req.TmdbID
	params := make(url.Values)
	if req.MediaType == subflux.MediaTypeEpisode {
		if req.Season < 0 || req.Episode <= 0 {
			return nil, nil
		}
		endpoint = apiPath + "/search/tv"
		tmdbID = req.SeriesTmdbID
		params.Set("tv_season", strconv.Itoa(req.Season))
		params.Set("tv_episode", strconv.Itoa(req.Episode))
	}

	title := strings.TrimSpace(req.Title)
	imdbID := strings.TrimSpace(req.ImdbID)
	switch {
	case tmdbID > 0:
		params.Set("tmdb_id", strconv.Itoa(tmdbID))
		results, err := p.searchPages(ctx, req, endpoint, params, subflux.MatchByTMDB)
		if err != nil || len(results) > 0 || title == "" {
			return results, err
		}
		params.Del("tmdb_id")
	case title == "" && imdbID != "":
		params.Set("imdb_id", imdbID)
		return p.searchPages(ctx, req, endpoint, params, subflux.MatchByIMDB)
	case title == "":
		return nil, nil
	}
	params.Set("name", title)
	return p.searchPages(ctx, req, endpoint, params, subflux.MatchByTitle)
}

func (p *source) searchPages(ctx context.Context, req *subflux.SearchRequest, endpoint string, params url.Values, match subflux.MatchMethod) ([]subflux.Subtitle, error) {
	limit := req.MaxResults
	if limit <= 0 {
		limit = pageSize
	}
	params.Set("per_page", strconv.Itoa(min(limit, pageSize)))

	isTV := req.MediaType == subflux.MediaTypeEpisode
	results := make([]subflux.Subtitle, 0, min(limit, maxPages*pageSize))
	seen := make(map[int]bool)
	for page := 1; page <= maxPages; page++ {
		params.Set("page", strconv.Itoa(page))
		resp, err := p.get(ctx, endpoint+"?"+params.Encode(), httpwire.ContentTypeJSON)
		if err != nil {
			return results, err
		}
		data, err := readResponse(resp, httpwire.MaxSearchResponseBytes)
		if err != nil {
			return results, fmt.Errorf("legendasnet search: %w", err)
		}

		var reply searchPage
		if json.Unmarshal(data, &reply) != nil {
			return results, errors.New("legendasnet: invalid search response")
		}
		items := reply.Movies
		if isTV {
			items = reply.TVShows
		}
		if items == nil {
			return results, errors.New("legendasnet: search response is missing the subtitle list")
		}
		for _, item := range *items {
			if item.ID <= 0 || seen[item.ID] {
				continue
			}
			sub, ok := toSubtitle(item, req, match)
			if !ok {
				continue
			}
			seen[item.ID] = true
			results = append(results, sub)
			if len(results) == limit {
				return results, nil
			}
		}
		if !reply.HasMore {
			break
		}
	}
	return results, nil
}

func toSubtitle(item searchResult, req *subflux.SearchRequest, match subflux.MatchMethod) (subflux.Subtitle, bool) {
	id, err := downloadID(item.Path)
	if err != nil {
		return subflux.Subtitle{}, false
	}
	var season, episode int
	expectedTmdbID := req.TmdbID
	expectedPrefix := movieDownloadPrefix
	if req.MediaType == subflux.MediaTypeEpisode {
		expectedTmdbID = req.SeriesTmdbID
		expectedPrefix = tvDownloadPrefix
		season, episode = req.Season, req.Episode
		if item.Season != nil && *item.Season != season || item.Episode != nil && *item.Episode != episode {
			return subflux.Subtitle{}, false
		}
	}
	if !strings.HasPrefix(id, expectedPrefix) || expectedTmdbID > 0 && item.TmdbID > 0 && item.TmdbID != expectedTmdbID {
		return subflux.Subtitle{}, false
	}
	return subflux.Subtitle{
		Provider: subflux.ProviderNameLegendasNet, ID: id, DownloadURL: origin + id,
		Title: item.Name, ReleaseName: item.ReleaseName, Language: langcode.BrazilianPortuguese, MatchedBy: match,
		Season: season, Episode: episode,
		Forced:     classify.IsForced(item.Comment) || classify.IsForced(item.ReleaseName),
		HearingImp: classify.IsHearingImpaired(item.Comment+" "+item.ReleaseName, ""),
	}, true
}
