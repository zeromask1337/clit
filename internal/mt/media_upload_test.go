package mt

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"clit/internal/runner"
	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
)

func mediaTestFile(t *testing.T, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "private-name")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func mediaTestPhoto(t *testing.T, asPNG bool, width int) []byte {
	t.Helper()
	var data bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, width, 1))
	var err error
	if asPNG {
		err = png.Encode(&data, img)
	} else {
		err = jpeg.Encode(&data, img, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func mediaTestVoice(t *testing.T) []byte {
	t.Helper()
	// One second of silence encoded as Ogg Opus with a 312-sample pre-skip.
	data, err := base64.StdEncoding.DecodeString("T2dnUwACAAAAAAAAAABWjTn9AAAAAKpTk0wBE09wdXNIZWFkAQE4AYC7AAAAAABPZ2dTAAAAAAAAAAAAAFaNOf0BAAAAXYMHxwE+T3B1c1RhZ3MNAAAATGF2ZjYzLjE2LjEwMAEAAAAdAAAAZW5jb2Rlcj1MYXZjNjMuMjQuMTAwIGxpYm9wdXNPZ2dTAAS4vAAAAAAAAFaNOf0CAAAA+FIVrhEICAgICAgICAgICAgICAgICPsD//7//v/++wP//v/+//77A//+//7//vsD//7//v/++wP//v/+//77A//+//7//vsD//7//v/++wP//v/+//77A//+//7//vsD//7//v/++wP//v/+//77A//+//7//vsD//7//v/++wP//v/+//77A//+//7//vsD//7//v/++wP//v/+//4=")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestNativeMediaSend(t *testing.T) {
	for _, op := range []string{"media photo", "media voice"} {
		t.Run(op, func(t *testing.T) {
			data := mediaTestPhoto(t, true, 2)
			if op == "media voice" {
				data = mediaTestVoice(t)
			}
			bus := new(runner.Events)
			var steps []string
			client := fakeClient(bus, func(in bin.Encoder, out bin.Decoder) error {
				switch req := in.(type) {
				case *tg.ChannelsGetMessagesRequest:
					steps = append(steps, "reply")
					msg := groupMessage(88, "")
					msg.ReplyTo = &tg.MessageReplyHeader{ForumTopic: true, ReplyToTopID: 7, ReplyToMsgID: 81}
					out.(*tg.MessagesMessagesBox).Messages = &tg.MessagesChannelMessages{Messages: []tg.MessageClass{msg}}
				case *tg.MessagesGetForumTopicsByIDRequest:
					steps = append(steps, "topic")
					if !slices.Equal(req.Topics, []int{7}) || req.Peer.(*tg.InputPeerChannel).ChannelID != 90 {
						t.Fatal(req)
					}
					out.(*tg.MessagesForumTopics).Topics = []tg.ForumTopicClass{&tg.ForumTopic{Peer: &tg.PeerChannel{ChannelID: 90}, ID: 7}}
				case *tg.UploadSaveFilePartRequest:
					steps = append(steps, "upload")
					if !bytes.Equal(req.Bytes, data) {
						return errors.New("wrong upload content")
					}
					out.(*tg.BoolBox).Bool = &tg.BoolTrue{}
				case *tg.MessagesSendMediaRequest:
					steps = append(steps, "send")
					h := req.ReplyTo.(*tg.InputReplyToMessage)
					if req.Peer.(*tg.InputPeerChannel).ChannelID != 90 || !req.Silent || req.Message != "private-caption" ||
						h.ReplyToMsgID != 88 || h.TopMsgID != 7 || req.RandomID == 0 {
						t.Fatal(req)
					}
					var buf bin.Buffer
					if err := req.Encode(&buf); err != nil {
						t.Fatal(err)
					}
					if op == "media voice" {
						doc := req.Media.(*tg.InputMediaUploadedDocument)
						attr := doc.Attributes[0].(*tg.DocumentAttributeAudio)
						if !attr.Voice || attr.Duration != 1 || doc.ForceFile || doc.MimeType != "audio/ogg" || doc.File.(*tg.InputFile).Name != "voice.ogg" {
							t.Fatal(doc)
						}
					} else if photo := req.Media.(*tg.InputMediaUploadedPhoto); !photo.Spoiler || photo.File.(*tg.InputFile).Name != "photo.png" {
						t.Fatal(photo)
					}
					out.(*tg.UpdatesBox).Updates = &tg.UpdateShortSentMessage{ID: 89}
				default:
					return fmt.Errorf("unexpected RPC %T", in)
				}
				return nil
			})
			r := chatRequest(op, "@Sandbox")
			r.File, r.Text, r.ReplyTo, r.Silent, r.MediaSpoiler = mediaTestFile(t, data), "private-caption", 88, true, op == "media photo"
			res := runner.Execute(t.Context(), client, bus, r)
			encoded, _ := json.Marshal(res)
			if !res.OK || res.Action != op || res.Sent != 89 || res.MessageID != 88 || strings.Contains(string(encoded), "private") ||
				!slices.Equal(steps, []string{"reply", "topic", "upload", "send"}) {
				t.Fatal(string(encoded), steps)
			}
		})
	}
}

func TestMediaValidationBlocksUploads(t *testing.T) {
	bus := new(runner.Events)
	unexpected := 0
	client := fakeClient(bus, func(in bin.Encoder, out bin.Decoder) error {
		switch in.(type) {
		case *tg.MessagesGetForumTopicsByIDRequest:
			out.(*tg.MessagesForumTopics).Topics = []tg.ForumTopicClass{&tg.ForumTopic{Peer: &tg.PeerChannel{ChannelID: 91}, ID: 7}}
		case *tg.ChannelsGetMessagesRequest:
			m := groupMessage(8, "")
			m.ReplyTo = &tg.MessageReplyHeader{ForumTopic: true, ReplyToMsgID: 11}
			out.(*tg.MessagesMessagesBox).Messages = &tg.MessagesChannelMessages{Messages: []tg.MessageClass{m}}
		default:
			unexpected++
			return fmt.Errorf("unexpected RPC %T", in)
		}
		return nil
	})
	check := func(r runner.Request) {
		t.Helper()
		res := runner.Execute(t.Context(), client, bus, r)
		if res.OK || res.Error == "" || strings.Contains(res.Error, "private") || unexpected != 0 {
			t.Fatal(r.Op, res, unexpected)
		}
	}
	large := mediaTestFile(t, nil)
	if err := os.Truncate(large, (10<<20)+1); err != nil {
		t.Fatal(err)
	}
	jpeg := mediaTestPhoto(t, false, 1)
	bad := mediaTestFile(t, []byte("private"))
	r := chatRequest("media photo", "@Sandbox")
	for _, path := range []string{large, t.TempDir(), large + ".missing", bad, mediaTestFile(t, nil),
		mediaTestFile(t, jpeg[:len(jpeg)-12]), mediaTestFile(t, mediaTestPhoto(t, true, 25))} {
		r.File = path
		check(r)
	}
	r.Op, r.File = "media voice", mediaTestFile(t, jpeg)
	check(r)
	r.Op, r.AlbumFiles = "media album", []string{bad}
	check(r) // The valid first item must not have been uploaded.
	r.AlbumFiles, r.Topic = []string{r.File}, 7
	check(r)
	r.ReplyTo = 8
	check(r)
	r.Target = "@Alice"
	check(r)
}

func TestMediaEmptyWrites(t *testing.T) {
	// Exercise the adapter directly. Either call reaching RPC would panic.
	client := new(Client)
	if _, err := client.SendAlbum(t.Context(), runner.Peer{}, runner.MediaSend{}, nil, false); err == nil {
		t.Fatal("accepted empty album")
	}
	if err := client.VotePoll(t.Context(), runner.Peer{}, 12, 0, nil); err == nil {
		t.Fatal("accepted empty vote")
	}
}

func TestMediaVoiceContainer(t *testing.T) {
	recording := mediaTestVoice(t)
	for i := range recording {
		if mediaOpusSeconds(recording[:i]) != 0 {
			t.Fatalf("accepted truncated recording at %d", i)
		}
	}
	if mediaOpusSeconds(append(slices.Clone(recording), recording...)) != 0 {
		t.Fatal("accepted chained streams")
	}
	corrupt := slices.Clone(recording)
	corrupt[len(corrupt)-1] ^= 1
	if mediaOpusSeconds(corrupt) != 0 {
		t.Fatal("accepted corrupt audio page")
	}
	for _, marker := range []string{"OpusHead", "OpusTags"} {
		bad := slices.Clone(recording)
		bad[bytes.Index(bad, []byte(marker))] = 'X'
		if mediaOpusSeconds(bad) != 0 {
			t.Fatalf("accepted invalid %s", marker)
		}
	}
}

func TestMediaAlbumDelivery(t *testing.T) {
	bus := new(runner.Events)
	r := chatRequest("media album", "@Alice")
	r.File, r.AlbumFiles = mediaTestFile(t, mediaTestPhoto(t, false, 1)), []string{mediaTestFile(t, mediaTestPhoto(t, true, 1))}
	r.MediaSpoiler, r.Silent, r.Text = true, true, "caption"
	var parts, refs, sends, applied int
	client := fakeClient(bus, func(in bin.Encoder, out bin.Decoder) error {
		switch req := in.(type) {
		case *tg.UploadSaveFilePartRequest:
			parts++
			out.(*tg.BoolBox).Bool = &tg.BoolTrue{}
		case *tg.MessagesUploadMediaRequest:
			refs++
			if parts != refs || req.Peer.(*tg.InputPeerUser).UserID != 73 || req.Media.(*tg.InputMediaUploadedPhoto).File == nil {
				t.Fatal(req)
			}
			out.(*tg.MessageMediaBox).MessageMedia = &tg.MessageMediaPhoto{Photo: &tg.Photo{
				ID: int64(refs), AccessHash: 9876543, FileReference: []byte("private"),
			}}
		case *tg.MessagesSendMultiMediaRequest:
			sends++
			items := req.MultiMedia
			if len(items) != 2 || !req.Silent || items[0].Message != "caption" || items[1].Message != "" ||
				items[0].RandomID == items[1].RandomID || req.Peer.(*tg.InputPeerUser).UserID != 73 {
				t.Fatal(req)
			}
			for i, item := range items {
				photo := item.Media.(*tg.InputMediaPhoto)
				ref := photo.ID.(*tg.InputPhoto)
				if !photo.Spoiler || ref.ID != int64(refs-1+i) || ref.AccessHash != 9876543 || string(ref.FileReference) != "private" {
					t.Fatal(photo)
				}
			}
			updates := &tg.Updates{Updates: []tg.UpdateClass{
				&tg.UpdateMessageID{RandomID: items[1].RandomID, ID: 105},
				&tg.UpdateMessageID{RandomID: 0, ID: 12},
			}}
			if sends == 1 {
				updates.Updates = append(updates.Updates, &tg.UpdateMessageID{RandomID: items[0].RandomID, ID: 101})
			}
			out.(*tg.UpdatesBox).Updates = updates
		default:
			return fmt.Errorf("unexpected RPC %T", in)
		}
		return nil
	})
	client.apply = func(context.Context, tg.UpdatesClass) error { applied++; return nil }
	res := runner.Execute(t.Context(), client, bus, r)
	encoded, _ := json.Marshal(res)
	if !res.OK || !slices.Equal(res.SentIDs, []int{101, 105}) || parts != 2 || refs != 2 || sends != 1 || applied != 1 ||
		strings.Contains(string(encoded), "9876543") || strings.Contains(string(encoded), "cHJpdmF0ZQ") {
		t.Fatal(string(encoded), parts, refs, sends, applied)
	}
	res = runner.Execute(t.Context(), client, bus, r)
	if res.OK || sends != 2 || applied != 2 || len(res.SentIDs) != 0 || !strings.Contains(res.Error, "before retrying") {
		t.Fatal(res, sends, applied)
	}
}

func TestMediaUploadFailureDoesNotLeakOrSend(t *testing.T) {
	bus := new(runner.Events)
	client := fakeClient(bus, func(in bin.Encoder, out bin.Decoder) error {
		if _, ok := in.(*tg.UploadSaveFilePartRequest); !ok {
			t.Errorf("unexpected RPC %T", in)
		}
		return errors.New("private data and 9876543")
	})
	r := chatRequest("media photo", "@Alice")
	r.File = mediaTestFile(t, mediaTestPhoto(t, false, 1))
	res := runner.Execute(t.Context(), client, bus, r)
	if res.OK || res.Error != "media upload failed" {
		t.Fatal(res)
	}
}
