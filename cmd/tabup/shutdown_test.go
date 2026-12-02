package main

import (
	"context"
	"io"
	"log"
	"net"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ulzuhan/tabup/internal/httpapi"
)

// Shutdown, tested for real and in milliseconds: what matters is not that the
// process ends, but that the database is closed only after every handler has
// returned, and that all of it fits in the budget.

type tracked struct {
	n       atomic.Int64
	handler http.Handler
}

func (t *tracked) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	t.n.Add(1)
	defer t.n.Add(-1)
	t.handler.ServeHTTP(w, r)
}

func (t *tracked) InFlight() int64 { return t.n.Load() }

func (t *tracked) WaitIdle(timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for t.n.Load() != 0 {
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(time.Millisecond)
	}
	return true
}

type rig struct {
	srv        *http.Server
	api        *tracked
	url        string
	cancelBase context.CancelFunc
	started    chan struct{}
	finished   atomic.Int64 // UnixNano when the slow handler returned
}

func newRig(t *testing.T, slow func(r *http.Request)) *rig {
	t.Helper()
	g := &rig{started: make(chan struct{}, 1)}
	mux := http.NewServeMux()
	mux.HandleFunc("/slow", func(w http.ResponseWriter, r *http.Request) {
		g.started <- struct{}{}
		slow(r)
		g.finished.Store(time.Now().UnixNano())
		w.WriteHeader(http.StatusOK)
	})
	g.api = &tracked{handler: mux}
	base, cancel := context.WithCancel(context.Background())
	g.cancelBase = cancel
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	g.srv = &http.Server{
		Handler:     g.api,
		BaseContext: func(net.Listener) context.Context { return base },
		ErrorLog:    log.New(io.Discard, "", 0),
	}
	go g.srv.Serve(l)
	g.url = "http://" + l.Addr().String()
	return g
}

func (g *rig) stop(b Budget) (closedAt time.Time, took time.Duration) {
	start := time.Now()
	tasks, stopTasks := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { <-tasks.Done(); close(done) }()
	shutdown(g.srv, g.api, g.cancelBase, stopTasks, httpapi.Background(done), func() error {
		closedAt = time.Now()
		return nil
	}, b)
	return closedAt, time.Since(start)
}

func TestShutdownWaitsForARequestThatFinishes(t *testing.T) {
	g := newRig(t, func(*http.Request) { time.Sleep(150 * time.Millisecond) })
	status := make(chan int, 1)
	go func() {
		res, err := http.Get(g.url + "/slow")
		if err != nil {
			status <- 0
			return
		}
		res.Body.Close()
		status <- res.StatusCode
	}()
	<-g.started
	closedAt, took := g.stop(Budget{Total: 2 * time.Second, Grace: time.Second, Handlers: 500 * time.Millisecond, Tasks: 100 * time.Millisecond})
	if s := <-status; s != http.StatusOK {
		t.Fatalf("the request in flight got %d, want 200", s)
	}
	if closedAt.UnixNano() < g.finished.Load() {
		t.Fatal("the database closed before the handler returned")
	}
	if took > 2*time.Second {
		t.Fatalf("took %s", took)
	}
}

func TestShutdownCancelsARequestThatWouldNot(t *testing.T) {
	g := newRig(t, func(r *http.Request) { <-r.Context().Done() })
	go func() {
		if res, err := http.Get(g.url + "/slow"); err == nil {
			res.Body.Close()
		}
	}()
	<-g.started
	b := Budget{Total: 800 * time.Millisecond, Grace: 200 * time.Millisecond, Handlers: 200 * time.Millisecond, Tasks: 100 * time.Millisecond}
	closedAt, took := g.stop(b)
	if g.finished.Load() == 0 {
		t.Fatal("the blocked handler never returned")
	}
	if closedAt.UnixNano() < g.finished.Load() {
		t.Fatal("the database closed before the handler returned")
	}
	if took > b.Total+200*time.Millisecond {
		t.Fatalf("took %s, budget %s", took, b.Total)
	}
}
