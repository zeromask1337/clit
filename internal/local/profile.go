// Package local owns account directories and the local Unix socket.
package local

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	"golang.org/x/sys/unix"
)

type Profile struct {
	Name string
	Dir  string
}

type account struct {
	AppID   int    `json:"app_id"`
	AppHash string `json:"app_hash"`
	ID      int64  `json:"user_id"`
}

var validProfile = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,31}$`)

func Open(name string) (Profile, error) {
	if !validProfile.MatchString(name) {
		return Profile{}, errors.New("use a 1–32 character profile name with letters, digits, _ or -")
	}
	root := os.Getenv("CLIT_HOME")
	if root == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return Profile{}, err
		}
		root = filepath.Join(home, ".clit")
	}
	dir, err := filepath.Abs(filepath.Join(root, name))
	if err != nil {
		return Profile{}, err
	}
	p := Profile{name, dir}
	if len(p.socket()) >= 104 {
		return Profile{}, errors.New("profile path too long for a Unix socket, choose a shorter CLIT_HOME")
	}
	return p, nil
}

func (p Profile) socket() string { return filepath.Join(p.Dir, "clit.sock") }
func (p Profile) checkDir() error {
	info, err := os.Lstat(p.Dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return fmt.Errorf("profile %s must be a private directory with mode 0700", p.Name)
	}
	return nil
}

// Lock guards both login and the daemon. A stale socket can only be removed
// after this process has exclusive ownership of gotd's session directory.
func (p Profile) lock() (*os.File, error) {
	if err := os.MkdirAll(p.Dir, 0700); err != nil {
		return nil, err
	}
	if err := p.checkDir(); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(p.Dir, "lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, errors.New("profile busy, stop its daemon before login")
		}
		return nil, err
	}
	return f, nil
}

var errNoLogin = errors.New("profile is not signed in, run clit login")

func (p Profile) load() (account, error) {
	var a account
	if err := p.checkDir(); err != nil {
		if os.IsNotExist(err) {
			return a, errNoLogin
		}
		return a, err
	}
	b, err := os.ReadFile(filepath.Join(p.Dir, "account.json"))
	if os.IsNotExist(err) {
		return a, errNoLogin
	}
	if err != nil {
		return a, err
	}
	if json.Unmarshal(b, &a) != nil || a.ID <= 0 || a.AppID <= 0 || a.AppHash == "" {
		return account{}, errors.New("invalid account configuration")
	}
	return a, nil
}

func (p Profile) save(a account) error {
	f, err := os.CreateTemp(p.Dir, ".account-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(a)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), filepath.Join(p.Dir, "account.json"))
}
