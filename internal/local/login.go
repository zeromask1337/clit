package local

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"clit/internal/mt"
	"clit/internal/runner"
	"github.com/gotd/td/telegram/auth"
	"github.com/gotd/td/telegram/auth/qrlogin"
	"github.com/gotd/td/telegram/user"
	"github.com/gotd/td/tg"
	"github.com/skip2/go-qrcode"
	"golang.org/x/term"
)

// Telegram's public sample ID also identifies test profiles after a rebuild.
const testAppID = 17349

type LoginOptions struct {
	Phone   bool
	TestApp bool
}

type terminal struct{ tty *os.File }

func (t terminal) read(label string) (string, error) {
	fmt.Fprint(t.tty, label, " (hidden) ")
	b, err := term.ReadPassword(int(t.tty.Fd()))
	fmt.Fprintln(t.tty)
	if err != nil {
		return "", err
	}
	if len(b) == 0 {
		return "", errors.New("empty input")
	}
	return string(b), nil
}

func (t terminal) Password(context.Context) (string, error) {
	return t.read("Two-step verification password")
}

func (t terminal) Phone(context.Context) (string, error) {
	return t.read("Phone including country code")
}

func (t terminal) Code(context.Context, *tg.AuthSentCode) (string, error) {
	return t.read("Telegram login code")
}

func (t terminal) SignUp(context.Context) (auth.UserInfo, error) {
	return auth.UserInfo{}, errors.New("an existing Telegram account is required")
}

func (t terminal) AcceptTermsOfService(context.Context, tg.HelpTermsOfService) error {
	return errors.New("complete signup in Telegram")
}

func (t terminal) show(_ context.Context, token qrlogin.Token) error {
	code, err := qrcode.New(token.URL(), qrcode.Medium)
	if err != nil {
		return err
	}
	fmt.Fprintln(t.tty, "Telegram → Settings → Devices → Link Desktop Device")
	// A fixed white background keeps the quiet zone readable in dark terminals.
	_, err = fmt.Fprint(t.tty, "\033[30;47m", code.ToSmallString(true), "\033[0m")
	return err
}

func (t terminal) app() (account, error) {
	id := os.Getenv("TG_API_ID")
	hash := os.Getenv("TG_API_HASH")
	var err error
	if id == "" || hash == "" {
		fmt.Fprintln(t.tty, "Use your API development credentials from my.telegram.org/apps.")
	}
	if id == "" {
		id, err = t.read("API ID")
		if err != nil {
			return account{}, err
		}
	}
	n, err := strconv.ParseInt(strings.TrimSpace(id), 10, 32)
	if err != nil || n <= 0 {
		return account{}, errors.New("invalid API ID")
	}
	if hash == "" {
		hash, err = t.read("API hash")
		if err != nil {
			return account{}, err
		}
	}
	hash = strings.TrimSpace(hash)
	if hash == "" {
		return account{}, errors.New("empty API hash")
	}
	return account{AppID: int(n), AppHash: hash}, nil
}

func (p Profile) loginAccount(t terminal, testApp bool) (account, error) {
	a, err := p.load()
	if errors.Is(err, errNoLogin) {
		if !testApp {
			return t.app()
		}
		if testAppHash == "" {
			return account{}, errors.New("for local testing, rebuild with go build -tags telegramtest -o bin/clit .")
		}
		return account{AppID: testAppID, AppHash: testAppHash}, nil
	}
	if err == nil && testApp && a.AppID != testAppID {
		return account{}, fmt.Errorf("profile %q already uses a different Telegram app, choose a new --profile for --test-app", p.Name)
	}
	return a, err
}

func (p Profile) Login(ctx context.Context, opts LoginOptions) (Status, error) {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return Status{}, errors.New("login requires an interactive terminal")
	}
	defer tty.Close()
	if !term.IsTerminal(int(tty.Fd())) {
		return Status{}, errors.New("login requires an interactive terminal")
	}
	lock, err := p.lock()
	if err != nil {
		return Status{}, err
	}
	defer lock.Close()
	t := terminal{tty}
	fmt.Fprintf(tty, "App credentials and the Telegram session will be saved locally in %s\n", p.Dir)
	a, err := p.loginAccount(t, opts.TestApp)
	if err != nil {
		return Status{}, err
	}
	if a.AppID == testAppID {
		fmt.Fprintln(tty, "Telegram's limited sample app is for local testing only. This connects to real Telegram. Use a test account.")
	}
	opt := mt.Options(p.Dir, a.ID, new(runner.Events))
	if opts.Phone {
		opt.Auth = user.Phone(t, auth.SendCodeOptions{})
	} else {
		opt.Auth = user.QR(user.QROptions{Show: t.show, Password: t.Password})
	}
	u, err := user.Start(ctx, a.AppID, a.AppHash, opt)
	if err != nil {
		if a.AppID == testAppID && (tg.IsAPIIDPublishedFlood(err) || tg.IsAPIIDInvalid(err)) {
			return Status{}, fmt.Errorf("Telegram rejected its sample app, use your own API credentials with a fresh profile: %w", err)
		}
		return Status{}, err
	}
	defer u.Close()
	a.ID = u.ID()
	if err := p.save(a); err != nil {
		return Status{}, err
	}
	return p.accountStatus(a), nil
}
