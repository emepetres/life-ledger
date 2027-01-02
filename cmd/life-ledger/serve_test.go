package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"testing"
	"time"
)

// When the service stops, the requests in progress finish and no more are taken.
func TestServeLetsTheRequestsInProgressFinish(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		stop()
		// Until the server has begun to stop, and so takes no more.
		for {
			c, err := net.Dial("tcp", ln.Addr().String())
			if err != nil {
				break
			}
			_ = c.Close()
			time.Sleep(time.Millisecond)
		}
		_, _ = io.WriteString(w, "finished")
	})}
	served := make(chan error, 1)
	go func() { served <- serve(ctx, srv, ln) }()

	resp, err := http.Get("http://" + ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if body, err := io.ReadAll(resp.Body); err != nil || string(body) != "finished" {
		t.Errorf("the request in progress got %q, %v", body, err)
	}
	if err := <-served; err != nil {
		t.Errorf("serve = %v, want nil", err)
	}
}

func TestServeReportsAServerThatFails(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_ = ln.Close()
	if err := serve(t.Context(), &http.Server{}, ln); err == nil {
		t.Error("serve = nil, want an error")
	}
}
