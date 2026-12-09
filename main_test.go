package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
)

func testRouter(t *testing.T) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	return setupRouterWithStore(newAlbumStore(seedAlbums()))
}

func TestOpenAPIUsesServingOrigin(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "https://albums.example:9090/swagger/doc.json", nil)
	response := httptest.NewRecorder()
	testRouter(t).ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", response.Code, response.Body.String())
	}
	var spec struct {
		Host     string                                `json:"host"`
		Schemes  []string                              `json:"schemes"`
		BasePath string                                `json:"basePath"`
		Paths    map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &spec); err != nil {
		t.Fatalf("decode OpenAPI document: %v", err)
	}
	if spec.Host != "" || len(spec.Schemes) != 0 {
		t.Fatalf("OpenAPI must inherit the serving origin, got host %q and schemes %v", spec.Host, spec.Schemes)
	}
	if spec.BasePath != "/" {
		t.Fatalf("expected API base path /, got %q", spec.BasePath)
	}
	for path, methods := range map[string][]string{
		"/albums":      {"get", "head", "post"},
		"/albums/{id}": {"get", "head", "put", "patch", "delete"},
		"/health":      {"get", "head"},
	} {
		for _, method := range methods {
			if len(spec.Paths[path][method]) == 0 {
				t.Errorf("OpenAPI document is missing %s %s", method, path)
			}
		}
	}
}

func TestHeadOpenAPIDocument(t *testing.T) {
	router := testRouter(t)
	for _, path := range []string{"/swagger/doc.json", "/swagger/doc.json?source=uptime"} {
		t.Run(path, func(t *testing.T) {
			get := httptest.NewRecorder()
			router.ServeHTTP(get, httptest.NewRequest(http.MethodGet, path, nil))
			if get.Code != http.StatusOK || !json.Valid(get.Body.Bytes()) {
				t.Fatalf("expected GET to serve the OpenAPI document, got status %d: %s", get.Code, get.Body.String())
			}
			head := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodHead, path, nil)
			router.ServeHTTP(head, request)
			if head.Code != get.Code {
				t.Errorf("expected GET status %d, got %d", get.Code, head.Code)
			}
			if got, want := head.Header().Get("Content-Type"), get.Header().Get("Content-Type"); got != want {
				t.Errorf("expected GET content type %q, got %q", want, got)
			}
			if head.Body.Len() != 0 {
				t.Errorf("expected no response body, got %q", head.Body.String())
			}
			if request.Method != http.MethodHead {
				t.Errorf("expected original request method HEAD, got %q", request.Method)
			}
		})
	}
}

func TestConditionalDocumentation(t *testing.T) {
	for _, document := range []struct {
		path string
		body []byte
	}{
		{"/swagger/doc.json", openAPIJSON},
		{"/docs", scalarHTML},
	} {
		t.Run(document.path, func(t *testing.T) {
			router := testRouter(t)
			get := httptest.NewRecorder()
			router.ServeHTTP(get, httptest.NewRequest(http.MethodGet, document.path, nil))
			etag := get.Header().Get("ETag")
			if len(etag) < 2 || !strings.HasPrefix(etag, `"`) || !strings.HasSuffix(etag, `"`) {
				t.Fatalf("expected a strong quoted ETag, got %q", etag)
			}
			if get.Code != http.StatusOK || !bytes.Equal(get.Body.Bytes(), document.body) {
				t.Fatalf("expected the embedded document, got status %d: %s", get.Code, get.Body.String())
			}
			for _, method := range []string{http.MethodGet, http.MethodHead} {
				for _, tc := range []struct {
					name      string
					validator string
					status    int
				}{
					{"unconditional", "", http.StatusOK},
					{"matching", etag, http.StatusNotModified},
					{"weak matching", "W/" + etag, http.StatusNotModified},
					{"list matching", `"older", W/` + etag + `, "other"`, http.StatusNotModified},
					{"wildcard", "*", http.StatusNotModified},
					{"stale", `"older"`, http.StatusOK},
					{"malformed", "invalid", http.StatusOK},
				} {
					t.Run(method+"/"+tc.name, func(t *testing.T) {
						request := httptest.NewRequest(method, document.path+"?source=cache", nil)
						request.Header.Set("If-None-Match", tc.validator)
						response := httptest.NewRecorder()
						router.ServeHTTP(response, request)
						if response.Code != tc.status {
							t.Fatalf("expected status %d, got %d: %s", tc.status, response.Code, response.Body.String())
						}
						if got := response.Header().Get("ETag"); got != etag {
							t.Errorf("expected stable ETag %q, got %q", etag, got)
						}
						if method == http.MethodHead || tc.status == http.StatusNotModified {
							if response.Body.Len() != 0 {
								t.Errorf("expected no response body, got %q", response.Body.String())
							}
						} else if !bytes.Equal(response.Body.Bytes(), get.Body.Bytes()) {
							t.Error("expected the unchanged document body")
						}
						if tc.status == http.StatusOK && response.Header().Get("Content-Type") != get.Header().Get("Content-Type") {
							t.Error("expected the document content type")
						}
					})
				}
			}
		})
	}
}

func TestHeadDocs(t *testing.T) {
	router := testRouter(t)
	get := httptest.NewRecorder()
	router.ServeHTTP(get, httptest.NewRequest(http.MethodGet, "/docs", nil))
	if get.Code != http.StatusOK || !bytes.Equal(get.Body.Bytes(), scalarHTML) {
		t.Fatalf("expected GET to serve the documentation page, got status %d: %s", get.Code, get.Body.String())
	}
	head := httptest.NewRecorder()
	router.ServeHTTP(head, httptest.NewRequest(http.MethodHead, "/docs", nil))
	if head.Code != get.Code {
		t.Errorf("expected GET status %d, got %d", get.Code, head.Code)
	}
	if got, want := head.Header().Get("Content-Type"), get.Header().Get("Content-Type"); got != want {
		t.Errorf("expected GET content type %q, got %q", want, got)
	}
	if head.Body.Len() != 0 {
		t.Errorf("expected no response body, got %q", head.Body.String())
	}
}

func TestRouterDoesNotChangeGinJSONDecoderSetting(t *testing.T) {
	previous := binding.EnableDecoderDisallowUnknownFields
	t.Cleanup(func() { binding.EnableDecoderDisallowUnknownFields = previous })
	binding.EnableDecoderDisallowUnknownFields = false

	setupRouterWithStore(newAlbumStore(seedAlbums()))

	if binding.EnableDecoderDisallowUnknownFields {
		t.Fatal("router setup changed Gin's process-wide JSON decoder setting")
	}
}

func TestListenAddress(t *testing.T) {
	t.Run("uses the default when unset", func(t *testing.T) {
		t.Setenv("LISTEN_ADDRESS", "")

		if got, want := listenAddress(), "localhost:8080"; got != want {
			t.Fatalf("expected listen address %q, got %q", want, got)
		}
	})

	t.Run("uses the configured address", func(t *testing.T) {
		t.Setenv("LISTEN_ADDRESS", ":9090")

		if got, want := listenAddress(), ":9090"; got != want {
			t.Fatalf("expected listen address %q, got %q", want, got)
		}
	})
}

func TestNewHTTPServerBoundsConnectionWaits(t *testing.T) {
	server := newHTTPServer(http.NotFoundHandler())

	if got, want := server.ReadTimeout, 10*time.Second; got != want {
		t.Fatalf("expected read timeout %s, got %s", want, got)
	}
	if got, want := server.WriteTimeout, 10*time.Second; got != want {
		t.Fatalf("expected write timeout %s, got %s", want, got)
	}
	if got, want := server.ReadHeaderTimeout, 5*time.Second; got != want {
		t.Fatalf("expected read header timeout %s, got %s", want, got)
	}
	if got, want := server.MaxHeaderBytes, 16<<10; got != want {
		t.Fatalf("expected maximum header size %d bytes, got %d", want, got)
	}
	if got, want := server.IdleTimeout, 60*time.Second; got != want {
		t.Fatalf("expected idle timeout %s, got %s", want, got)
	}
}

func TestRunHTTPServerReportsBoundAddress(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	address := listener.Addr().String()
	_, port, err := net.SplitHostPort(address)
	if err != nil || port == "0" {
		t.Fatalf("expected an assigned port, got %q: %v", address, err)
	}

	var output bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&output)
	t.Cleanup(func() { log.SetOutput(previous) })

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := runHTTPServer(ctx, newHTTPServer(http.NotFoundHandler()), listener, time.Second); err != nil {
		t.Fatal(err)
	}
	if want := "Listening on " + address; !strings.Contains(output.String(), want) {
		t.Fatalf("expected startup log %q, got %q", want, output.String())
	}
}

func TestRunHTTPServerDrainsInFlightRequestAfterCancellation(t *testing.T) {
	requestStarted := make(chan struct{})
	releaseRequest := make(chan struct{})
	server := &http.Server{
		Handler: http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
			close(requestStarted)
			<-releaseRequest
			_, _ = response.Write([]byte("done"))
		}),
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	serverDone := make(chan error, 1)
	go func() {
		serverDone <- runHTTPServer(ctx, server, listener, time.Second)
	}()

	responseDone := make(chan error, 1)
	go func() {
		response, err := http.Get("http://" + listener.Addr().String())
		if err != nil {
			responseDone <- err
			return
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		if err == nil && string(body) != "done" {
			err = fmt.Errorf("expected response body %q, got %q", "done", body)
		}
		responseDone <- err
	}()

	select {
	case <-requestStarted:
	case <-time.After(time.Second):
		t.Fatal("request did not reach the server")
	}
	cancel()

	select {
	case err := <-serverDone:
		t.Fatalf("server returned before the in-flight request completed: %v", err)
	case <-time.After(50 * time.Millisecond):
	}

	close(releaseRequest)
	if err := <-responseDone; err != nil {
		t.Fatalf("request failed during graceful shutdown: %v", err)
	}
	if err := <-serverDone; err != nil {
		t.Fatalf("run server: %v", err)
	}
}

func TestRunHTTPServerForceClosesAfterShutdownTimeout(t *testing.T) {
	requestStarted := make(chan struct{})
	requestStopped := make(chan struct{})
	server := &http.Server{
		Handler: http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) {
			close(requestStarted)
			<-request.Context().Done()
			close(requestStopped)
		}),
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	serverDone := make(chan error, 1)
	go func() {
		serverDone <- runHTTPServer(ctx, server, listener, 50*time.Millisecond)
	}()

	requestDone := make(chan struct{})
	go func() {
		response, err := http.Get("http://" + listener.Addr().String())
		if err == nil {
			_ = response.Body.Close()
		}
		close(requestDone)
	}()

	select {
	case <-requestStarted:
	case <-time.After(time.Second):
		t.Fatal("request did not reach the server")
	}
	cancel()

	select {
	case err := <-serverDone:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expected shutdown deadline error, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("server did not return after the shutdown deadline")
	}

	select {
	case <-requestStopped:
	case <-time.After(time.Second):
		t.Fatal("force close did not stop the in-flight request")
	}
	select {
	case <-requestDone:
	case <-time.After(time.Second):
		t.Fatal("force close did not release the client request")
	}
}

type stubAlbumStore struct {
	albums []album
}

func (s *stubAlbumStore) count(artist string) int {
	return len(s.albums)
}

func (s *stubAlbumStore) listPage(page albumPage) ([]album, int) {
	total := len(s.albums)
	if page.offset >= total {
		return nil, total
	}
	albums := s.albums[page.offset:]
	if page.limit > 0 && page.limit < len(albums) {
		albums = albums[:page.limit]
	}
	return append([]album(nil), albums...), total
}

func (s *stubAlbumStore) get(id string) (album, bool) {
	for _, candidate := range s.albums {
		if candidate.ID == id {
			return candidate, true
		}
	}
	return album{}, false
}

func (s *stubAlbumStore) create(newAlbum album) bool {
	for _, candidate := range s.albums {
		if candidate.ID == newAlbum.ID {
			return false
		}
	}
	s.albums = append(s.albums, newAlbum)
	return true
}

func (s *stubAlbumStore) update(updatedAlbum album) bool {
	for index, candidate := range s.albums {
		if candidate.ID == updatedAlbum.ID {
			s.albums[index] = updatedAlbum
			return true
		}
	}
	return false
}

func (s *stubAlbumStore) patch(id string, changes albumPatch) (album, bool) {
	for index, candidate := range s.albums {
		if candidate.ID == id {
			updatedAlbum := changes.apply(candidate)
			s.albums[index] = updatedAlbum
			return updatedAlbum, true
		}
	}
	return album{}, false
}

func (s *stubAlbumStore) delete(id string) bool {
	for index, candidate := range s.albums {
		if candidate.ID == id {
			s.albums = append(s.albums[:index], s.albums[index+1:]...)
			return true
		}
	}
	return false
}

func TestRouterAcceptsAlbumStoreImplementation(t *testing.T) {
	want := album{ID: "custom", Title: "Custom Store", Artist: "Test Artist", Price: 1}
	router := setupRouterWithStore(&stubAlbumStore{albums: []album{want}})
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/albums/custom", nil)

	router.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, response.Code)
	}
	var got album
	if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got != want {
		t.Fatalf("expected album %#v, got %#v", want, got)
	}
}

func TestHealth(t *testing.T) {
	router := testRouter(t)
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/health", nil)

	router.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, response.Code)
	}
	var got map[string]string
	if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got["status"] != "ok" {
		t.Fatalf("expected healthy status, got %#v", got)
	}
}

func TestHeadHealth(t *testing.T) {
	router := testRouter(t)
	get := httptest.NewRecorder()
	router.ServeHTTP(get, httptest.NewRequest(http.MethodGet, "/health", nil))
	head := httptest.NewRecorder()
	router.ServeHTTP(head, httptest.NewRequest(http.MethodHead, "/health", nil))

	if head.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, head.Code)
	}
	if got, want := head.Header().Get("Content-Type"), get.Header().Get("Content-Type"); got != want {
		t.Errorf("expected GET content type %q, got %q", want, got)
	}
	if head.Body.Len() != 0 {
		t.Errorf("expected no response body, got %q", head.Body.String())
	}
}

func TestRouterReturnsJSONForRoutingErrors(t *testing.T) {
	tests := []struct {
		name        string
		method      string
		path        string
		wantStatus  int
		wantMessage string
	}{
		{
			name:        "unmatched route",
			method:      http.MethodGet,
			path:        "/missing",
			wantStatus:  http.StatusNotFound,
			wantMessage: "route not found",
		},
		{
			name:        "unsupported method",
			method:      http.MethodConnect,
			path:        "/albums/1",
			wantStatus:  http.StatusMethodNotAllowed,
			wantMessage: "method not allowed",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			request := httptest.NewRequest(tt.method, tt.path, nil)

			testRouter(t).ServeHTTP(response, request)

			if response.Code != tt.wantStatus {
				t.Fatalf("expected status %d, got %d", tt.wantStatus, response.Code)
			}
			if got := response.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
				t.Fatalf("expected JSON content type, got %q", got)
			}
			var got errorResponse
			if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if got.Message != tt.wantMessage {
				t.Fatalf("expected message %q, got %q", tt.wantMessage, got.Message)
			}
		})
	}
}

func TestGetAlbums(t *testing.T) {
	router := testRouter(t)
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/albums", nil)

	router.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, response.Code)
	}
	if got := response.Header().Get("X-Total-Count"); got != "" {
		t.Fatalf("expected no pagination metadata, got total count %q", got)
	}

	var got []album
	if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	want := seedAlbums()
	if len(got) != len(want) {
		t.Fatalf("expected %d albums, got %d", len(want), len(got))
	}
}

func TestGetAlbumsEmptyCollectionReturnsArray(t *testing.T) {
	stores := []struct {
		name  string
		store albumStore
	}{
		{name: "initially empty", store: newAlbumStore(nil)},
		{name: "all albums deleted", store: newAlbumStore(seedAlbums())},
		{name: "alternate store", store: &stubAlbumStore{}},
	}
	for _, scenario := range stores {
		t.Run(scenario.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			router := setupRouterWithStore(scenario.store)
			for _, current := range allStoredAlbums(scenario.store) {
				response := httptest.NewRecorder()
				router.ServeHTTP(response, httptest.NewRequest(http.MethodDelete, "/albums/"+current.ID, nil))
				if response.Code != http.StatusNoContent {
					t.Fatalf("delete album: expected status %d, got %d", http.StatusNoContent, response.Code)
				}
			}
			for _, query := range []struct {
				path      string
				wantTotal string
			}{
				{path: "/albums"},
				{path: "/albums?limit=1", wantTotal: "0"},
				{path: "/albums?offset=1", wantTotal: "0"},
			} {
				t.Run(query.path, func(t *testing.T) {
					response := httptest.NewRecorder()
					router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, query.path, nil))
					if response.Code != http.StatusOK {
						t.Fatalf("expected status %d, got %d", http.StatusOK, response.Code)
					}
					if got := response.Header().Get("X-Total-Count"); got != query.wantTotal {
						t.Fatalf("expected total count %q, got %q", query.wantTotal, got)
					}
					if got := response.Body.String(); got != "[]" {
						t.Fatalf("expected empty JSON array, got %q", got)
					}
				})
			}
		})
	}
}

func TestGetAlbumsPagination(t *testing.T) {
	tests := []struct {
		name string
		path string
		want []album
	}{
		{name: "limit", path: "/albums?limit=2", want: seedAlbums()[:2]},
		{name: "offset", path: "/albums?offset=1", want: seedAlbums()[1:]},
		{name: "limit and offset", path: "/albums?limit=1&offset=1", want: seedAlbums()[1:2]},
		{name: "encoded parameters", path: "/albums?%6cimit=%31&offset=%31", want: seedAlbums()[1:2]},
		{name: "encoded semicolon in unrelated value", path: "/albums?limit=1&note=a%3Bb", want: seedAlbums()[:1]},
		{name: "limit exceeds collection", path: "/albums?limit=10", want: seedAlbums()},
		{name: "offset reaches end", path: "/albums?offset=3", want: []album{}},
		{name: "offset exceeds collection", path: "/albums?offset=10", want: []album{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodGet, tt.path, nil)

			testRouter(t).ServeHTTP(response, request)

			if response.Code != http.StatusOK {
				t.Fatalf("expected status %d, got %d", http.StatusOK, response.Code)
			}
			if got, want := response.Header().Get("X-Total-Count"), fmt.Sprint(len(seedAlbums())); got != want {
				t.Fatalf("expected total count %q, got %q", want, got)
			}
			var got []album
			if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if fmt.Sprint(got) != fmt.Sprint(tt.want) {
				t.Fatalf("expected albums %#v, got %#v", tt.want, got)
			}
		})
	}
}

type pageOnlyAlbumStore struct {
	stubAlbumStore
	page  albumPage
	calls int
}

func (s *pageOnlyAlbumStore) listPage(page albumPage) ([]album, int) {
	s.calls++
	s.page = page
	return s.albums, 42
}

func TestGetAlbumsUsesStoragePageAndTotal(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, query := range []struct {
		path      string
		page      albumPage
		wantTotal string
	}{
		{path: "/albums"},
		{path: "/albums?limit=1&offset=2", page: albumPage{limit: 1, offset: 2}, wantTotal: "42"},
		{path: "/albums?offset=0", wantTotal: "42"},
		{path: "/albums?limit=1", page: albumPage{limit: 1}, wantTotal: "42"},
		{path: "/albums?artist=Sarah+Vaughan", page: albumPage{artist: "Sarah Vaughan"}, wantTotal: "42"},
	} {
		t.Run(query.path, func(t *testing.T) {
			store := &pageOnlyAlbumStore{stubAlbumStore: stubAlbumStore{albums: seedAlbums()[2:]}}
			response := httptest.NewRecorder()
			setupRouterWithStore(store).ServeHTTP(response, httptest.NewRequest(http.MethodGet, query.path, nil))
			if response.Code != http.StatusOK {
				t.Fatalf("expected status %d, got %d", http.StatusOK, response.Code)
			}
			if store.calls != 1 {
				t.Fatalf("expected one collection read, got %d", store.calls)
			}
			if store.page != query.page {
				t.Fatalf("expected storage page %+v, got %+v", query.page, store.page)
			}
			if got := response.Header().Get("X-Total-Count"); got != query.wantTotal {
				t.Fatalf("expected storage total %q, got %q", query.wantTotal, got)
			}
			var got []album
			if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if fmt.Sprint(got) != fmt.Sprint(store.albums) {
				t.Fatalf("expected storage page %#v, got %#v", store.albums, got)
			}
		})
	}
}

func TestGetAlbumsRejectsInvalidPagination(t *testing.T) {
	tests := []struct {
		name        string
		path        string
		wantMessage string
	}{
		{name: "empty limit", path: "/albums?limit=", wantMessage: "limit must be a positive integer"},
		{name: "zero limit", path: "/albums?limit=0", wantMessage: "limit must be a positive integer"},
		{name: "negative limit", path: "/albums?limit=-1", wantMessage: "limit must be a positive integer"},
		{name: "non-integer limit", path: "/albums?limit=one", wantMessage: "limit must be a positive integer"},
		{name: "repeated limit", path: "/albums?limit=1&limit=2", wantMessage: "limit must be specified once"},
		{name: "empty offset", path: "/albums?offset=", wantMessage: "offset must be a non-negative integer"},
		{name: "negative offset", path: "/albums?offset=-1", wantMessage: "offset must be a non-negative integer"},
		{name: "non-integer offset", path: "/albums?offset=one", wantMessage: "offset must be a non-negative integer"},
		{name: "repeated offset", path: "/albums?offset=0&offset=1", wantMessage: "offset must be specified once"},
		{name: "invalid limit escape", path: "/albums?limit=%zz", wantMessage: "invalid query string"},
		{name: "incomplete offset escape", path: "/albums?limit=1&offset=%", wantMessage: "invalid query string"},
		{name: "invalid parameter name escape", path: "/albums?%6limit=1", wantMessage: "invalid query string"},
		{name: "semicolon separator", path: "/albums?limit=1;offset=1", wantMessage: "invalid query string"},
		{name: "invalid repeated limit escape", path: "/albums?limit=1&limit=%zz", wantMessage: "invalid query string"},
		{name: "invalid unrelated value escape", path: "/albums?note=%zz", wantMessage: "invalid query string"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodGet, tt.path, nil)

			testRouter(t).ServeHTTP(response, request)

			if response.Code != http.StatusBadRequest {
				t.Fatalf("expected status %d, got %d", http.StatusBadRequest, response.Code)
			}
			var got errorResponse
			if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if got.Message != tt.wantMessage {
				t.Fatalf("expected message %q, got %q", tt.wantMessage, got.Message)
			}
		})
	}
}

func TestGetAlbumByID(t *testing.T) {
	router := testRouter(t)
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/albums/2", nil)

	router.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, response.Code)
	}

	var got album
	if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	want := seedAlbums()[1]
	if got != want {
		t.Fatalf("expected album %#v, got %#v", want, got)
	}
}

func TestGetAlbumByIDNotFound(t *testing.T) {
	router := testRouter(t)
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/albums/missing", nil)

	router.ServeHTTP(response, request)

	if response.Code != http.StatusNotFound {
		t.Fatalf("expected status %d, got %d", http.StatusNotFound, response.Code)
	}

	var got map[string]string
	if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got["message"] != "album not found" {
		t.Fatalf("expected not-found message, got %#v", got)
	}
}

func TestPostAlbums(t *testing.T) {
	store := newAlbumStore(seedAlbums())
	router := setupRouterWithStore(store)
	response := httptest.NewRecorder()
	body := []byte(`{"id":"4","title":"Kind of Blue","artist":"Miles Davis","price":29.99}`)
	request := httptest.NewRequest(http.MethodPost, "/albums", bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")

	router.ServeHTTP(response, request)

	if response.Code != http.StatusCreated {
		t.Fatalf("expected status %d, got %d", http.StatusCreated, response.Code)
	}
	if got, want := response.Header().Get("Location"), "/albums/4"; got != want {
		t.Fatalf("expected location %q, got %q", want, got)
	}
	if got := len(allStoredAlbums(store)); got != 4 {
		t.Fatalf("expected 4 albums after creation, got %d", got)
	}
}

func TestPostAlbumsLocationSupportsEscapedPathSeparator(t *testing.T) {
	store := newAlbumStore(seedAlbums())
	router := setupRouterWithStore(store)
	createResponse := httptest.NewRecorder()
	createRequest := httptest.NewRequest(
		http.MethodPost,
		"/albums",
		bytes.NewBufferString(`{"id":"catalog/4","title":"Kind of Blue","artist":"Miles Davis","price":29.99}`),
	)
	createRequest.Header.Set("Content-Type", "application/json")

	router.ServeHTTP(createResponse, createRequest)

	if createResponse.Code != http.StatusCreated {
		t.Fatalf("expected create status %d, got %d", http.StatusCreated, createResponse.Code)
	}
	location := createResponse.Header().Get("Location")
	if want := "/albums/catalog%2F4"; location != want {
		t.Fatalf("expected location %q, got %q", want, location)
	}

	getResponse := httptest.NewRecorder()
	getRequest := httptest.NewRequest(http.MethodGet, location, nil)
	router.ServeHTTP(getResponse, getRequest)

	if getResponse.Code != http.StatusOK {
		t.Fatalf("expected canonical location status %d, got %d", http.StatusOK, getResponse.Code)
	}
	var got album
	if err := json.Unmarshal(getResponse.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got.ID != "catalog/4" {
		t.Fatalf("expected album id %q, got %q", "catalog/4", got.ID)
	}
}

func TestAlbumTrailingSlashRedirectPreservesID(t *testing.T) {
	for _, id := range []string{"catalog/4", "catalog+live/4", "catalog/", "catalog%2F4", "catalog?/4"} {
		for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodPatch, http.MethodDelete} {
			t.Run(method+"/"+id, func(t *testing.T) {
				original := album{ID: id, Title: "Original", Artist: "Artist", Price: 10}
				store := newAlbumStore([]album{original})
				router := setupRouterWithStore(store)
				body := ""
				if method == http.MethodPut {
					payload, err := json.Marshal(original)
					if err != nil {
						t.Fatal(err)
					}
					body = string(payload)
				} else if method == http.MethodPatch {
					body = `{"title":"Updated"}`
				}
				canonical := "/albums/" + url.PathEscape(id)
				query := "?source=a%2Fb&label=x+y"
				request := httptest.NewRequest(method, canonical+"/"+query, bytes.NewBufferString(body))
				request.Header.Set("Content-Type", "application/json")
				response := httptest.NewRecorder()
				router.ServeHTTP(response, request)

				wantStatus := http.StatusTemporaryRedirect
				if method == http.MethodGet {
					wantStatus = http.StatusMovedPermanently
				}
				if response.Code != wantStatus {
					t.Fatalf("expected redirect status %d, got %d: %s", wantStatus, response.Code, response.Body.String())
				}
				location := response.Header().Get("Location")
				if want := canonical + query; location != want {
					t.Fatalf("expected location %q, got %q", want, location)
				}
				if got, ok := store.get(id); !ok || got != original {
					t.Fatalf("redirect changed album: %#v, found %v", got, ok)
				}

				followed := httptest.NewRecorder()
				followRequest := httptest.NewRequest(method, location, bytes.NewBufferString(body))
				followRequest.Header.Set("Content-Type", "application/json")
				router.ServeHTTP(followed, followRequest)
				if method == http.MethodDelete {
					if followed.Code != http.StatusNoContent {
						t.Fatalf("expected delete status 204, got %d: %s", followed.Code, followed.Body.String())
					}
					if _, ok := store.get(id); ok {
						t.Fatal("redirected delete left the album in storage")
					}
					return
				}
				if followed.Code != http.StatusOK {
					t.Fatalf("expected followed status 200, got %d: %s", followed.Code, followed.Body.String())
				}
				var got album
				if err := json.Unmarshal(followed.Body.Bytes(), &got); err != nil {
					t.Fatal(err)
				}
				if got.ID != id {
					t.Fatalf("expected album ID %q, got %q", id, got.ID)
				}
				if method == http.MethodPatch && got.Title != "Updated" {
					t.Fatalf("redirected patch did not update title: %#v", got)
				}
			})
		}
	}
}

func TestAlbumMutationsRejectNonJSONContentType(t *testing.T) {
	tests := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{
			name:   "create",
			method: http.MethodPost,
			path:   "/albums",
			body:   `{"id":"4","title":"Kind of Blue","artist":"Miles Davis","price":29.99}`,
		},
		{
			name:   "update",
			method: http.MethodPut,
			path:   "/albums/2",
			body:   `{"id":"2","title":"Night Lights","artist":"Gerry Mulligan","price":24.99}`,
		},
		{
			name:   "partial update",
			method: http.MethodPatch,
			path:   "/albums/2",
			body:   `{"title":"Night Lights"}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := newAlbumStore(seedAlbums())
			before := allStoredAlbums(store)
			response := httptest.NewRecorder()
			request := httptest.NewRequest(tt.method, tt.path, bytes.NewBufferString(tt.body))
			request.Header.Set("Content-Type", "text/plain")

			setupRouterWithStore(store).ServeHTTP(response, request)

			if response.Code != http.StatusUnsupportedMediaType {
				t.Fatalf("expected status %d, got %d", http.StatusUnsupportedMediaType, response.Code)
			}
			if after := allStoredAlbums(store); fmt.Sprint(after) != fmt.Sprint(before) {
				t.Fatalf("unsupported media type changed albums from %#v to %#v", before, after)
			}

			var got errorResponse
			if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if got.Message != "content type must be application/json" {
				t.Fatalf("expected unsupported-media-type message, got %q", got.Message)
			}
		})
	}
}

func TestPostAlbumsRejectsDuplicateID(t *testing.T) {
	store := newAlbumStore(seedAlbums())
	before := allStoredAlbums(store)
	router := setupRouterWithStore(store)
	response := httptest.NewRecorder()
	request := httptest.NewRequest(
		http.MethodPost,
		"/albums",
		bytes.NewBufferString(`{"id":"2","title":"Duplicate","artist":"Another Artist","price":10}`),
	)
	request.Header.Set("Content-Type", "application/json")

	router.ServeHTTP(response, request)

	if response.Code != http.StatusConflict {
		t.Fatalf("expected status %d, got %d", http.StatusConflict, response.Code)
	}
	if after := allStoredAlbums(store); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Fatalf("duplicate create changed albums from %#v to %#v", before, after)
	}

	var got errorResponse
	if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got.Message != "album id already exists" {
		t.Fatalf("expected duplicate-id message, got %q", got.Message)
	}
}

func TestPostAlbumsCreatesDuplicateIDOnlyOnceConcurrently(t *testing.T) {
	store := newAlbumStore(nil)
	router := setupRouterWithStore(store)

	const requestCount = 25
	var created atomic.Int32
	var conflicts atomic.Int32
	errs := make(chan error, requestCount)
	var wg sync.WaitGroup

	for range requestCount {
		wg.Add(1)
		go func() {
			defer wg.Done()
			response := httptest.NewRecorder()
			request := httptest.NewRequest(
				http.MethodPost,
				"/albums",
				bytes.NewBufferString(`{"id":"shared","title":"Concurrent","artist":"Test Artist","price":10}`),
			)
			request.Header.Set("Content-Type", "application/json")

			router.ServeHTTP(response, request)

			switch response.Code {
			case http.StatusCreated:
				created.Add(1)
			case http.StatusConflict:
				conflicts.Add(1)
			default:
				errs <- fmt.Errorf("expected status 201 or 409, got %d", response.Code)
			}
		}()
	}

	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	if got := created.Load(); got != 1 {
		t.Fatalf("expected one created response, got %d", got)
	}
	if got := conflicts.Load(); got != requestCount-1 {
		t.Fatalf("expected %d conflict responses, got %d", requestCount-1, got)
	}
	if got := len(allStoredAlbums(store)); got != 1 {
		t.Fatalf("expected one stored album, got %d", got)
	}
}

func TestPostAlbumsRejectsMalformedJSON(t *testing.T) {
	store := newAlbumStore(seedAlbums())
	before := len(allStoredAlbums(store))
	router := setupRouterWithStore(store)
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/albums", bytes.NewBufferString(`{"id":`))
	request.Header.Set("Content-Type", "application/json")

	router.ServeHTTP(response, request)

	if response.Code != http.StatusBadRequest {
		t.Fatalf("expected status %d, got %d", http.StatusBadRequest, response.Code)
	}
	if got := len(allStoredAlbums(store)); got != before {
		t.Fatalf("malformed request changed album count from %d to %d", before, got)
	}

	var got errorResponse
	if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got.Message != "invalid request body" {
		t.Fatalf("expected invalid-body message, got %q", got.Message)
	}
}

func TestPostAlbumsRejectsInvalidUTF8(t *testing.T) {
	store := newAlbumStore(seedAlbums())
	before := allStoredAlbums(store)
	body := []byte(`{"id":"4","title":"`)
	body = append(body, 0xff)
	body = append(body, []byte(`","artist":"Miles Davis","price":29.99}`)...)
	request := httptest.NewRequest(http.MethodPost, "/albums", bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()

	setupRouterWithStore(store).ServeHTTP(response, request)

	if response.Code != http.StatusBadRequest {
		t.Fatalf("expected status %d, got %d", http.StatusBadRequest, response.Code)
	}
	var got errorResponse
	if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got.Message != "invalid request body" {
		t.Fatalf("expected invalid-body message, got %q", got.Message)
	}
	if after := allStoredAlbums(store); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Fatalf("invalid UTF-8 changed albums from %#v to %#v", before, after)
	}
}

func TestAlbumMutationsRejectDuplicateFields(t *testing.T) {
	tests := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{name: "create", method: http.MethodPost, path: "/albums", body: `{"id":"4","title":"First","title":"Second","artist":"Miles Davis","price":29.99}`},
		{name: "replace case variant", method: http.MethodPut, path: "/albums/2", body: `{"id":"2","title":"First","Title":"Second","artist":"Gerry Mulligan","price":24.99}`},
		{name: "patch escaped name", method: http.MethodPatch, path: "/albums/2", body: `{"title":"First","\u0074itle":"Second"}`},
		{name: "create Unicode alias", method: http.MethodPost, path: "/albums", body: `{"id":"4","title":"Kind of Blue","artist":"First","artiſt":"Second","price":29.99}`},
		{name: "replace escaped Unicode alias", method: http.MethodPut, path: "/albums/2", body: `{"id":"2","title":"Jeru","arti\u017ft":"First","ARTIST":"Second","price":24.99}`},
		{name: "patch Unicode alias", method: http.MethodPatch, path: "/albums/2", body: `{"artiſt":"First","artist":"Second"}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := newAlbumStore(seedAlbums())
			before := allStoredAlbums(store)
			request := httptest.NewRequest(tt.method, tt.path, bytes.NewBufferString(tt.body))
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()

			setupRouterWithStore(store).ServeHTTP(response, request)

			if response.Code != http.StatusBadRequest {
				t.Fatalf("expected status %d, got %d", http.StatusBadRequest, response.Code)
			}
			var got errorResponse
			if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if got.Message != "invalid request body" {
				t.Fatalf("expected invalid-body message, got %q", got.Message)
			}
			if after := allStoredAlbums(store); fmt.Sprint(after) != fmt.Sprint(before) {
				t.Fatalf("duplicate fields changed albums from %#v to %#v", before, after)
			}
		})
	}
}

func TestPostAlbumsRejectsOversizedBody(t *testing.T) {
	store := newAlbumStore(seedAlbums())
	before := allStoredAlbums(store)
	response := httptest.NewRecorder()
	request := httptest.NewRequest(
		http.MethodPost,
		"/albums",
		bytes.NewBufferString(fmt.Sprintf(`{"id":"4","title":"%s","artist":"Miles Davis","price":29.99}`, string(bytes.Repeat([]byte("x"), int(maxAlbumRequestBodyBytes))))),
	)
	request.Header.Set("Content-Type", "application/json")

	setupRouterWithStore(store).ServeHTTP(response, request)

	if response.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected status %d, got %d", http.StatusRequestEntityTooLarge, response.Code)
	}
	if after := allStoredAlbums(store); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Fatalf("oversized request changed albums from %#v to %#v", before, after)
	}

	var got errorResponse
	if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got.Message != "request body too large" {
		t.Fatalf("expected oversized-body message, got %q", got.Message)
	}
}

func TestPostAlbumsRejectsOversizedTrailingData(t *testing.T) {
	store := newAlbumStore(seedAlbums())
	before := allStoredAlbums(store)
	body := append(
		[]byte(`{"id":"4","title":"Kind of Blue","artist":"Miles Davis","price":29.99}`),
		bytes.Repeat([]byte(" "), int(maxAlbumRequestBodyBytes))...,
	)
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/albums", bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")

	setupRouterWithStore(store).ServeHTTP(response, request)

	if response.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected status %d, got %d", http.StatusRequestEntityTooLarge, response.Code)
	}
	if after := allStoredAlbums(store); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Fatalf("oversized request changed albums from %#v to %#v", before, after)
	}

	var got errorResponse
	if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got.Message != "request body too large" {
		t.Fatalf("expected oversized-body message, got %q", got.Message)
	}
}

func TestPostAlbumsValidatesRequest(t *testing.T) {
	tests := []struct {
		name        string
		body        string
		wantMessage string
	}{
		{name: "missing id", body: `{"title":"Kind of Blue","artist":"Miles Davis","price":29.99}`, wantMessage: "id is required"},
		{name: "blank title", body: `{"id":"4","title":" ","artist":"Miles Davis","price":29.99}`, wantMessage: "title is required"},
		{name: "missing artist", body: `{"id":"4","title":"Kind of Blue","price":29.99}`, wantMessage: "artist is required"},
		{name: "zero price", body: `{"id":"4","title":"Kind of Blue","artist":"Miles Davis","price":0}`, wantMessage: "price must be greater than zero"},
		{name: "negative price", body: `{"id":"4","title":"Kind of Blue","artist":"Miles Davis","price":-1}`, wantMessage: "price must be greater than zero"},
		{name: "unknown field", body: `{"id":"4","title":"Kind of Blue","artist":"Miles Davis","price":29.99,"genre":"jazz"}`, wantMessage: "invalid request body"},
		{name: "trailing JSON value", body: `{"id":"4","title":"Kind of Blue","artist":"Miles Davis","price":29.99} {}`, wantMessage: "invalid request body"},
		{name: "trailing malformed JSON", body: `{"id":"4","title":"Kind of Blue","artist":"Miles Davis","price":29.99} {`, wantMessage: "invalid request body"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := newAlbumStore(seedAlbums())
			before := len(allStoredAlbums(store))
			router := setupRouterWithStore(store)
			response := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPost, "/albums", bytes.NewBufferString(tt.body))
			request.Header.Set("Content-Type", "application/json")

			router.ServeHTTP(response, request)

			if response.Code != http.StatusBadRequest {
				t.Fatalf("expected status %d, got %d", http.StatusBadRequest, response.Code)
			}
			if got := len(allStoredAlbums(store)); got != before {
				t.Fatalf("invalid request changed album count from %d to %d", before, got)
			}

			var got errorResponse
			if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if got.Message != tt.wantMessage {
				t.Fatalf("expected message %q, got %q", tt.wantMessage, got.Message)
			}
		})
	}
}

func TestPutAlbumByID(t *testing.T) {
	store := newAlbumStore(seedAlbums())
	router := setupRouterWithStore(store)
	response := httptest.NewRecorder()
	request := httptest.NewRequest(
		http.MethodPut,
		"/albums/2",
		bytes.NewBufferString(`{"id":"2","title":"Night Lights","artist":"Gerry Mulligan","price":24.99}`),
	)
	request.Header.Set("Content-Type", "application/json")

	router.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, response.Code)
	}
	want := album{ID: "2", Title: "Night Lights", Artist: "Gerry Mulligan", Price: 24.99}
	got, ok := store.get("2")
	if !ok || got != want {
		t.Fatalf("expected stored album %#v, got %#v (found: %t)", want, got, ok)
	}
}

func TestPatchAlbumByIDPreservesUnchangedFields(t *testing.T) {
	store := newAlbumStore(seedAlbums())
	router := setupRouterWithStore(store)
	response := httptest.NewRecorder()
	request := httptest.NewRequest(
		http.MethodPatch,
		"/albums/2",
		bytes.NewBufferString(`{"title":"Night Lights","price":24.99}`),
	)
	request.Header.Set("Content-Type", "application/json")

	router.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, response.Code)
	}
	want := album{ID: "2", Title: "Night Lights", Artist: "Gerry Mulligan", Price: 24.99}
	got, ok := store.get("2")
	if !ok || got != want {
		t.Fatalf("expected stored album %#v, got %#v (found: %t)", want, got, ok)
	}

	var responseAlbum album
	if err := json.Unmarshal(response.Body.Bytes(), &responseAlbum); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if responseAlbum != want {
		t.Fatalf("expected response album %#v, got %#v", want, responseAlbum)
	}
}

func TestPatchAlbumByIDRejectsInvalidRequests(t *testing.T) {
	tests := []struct {
		name        string
		path        string
		body        string
		wantStatus  int
		wantMessage string
	}{
		{name: "malformed body", path: "/albums/2", body: `{"title":`, wantStatus: http.StatusBadRequest, wantMessage: "invalid request body"},
		{name: "unknown field", path: "/albums/2", body: `{"genre":"jazz"}`, wantStatus: http.StatusBadRequest, wantMessage: "invalid request body"},
		{name: "immutable id", path: "/albums/2", body: `{"id":"3"}`, wantStatus: http.StatusBadRequest, wantMessage: "invalid request body"},
		{name: "null title", path: "/albums/2", body: `{"title":null}`, wantStatus: http.StatusBadRequest, wantMessage: "invalid request body"},
		{name: "null artist", path: "/albums/2", body: `{"artist":null}`, wantStatus: http.StatusBadRequest, wantMessage: "invalid request body"},
		{name: "null price", path: "/albums/2", body: `{"price":null}`, wantStatus: http.StatusBadRequest, wantMessage: "invalid request body"},
		{name: "case insensitive null field", path: "/albums/2", body: `{"Title":null}`, wantStatus: http.StatusBadRequest, wantMessage: "invalid request body"},
		{name: "Unicode alias null field", path: "/albums/2", body: `{"artiſt":null}`, wantStatus: http.StatusBadRequest, wantMessage: "invalid request body"},
		{name: "Unicode alias null with valid update", path: "/albums/2", body: `{"artiſt":null,"title":"Night Lights"}`, wantStatus: http.StatusBadRequest, wantMessage: "invalid request body"},
		{name: "escaped Unicode alias null with valid update", path: "/albums/2", body: `{"arti\u017ft":null,"price":24.99}`, wantStatus: http.StatusBadRequest, wantMessage: "invalid request body"},
		{name: "null patch", path: "/albums/2", body: `null`, wantStatus: http.StatusBadRequest, wantMessage: "invalid request body"},
		{name: "spaced null field", path: "/albums/2", body: "{ \"title\" : null }", wantStatus: http.StatusBadRequest, wantMessage: "invalid request body"},
		{name: "empty patch", path: "/albums/2", body: `{}`, wantStatus: http.StatusBadRequest, wantMessage: "at least one album field is required"},
		{name: "blank title", path: "/albums/2", body: `{"title":" "}`, wantStatus: http.StatusBadRequest, wantMessage: "title is required"},
		{name: "zero price", path: "/albums/2", body: `{"price":0}`, wantStatus: http.StatusBadRequest, wantMessage: "price must be greater than zero"},
		{name: "missing album", path: "/albums/missing", body: `{"title":"Night Lights"}`, wantStatus: http.StatusNotFound, wantMessage: "album not found"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := newAlbumStore(seedAlbums())
			before := allStoredAlbums(store)
			response := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPatch, tt.path, bytes.NewBufferString(tt.body))
			request.Header.Set("Content-Type", "application/json")

			setupRouterWithStore(store).ServeHTTP(response, request)

			if response.Code != tt.wantStatus {
				t.Fatalf("expected status %d, got %d", tt.wantStatus, response.Code)
			}
			var got errorResponse
			if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if got.Message != tt.wantMessage {
				t.Fatalf("expected message %q, got %q", tt.wantMessage, got.Message)
			}
			if after := allStoredAlbums(store); fmt.Sprint(after) != fmt.Sprint(before) {
				t.Fatalf("failed patch changed albums from %#v to %#v", before, after)
			}
		})
	}
}

func TestPutAlbumByIDRejectsInvalidRequests(t *testing.T) {
	tests := []struct {
		name        string
		path        string
		body        string
		wantStatus  int
		wantMessage string
	}{
		{name: "malformed body", path: "/albums/2", body: `{"id":`, wantStatus: http.StatusBadRequest, wantMessage: "invalid request body"},
		{name: "unknown field", path: "/albums/2", body: `{"id":"2","title":"Night Lights","artist":"Gerry Mulligan","price":24.99,"genre":"jazz"}`, wantStatus: http.StatusBadRequest, wantMessage: "invalid request body"},
		{name: "invalid album", path: "/albums/2", body: `{"id":"2","title":"","artist":"Gerry Mulligan","price":24.99}`, wantStatus: http.StatusBadRequest, wantMessage: "title is required"},
		{name: "null title", path: "/albums/2", body: `{"id":"2","title":null,"artist":"Gerry Mulligan","price":24.99}`, wantStatus: http.StatusBadRequest, wantMessage: "title is required"},
		{name: "mismatched id", path: "/albums/2", body: `{"id":"3","title":"Night Lights","artist":"Gerry Mulligan","price":24.99}`, wantStatus: http.StatusBadRequest, wantMessage: "album id must match path id"},
		{name: "missing album", path: "/albums/missing", body: `{"id":"missing","title":"Night Lights","artist":"Gerry Mulligan","price":24.99}`, wantStatus: http.StatusNotFound, wantMessage: "album not found"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := newAlbumStore(seedAlbums())
			before := allStoredAlbums(store)
			router := setupRouterWithStore(store)
			response := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPut, tt.path, bytes.NewBufferString(tt.body))
			request.Header.Set("Content-Type", "application/json")

			router.ServeHTTP(response, request)

			if response.Code != tt.wantStatus {
				t.Fatalf("expected status %d, got %d", tt.wantStatus, response.Code)
			}
			var got errorResponse
			if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if got.Message != tt.wantMessage {
				t.Fatalf("expected message %q, got %q", tt.wantMessage, got.Message)
			}
			if after := allStoredAlbums(store); fmt.Sprint(after) != fmt.Sprint(before) {
				t.Fatalf("failed update changed albums from %#v to %#v", before, after)
			}
		})
	}
}

func TestPutAlbumByIDRejectsOversizedBody(t *testing.T) {
	store := newAlbumStore(seedAlbums())
	before := allStoredAlbums(store)
	response := httptest.NewRecorder()
	request := httptest.NewRequest(
		http.MethodPut,
		"/albums/2",
		bytes.NewBufferString(fmt.Sprintf(`{"id":"2","title":"%s","artist":"Gerry Mulligan","price":24.99}`, string(bytes.Repeat([]byte("x"), int(maxAlbumRequestBodyBytes))))),
	)
	request.Header.Set("Content-Type", "application/json")

	setupRouterWithStore(store).ServeHTTP(response, request)

	if response.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected status %d, got %d", http.StatusRequestEntityTooLarge, response.Code)
	}
	if after := allStoredAlbums(store); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Fatalf("oversized request changed albums from %#v to %#v", before, after)
	}

	var got errorResponse
	if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got.Message != "request body too large" {
		t.Fatalf("expected oversized-body message, got %q", got.Message)
	}
}

func TestDeleteAlbumByID(t *testing.T) {
	store := newAlbumStore(seedAlbums())
	router := setupRouterWithStore(store)
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodDelete, "/albums/2", nil)

	router.ServeHTTP(response, request)

	if response.Code != http.StatusNoContent {
		t.Fatalf("expected status %d, got %d", http.StatusNoContent, response.Code)
	}
	if response.Body.Len() != 0 {
		t.Fatalf("expected an empty response body, got %q", response.Body.String())
	}
	if _, ok := store.get("2"); ok {
		t.Fatal("expected album 2 to be deleted")
	}
}

func TestDeleteAlbumByIDNotFound(t *testing.T) {
	store := newAlbumStore(seedAlbums())
	before := len(allStoredAlbums(store))
	router := setupRouterWithStore(store)
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodDelete, "/albums/missing", nil)

	router.ServeHTTP(response, request)

	if response.Code != http.StatusNotFound {
		t.Fatalf("expected status %d, got %d", http.StatusNotFound, response.Code)
	}
	if got := len(allStoredAlbums(store)); got != before {
		t.Fatalf("missing delete changed album count from %d to %d", before, got)
	}
}

func TestAlbumRoutesHandleConcurrentRequests(t *testing.T) {
	store := newAlbumStore(seedAlbums())
	router := setupRouterWithStore(store)
	before := len(allStoredAlbums(store))

	const requestCount = 50
	errs := make(chan error, requestCount*2)
	var wg sync.WaitGroup

	for i := 0; i < requestCount; i++ {
		wg.Add(2)

		go func(i int) {
			defer wg.Done()
			body := fmt.Sprintf(
				`{"id":"concurrent-%d","title":"Album %d","artist":"Artist","price":1}`,
				i,
				i,
			)
			response := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPost, "/albums", bytes.NewBufferString(body))
			request.Header.Set("Content-Type", "application/json")

			router.ServeHTTP(response, request)
			if response.Code != http.StatusCreated {
				errs <- fmt.Errorf("POST %d: expected status %d, got %d", i, http.StatusCreated, response.Code)
			}
		}(i)

		go func(i int) {
			defer wg.Done()
			response := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodGet, "/albums", nil)

			router.ServeHTTP(response, request)
			if response.Code != http.StatusOK {
				errs <- fmt.Errorf("GET %d: expected status %d, got %d", i, http.StatusOK, response.Code)
			}
		}(i)
	}

	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}

	if got, want := len(allStoredAlbums(store)), before+requestCount; got != want {
		t.Fatalf("expected %d albums after concurrent creation, got %d", want, got)
	}
}

func TestRoutersUseIndependentStores(t *testing.T) {
	firstStore := newAlbumStore(seedAlbums())
	firstRouter := setupRouterWithStore(firstStore)
	secondStore := newAlbumStore(seedAlbums())
	secondRouter := setupRouterWithStore(secondStore)

	response := httptest.NewRecorder()
	request := httptest.NewRequest(
		http.MethodPost,
		"/albums",
		bytes.NewBufferString(`{"id":"4","title":"Kind of Blue","artist":"Miles Davis","price":29.99}`),
	)
	request.Header.Set("Content-Type", "application/json")
	firstRouter.ServeHTTP(response, request)

	if response.Code != http.StatusCreated {
		t.Fatalf("expected status %d, got %d", http.StatusCreated, response.Code)
	}
	if got := len(allStoredAlbums(firstStore)); got != 4 {
		t.Fatalf("expected first store to contain 4 albums, got %d", got)
	}

	response = httptest.NewRecorder()
	request = httptest.NewRequest(http.MethodGet, "/albums", nil)
	secondRouter.ServeHTTP(response, request)

	var got []album
	if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if want := len(seedAlbums()); len(got) != want {
		t.Fatalf("expected second store to remain at %d albums, got %d", want, len(got))
	}
}
