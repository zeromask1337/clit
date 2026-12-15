package cli

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"syscall"
	"time"

	"clit/internal/runner"
	"clit/internal/stats"
	"golang.org/x/sys/unix"
)

// Never use Telegram filenames or usernames to construct paths. Each call
// publishes a small file or checkpoints one range of a larger transfer.
func (c collector) download(ctx context.Context, f stats.Transfer, e *statsEvent) error {
	e.Step = "prepare archive media"
	root := c.path + ".media"
	chat := strconv.FormatInt(f.Chat, 10)
	token := f.PartID
	if token == "" {
		token = rand.Text()
	}
	var err error
	if !partToken.MatchString(token) || (f.Received == 0) != (f.PartID == "") || f.Received%runner.ArchivePartSize != 0 {
		err = errors.New("invalid archive checkpoint")
	} else {
		err = mediaDirs(root, chat, true)
	}
	if err == nil {
		relative := filepath.Join(chat, fmt.Sprintf("%d-%d-%s", f.PostID, f.MediaID, token))
		if f.Size > runner.ArchivePartSize {
			err = c.receivePart(ctx, f, e, relative, token)
		} else {
			err = c.receive(ctx, f, e, filepath.Join(root, relative))
			if err == nil {
				err = c.publish(ctx, f, e, relative)
			}
		}
	}
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, stats.ErrChanged) {
			return err
		}
		retry := time.Now().Add(max(time.Minute, time.Duration(e.RetryAfter)*time.Second))
		return errors.Join(err, c.db.FinishTransfer(ctx, f, "", retry))
	}
	e.Step = ""
	if f.PartID != "" && (e.Bytes == f.Size || e.Bytes == 0) {
		return c.cleanParts(ctx)
	}
	return nil
}

func (c collector) publish(ctx context.Context, f stats.Transfer, e *statsEvent, relative string) error {
	if err := c.db.FinishTransfer(ctx, f, relative, time.Time{}); err != nil {
		os.Remove(filepath.Join(c.path+".media", relative))
		return err
	}
	e.Files++
	return nil
}

func mediaDirs(root, chat string, create bool) error {
	for _, dir := range []string{root, filepath.Join(root, chat)} {
		if create {
			if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
				return err
			}
		}
		info, err := os.Lstat(dir)
		if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
			return errors.New("archive media requires private directories (mode 0700)")
		}
	}
	return nil
}

func (c collector) receive(ctx context.Context, f stats.Transfer, e *statsEvent, dest string) error {
	r := c.request
	r.Op, r.Target, r.Message, r.Output = "stats media", strconv.FormatInt(f.Chat, 10), f.PostID, dest
	r.Archive = &runner.ArchiveQuery{MediaID: f.MediaID}
	res, err := c.read(ctx, e, r)
	if err == nil {
		info, statErr := os.Lstat(dest)
		if statErr != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() != f.Size || res.Bytes != f.Size {
			err = errors.New("invalid archive download")
		}
	}
	if err != nil {
		os.Remove(dest)
		return err
	}
	e.Bytes, e.FileSize = f.Size, f.Size
	return nil
}

// SQLite is not a trusted source of paths. Only ever reopen or discard a
// staging file named with a locally generated random token.
var partToken = regexp.MustCompile(`^[A-Z2-7]{26,64}$`)

func (c collector) cleanParts(ctx context.Context) error {
	return c.db.CleanParts(ctx, func(id int64, token string) error {
		if !partToken.MatchString(token) {
			return errors.New("invalid archive staging token")
		}
		root, chat := c.path+".media", strconv.FormatInt(id, 10)
		err := mediaDirs(root, chat, false)
		if err == nil {
			err = os.Remove(filepath.Join(root, chat, "."+token+".part"))
		}
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	})
}

func (c collector) receivePart(ctx context.Context, f stats.Transfer, e *statsEvent, relative, token string) error {
	e.Bytes, e.FileSize = f.Received, f.Size
	flags := os.O_WRONLY | unix.O_NOFOLLOW | unix.O_NONBLOCK
	if f.PartID == "" {
		flags |= os.O_CREATE | os.O_EXCL
	}
	dest := filepath.Join(c.path+".media", relative)
	path := filepath.Join(filepath.Dir(dest), "."+token+".part")
	file, err := os.OpenFile(path, flags, 0600)
	if errors.Is(err, os.ErrNotExist) && f.PartID != "" {
		e.Bytes = 0
		return c.db.Checkpoint(ctx, f, "", 0)
	}
	if err != nil {
		return err
	}
	defer file.Close()
	keep := f.PartID != ""
	defer func() {
		if !keep {
			os.Remove(path)
		}
	}()
	if err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		if errors.Is(err, unix.EWOULDBLOCK) {
			return stats.ErrChanged
		}
		return err
	}
	if err := c.db.CheckTransfer(ctx, f); err != nil {
		return err
	}
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return errors.New("expected a private regular archive part")
	}
	if links := info.Sys().(*syscall.Stat_t).Nlink; links != 1 {
		// A crash can leave a completed hard link before the database
		// commit. Only undo our own link, with the checkpoint still live.
		other, err := os.Lstat(dest)
		if links != 2 || err != nil || !os.SameFile(info, other) || info.Size() != f.Size {
			return errors.New("unexpected archive staging link")
		}
		if err := os.Remove(dest); err != nil {
			return err
		}
	}
	if info.Size() < f.Received {
		// The staging file was truncated or lost. Never fill a missing
		// prefix with zeros or publish it as a valid download.
		e.Bytes = 0
		return c.db.Checkpoint(ctx, f, "", 0)
	}
	if info.Size() > f.Received {
		// Interrupted between the disk write and SQLite commit.
		if err := file.Truncate(f.Received); err != nil {
			return err
		}
	}
	r := c.request
	r.Op, r.Target, r.Message = "stats part", strconv.FormatInt(f.Chat, 10), f.PostID
	r.Archive = &runner.ArchiveQuery{MediaID: f.MediaID, Size: f.Size, Offset: f.Received}
	res, err := c.read(ctx, e, r)
	if err != nil {
		return err
	}
	n := min(int64(runner.ArchivePartSize), f.Size-f.Received)
	if int64(len(res.Part)) != n {
		return errors.New("incomplete archive range")
	}
	if _, err := file.WriteAt(res.Part, f.Received); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if f.Received+n == f.Size {
		if err := os.Link(path, dest); err != nil {
			return err
		}
		if err := c.publish(ctx, f, e, relative); err != nil {
			return err
		}
	} else if err := c.db.Checkpoint(ctx, f, token, f.Received+n); err != nil {
		return err
	}
	e.Bytes += n
	keep = true
	return nil
}
