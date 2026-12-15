package mt

import (
	"context"
	"errors"
	"mime"
	"os"
	"path/filepath"
	"slices"

	"clit/internal/runner"
	"github.com/gotd/td/telegram/uploader"
	"github.com/gotd/td/tg"
)

// Only display metadata crosses the socket. Fetch a fresh file reference for
// each download, after checking the message belongs to the requested chat.
func media(raw tg.MessageMediaClass) (*runner.Media, tg.InputFileLocationClass) {
	switch m := raw.(type) {
	case *tg.MessageMediaPhoto:
		info := &runner.Media{Kind: "photo", MIME: "image/jpeg"}
		photo, ok := m.Photo.(*tg.Photo)
		if !ok || m.TTLSeconds != 0 {
			return info, nil
		}
		var thumb string
		for _, raw := range photo.Sizes {
			var size int
			switch v := raw.(type) {
			case *tg.PhotoSize:
				size = v.Size
			case *tg.PhotoSizeProgressive:
				if len(v.Sizes) > 0 {
					size = slices.Max(v.Sizes)
				}
			}
			if int64(size) > info.Size {
				info.Size, thumb = int64(size), raw.GetType()
			}
		}
		if thumb == "" {
			return info, nil
		}
		return info, &tg.InputPhotoFileLocation{ID: photo.ID, AccessHash: photo.AccessHash, FileReference: photo.FileReference, ThumbSize: thumb}
	case *tg.MessageMediaDocument:
		info := &runner.Media{Kind: "document"}
		doc, ok := m.Document.(*tg.Document)
		if !ok || m.TTLSeconds != 0 {
			return info, nil
		}
		info.Size, info.MIME = doc.Size, doc.MimeType
		for _, attr := range doc.Attributes {
			switch v := attr.(type) {
			case *tg.DocumentAttributeFilename:
				info.Name = v.FileName
			case *tg.DocumentAttributeVideo:
				info.Kind = "video"
			case *tg.DocumentAttributeSticker:
				info.Kind = "sticker"
			case *tg.DocumentAttributeAudio:
				info.Kind = "audio"
				if v.Voice {
					info.Kind = "voice"
				}
			}
		}
		return info, &tg.InputDocumentFileLocation{ID: doc.ID, AccessHash: doc.AccessHash, FileReference: doc.FileReference}
	case *tg.MessageMediaWebPage:
		return &runner.Media{Kind: "webpage"}, nil
	case *tg.MessageMediaPoll:
		return &runner.Media{Kind: "poll"}, nil
	case nil, *tg.MessageMediaEmpty:
		return nil, nil
	default:
		return &runner.Media{Kind: "other"}, nil
	}
}

func (c *Client) upload(ctx context.Context, path string) (*tg.InputMediaUploadedDocument, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return nil, errors.New("upload requires a non-empty regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if opened, err := f.Stat(); err != nil || !os.SameFile(info, opened) {
		return nil, errors.New("upload file changed while opening")
	}
	file, err := uploader.NewUploader(c.api).FromFile(ctx, f)
	if err != nil {
		return nil, err
	}
	mimeType := mime.TypeByExtension(filepath.Ext(path))
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	return &tg.InputMediaUploadedDocument{File: file, MimeType: mimeType, ForceFile: true,
		Attributes: []tg.DocumentAttributeClass{&tg.DocumentAttributeFilename{FileName: info.Name()}}}, nil
}

func (c *Client) Download(ctx context.Context, p runner.Peer, id int, path string) (int64, error) {
	if _, err := os.Lstat(path); err == nil {
		return 0, errors.New("output already exists, choose a new path")
	} else if !os.IsNotExist(err) {
		return 0, err
	}
	raw, err := c.getRaw(ctx, p, id)
	if err != nil {
		return 0, err
	}
	m, ok := raw.(*tg.Message)
	if !ok || m.Noforwards {
		return 0, errors.New("message has no downloadable media or is protected")
	}
	info, location := media(m.Media)
	if location == nil || info.Size <= 0 {
		return 0, errors.New("expected a downloadable photo or document")
	}
	return c.saveDownload(ctx, path, info, location)
}

func (c *Client) saveDownload(ctx context.Context, path string, info *runner.Media, location tg.InputFileLocationClass) (int64, error) {
	// Publish only complete private files. Link fails if the destination has
	// appeared during the transfer, even if it is a dangling symlink.
	f, err := os.CreateTemp(filepath.Dir(path), ".clit-download-*")
	if err != nil {
		return 0, err
	}
	defer os.Remove(f.Name())
	_, err = c.download(location).WithSize(info.Size).Stream(ctx, f)
	stat, statErr := f.Stat()
	closeErr := f.Close()
	if err := errors.Join(err, statErr, closeErr, ctx.Err()); err != nil {
		return 0, err
	}
	if stat.Size() != info.Size {
		return 0, errors.New("download size did not match Telegram metadata")
	}
	if err := os.Link(f.Name(), path); err != nil {
		return 0, err
	}
	return info.Size, nil
}
