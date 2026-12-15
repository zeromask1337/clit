package mt

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"clit/internal/runner"
	"github.com/gotd/td/bin"
	"github.com/gotd/td/telegram/downloader"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

func TestArchiveVisiblePosts(t *testing.T) {
	m := &tg.Message{ID: 5, Date: 78, PeerID: &tg.PeerChannel{ChannelID: 91}, Message: "😀 https://secret",
		Entities: []tg.MessageEntityClass{&tg.MessageEntityURL{Offset: 3, Length: 14}, &tg.MessageEntityTextURL{URL: "https://secret.hidden"}},
		Media:    &tg.MessageMediaDocument{Document: &tg.Document{ID: 123, Size: 12, AccessHash: 87654321, FileReference: []byte("secret"), Attributes: []tg.DocumentAttributeClass{&tg.DocumentAttributeFilename{FileName: "secret.txt"}}}}}
	m.SetViews(0)
	m.SetForwards(4)
	m.SetReplies(tg.MessageReplies{Comments: true, Replies: 8})
	m.SetReactions(tg.MessageReactions{Results: []tg.ReactionCount{
		{Reaction: &tg.ReactionEmoji{Emoticon: "🎉"}, Count: 3}, {Reaction: &tg.ReactionCustomEmoji{DocumentID: 33}, Count: 2},
	}})
	c := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
		switch r := in.(type) {
		case *tg.MessagesGetHistoryRequest:
			if r.OffsetID != 12 || r.Limit != 10 || r.Peer.(*tg.InputPeerChannel).ChannelID != 91 {
				t.Fatal(r)
			}
		case *tg.ChannelsGetMessagesRequest:
			if len(r.ID) != 2 {
				t.Fatal(r)
			}
		default:
			t.Fatalf("unexpected RPC %T", in)
		}
		out.(*tg.MessagesMessagesBox).Messages = &tg.MessagesChannelMessages{Messages: []tg.MessageClass{m, &tg.MessageEmpty{ID: 3}}}
		return nil
	})
	_, err := c.ResolveChannel(t.Context(), "@Newsroom")
	if err != nil {
		t.Fatal(err)
	}
	r := chatRequest("stats posts", "-1000000000091")
	r.Before, r.Limit, r.Archive = 12, 10, &runner.ArchiveQuery{}
	res := runner.Execute(t.Context(), c, nil, r)
	checkChannelJSON(t, res)
	if !res.OK || res.Page == nil || len(res.Page.Posts) != 1 || len(res.Page.Deleted) != 0 {
		t.Fatal(res)
	}
	p := res.Page.Posts[0]
	if p.Content != nil || *p.Views != 0 || *p.Forwards != 4 || *p.Comments != 8 || *p.Reactions != 5 || p.ReactionCounts["custom:33"] != 2 {
		t.Fatal(p)
	}
	r.Before, r.Archive.Content, r.Archive.IDs = 0, true, []int{5, 3}
	res = runner.Execute(t.Context(), c, nil, r)
	if !res.OK || len(res.Page.Deleted) != 1 || res.Page.Deleted[0] != 3 {
		t.Fatal(res)
	}
	body := res.Page.Posts[0].Content
	if body.Text != m.Message || len(body.Links) != 2 || body.Links[0] != "https://secret" || body.MediaID != 123 || !body.Downloadable || body.Media.Name != "secret.txt" {
		t.Fatal(body)
	}
	b, _ := json.Marshal(res)
	if strings.Contains(string(b), "87654321") || strings.Contains(string(b), "c2VjcmV0") {
		t.Fatal(string(b))
	}
	m.PeerID = &tg.PeerChannel{ChannelID: 99}
	if res := runner.Execute(t.Context(), c, nil, r); res.OK || res.Page != nil {
		t.Fatal("cross-channel data accepted", res)
	}
}

func TestArchiveTransferValidatesMedia(t *testing.T) {
	m := &tg.Message{ID: 5, PeerID: &tg.PeerChannel{ChannelID: 91},
		Media: &tg.MessageMediaDocument{Document: &tg.Document{ID: 123, Size: 4, AccessHash: 87654321}}}
	downloads := 0
	c := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
		switch in.(type) {
		case *tg.ChannelsGetMessagesRequest:
			out.(*tg.MessagesMessagesBox).Messages = &tg.MessagesChannelMessages{Messages: []tg.MessageClass{m}}
		case *tg.UploadGetFileRequest:
			downloads++
			out.(*tg.UploadFileBox).File = &tg.UploadFile{Type: &tg.StorageFileUnknown{}, Bytes: []byte("body")}
		case *tg.MessagesGetHistoryRequest:
			return tgerr.New(420, "FLOOD_WAIT_50")
		default:
			t.Fatalf("unexpected RPC %T", in)
		}
		return nil
	})
	c.download = func(loc tg.InputFileLocationClass) *downloader.Builder {
		return downloader.NewDownloader().Download(c.api, loc)
	}
	if _, err := c.ResolveChannel(t.Context(), "@Newsroom"); err != nil {
		t.Fatal(err)
	}
	r := chatRequest("stats posts", "-1000000000091")
	r.Archive = &runner.ArchiveQuery{}
	if res := runner.Execute(t.Context(), c, nil, r); res.OK || res.RetryAfter != 50 {
		t.Fatal(res)
	}
	r.Op, r.Message, r.Output = "stats media", 5, filepath.Join(t.TempDir(), "post")
	r.Archive.MediaID = 121
	if res := runner.Execute(t.Context(), c, nil, r); res.OK || downloads != 0 {
		t.Fatal(res)
	}
	r.Archive.MediaID = 123
	m.Noforwards = true
	if res := runner.Execute(t.Context(), c, nil, r); res.OK || downloads != 0 {
		t.Fatal(res)
	}
	m.Noforwards = false
	if res := runner.Execute(t.Context(), c, nil, r); !res.OK || res.Bytes != 4 || downloads != 1 {
		t.Fatal(res)
	}
	if data, err := os.ReadFile(r.Output); err != nil || string(data) != "body" {
		t.Fatal(data, err)
	}
}

func TestArchivePartBeyondTwoGiB(t *testing.T) {
	const base = int64(1 << 31)
	const tail = 123
	doc := &tg.Document{ID: 42, Size: base + runner.ArchivePartSize + tail}
	m := &tg.Message{ID: 5, PeerID: &tg.PeerChannel{ChannelID: 91}, Media: &tg.MessageMediaDocument{Document: doc}}
	var offsets []int64
	lookups := 0
	c := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
		switch r := in.(type) {
		case *tg.ChannelsGetMessagesRequest:
			lookups++
			out.(*tg.MessagesMessagesBox).Messages = &tg.MessagesChannelMessages{Messages: []tg.MessageClass{m}}
		case *tg.UploadGetFileRequest:
			offsets = append(offsets, r.Offset)
			if r.Offset < base || r.Offset >= doc.Size {
				return tgerr.New(400, "OFFSET_INVALID")
			}
			n := min(int64(r.Limit), doc.Size-r.Offset)
			out.(*tg.UploadFileBox).File = &tg.UploadFile{Type: &tg.StorageFileUnknown{}, Bytes: make([]byte, n)}
		default:
			t.Errorf("unexpected RPC %T", in)
		}
		return nil
	})
	c.download = func(loc tg.InputFileLocationClass) *downloader.Builder {
		return downloader.NewDownloader().Download(c.api, loc)
	}
	if _, err := c.ResolveChannel(t.Context(), "@Newsroom"); err != nil {
		t.Fatal(err)
	}
	r := chatRequest("stats part", "-1000000000091")
	r.Message = 5
	r.Archive = &runner.ArchiveQuery{MediaID: 42, Size: doc.Size, Offset: base}
	for _, offset := range []int64{-1, 123, doc.Size, base + 2*runner.ArchivePartSize} {
		r.Archive.Offset = offset
		if res := runner.Execute(t.Context(), c, nil, r); res.OK || lookups != 0 {
			t.Fatal("invalid offset accepted", offset)
		}
	}
	r.Archive.Offset = base
	if res := runner.Execute(t.Context(), c, nil, r); !res.OK || len(res.Part) != runner.ArchivePartSize || len(offsets) != 4 || offsets[0] != base {
		t.Fatal(res.Error, len(res.Part), offsets)
	}
	r.Archive.Offset += runner.ArchivePartSize
	if res := runner.Execute(t.Context(), c, nil, r); !res.OK || len(res.Part) != tail || len(offsets) != 5 || offsets[4] != r.Archive.Offset {
		t.Fatal(res.Error, len(res.Part), offsets)
	}
	for i := range 3 {
		switch i {
		case 0:
			m.Noforwards = true
		case 1:
			m.Noforwards = false
			doc.Size++
		case 2:
			doc.Size--
			doc.ID++
		}
		if res := runner.Execute(t.Context(), c, nil, r); res.OK || res.Part != nil || len(offsets) != 5 {
			t.Fatal("accepted protected or changed media")
		}
	}
	if lookups != 5 {
		t.Fatal("missing permission check", lookups)
	}
}
