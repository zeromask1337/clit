package cli

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"clit/internal/runner"
	"clit/internal/stats"
)

// Never use Telegram filenames or usernames to construct paths. The daemon
// publishes a complete private file with no overwrite. A unique destination
// also lets concurrent one-shot requests safely discard their losing copy.
func (c collector) download(ctx context.Context, f stats.Transfer, e *statsEvent) error {
	relative, err := c.receive(ctx, f, e)
	if err != nil {
		retry := time.Now().Add(max(time.Minute, time.Duration(e.RetryAfter)*time.Second))
		return errors.Join(err, c.db.FinishTransfer(ctx, f, "", retry))
	}
	if err := c.db.FinishTransfer(ctx, f, relative, time.Time{}); err != nil {
		os.Remove(filepath.Join(c.path+".media", relative))
		return err
	}
	e.Step = ""
	return nil
}

func (c collector) receive(ctx context.Context, f stats.Transfer, e *statsEvent) (string, error) {
	e.Step = "prepare archive media"
	root := c.path + ".media"
	chat := strconv.FormatInt(f.Chat, 10)
	for _, dir := range []string{root, filepath.Join(root, chat)} {
		if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
			return "", err
		}
		info, err := os.Lstat(dir)
		if err != nil {
			return "", err
		}
		if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
			return "", errors.New("archive media requires private directories (mode 0700)")
		}
	}
	relative := filepath.Join(chat, fmt.Sprintf("%d-%d-%s", f.PostID, f.MediaID, rand.Text()))
	r := c.request
	r.Op, r.Target, r.Message, r.Output = "stats media", chat, f.PostID, filepath.Join(root, relative)
	r.Archive = &runner.ArchiveQuery{MediaID: f.MediaID}
	res, err := c.read(ctx, e, r)
	if err == nil {
		info, statErr := os.Lstat(r.Output)
		if statErr != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() != f.Size || res.Bytes != f.Size {
			err = errors.New("invalid archive download")
		}
	}
	if err != nil {
		os.Remove(r.Output)
		return "", err
	}
	return relative, nil
}
