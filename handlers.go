package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
)

const maxAlbumRequestBodyBytes int64 = 64 << 10

type albumHandler struct {
	store albumStore
}

// getAlbums responds with albums matching the optional artist filter as JSON.
// @Summary List albums
// @Description Get albums in collection order, optionally filtered by an exact, case-sensitive artist match before pagination. Artist, limit, and offset can each be specified once. Artist must be non-blank valid UTF-8; spaces are preserved when matching.
// @Tags albums
// @Produce json
// @Param artist query string false "Exact, case-sensitive artist name; non-blank valid UTF-8"
// @Param limit query int false "Maximum number of albums to return" minimum(1)
// @Param offset query int false "Number of albums to skip" minimum(0)
// @Success 200 {array} album
// @Header 200 {integer} X-Total-Count "Number of matching albums before pagination, included when filtering or pagination is requested"
// @Header 200 {string} Link "Relative next-page URL with rel=next, included when a limited page has more matching albums"
// @Failure 400 {object} errorResponse
// @Router /albums [get]
func (h albumHandler) getAlbums(c *gin.Context) {
	query, err := parseAlbumListQuery(c.Request.URL.RawQuery)
	if err != nil {
		c.IndentedJSON(http.StatusBadRequest, errorResponse{Message: err.Error()})
		return
	}

	// HEAD needs validated metadata, without copying or encoding album payloads.
	if c.Request.Method == http.MethodHead {
		if query.includeMetadata {
			setAlbumPageHeaders(c, query, h.store.count(query.artist))
		}
		respondHeadJSON(c)
		return
	}

	albums, total := h.store.listPage(query.albumPage)
	if query.includeMetadata {
		setAlbumPageHeaders(c, query, total)
	}
	if albums == nil {
		albums = []album{}
	}
	c.IndentedJSON(http.StatusOK, albums)
}

// albumListQuery holds validated GET and HEAD /albums query parameters.
type albumListQuery struct {
	// values keeps the parsed query so next-page links preserve the request's parameters.
	values url.Values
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
		values:          values,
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

// respondHeadJSON completes a successful HEAD request with GET's status and
// JSON content type, without encoding a response body.
func respondHeadJSON(c *gin.Context) {
	c.Header("Content-Type", "application/json; charset=utf-8")
	c.Status(http.StatusOK)
}

// respondAlbumNotFound is the shared 404 for lookup, replacement, partial
// update, and deletion of a missing album.
func respondAlbumNotFound(c *gin.Context) {
	c.IndentedJSON(http.StatusNotFound, errorResponse{Message: "album not found"})
}

// setAlbumPageHeaders uses the page's snapshot total and already validated query.
// It builds the next-page link from a copy, leaving the query's values unchanged.
func setAlbumPageHeaders(c *gin.Context, query albumListQuery, total int) {
	c.Header("X-Total-Count", strconv.Itoa(total))
	// Subtract before adding so even the largest accepted integers cannot overflow.
	if query.limit > 0 && query.offset < total && query.limit < total-query.offset {
		next := maps.Clone(query.values)
		next.Set("offset", strconv.Itoa(query.offset+query.limit))
		c.Header("Link", "</albums?"+next.Encode()+">; rel=\"next\"")
	}
}

// postAlbums adds an album from JSON received in the request body.
// @Summary Create an album
// @Description Add a new album to the collection.
// @Description Requires Content-Type: application/json; media type parameters are accepted. The complete body, including trailing whitespace or data, must not exceed 64 KiB.
// @Description Send exactly one JSON object. Malformed JSON, unknown fields, duplicate fields under Unicode case folding, invalid UTF-8, and unpaired Unicode surrogate escapes are rejected with 400. Rejected requests leave stored albums unchanged.
// @Tags albums
// @Accept json
// @Produce json
// @Param album body album true "Album to create"
// @Success 201 {object} album
// @Header 201 {string} Location "Canonical URL of the created album"
// @Failure 400 {object} errorResponse
// @Failure 409 {object} errorResponse
// @Failure 413 {object} errorResponse "Request body exceeds 64 KiB"
// @Failure 415 {object} errorResponse "Missing, malformed, or unsupported Content-Type; application/json is required"
// @Router /albums [post]
func (h albumHandler) postAlbums(c *gin.Context) {
	newAlbum, ok := decodeJSONRequest(c, validateAlbum)
	if !ok {
		return
	}

	if !h.store.create(newAlbum) {
		c.IndentedJSON(http.StatusConflict, errorResponse{Message: "album id already exists"})
		return
	}
	c.Header("Location", "/albums/"+url.PathEscape(newAlbum.ID))
	c.IndentedJSON(http.StatusCreated, newAlbum)
}

// getAlbumByID locates the album whose ID value matches the id
// parameter sent by the client, then returns that album as a response.
// @Summary Get an album by ID
// @Description Get a single album by its ID
// @Tags albums
// @Produce json
// @Param id path string true "Album ID"
// @Success 200 {object} album
// @Failure 404 {object} errorResponse
// @Router /albums/{id} [get]
func (h albumHandler) getAlbumByID(c *gin.Context) {
	currentAlbum, ok := h.store.get(c.Param("id"))
	if !ok {
		respondAlbumNotFound(c)
		return
	}

	if c.Request.Method == http.MethodHead {
		respondHeadJSON(c)
		return
	}

	c.IndentedJSON(http.StatusOK, currentAlbum)
}

// putAlbumByID replaces the album whose ID matches the path parameter.
// @Summary Update an album
// @Description Replace an existing album while retaining its ID.
// @Description Requires Content-Type: application/json; media type parameters are accepted. The complete body, including trailing whitespace or data, must not exceed 64 KiB.
// @Description Send exactly one JSON object. Malformed JSON, unknown fields, duplicate fields under Unicode case folding, invalid UTF-8, and unpaired Unicode surrogate escapes are rejected with 400. Rejected requests leave stored albums unchanged.
// @Tags albums
// @Accept json
// @Produce json
// @Param id path string true "Album ID"
// @Param album body album true "Replacement album"
// @Success 200 {object} album
// @Failure 400 {object} errorResponse
// @Failure 404 {object} errorResponse
// @Failure 413 {object} errorResponse "Request body exceeds 64 KiB"
// @Failure 415 {object} errorResponse "Missing, malformed, or unsupported Content-Type; application/json is required"
// @Router /albums/{id} [put]
func (h albumHandler) putAlbumByID(c *gin.Context) {
	updatedAlbum, ok := decodeJSONRequest(c, validateAlbum)
	if !ok {
		return
	}
	if updatedAlbum.ID != c.Param("id") {
		c.IndentedJSON(http.StatusBadRequest, errorResponse{Message: "album id must match path id"})
		return
	}

	if !h.store.update(updatedAlbum) {
		respondAlbumNotFound(c)
		return
	}

	c.IndentedJSON(http.StatusOK, updatedAlbum)
}

// patchAlbumByID updates only the supplied mutable fields of an existing album.
// @Summary Partially update an album
// @Description Update selected fields of an existing album while retaining its ID. Explicit null fields are rejected.
// @Description Requires Content-Type: application/json; media type parameters are accepted. The complete body, including trailing whitespace or data, must not exceed 64 KiB.
// @Description Send exactly one JSON object. Malformed JSON, unknown fields, duplicate fields under Unicode case folding, invalid UTF-8, and unpaired Unicode surrogate escapes are rejected with 400. Rejected requests leave stored albums unchanged.
// @Tags albums
// @Accept json
// @Produce json
// @Param id path string true "Album ID"
// @Param album body albumPatch true "Album fields to update"
// @Success 200 {object} album
// @Failure 400 {object} errorResponse
// @Failure 404 {object} errorResponse
// @Failure 413 {object} errorResponse "Request body exceeds 64 KiB"
// @Failure 415 {object} errorResponse "Missing, malformed, or unsupported Content-Type; application/json is required"
// @Router /albums/{id} [patch]
func (h albumHandler) patchAlbumByID(c *gin.Context) {
	changes, ok := decodeJSONRequest(c, validateAlbumPatch)
	if !ok {
		return
	}

	updatedAlbum, ok := h.store.patch(c.Param("id"), changes)
	if !ok {
		respondAlbumNotFound(c)
		return
	}

	c.IndentedJSON(http.StatusOK, updatedAlbum)
}

// decodeJSONRequest validates the media type and applies the shared body limit,
// decodes the body, and checks it with validate. It maps any read, decode, or
// validation failure to its client-error response and returns T's zero value;
// validation errors carry client-facing messages.
func decodeJSONRequest[T any](c *gin.Context, validate func(T) error) (T, bool) {
	var empty T
	mediaType, _, err := mime.ParseMediaType(c.GetHeader("Content-Type"))
	if err != nil || mediaType != "application/json" {
		c.IndentedJSON(http.StatusUnsupportedMediaType, errorResponse{Message: "content type must be application/json"})
		return empty, false
	}

	request, err := readJSONRequest[T](http.MaxBytesReader(c.Writer, c.Request.Body, maxAlbumRequestBodyBytes))
	var maxBytesError *http.MaxBytesError
	switch {
	case errors.As(err, &maxBytesError):
		c.IndentedJSON(http.StatusRequestEntityTooLarge, errorResponse{Message: "request body too large"})
	case err != nil:
		c.IndentedJSON(http.StatusBadRequest, errorResponse{Message: "invalid request body"})
	default:
		err := validate(request)
		if err == nil {
			return request, true
		}
		c.IndentedJSON(http.StatusBadRequest, errorResponse{Message: err.Error()})
	}
	return empty, false
}

// nullRejectingRequest marks request types that reject explicit JSON nulls,
// both for the whole body and for every top-level field. Unknown fields fail
// decoding regardless, so no field list is needed.
type nullRejectingRequest interface {
	rejectsNulls()
}

// readJSONRequest reads the complete body and decodes exactly one JSON value
// into T. It rejects text, duplicate fields, unknown fields, and nulls rejected
// by T that encoding/json would otherwise accept. Read errors are returned
// unwrapped.
func readJSONRequest[T any](body io.Reader) (T, error) {
	var request T
	data, err := io.ReadAll(body)
	if err != nil {
		return request, err
	}
	if !validJSONText(data) {
		return request, errors.New("invalid JSON text")
	}
	_, rejectNulls := any(request).(nullRejectingRequest)
	if err := scanTopLevelFields(data, rejectNulls); err != nil {
		return request, err
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	err = decoder.Decode(&request)
	return request, err
}

// validJSONText checks the entire body for a single JSON value and rejects
// text that encoding/json would silently replace. Valid syntax makes escape
// scanning safe, including escaped backslashes.
func validJSONText(body []byte) bool {
	if !utf8.Valid(body) || !json.Valid(body) {
		return false
	}
	for i := 0; i < len(body); i++ {
		if body[i] != '\\' {
			continue
		}
		i++
		if body[i] != 'u' {
			continue
		}
		code, _ := strconv.ParseUint(string(body[i+1:i+5]), 16, 16)
		i += 4
		switch {
		case code >= 0xd800 && code <= 0xdbff:
			if i+6 >= len(body) || body[i+1] != '\\' || body[i+2] != 'u' {
				return false
			}
			low, _ := strconv.ParseUint(string(body[i+3:i+7]), 16, 16)
			if low < 0xdc00 || low > 0xdfff {
				return false
			}
			i += 6
		case code >= 0xdc00 && code <= 0xdfff:
			return false
		}
	}
	return true
}

// scanTopLevelFields checks the top-level album fields in one pass before JSON
// decoding can discard repeated names or treat nulls as omitted. Field matching
// follows encoding/json's case folding. rejectNulls rejects a null body and
// every null field value.
func scanTopLevelFields(body []byte, rejectNulls bool) error {
	decoder := json.NewDecoder(bytes.NewReader(body))
	start, err := decoder.Token()
	if err != nil {
		return err
	}
	if start == nil && rejectNulls {
		return errors.New("request body cannot be null")
	}
	if start != json.Delim('{') {
		return nil // The typed decoder reports other invalid request shapes.
	}

	seen := make(map[string]struct{})
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return err
		}
		name := foldJSONFieldName(token.(string))
		if _, exists := seen[name]; exists {
			return errors.New("duplicate field")
		}
		seen[name] = struct{}{}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return err
		}
		if rejectNulls && string(value) == "null" {
			return errors.New("field cannot be null")
		}
	}
	_, err = decoder.Token()
	return err
}

// foldJSONFieldName uses the smallest rune in each Unicode simple-fold set,
// matching encoding/json's case-insensitive field comparison.
func foldJSONFieldName(name string) string {
	return strings.Map(func(r rune) rune {
		for {
			next := unicode.SimpleFold(r)
			if next <= r {
				return next
			}
			r = next
		}
	}, name)
}

// deleteAlbumByID removes the album whose ID matches the path parameter.
// @Summary Delete an album
// @Description Remove an album from the collection by its ID
// @Tags albums
// @Produce json
// @Param id path string true "Album ID"
// @Success 204
// @Failure 404 {object} errorResponse
// @Router /albums/{id} [delete]
func (h albumHandler) deleteAlbumByID(c *gin.Context) {
	if !h.store.delete(c.Param("id")) {
		respondAlbumNotFound(c)
		return
	}

	c.Status(http.StatusNoContent)
}
