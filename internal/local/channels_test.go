package local

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"clit/internal/runner"
)

type channelWireAPI struct {
	runner.API
}

func (channelWireAPI) CreateChannel(_ context.Context, title, about string, supergroup bool) (int64, error) {
	if title != "Club" || about != "News" || supergroup {
		return 0, errors.New("wrong channel fields on the wire")
	}
	return -1000000000091, nil
}

func TestChannelIPC(t *testing.T) {
	s := server{api: channelWireAPI{}, busy: make(chan struct{}, 1)}
	client, daemon := net.Pipe()
	go s.handle(t.Context(), daemon, func() {})
	r := runner.Request{Op: wirePrefix + "channel create", Title: "Club", Timeout: time.Second, Limit: 10}
	r.ChannelAbout = "News"
	res, err := exchange(t.Context(), client, r)
	if err != nil || !res.OK || res.Chat != -1000000000091 || res.Action != "channel create" {
		t.Fatal(res, err)
	}
}

func TestChannelIPCRequiresConfirmation(t *testing.T) {
	s := server{busy: make(chan struct{}, 1)}
	client, daemon := net.Pipe()
	go s.handle(t.Context(), daemon, func() {})
	r := runner.Request{Op: wirePrefix + "channel username", Target: "@ClubNews", Remove: true, Timeout: time.Second, Limit: 10}
	res, err := exchange(t.Context(), client, r)
	if err != nil || res.OK || !strings.Contains(res.Error, "--confirm") {
		t.Fatal(res, err)
	}
}
