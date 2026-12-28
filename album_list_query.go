package main

import (
	"errors"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"
)

// albumListQuery holds validated GET and HEAD /albums query parameters.
type albumListQuery struct {
	albumPage
	// includeMetadata reports whether artist, limit, or offset was supplied,
	// which adds X-Total-Count and next-page links to the response.
	includeMetadata bool
}

// parseAlbumListQuery validates the raw /albums query. Errors carry
// client-facing messages, checked fully for limit, then offset, then artist.
func parseAlbumListQuery(rawQuery string) (albumListQuery, error) {
	values, err := url.ParseQuery(rawQuery)
	if err != nil {
		return albumListQuery{}, errors.New("invalid query string")
	}
	query := albumListQuery{
		includeMetadata: values.Has("limit") || values.Has("offset") || values.Has("artist"),
	}
	if query.limit, err = queryIntAtLeast(values, "limit", 1, "limit must be a positive integer"); err != nil {
		return albumListQuery{}, err
	}
	if query.offset, err = queryIntAtLeast(values, "offset", 0, "offset must be a non-negative integer"); err != nil {
		return albumListQuery{}, err
	}
	if query.artist, err = queryArtist(values); err != nil {
		return albumListQuery{}, err
	}
	return query, nil
}

// queryArtist returns an empty string for an absent artist filter. A supplied
// artist must be non-blank valid UTF-8.
func queryArtist(values url.Values) (string, error) {
	artist, present, err := singleQueryValue(values, "artist")
	if !present {
		return "", err
	}
	if !utf8.ValidString(artist) || strings.TrimSpace(artist) == "" {
		return "", errors.New("artist must be non-blank valid UTF-8")
	}
	return artist, nil
}

// queryIntAtLeast returns zero for an absent parameter.
func queryIntAtLeast(values url.Values, name string, minimum int, invalidMessage string) (int, error) {
	raw, present, err := singleQueryValue(values, name)
	if !present {
		return 0, err
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < minimum {
		return 0, errors.New(invalidMessage)
	}
	return value, nil
}

// singleQueryValue reports whether the parameter is present exactly once and
// returns its value. A repeated parameter is not present and returns an error.
func singleQueryValue(values url.Values, name string) (string, bool, error) {
	switch supplied := values[name]; len(supplied) {
	case 0:
		return "", false, nil
	case 1:
		return supplied[0], true, nil
	default:
		return "", false, errors.New(name + " must be specified once")
	}
}

// nextPageURL returns an empty string when no further page is available.
func (query albumListQuery) nextPageURL(total int) string {
	// Subtract before adding so even the largest accepted integers cannot overflow.
	if query.limit == 0 || query.offset >= total || query.limit >= total-query.offset {
		return ""
	}
	next := url.Values{
		"limit":  {strconv.Itoa(query.limit)},
		"offset": {strconv.Itoa(query.offset + query.limit)},
	}
	if query.artist != "" {
		next.Set("artist", query.artist)
	}
	return "/albums?" + next.Encode()
}
