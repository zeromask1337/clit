package local

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"

	"clit/internal/mt"
	"clit/internal/runner"
	"github.com/gotd/td/session"
	"github.com/gotd/td/telegram/user"
	"golang.org/x/sys/unix"
)

// Both the daemon and the one-shot logout own the exclusive profile lock.
// The daemon supplies its active API and shutdown function. A stopped
// profile can have an expired session that would prevent normal startup.
type accountSession struct {
	runner.API
	profile  Profile
	signedIn account
	shutdown func()
	connect  func(context.Context, account, user.Options) (runner.API, func(), error)
}

func (p Profile) callLogout(ctx context.Context, r runner.Request) (runner.Result, error) {
	if r.DryRun {
		result := runner.Execute(ctx, nil, nil, r)
		result.Preview += " " + p.Name
		return result, nil
	}
	if _, err := p.checkLogoutFiles(); err != nil {
		if os.IsNotExist(err) {
			return runner.Result{}, errNoLogin
		}
		return runner.Result{}, err
	}
	conn, err := p.dial(ctx)
	if err == nil {
		r.Op = wirePrefix + r.Op
		result, err := exchange(ctx, conn, r)
		if err != nil {
			return runner.Result{}, errors.New("lost logout response, check clit status and Telegram Devices before retrying")
		}
		if result.OK {
			if result.Logout == nil || result.Logout.Profile != p.Name || !result.Logout.LocalCleared {
				return runner.Result{}, errors.New("incomplete logout response, check clit status and Telegram Devices")
			}
			if err := p.waitStopped(ctx); err != nil {
				result.OK, result.Error = false, err.Error()
			}
		}
		return result, nil
	}
	if !errors.Is(err, syscall.ECONNREFUSED) && !errors.Is(err, syscall.ENOENT) {
		return runner.Result{}, errors.New("could not reach the profile daemon")
	}
	lock, err := p.lock()
	if err != nil {
		return runner.Result{}, err
	}
	defer lock.Close()
	s := accountSession{profile: p, connect: connectForLogout}
	return runner.Execute(ctx, s, nil, r), nil
}

func (s accountSession) Logout(ctx context.Context) (runner.LogoutInfo, error) {
	p := s.profile
	info := runner.LogoutInfo{Profile: p.Name, Remote: "unconfirmed"}
	hasSession, err := p.checkLogoutFiles()
	if err != nil {
		return info, err
	}
	a, err := p.load()
	if err != nil {
		return info, err
	}
	switch {
	case s.API != nil:
		if a != s.signedIn {
			return info, errors.New("profile changed since the daemon started, refusing logout")
		}
		info, err = s.API.Logout(ctx)
	case hasSession:
		info, err = s.logoutSaved(ctx, a)
	default:
		// Without a stored key we can only forget the remaining local data.
		info.Remote = "session_missing"
	}
	info.Profile = p.Name
	if err != nil {
		return info, err
	}
	if info.Remote != "revoked" && info.Remote != "already_unauthorized" && info.Remote != "session_missing" {
		return info, errors.New("logout unconfirmed, local login retained")
	}
	// Once revoked, finish cleanup even if the caller disconnects. No gotd
	// writer may outlive removal of the state files.
	if s.shutdown != nil {
		s.shutdown()
	}
	if err := p.clearLogoutFiles(a); err != nil {
		return info, err
	}
	info.LocalCleared = true
	return info, nil
}

func connectForLogout(ctx context.Context, a account, opt user.Options) (runner.API, func(), error) {
	u, err := user.Start(ctx, a.AppID, a.AppHash, opt)
	if err != nil {
		return nil, nil, err
	}
	return mt.New(u), func() { _ = u.Close() }, nil
}

func (s accountSession) logoutSaved(ctx context.Context, a account) (runner.LogoutInfo, error) {
	unconfirmed := runner.LogoutInfo{Remote: "unconfirmed"}
	// Open a private in-memory copy. Login attempts, update recovery and
	// transient connection failures must not replace the saved key.
	data, err := os.ReadFile(filepath.Join(s.profile.Dir, user.SessionFile))
	if err != nil {
		return unconfirmed, errors.New("cannot read the saved session")
	}
	store := new(session.StorageMemory)
	if err := store.StoreSession(ctx, data); err != nil {
		return unconfirmed, errors.New("cannot load the saved session")
	}
	saved, err := (&session.Loader{Storage: store}).Load(ctx)
	if err != nil || len(saved.AuthKey) != 256 || len(saved.AuthKeyID) != 8 {
		return unconfirmed, errors.New("invalid session, check Telegram Devices before changing local files")
	}
	if saved.Bot || saved.UserID != 0 && saved.UserID != a.ID {
		return unconfirmed, errors.New("session does not match this profile, refusing logout")
	}
	opt := mt.Options("", a.ID, new(runner.Events))
	opt.Client.SessionStorage = store
	api, closeClient, err := s.connect(ctx, a, opt)
	if mt.StaleSession(err) {
		return runner.LogoutInfo{Remote: "already_unauthorized"}, nil
	}
	if err != nil {
		return unconfirmed, errors.New("cannot verify the saved session, local login retained")
	}
	defer closeClient()
	return api.Logout(ctx)
}

var logoutFiles = [...]string{"clit.sock", user.SessionFile, user.UpdatesFile, "account.json"}

// Inspect the complete allowlist before any RPC, then again before unlink.
// Never read a linked credential or remove a directory or unexpected file.
func (p Profile) checkLogoutFiles() (hasSession bool, err error) {
	if err := p.checkDir(); err != nil {
		return false, err
	}
	for _, name := range append([]string{"lock"}, logoutFiles[:]...) {
		fi, err := os.Lstat(filepath.Join(p.Dir, name))
		if os.IsNotExist(err) {
			if name == "account.json" {
				return false, errNoLogin
			}
			continue
		}
		if err != nil {
			return false, errors.New("cannot check local profile files")
		}
		stat := fi.Sys().(*syscall.Stat_t)
		socket := name == "clit.sock"
		if stat.Uid != uint32(os.Geteuid()) || stat.Nlink != 1 || fi.Mode().Perm()&0077 != 0 ||
			socket && fi.Mode().Type() != os.ModeSocket || !socket && !fi.Mode().IsRegular() {
			return false, errors.New("refusing logout with unsafe profile file " + name)
		}
		if name == "account.json" && fi.Size() > 64<<10 || name == user.SessionFile && fi.Size() > 4<<20 {
			return false, errors.New("oversized profile file " + name)
		}
		if name == user.SessionFile {
			hasSession = fi.Size() > 0
		}
	}
	return hasSession, nil
}

func (p Profile) clearLogoutFiles(expected account) error {
	if _, err := p.checkLogoutFiles(); err != nil {
		return err
	}
	if a, err := p.load(); err != nil || a != expected {
		return errors.New("profile changed during logout, local cleanup skipped")
	}
	// A stopped daemon can have left a stale socket. Remove account.json
	// last so that cleanup can be retried if interrupted.
	for _, name := range logoutFiles {
		if err := unix.Unlink(filepath.Join(p.Dir, name)); err != nil && !errors.Is(err, unix.ENOENT) {
			return errors.New("could not finish logout cleanup of " + name)
		}
	}
	return nil
}
