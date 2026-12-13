package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"testing"
	"time"
)

type failingListener struct {
	addr    net.Addr
	trigger chan struct{}
	err     error
}

func (l *failingListener) Accept() (net.Conn, error) {
	<-l.trigger
	return nil, l.err
}

func (l *failingListener) Close() error {
	select {
	case <-l.trigger:
	default:
		close(l.trigger)
	}
	return nil
}

func (l *failingListener) Addr() net.Addr { return l.addr }

func TestServeBindingsShutsDownSiblingsBeforeReturningOnListenerError(t *testing.T) {
	siblingLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer siblingLn.Close()

	inHandler := make(chan struct{})
	releaseHandler := make(chan struct{})
	siblingSrv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			close(inHandler)
			<-releaseHandler
			w.WriteHeader(http.StatusOK)
		}),
	}

	listenerErr := errors.New("synthetic listener failure")
	failingLn := &failingListener{
		addr:    siblingLn.Addr(),
		trigger: make(chan struct{}),
		err:     listenerErr,
	}
	failingSrv := &http.Server{Handler: http.NotFoundHandler()}

	serveDone := make(chan error, 1)
	go func() {
		serveDone <- serveBindings(context.Background(), []serverBinding{
			{server: failingSrv, listener: failingLn},
			{server: siblingSrv, listener: siblingLn},
		}, nil, nil, 5*time.Second)
	}()

	reqDone := make(chan int, 1)
	reqErr := make(chan error, 1)
	go func() {
		resp, err := http.Get("http://" + siblingLn.Addr().String() + "/slow")
		if err != nil {
			reqErr <- err
			return
		}
		defer resp.Body.Close()
		reqDone <- resp.StatusCode
	}()

	select {
	case <-inHandler:
	case err := <-reqErr:
		t.Fatalf("sibling request failed before reaching handler: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for sibling request to enter handler")
	}

	close(failingLn.trigger)

	select {
	case err := <-serveDone:
		t.Fatalf("serveBindings returned while sibling request was still in flight: %v", err)
	case <-time.After(150 * time.Millisecond):
	}

	close(releaseHandler)

	select {
	case code := <-reqDone:
		if code != http.StatusOK {
			t.Fatalf("sibling response status = %d, want 200", code)
		}
	case err := <-reqErr:
		t.Fatalf("sibling request failed during graceful shutdown: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for sibling request to complete")
	}

	select {
	case err := <-serveDone:
		if !errors.Is(err, listenerErr) {
			t.Fatalf("serveBindings error = %v, want %v", err, listenerErr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for serveBindings to return")
	}
}
