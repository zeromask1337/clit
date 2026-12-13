package local

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"clit/internal/runner"
	"github.com/gotd/td/session"
	"github.com/gotd/td/telegram/user"
)

func logoutRequest() runner.Request {
	return runner.Request{Op: "logout", Confirm: true, Limit: 10, Timeout: 2 * time.Second}
}

func logoutFixture(t *testing.T, p Profile) account {
	t.Helper()
	lock, err := p.lock()
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	a := account{123, "fixture", 777}
	if err := p.save(a); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{user.SessionFile, user.UpdatesFile, "keep.txt", ".account-keep", "updates.json.tmpkeep"} {
		if err := os.WriteFile(filepath.Join(p.Dir, name), []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return a
}

func checkLogoutFilesCleared(t *testing.T, p Profile) {
	t.Helper()
	for _, name := range []string{user.SessionFile, user.UpdatesFile, "account.json"} {
		if _, err := os.Lstat(filepath.Join(p.Dir, name)); !os.IsNotExist(err) {
			t.Errorf("%s still present, err %v", name, err)
		}
	}
	for _, name := range []string{"keep.txt", ".account-keep", "updates.json.tmpkeep"} {
		if b, err := os.ReadFile(filepath.Join(p.Dir, name)); err != nil || string(b) != "fixture" {
			t.Errorf("unrelated file %s modified", name)
		}
	}
	if _, err := os.Stat(filepath.Join(p.Dir, "lock")); err != nil {
		t.Fatal("removed the profile lock")
	}
}

type logoutFake struct {
	runner.API
	calls atomic.Int32
}

func (f *logoutFake) Logout(context.Context) (runner.LogoutInfo, error) {
	if f.calls.Add(1) == 1 {
		return runner.LogoutInfo{Remote: "unconfirmed"}, errors.New("connection failed")
	}
	return runner.LogoutInfo{Remote: "revoked"}, nil
}

func TestLogoutDaemonLifecycle(t *testing.T) {
	p := tempProfile(t)
	a := logoutFixture(t, p)
	other, err := Open("other")
	if err != nil {
		t.Fatal(err)
	}
	logoutFixture(t, other)
	lock, err := p.lock()
	if err != nil {
		t.Fatal(err)
	}
	listener, err := p.listen()
	if err != nil {
		lock.Close()
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	daemon, stop := context.WithCancel(ctx)
	fake := new(logoutFake)
	api := accountSession{API: fake, profile: p, signedIn: a, shutdown: func() {
		stop()
		if f, err := p.lock(); err == nil {
			f.Close()
			t.Error("profile lock released before shutdown")
		}
		// Simulate a final update checkpoint as gotd closes.
		if err := os.WriteFile(filepath.Join(p.Dir, user.UpdatesFile), []byte("last write"), 0600); err != nil {
			t.Error(err)
		}
	}}
	s := server{api, new(runner.Events), make(chan struct{}, 1)}
	done := make(chan error, 1)
	go func() {
		err := s.serve(daemon, listener)
		lock.Close()
		done <- err
	}()
	defer func() {
		stop()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()

	r := logoutRequest()
	for _, alter := range []func(*runner.Request){
		func(r *runner.Request) { r.Confirm = false },
		func(r *runner.Request) { r.Op = "v2/logout" },
		func(r *runner.Request) { r.Target = "other" },
		func(r *runner.Request) { r.AccountClearAbout = true },
		func(r *runner.Request) { r.DryRun = true },
	} {
		raw := r
		raw.Op = wirePrefix + r.Op
		alter(&raw)
		conn, err := p.dial(ctx)
		if err != nil {
			t.Fatal(err)
		}
		res, err := exchange(ctx, conn, raw)
		if err != nil || res.OK != raw.DryRun || fake.calls.Load() != 0 {
			t.Fatal(res, err)
		}
	}
	s.busy <- struct{}{}
	busy, err := p.Call(ctx, r)
	<-s.busy
	if err != nil || busy.OK || fake.calls.Load() != 0 {
		t.Fatal(busy, err)
	}
	failed, err := p.Call(ctx, r)
	if err != nil || failed.OK || failed.Logout == nil || failed.Logout.LocalCleared || failed.Logout.Remote != "unconfirmed" {
		t.Fatal(failed, err)
	}
	if st, err := p.Status(ctx); err != nil || !st.Running || st.Account != a.ID {
		t.Fatal(st, err)
	}
	if b, err := os.ReadFile(filepath.Join(p.Dir, user.SessionFile)); err != nil || string(b) != "fixture" {
		t.Fatal("session changed on RPC error")
	}
	res, err := p.Call(ctx, r)
	if err != nil || !res.OK || res.Logout == nil || !res.Logout.LocalCleared || res.Logout.Remote != "revoked" || res.Logout.Profile != p.Name || fake.calls.Load() != 2 {
		t.Fatal(res, err)
	}
	checkLogoutFilesCleared(t, p)
	if _, err := os.Stat(p.socket()); !os.IsNotExist(err) {
		t.Fatal("daemon socket still present")
	}
	if next, err := p.lock(); err != nil {
		t.Fatal("daemon still holds session lock")
	} else {
		next.Close()
	}
	if st, err := other.Status(ctx); err != nil || st.Account != a.ID {
		t.Fatal("other profile changed", st, err)
	}
}

func TestLogoutStoppedAndStale(t *testing.T) {
	p := tempProfile(t)
	r := logoutRequest()
	r.DryRun, r.Confirm = true, false
	if res, err := p.Call(t.Context(), r); err != nil || !res.OK || !strings.Contains(res.Preview, p.Name) {
		t.Fatal(res, err)
	}
	r.DryRun = false
	if _, err := p.Call(t.Context(), r); err == nil || !strings.Contains(err.Error(), "--confirm") {
		t.Fatal(err)
	}
	if _, err := os.Stat(p.Dir); !os.IsNotExist(err) {
		t.Fatal("dry run or unconfirmed logout created a profile")
	}
	r.Confirm = true
	if _, err := p.Call(t.Context(), r); !errors.Is(err, errNoLogin) {
		t.Fatal(err)
	}
	a := logoutFixture(t, p)
	lock, err := p.lock()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Call(t.Context(), r); err == nil {
		t.Fatal("bypassed busy profile")
	}
	lock.Close()
	// A corrupt key cannot prove revocation. No connection should be made.
	res, err := p.Call(t.Context(), r)
	if err != nil || res.OK || strings.Contains(res.Error, "fixture") || res.Logout == nil || res.Logout.LocalCleared {
		t.Fatal(res, err)
	}
	path := filepath.Join(p.Dir, user.SessionFile)
	loader := session.Loader{Storage: &session.FileStorage{Path: path}}
	if err := loader.Save(t.Context(), &session.Data{UserID: 999, AuthKey: make([]byte, 256), AuthKeyID: make([]byte, 8)}); err != nil {
		t.Fatal(err)
	}
	if res, err := p.Call(t.Context(), r); err != nil || res.OK || !strings.Contains(res.Error, "match") {
		t.Fatal(res, err)
	}
	if got, err := p.load(); err != nil || got != a {
		t.Fatal("cleared another account's login")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	listener, err := p.listen()
	if err != nil {
		t.Fatal(err)
	}
	listener.(*net.UnixListener).SetUnlinkOnClose(false)
	listener.Close()
	res, err = p.Call(t.Context(), r)
	if err != nil || !res.OK || res.Logout == nil || !res.Logout.LocalCleared || res.Logout.Remote != "session_missing" {
		t.Fatal(res, err)
	}
	checkLogoutFilesCleared(t, p)
	if _, err := os.Lstat(p.socket()); !os.IsNotExist(err) {
		t.Fatal("stale socket survived cleanup")
	}
}

func TestLogoutUnsafeFiles(t *testing.T) {
	for _, name := range []string{"symlink", "hardlink", "directory", "exposed", "socket", "lock", "account"} {
		t.Run(name, func(t *testing.T) {
			p := tempProfile(t)
			logoutFixture(t, p)
			victim := filepath.Join(p.Dir, "keep.txt")
			path := filepath.Join(p.Dir, user.UpdatesFile)
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			var err error
			switch name {
			case "symlink":
				err = os.Symlink(victim, path)
			case "hardlink":
				err = os.Link(victim, path)
			case "directory":
				err = os.Mkdir(path, 0700)
			case "exposed":
				err = os.Chmod(filepath.Join(p.Dir, user.SessionFile), 0644)
			case "socket":
				err = os.Symlink(victim, p.socket())
			case "lock":
				err = os.Chmod(filepath.Join(p.Dir, "lock"), 0666)
			case "account":
				err = os.Chmod(filepath.Join(p.Dir, "account.json"), 0644)
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := p.Call(t.Context(), logoutRequest()); err == nil || !strings.Contains(err.Error(), "unsafe") {
				t.Fatal(err)
			}
			for _, name := range []string{"keep.txt", "account.json", user.SessionFile} {
				if _, err := os.Stat(filepath.Join(p.Dir, name)); err != nil {
					t.Fatal("unsafe logout removed", name)
				}
			}
		})
	}
}

func TestLogoutSavedSessionStartup(t *testing.T) {
	for _, tc := range []struct {
		name, remote string
		startErr     error
	}{
		{"revoked", "already_unauthorized", user.ErrNotAuthorized},
		{"network", "unconfirmed", errors.New("do not print")},
		{"mismatch", "unconfirmed", user.ErrSessionMismatch},
		{"active", "revoked", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := tempProfile(t)
			a := logoutFixture(t, p)
			lock, err := p.lock()
			if err != nil {
				t.Fatal(err)
			}
			defer lock.Close()
			path := filepath.Join(p.Dir, user.SessionFile)
			loader := session.Loader{Storage: &session.FileStorage{Path: path}}
			if err := loader.Save(t.Context(), &session.Data{UserID: a.ID, AuthKey: make([]byte, 256), AuthKeyID: make([]byte, 8)}); err != nil {
				t.Fatal(err)
			}
			fake := new(logoutFake)
			fake.calls.Store(1)
			called, closed := false, false
			api := accountSession{profile: p, connect: func(ctx context.Context, got account, opt user.Options) (runner.API, func(), error) {
				called = true
				if got != a || opt.Auth != nil || opt.Dir != "" || opt.UserID != a.ID {
					t.Fatal("startup attempted sign-in or used the wrong account")
				}
				if _, ok := opt.Client.SessionStorage.(*session.StorageMemory); !ok {
					t.Fatal("logout must isolate session writes")
				}
				if err := opt.Client.SessionStorage.StoreSession(ctx, nil); err != nil {
					t.Fatal(err)
				}
				return fake, func() {
					closed = true
					if _, err := os.Stat(path); err != nil {
						t.Fatal("session removed before close")
					}
				}, tc.startErr
			}}
			res := runner.Execute(t.Context(), api, nil, logoutRequest())
			if !called || closed != (tc.startErr == nil) || res.Logout == nil || res.Logout.Remote != tc.remote ||
				res.OK != (tc.remote != "unconfirmed") || res.OK != res.Logout.LocalCleared || strings.Contains(res.Error, "do not print") {
				t.Fatal(res)
			}
			if res.OK {
				checkLogoutFilesCleared(t, p)
			} else if data, err := loader.Load(t.Context()); err != nil || data.UserID != a.ID {
				t.Fatal("overwrote the saved session on an uncertain failure")
			}
		})
	}
}

func TestLogoutRechecksAfterShutdown(t *testing.T) {
	p := tempProfile(t)
	a := logoutFixture(t, p)
	lock, err := p.lock()
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	fake := new(logoutFake)
	fake.calls.Store(1)
	api := accountSession{API: fake, profile: p, signedIn: a, shutdown: func() {
		if err := os.Chmod(filepath.Join(p.Dir, user.UpdatesFile), 0644); err != nil {
			t.Fatal(err)
		}
	}}
	res := runner.Execute(t.Context(), api, nil, logoutRequest())
	if res.OK || res.Logout == nil || res.Logout.Remote != "revoked" || res.Logout.LocalCleared {
		t.Fatal(res)
	}
	if _, err := os.Stat(filepath.Join(p.Dir, user.SessionFile)); err != nil {
		t.Fatal("partial cleanup before file checks")
	}
}
