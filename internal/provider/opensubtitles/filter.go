package opensubtitles

import (
	"strconv"
	"strings"

	"github.com/cplieger/runesafe/v3"
)

// --- Language Mapping ---

// Language mapping between ISO 639-1 and OpenSubtitles.com codes.
var (
	langToOS   = map[string]string{"pt": "pt-PT", "pb": langPtBR, "zh": "zh-CN"}
	langFromOS = map[string]string{"pt-PT": "pt", langPtBR: "pb", "zh-CN": "zh", "ea": "es"}
)

func toOSLang(lang string) string {
	if v, ok := langToOS[lang]; ok {
		return v
	}
	return lang
}

func fromOSLang(lang string) string {
	if v, ok := langFromOS[lang]; ok {
		return v
	}
	return lang
}

// --- API Response Types ---

// API response types.
type loginResponse struct {
	Token string `json:"token"`
	// BaseURL is an upstream-controlled redirect host, tagged at the decode
	// boundary: validation and use read Raw(); any emit sanitizes itself.
	BaseURL runesafe.Untrusted `json:"base_url"`
	User    loginUser          `json:"user"`
}

type loginUser struct {
	VIP bool `json:"vip"`
}

type searchResponse struct {
	Data       []searchResult `json:"data"`
	TotalPages int            `json:"total_pages"`
	TotalCount int            `json:"total_count"`
}

type searchResult struct {
	Attributes searchAttributes `json:"attributes"`
}

type searchAttributes struct {
	Language          string         `json:"language"`
	Release           string         `json:"release"`
	Files             []searchFile   `json:"files"`
	FeatureDetails    featureDetails `json:"feature_details"`
	HearingImpaired   bool           `json:"hearing_impaired"`
	ForeignPartsOnly  bool           `json:"foreign_parts_only"`
	AITranslated      bool           `json:"ai_translated"`
	MachineTranslated bool           `json:"machine_translated"`
	MoviehashMatch    bool           `json:"moviehash_match"`
}

type featureDetails struct {
	Title         string `json:"title"`
	MovieName     string `json:"movie_name"`
	FeatureType   string `json:"feature_type"`
	SeasonNumber  int    `json:"season_number"`
	EpisodeNumber int    `json:"episode_number"`
}

func (f featureDetails) subtitleTitle() string {
	if strings.EqualFold(f.FeatureType, "episode") || f.SeasonNumber > 0 || f.EpisodeNumber > 0 {
		return f.MovieName
	}
	if title := strings.TrimSpace(f.Title); title != "" {
		return title
	}

	// Older responses may only carry the display name, formatted as "YYYY - Title".
	name := strings.TrimSpace(f.MovieName)
	if yearText, title, ok := strings.Cut(name, " - "); ok && len(yearText) == 4 {
		if year, err := strconv.Atoi(yearText); err == nil && year >= 1000 {
			return strings.TrimSpace(title)
		}
	}
	return name
}

type searchFile struct {
	FileID int `json:"file_id"`
}

type downloadResponse struct {
	Link         string `json:"link"`
	ResetTimeUTC string `json:"reset_time_utc"`
	Requests     int    `json:"requests"`
	Remaining    int    `json:"remaining"`
}
