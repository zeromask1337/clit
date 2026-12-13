package local

import (
	"context"
	"encoding/json"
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

func (m mockAPI) Dialogs(ctx context.Context, limit int) ([]runner.Peer, error) {
	if limit == 9 {
		close(m.entered)
		<-ctx.Done()
		close(m.canceled)
		return nil, ctx.Err()
	}
	return []runner.Peer{{Name: "QA", ID: 42, Kind: "bot", Hash: 876543}}, nil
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
	// A raw IPC client cannot bypass the preview gate.
	c, err := p.dial(ctx)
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
	if err = json.NewEncoder(c).Encode(r); err != nil {
		t.Fatal(err)
	}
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
