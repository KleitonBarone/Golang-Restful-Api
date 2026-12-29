package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestReadJSONRequestDiscardsPartialResult(t *testing.T) {
	for _, body := range []string{
		`{"title":"Kind of Blue","label":"Columbia"}`,
		`{"title":"Kind of Blue","price":"free"}`,
	} {
		got, err := readJSONRequest[album](bytes.NewBufferString(body))
		if err == nil || got != (album{}) {
			t.Errorf("readJSONRequest(%s) = %#v, %v, want zero album and an error", body, got, err)
		}
	}
}

func TestDecodeJSONRequestReturnsZeroValueOnFailure(t *testing.T) {
	for _, scenario := range []struct {
		name        string
		contentType string
		body        string
		status      int
	}{
		{"unsupported media type", "text/plain", `{"title":"Kind of Blue"}`, http.StatusUnsupportedMediaType},
		{"unknown field", "application/json", `{"title":"Kind of Blue","label":"Columbia"}`, http.StatusBadRequest},
		{"wrong field type", "application/json", `{"title":"Kind of Blue","price":"free"}`, http.StatusBadRequest},
		{"validation failure", "application/json", `{"title":"Kind of Blue","price":-1}`, http.StatusBadRequest},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(response)
			c.Request = httptest.NewRequest(http.MethodPatch, "/albums/1", bytes.NewBufferString(scenario.body))
			c.Request.Header.Set("Content-Type", scenario.contentType)

			got, ok := decodeJSONRequest(c, validateAlbumPatch)
			if ok || got != (albumPatch{}) {
				t.Fatalf("expected zero value and false, got %#v and %v", got, ok)
			}
			if response.Code != scenario.status {
				t.Fatalf("expected status %d, got %d: %s", scenario.status, response.Code, response.Body)
			}
		})
	}
}

func TestAlbumMutationsValidateUnicodeEscapes(t *testing.T) {
	for _, route := range []struct {
		method string
		path   string
		body   string
		status int
		id     string
	}{
		{http.MethodPost, "/albums", `{"id":"4","title":%s,"artist":"Miles Davis","price":29.99}`, http.StatusCreated, "4"},
		{http.MethodPut, "/albums/2", `{"id":"2","title":%s,"artist":"Gerry Mulligan","price":24.99}`, http.StatusOK, "2"},
		{http.MethodPatch, "/albums/2", `{"title":%s}`, http.StatusOK, "2"},
	} {
		for _, scenario := range []struct {
			name  string
			title string
			want  string
		}{
			{name: "lone high surrogate", title: `"\ud800"`},
			{name: "lone low surrogate", title: `"\udfff"`},
			{name: "reversed pair", title: `"\udc00\ud800"`},
			{name: "two high surrogates", title: `"\ud800\udbff"`},
			{name: "high followed by BMP escape", title: `"\ud800\u0041"`},
			{name: "separated pair", title: `"\ud800x\udc00"`},
			{name: "escaped second backslash", title: `"\ud800\\udc00"`},
			{name: "valid pair", title: `"\uD834\uDD1E"`, want: "𝄞"},
			{name: "pair boundaries", title: `"\ud800\udc00\udbff\udfff"`, want: "\U00010000\U0010ffff"},
			{name: "BMP boundaries", title: `"\ud7ff\ue000"`, want: "\ud7ff\ue000"},
			{name: "literal escape text", title: `"\\ud800"`, want: `\ud800`},
			{name: "backslash before pair", title: `"\\\ud834\udd1e"`, want: "\\𝄞"},
			{name: "intentional replacement character", title: `"\ufffd"`, want: "�"},
		} {
			t.Run(route.method+"/"+scenario.name, func(t *testing.T) {
				store := newAlbumStore(seedAlbums())
				before := allStoredAlbums(store)
				request := httptest.NewRequest(route.method, route.path, bytes.NewBufferString(fmt.Sprintf(route.body, scenario.title)))
				request.Header.Set("Content-Type", "application/json")
				response := httptest.NewRecorder()
				setupRouterWithStore(store).ServeHTTP(response, request)

				if scenario.want == "" {
					if response.Code != http.StatusBadRequest {
						t.Fatalf("expected status 400, got %d: %s", response.Code, response.Body)
					}
					var got errorResponse
					if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil || got.Message != "invalid request body" {
						t.Fatalf("expected invalid-body response, got %s, error %v", response.Body, err)
					}
					if !slices.Equal(before, allStoredAlbums(store)) {
						t.Fatal("invalid Unicode escape changed stored albums")
					}
					return
				}
				if response.Code != route.status {
					t.Fatalf("expected status %d, got %d: %s", route.status, response.Code, response.Body)
				}
				if got, ok := store.get(route.id); !ok || got.Title != scenario.want {
					t.Fatalf("expected stored title %q, got %#v", scenario.want, got)
				}
			})
		}
	}
}
