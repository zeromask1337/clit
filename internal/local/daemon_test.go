package local

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"clit/internal/runner"
)

func tempProfile(t *testing.T) Profile {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "clit-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	t.Setenv("CLIT_HOME", dir)
	p, err := Open("qa")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestProfilePrivacyAndLock(t *testing.T) {
	p := tempProfile(t)
	for _, name := range []string{"", "..", "../../foo", "a/b", "a.b", "-test"} {
		if _, err := Open(name); err == nil {
			t.Errorf("accepted profile %q", name)
		}
	}
	lock, err := p.lock()
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if _, err = p.lock(); err == nil {
		t.Fatal("acquired lock twice")
	}
	a := account{12345, "secret", 777}
	if err = p.save(a); err != nil {
		t.Fatal(err)
	}
	if got, err := p.load(); err != nil || got != a {
		t.Fatal(err)
	}
	file := filepath.Join(p.Dir, "account.json")
	if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("account is not private")
	}
	other, _ := Open("another")
	if st, err := other.Status(t.Context()); err != nil || st.Account != 0 || st.Running {
		t.Fatal(st, err)
	}
	if err = os.WriteFile(p.socket(), []byte("preserve"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := p.listen(); err == nil {
		t.Fatal("removed an unrelated file")
	}
	if err = os.Chmod(p.Dir, 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := p.load(); err == nil {
		t.Fatal("read an exposed profile")
	}
}

type mockAPI struct {
	runner.API
	entered  chan struct{}
	canceled chan struct{}
}

func (m mockAPI) ListDialogs(ctx context.Context, q runner.DialogQuery) ([]runner.Peer, string, error) {
	if q.Limit == 9 {
		close(m.entered)
		<-ctx.Done()
		close(m.canceled)
		return nil, "", ctx.Err()
	}
	return []runner.Peer{{Name: "QA", ID: 42, Kind: "bot", Hash: 876543}}, "", nil
}

func TestLiveUnixSocket(t *testing.T) {
	p := tempProfile(t)
	lock, err := p.lock()
	if err != nil {
		t.Fatal(err)
	}
	if err = p.save(account{123, "fake", 777}); err != nil {
		t.Fatal(err)
	}
	listener, err := p.listen()
	if err != nil {
		t.Fatal(err)
	}
	api := mockAPI{entered: make(chan struct{}), canceled: make(chan struct{})}
	s := server{api, new(runner.Events), make(chan struct{}, 1)}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	finished := make(chan error, 1)
	go func() {
		err := s.serve(ctx, listener)
		lock.Close()
		finished <- err
	}()
	st, err := p.Status(ctx)
	if err != nil || !st.Running || st.Account != 777 {
		t.Fatal(st, err)
	}
	r := runner.Request{Op: "dialogs", Limit: 1, Timeout: 2 * time.Second}
	result, err := p.Call(ctx, r)
	if err != nil || !result.OK || len(result.Dialogs) != 1 || result.Dialogs[0].Hash != 0 {
		t.Fatal(result, err)
	}
	c, err := p.dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	stale := r
	stale.Op = "v2/dialogs"
	rejected, err := exchange(ctx, c, stale)
	if err != nil || rejected.OK || !strings.Contains(rejected.Error, "incompatible daemon") {
		t.Fatalf("old client accepted: %+v %v", rejected, err)
	}
	// A raw IPC client cannot bypass the preview gate.
	c, err = p.dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	preview, err := exchange(ctx, c, runner.Request{Op: "send", Target: "@ExampleBot", Text: "test", DryRun: true, Limit: 1, Timeout: time.Second})
	if err != nil || !preview.OK || preview.Preview == "" {
		t.Fatal(preview, err)
	}
	// Start a request then disconnect while it is in flight.
	c, err = p.dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	r.Limit = 9
	r.Op = wirePrefix + r.Op
	if err = json.NewEncoder(c).Encode(r); err != nil {
		t.Fatal(err)
	}
	r.Op = "dialogs"
	select {
	case <-api.entered:
	case <-ctx.Done():
		t.Fatal("operation stalled")
	}
	busy, err := p.Call(ctx, r)
	if err != nil || busy.OK || !strings.Contains(busy.Error, "another operation") {
		t.Fatal(busy, err)
	}
	c.Close()
	select {
	case <-api.canceled:
	case <-ctx.Done():
		t.Fatal("abandoned test did not cancel")
	}
	if err = p.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if err = <-finished; err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(p.socket()); !os.IsNotExist(err) {
		t.Fatal("stale socket")
	}
	st, err = p.Status(ctx)
	if err != nil || st.Running || st.Account != 777 {
		t.Fatal(st, err)
	}
}

type listeningAPI struct {
	runner.API
	bus   *runner.Events
	ready chan struct{}
}

func (l listeningAPI) Resolve(_ context.Context, target string) (runner.Peer, error) {
	if target == "@Alice" {
		return runner.Peer{Kind: "user", ID: 77}, nil
	}
	return runner.Peer{Kind: "supergroup", ID: -1000000000050}, nil
}

func (l listeningAPI) History(_ context.Context, chat runner.Peer, limit int) ([]runner.Message, error) {
	close(l.ready)
	return []runner.Message{{ID: 7, Chat: chat.ID}}, nil
}

func (l listeningAPI) Post(_ context.Context, chat runner.Peer, post runner.Post) (int, error) {
	good := runner.Message{Chat: chat.ID, ID: 9, From: 77, Text: "ready", Topic: 12}
	for _, change := range []func(*runner.Message){
		func(m *runner.Message) { m.From = 55 }, func(m *runner.Message) { m.ID = 6 },
		func(m *runner.Message) { m.Out = true }, func(m *runner.Message) { m.Chat = 55 },
		func(m *runner.Message) { m.Topic = 13 }, func(m *runner.Message) { m.Text = "other" },
	} {
		m := good
		change(&m)
		l.bus.Publish(m)
	}
	good.ID = 10
	l.bus.Publish(good)
	return 8, nil
}

func TestWaitDoesNotBlockSending(t *testing.T) {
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
	api := listeningAPI{bus: new(runner.Events), ready: make(chan struct{})}
	s := server{api, api.bus, make(chan struct{}, 1)}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	stopped := make(chan error, 1)
	go func() { stopped <- s.serve(ctx, listener) }()
	defer func() {
		cancel()
		if err := <-stopped; err != nil {
			t.Error(err)
		}
	}()
	r := runner.Request{Op: "wait", Target: "@Forum", From: "@Alice", Expect: "ready", Topic: 12, Timeout: 3 * time.Second, Limit: 1}
	type response struct {
		result runner.Result
		err    error
	}
	done := make(chan response, 1)
	go func() {
		res, err := p.Call(ctx, r)
		done <- response{res, err}
	}()
	select {
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	case <-api.ready:
	}
	sent, err := p.Call(ctx, runner.Request{Op: "message send", Target: "@Forum", Text: "go", Timeout: time.Second, Limit: 1})
	if err != nil || !sent.OK || sent.Sent != 8 {
		t.Fatal(sent, err)
	}
	resp := <-done
	if resp.err != nil || !resp.result.OK || resp.result.Message == nil || resp.result.Message.ID != 10 {
		t.Fatal(resp)
	}
}

func TestTrailingWhitespaceDoesNotCancelRequest(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	api := mockAPI{entered: make(chan struct{}), canceled: make(chan struct{})}
	s := server{api: api, events: new(runner.Events), busy: make(chan struct{}, 1)}
	client, daemon := net.Pipe()
	defer client.Close()
	client.SetDeadline(time.Now().Add(2 * time.Second))
	go s.handle(ctx, daemon, cancel)
	request, err := json.Marshal(runner.Request{Op: wirePrefix + "dialogs", Limit: 9, Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Write(request); err != nil {
		t.Fatal(err)
	}
	select {
	case <-api.entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	// net.Pipe only completes a write after the peer has read all bytes.
	// Force the JSON line terminator to arrive after the initial decode.
	if _, err := client.Write([]byte("\r\n")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-api.canceled:
		t.Fatal("canceled while the client was still connected")
	default:
	}
	client.Close()
	select {
	case <-api.canceled:
	case <-ctx.Done():
		t.Fatal("disconnect did not cancel the operation")
	}
}
