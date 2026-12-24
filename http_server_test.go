package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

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

func TestConfigureGinMode(t *testing.T) {
	previous := gin.Mode()
	t.Cleanup(func() { gin.SetMode(previous) })

	t.Run("defaults to release when unset", func(t *testing.T) {
		t.Setenv(gin.EnvGinMode, "")
		if err := os.Unsetenv(gin.EnvGinMode); err != nil {
			t.Fatal(err)
		}
		gin.SetMode(gin.DebugMode)

		configureGinMode()
		if got := gin.Mode(); got != gin.ReleaseMode {
			t.Fatalf("expected Gin release mode, got %q", got)
		}
	})

	t.Run("preserves explicit debug mode", func(t *testing.T) {
		t.Setenv(gin.EnvGinMode, gin.DebugMode)
		gin.SetMode(gin.DebugMode)

		configureGinMode()
		if got := gin.Mode(); got != gin.DebugMode {
			t.Fatalf("expected Gin debug mode, got %q", got)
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
