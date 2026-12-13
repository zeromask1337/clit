package mt

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"regexp"
	"syscall"

	"clit/internal/runner"
	"github.com/gotd/td/telegram/uploader"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

// Keep paths, references and request bodies out of errors, including errors
// wrapping the upload or update handler. Preserve Telegram's named failures.
var mediaErrorName = regexp.MustCompile(`^[A-Z][A-Z_]{1,63}$`)

func mediaRPCError(err error, failure string) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	if rpc, ok := tgerr.As(err); ok && mediaErrorName.MatchString(rpc.Type) {
		if rpc.IsOneOf("FLOOD_WAIT", "SLOWMODE_WAIT") {
			return fmt.Errorf("%s (%d seconds)", rpc.Type, rpc.Argument)
		}
		return errors.New(rpc.Type)
	}
	return errors.New(failure)
}

// Read a bounded snapshot so the bytes we validate are exactly what we send.
// In particular an invalid last album item must prevent every upload.
func readMediaFile(path string, maxMiB int64) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > maxMiB<<20 {
		return nil, fmt.Errorf("expected a readable, non-empty regular file up to %d MiB", maxMiB)
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, errors.New("cannot open media file")
	}
	defer f.Close()
	if opened, err := f.Stat(); err != nil || !os.SameFile(info, opened) || opened.Size() != info.Size() {
		return nil, errors.New("media file changed while opening")
	}
	data := make([]byte, info.Size())
	if _, err := io.ReadFull(f, data); err != nil {
		return nil, errors.New("cannot read complete media file")
	}
	return data, nil
}

type mediaPhoto struct {
	name string
	data []byte
}

func readMediaPhoto(path string) (mediaPhoto, error) {
	data, err := readMediaFile(path, 10)
	if err != nil {
		return mediaPhoto{}, err
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "jpeg" && format != "png") {
		return mediaPhoto{}, errors.New("expected a JPEG or PNG photo")
	}
	w, h := cfg.Width, cfg.Height
	if w <= 0 || h <= 0 || w > 10000-h || max(w, h) > 20*min(w, h) {
		return mediaPhoto{}, errors.New("photo width plus height must be at most 10000 pixels and aspect ratio at most 20:1")
	}
	// Bound the decoded dimensions before checking the entire image.
	if _, _, err := image.Decode(bytes.NewReader(data)); err != nil {
		return mediaPhoto{}, errors.New("invalid or incomplete photo")
	}
	return mediaPhoto{"photo." + format, data}, nil
}

func (c *Client) uploadNative(ctx context.Context, name string, data []byte) (tg.InputFileClass, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	file, err := uploader.NewUploader(c.api).FromBytes(ctx, name, data)
	if err != nil {
		return nil, mediaRPCError(err, "media upload failed")
	}
	return file, ctx.Err()
}

func (c *Client) checkMediaTopic(ctx context.Context, p runner.Peer, topic int) error {
	if topic == 0 {
		return nil
	}
	return mediaRPCError(c.CheckTopic(ctx, p, topic), "could not verify topic in selected chat")
}

func mediaReplyTo(send runner.MediaSend) *tg.InputReplyToMessage {
	return replyTo(runner.Post{ReplyTo: send.ReplyTo, Topic: send.Topic})
}

func (c *Client) sendNative(ctx context.Context, p runner.Peer, send runner.MediaSend, media tg.InputMediaClass) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	req := &tg.MessagesSendMediaRequest{Peer: input(p), RandomID: randomID(), Media: media, Message: send.Text, Silent: send.Silent}
	if reply := mediaReplyTo(send); reply != nil {
		req.SetReplyTo(reply)
	}
	updates, err := c.api.MessagesSendMedia(ctx, req)
	if err != nil {
		return 0, mediaRPCError(err, "send failed, inspect the chat before retrying")
	}
	id, err := c.sent(ctx, p, req.RandomID, updates)
	return id, mediaRPCError(err, "send could not be confirmed, inspect the chat before retrying")
}

func (c *Client) SendPhoto(ctx context.Context, p runner.Peer, send runner.MediaSend, path string, spoiler bool) (int, error) {
	if err := c.checkMediaTopic(ctx, p, send.Topic); err != nil {
		return 0, err
	}
	photo, err := readMediaPhoto(path)
	if err != nil {
		return 0, err
	}
	file, err := c.uploadNative(ctx, photo.name, photo.data)
	if err != nil {
		return 0, err
	}
	return c.sendNative(ctx, p, send, &tg.InputMediaUploadedPhoto{File: file, Spoiler: spoiler})
}

func (c *Client) SendVoice(ctx context.Context, p runner.Peer, send runner.MediaSend, path string) (int, error) {
	if err := c.checkMediaTopic(ctx, p, send.Topic); err != nil {
		return 0, err
	}
	data, err := readMediaFile(path, 50)
	if err != nil {
		return 0, err
	}
	duration := mediaOpusSeconds(data)
	if duration == 0 {
		return 0, errors.New("expected a complete single-stream Ogg Opus voice recording")
	}
	file, err := c.uploadNative(ctx, "voice.ogg", data)
	if err != nil {
		return 0, err
	}
	return c.sendNative(ctx, p, send, &tg.InputMediaUploadedDocument{
		File: file, MimeType: "audio/ogg",
		Attributes: []tg.DocumentAttributeClass{&tg.DocumentAttributeAudio{Voice: true, Duration: duration}},
	})
}

func (c *Client) SendAlbum(ctx context.Context, p runner.Peer, send runner.MediaSend, paths []string, spoiler bool) ([]int, error) {
	if len(paths) < 2 || len(paths) > 10 {
		return nil, errors.New("media album requires 2–10 files")
	}
	if err := c.checkMediaTopic(ctx, p, send.Topic); err != nil {
		return nil, err
	}
	photos := make([]mediaPhoto, len(paths))
	for i, path := range paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		photo, err := readMediaPhoto(path)
		if err != nil {
			return nil, fmt.Errorf("album item %d: %w", i+1, err)
		}
		photos[i] = photo
	}

	req := &tg.MessagesSendMultiMediaRequest{Peer: input(p), Silent: send.Silent}
	if reply := mediaReplyTo(send); reply != nil {
		req.SetReplyTo(reply)
	}
	for i, photo := range photos {
		file, err := c.uploadNative(ctx, photo.name, photo.data)
		if err != nil {
			return nil, err
		}
		// Resolve each upload to the input photo reference required for albums.
		raw, err := c.api.MessagesUploadMedia(ctx, &tg.MessagesUploadMediaRequest{
			Peer: req.Peer, Media: &tg.InputMediaUploadedPhoto{File: file},
		})
		if err != nil {
			return nil, mediaRPCError(err, "could not prepare album photo")
		}
		uploaded, ok := raw.(*tg.MessageMediaPhoto)
		if !ok {
			return nil, errors.New("Telegram did not return an album photo")
		}
		ref, ok := uploaded.Photo.(*tg.Photo)
		if !ok || ref.ID == 0 {
			return nil, errors.New("Telegram returned an empty album photo")
		}
		req.MultiMedia = append(req.MultiMedia, tg.InputSingleMedia{
			RandomID: randomID(), Media: &tg.InputMediaPhoto{ID: ref.AsInput(), Spoiler: spoiler},
		})
		photos[i].data = nil
	}
	req.MultiMedia[0].Message = send.Text
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	updates, err := c.api.MessagesSendMultiMedia(ctx, req)
	if err != nil {
		return nil, mediaRPCError(err, "album send failed, inspect the chat before retrying")
	}
	ids := albumSentIDs(req.MultiMedia, updates)
	if err := c.apply(ctx, updates); err != nil {
		return ids, mediaRPCError(err, "could not process album updates, inspect the chat before retrying")
	}
	if ids == nil {
		return nil, errors.New("incomplete or ambiguous album acknowledgement, inspect the chat before retrying")
	}
	return ids, nil
}

// Match by random ID, never by position in a batch of unrelated updates.
func albumSentIDs(items []tg.InputSingleMedia, updates tg.UpdatesClass) []int {
	ids := make([]int, len(items))
	for _, raw := range updatesOf(updates) {
		mapping, ok := raw.(*tg.UpdateMessageID)
		if !ok {
			continue
		}
		for i, item := range items {
			if item.RandomID == mapping.RandomID {
				if ids[i] != 0 && ids[i] != mapping.ID {
					return nil
				}
				ids[i] = mapping.ID
			}
		}
	}
	seen := make(map[int]bool)
	for _, id := range ids {
		if id <= 0 || seen[id] {
			return nil
		}
		seen[id] = true
	}
	return ids
}
