package local

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"clit/internal/runner"
)

func TestForumDaemonValidation(t *testing.T) {
	// Send requests straight to the v3 handler, bypassing Profile.Call and
	// the CLI. There is deliberately no Telegram client behind the server.
	for _, tc := range []struct {
		op              string
		topic           int
		confirm, dryRun bool
		want            string
	}{
		{"forum disable", 0, false, false, "--confirm"},
		{"topic delete", 7, false, false, "--confirm"},
		{"topic delete", 1, true, false, "General"},
		{"topic hide", 7, false, false, "General"},
		{"topic delete", 7, false, true, "topic delete @Forum topic 7"},
	} {
		s := server{busy: make(chan struct{}, 1)}
		client, daemon := net.Pipe()
		ctx, cancel := context.WithCancel(t.Context())
		go s.handle(ctx, daemon, cancel)
		res, err := exchange(ctx, client, runner.Request{
			Op: wirePrefix + tc.op, Target: "@Forum", Topic: tc.topic, Confirm: tc.confirm,
			DryRun: tc.dryRun, Limit: 10, Timeout: time.Second,
		})
		cancel()
		if err != nil || res.OK != tc.dryRun || !strings.Contains(res.Error+res.Preview, tc.want) {
			t.Fatal(tc, res, err)
		}
	}
}
