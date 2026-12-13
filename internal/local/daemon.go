package local

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"clit/internal/mt"
	"clit/internal/runner"
	"github.com/gotd/td/telegram/user"
)

const dialTimeout = 2 * time.Second

// Reject mismatched wire versions before an older daemon can silently
// ignore options that change the meaning of a write.
const wirePrefix = "v3/"

type Status struct {
	OK      bool   `json:"ok"`
	Profile string `json:"profile"`
	Account int64  `json:"account,omitempty"`
	TestApp bool   `json:"test_app,omitempty"`
	Running bool   `json:"running"`
}

func (p Profile) accountStatus(a account) Status {
	return Status{OK: true, Profile: p.Name, Account: a.ID, TestApp: a.AppID == testAppID}
}

type server struct {
	api    runner.API
	events *runner.Events
	busy   chan struct{}
}

func (s *server) handle(parent context.Context, conn net.Conn, stop context.CancelFunc) {
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(dialTimeout))
	var r runner.Request
	enc := json.NewEncoder(conn)
	if err := json.NewDecoder(io.LimitReader(conn, 256<<10)).Decode(&r); err != nil {
		enc.Encode(runner.Result{Error: "invalid daemon request"})
		return
	}
	switch r.Op {
	case "ping":
		enc.Encode(runner.Result{OK: true})
		return
	case "stop":
		enc.Encode(runner.Result{OK: true})
		stop()
		return
	}
	if !strings.HasPrefix(r.Op, wirePrefix) && !r.DryRun {
		enc.Encode(runner.Result{Error: "incompatible daemon, run clit daemon stop for this profile and retry"})
		return
	}
	r.Op = strings.TrimPrefix(r.Op, wirePrefix)
	if err := r.Normalize(); err != nil {
		enc.Encode(runner.Result{Error: err.Error()})
		return
	}
	// Concurrent mutations can make a single reply satisfy two tests. Passive
	// listeners can coexist with a send or another listener on this profile.
	if r.Op != "wait" && r.Op != "watch" {
		select {
		case s.busy <- struct{}{}:
			defer func() { <-s.busy }()
		default:
			enc.Encode(runner.Result{Error: "another operation is running on this profile"})
			return
		}
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	conn.SetDeadline(time.Now().Add(r.Timeout + time.Second))
	// A closed caller must not leave the daemon waiting or issuing more writes.
	// Decode can leave the encoder's trailing newline on the socket. Wait
	// for EOF or a read error before treating the caller as disconnected.
	go func() { io.Copy(io.Discard, conn); cancel() }()
	if r.Op == "watch" && !r.DryRun {
		conn.SetReadDeadline(time.Time{})
		send := func(frame runner.Result) error {
			conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			return enc.Encode(frame)
		}
		if err := runner.Watch(ctx, s.api, s.events, r, send); err != nil && ctx.Err() == nil {
			send(runner.Result{Action: "watch", Error: err.Error()})
		}
		return
	}
	enc.Encode(runner.Execute(ctx, s.api, s.events, r))
}

func (s *server) serve(ctx context.Context, listener net.Listener) error {
	ctx, stop := context.WithCancel(ctx)
	var clients sync.WaitGroup
	defer clients.Wait()
	defer stop()
	go func() { <-ctx.Done(); listener.Close() }()
	for {
		c, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		clients.Go(func() { s.handle(ctx, c, stop) })
	}
}

func (p Profile) listen() (net.Listener, error) {
	if stat, err := os.Lstat(p.socket()); err == nil {
		if stat.Mode()&os.ModeSocket == 0 {
			return nil, errors.New("unexpected file at daemon socket path")
		}
		if err = os.Remove(p.socket()); err != nil {
			return nil, err
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	l, err := net.Listen("unix", p.socket())
	if err != nil {
		return nil, err
	}
	if err = os.Chmod(p.socket(), 0600); err != nil {
		l.Close()
		return nil, err
	}
	return l, nil
}

// Serve keeps the exclusive session lock until both IPC and Telegram stop.
func (p Profile) Serve(ctx context.Context, ready func() error) error {
	lock, err := p.lock()
	if err != nil {
		return err
	}
	defer lock.Close()
	a, err := p.load()
	if err != nil {
		return err
	}
	bus := new(runner.Events)
	startup, cancel := context.WithTimeout(ctx, 25*time.Second)
	u, err := user.Start(startup, a.AppID, a.AppHash, mt.Options(p.Dir, a.ID, bus))
	cancel()
	if err != nil {
		return err
	}
	closeClient := sync.OnceFunc(func() { _ = u.Close() })
	defer closeClient()
	listener, err := p.listen()
	if err != nil {
		return err
	}
	defer listener.Close()
	if err := ready(); err != nil {
		return err
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	go func() {
		select {
		case <-u.Done():
			stop()
		case <-ctx.Done():
		}
	}()
	api := accountSession{API: mt.New(u), profile: p, signedIn: a, shutdown: func() {
		stop()
		closeClient()
	}}
	s := server{api, bus, make(chan struct{}, 1)}
	return s.serve(ctx, listener)
}

func (p Profile) dial(ctx context.Context) (net.Conn, error) {
	dialer := net.Dialer{Timeout: dialTimeout}
	return dialer.DialContext(ctx, "unix", p.socket())
}

func exchange(ctx context.Context, c net.Conn, r runner.Request) (runner.Result, error) {
	defer c.Close()
	cleanup := context.AfterFunc(ctx, func() { c.Close() })
	defer cleanup()
	c.SetDeadline(time.Now().Add(r.Timeout + 2*time.Second))
	var res runner.Result
	if err := json.NewEncoder(c).Encode(r); err != nil {
		return res, err
	}
	if err := json.NewDecoder(c).Decode(&res); err != nil {
		return res, fmt.Errorf("lost daemon response, check the chat before retrying: %w", err)
	}
	return res, nil
}

func (p Profile) Status(ctx context.Context) (Status, error) {
	st := Status{OK: true, Profile: p.Name}
	a, err := p.load()
	if errors.Is(err, errNoLogin) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	st = p.accountStatus(a)
	c, err := p.dial(ctx)
	if err != nil {
		if errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ENOENT) {
			return st, nil
		}
		return st, err
	}
	pong, err := exchange(ctx, c, runner.Request{Op: "ping"})
	st.Running = pong.OK
	return st, err
}

func (p Profile) Stop(ctx context.Context) error {
	st, err := p.Status(ctx)
	if err != nil || !st.Running {
		return err
	}
	c, err := p.dial(ctx)
	if err != nil {
		return err
	}
	if _, err = exchange(ctx, c, runner.Request{Op: "stop"}); err != nil {
		return err
	}
	return p.waitStopped(ctx)
}

func (p Profile) waitStopped(ctx context.Context) error {
	// Wait for the session lock to be released so an immediate restart is safe.
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for {
		if f, e := p.lock(); e == nil {
			f.Close()
			return nil
		}
		select {
		case <-ctx.Done():
			return errors.New("shutdown still in progress")
		case <-time.After(25 * time.Millisecond):
		}
	}
}

// Start waits on a private readiness pipe. Data commands are sent only once.
func (p Profile) Start(ctx context.Context) error {
	st, err := p.Status(ctx)
	if err != nil || st.Running {
		return err
	}
	if st.Account == 0 {
		return errNoLogin
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		return err
	}
	defer reader.Close()
	cmd := exec.Command(exe, "__daemon", p.Name)
	cmd.ExtraFiles = []*os.File{writer}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	err = cmd.Start()
	writer.Close()
	if err != nil {
		return err
	}
	defer cmd.Process.Release()
	reader.SetReadDeadline(time.Now().Add(30 * time.Second))
	cleanup := context.AfterFunc(ctx, func() { reader.Close() })
	defer cleanup()
	var res runner.Result
	if err = json.NewDecoder(reader).Decode(&res); err != nil {
		cmd.Process.Kill()
		return fmt.Errorf("daemon startup failed: %w", err)
	}
	if !res.OK {
		return errors.New(res.Error)
	}
	return nil
}

// Child is the detached entrypoint. fd 3 exists only for startup notification.
func (p Profile) Child(ctx context.Context) error {
	pipe := os.NewFile(3, "ready")
	if pipe == nil {
		return errors.New("missing startup pipe")
	}
	defer pipe.Close()
	notify := json.NewEncoder(pipe)
	started := false
	err := p.Serve(ctx, func() error {
		started = true
		defer pipe.Close()
		return notify.Encode(runner.Result{OK: true})
	})
	if !started && err != nil {
		notify.Encode(runner.Result{Error: err.Error()})
	}
	return err
}

func (p Profile) Call(ctx context.Context, r runner.Request) (runner.Result, error) {
	if err := r.Normalize(); err != nil {
		return runner.Result{}, err
	}
	if r.Op == "logout" {
		return p.callLogout(ctx, r)
	}
	if r.DryRun {
		return runner.Execute(ctx, nil, nil, r), nil
	}
	if r.Op == "watch" {
		return runner.Result{}, errors.New("watch requires a streaming connection")
	}
	c, err := p.connect(ctx)
	if err != nil {
		return runner.Result{}, err
	}
	r.Op = wirePrefix + r.Op
	result, err := exchange(ctx, c, r)
	if err == nil && !result.OK && result.Error == "unknown command" {
		result.Error = "incompatible daemon, run clit daemon stop for this profile and retry"
	}
	return result, err
}

func (p Profile) connect(ctx context.Context) (net.Conn, error) {
	if err := p.checkDir(); err != nil {
		if os.IsNotExist(err) {
			return nil, errNoLogin
		}
		return nil, err
	}
	c, err := p.dial(ctx)
	if err != nil && (errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ENOENT)) {
		if err = p.Start(ctx); err != nil {
			return nil, err
		}
		c, err = p.dial(ctx)
	}
	if err != nil {
		return nil, err
	}
	return c, nil
}
