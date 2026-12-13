package local

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"clit/internal/runner"
)

type liveAPI struct{ listeningAPI }

func (a liveAPI) Resolve(ctx context.Context, target string) (runner.Peer, error) {
	p, err := a.listeningAPI.Resolve(ctx, target)
	p.Forum = p.Kind == "supergroup"
	return p, err
}

func TestWatchOverUnixSocket(t *testing.T) {
	p := tempProfile(t)
	lock, err := p.lock()
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	listener, err := p.listen()
	if err != nil {
		t.Fatal(err)
	}
	api := liveAPI{listeningAPI{bus: new(runner.Events)}}
	s := server{api: api, events: api.bus, busy: make(chan struct{}, 1)}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	stopped := make(chan error, 1)
	go func() { stopped <- s.serve(ctx, listener) }()
	defer func() {
		cancel()
		if err := <-stopped; err != nil {
			t.Error(err)
		}
	}()
	r := runner.Request{Op: "watch", Target: "@Forum", From: "@Alice", Expect: "ready", Topic: 12, After: 7, Timeout: time.Second, Limit: 2}
	var events []string
	err = p.Watch(ctx, r, func(frame runner.Result) error {
		events = append(events, frame.Event)
		if frame.Chat != -1000000000050 || !frame.OK || frame.Action != "watch" {
			t.Fatalf("bad event %+v", frame)
		}
		switch frame.Event {
		case "ready":
			// A send during the subscription produces several nonmatching
			// events followed by a matching message and then an edit.
			res, err := p.Call(ctx, runner.Request{Op: "message send", Target: "@Forum", Text: "go", Timeout: time.Second, Limit: 1})
			if err != nil || !res.OK || res.Sent != 8 {
				t.Fatal(res, err)
			}
			api.bus.Publish(runner.Message{Chat: frame.Chat, ID: 10, From: 77, Text: "ready again", Topic: 12, Edited: true})
		case "message", "edit":
			if frame.Message == nil || frame.Message.ID != 10 || frame.Message.Edited != (frame.Event == "edit") {
				t.Fatalf("unexpected event %+v", frame)
			}
		}
		return nil
	})
	if err != nil || !slices.Equal(events, []string{"ready", "message", "edit", "end"}) {
		t.Fatalf("events %v, error %v", events, err)
	}

	r.Limit = 0
	err = p.Watch(ctx, r, func(frame runner.Result) error {
		api.bus.Gap(frame.Chat)
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), "lost updates") {
		t.Fatalf("ignored update gap: %v", err)
	}
	watchCtx, stopWatch := context.WithCancel(ctx)
	defer stopWatch()
	err = p.Watch(watchCtx, r, func(frame runner.Result) error {
		stopWatch()
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("watch did not stop: %v", err)
	}
}
