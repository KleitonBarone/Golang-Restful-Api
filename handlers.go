package main

import (
	"errors"
	"mime"
	"net/http"
	"net/url"
	"strconv"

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
		respondError(c, http.StatusBadRequest, err.Error())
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

// respondHeadJSON completes a successful HEAD request with GET's status and
// JSON content type, without encoding a response body.
func respondHeadJSON(c *gin.Context) {
	c.Header("Content-Type", "application/json; charset=utf-8")
	c.Status(http.StatusOK)
}

// respondError writes a client-facing message in the shared error shape.
func respondError(c *gin.Context, status int, message string) {
	c.IndentedJSON(status, errorResponse{Message: message})
}

// respondAlbumNotFound is the shared 404 for lookup, replacement, partial
// update, and deletion of a missing album.
func respondAlbumNotFound(c *gin.Context) {
	respondError(c, http.StatusNotFound, "album not found")
}

// setAlbumPageHeaders uses the page's snapshot total and already validated query.
// The next-page link carries only the validated artist, limit, and offset.
func setAlbumPageHeaders(c *gin.Context, query albumListQuery, total int) {
	c.Header("X-Total-Count", strconv.Itoa(total))
	if next := query.nextPageURL(total); next != "" {
		c.Header("Link", "<"+next+">; rel=\"next\"")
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
	newAlbum, ok := decodeJSONRequest[album](c)
	if !ok {
		return
	}

	if !h.store.create(newAlbum) {
		respondError(c, http.StatusConflict, "album id already exists")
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
	updatedAlbum, ok := decodeJSONRequest[album](c)
	if !ok {
		return
	}
	if updatedAlbum.ID != c.Param("id") {
		respondError(c, http.StatusBadRequest, "album id must match path id")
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
	changes, ok := decodeJSONRequest[albumPatch](c)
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
func decodeJSONRequest[T interface{ validate() error }](c *gin.Context) (T, bool) {
	var empty T
	mediaType, _, err := mime.ParseMediaType(c.GetHeader("Content-Type"))
	if err != nil || mediaType != "application/json" {
		respondError(c, http.StatusUnsupportedMediaType, "content type must be application/json")
		return empty, false
	}

	request, err := readJSONRequest[T](http.MaxBytesReader(c.Writer, c.Request.Body, maxAlbumRequestBodyBytes))
	var maxBytesError *http.MaxBytesError
	switch {
	case errors.As(err, &maxBytesError):
		respondError(c, http.StatusRequestEntityTooLarge, "request body too large")
	case err != nil:
		respondError(c, http.StatusBadRequest, "invalid request body")
	default:
		if err := request.validate(); err != nil {
			respondError(c, http.StatusBadRequest, err.Error())
			return empty, false
		}
		return request, true
	}
	return empty, false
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
