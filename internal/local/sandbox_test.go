package local

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"clit/internal/runner"
)

type sandboxWireAPI struct{ runner.API }

func (sandboxWireAPI) Sandbox(_ context.Context, username string, chat int64, create bool) (runner.Sandbox, error) {
	if username != "@ExampleBot" || chat != -73 || create {
		return runner.Sandbox{}, errors.New("wrong sandbox request")
	}
	return runner.Sandbox{Chat: chat, Bot: 42, Verified: true, ReadsAll: true, Commands: []string{"help"}}, nil
}

func TestSandboxInspectIPC(t *testing.T) {
	s := server{api: sandboxWireAPI{}, busy: make(chan struct{}, 1)}
	client, daemon := net.Pipe()
	go s.handle(t.Context(), daemon, func() {})
	r := runner.Request{Op: wirePrefix + "sandbox inspect", Target: "@ExampleBot", Group: "-73", Timeout: time.Second, Limit: 10}
	res, err := exchange(t.Context(), client, r)
	if err != nil || !res.OK || res.Chat != -73 || res.Bot != 42 || res.Action != "sandbox inspect" || res.Sandbox == nil {
		t.Fatal(res, err)
	}
	if info := res.Sandbox; !info.Verified || !info.ReadsAll || len(info.Commands) != 1 || info.Commands[0] != "help" {
		t.Fatal(info)
	}
}
