package mt

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"clit/internal/runner"
	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
)

const platformTestHash = 817263549191

func platformJSON(t *testing.T, res runner.Result) string {
	t.Helper()
	data, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"817263549191", "sensitive", base64.StdEncoding.EncodeToString([]byte("sensitive")), "access_hash", "AccessHash"} {
		if strings.Contains(string(data), forbidden) {
			t.Fatalf("private field leaked into %s", data)
		}
	}
	return string(data)
}

func TestPlatformStoryPages(t *testing.T) {
	story := &tg.StoryItem{ID: 8, Date: 200, ExpireDate: 300, Caption: "hello", Noforwards: true,
		Media: &tg.MessageMediaPhoto{Photo: &tg.Photo{AccessHash: platformTestHash, FileReference: []byte("sensitive")}}}
	story.SetViews(tg.StoryViews{ViewsCount: 6, ReactionsCount: 4, RecentViewers: []int64{platformTestHash}})
	owner := int64(73)
	c := fakeClient(nil, func(in bin.Encoder, out bin.Decoder) error {
		switch q := in.(type) {
		case *tg.StoriesGetPeerStoriesRequest:
			if p := q.Peer.(*tg.InputPeerUser); p.UserID != 73 || p.AccessHash != 173 {
				t.Fatal(p)
			}
			out.(*tg.StoriesPeerStories).Stories = tg.PeerStories{
				Peer: &tg.PeerUser{UserID: owner}, MaxReadID: 6,
				Stories: []tg.StoryItemClass{&tg.StoryItem{ID: 6}, &tg.StoryItemDeleted{ID: 9}, story, &tg.StoryItemSkipped{ID: 7}},
			}
		case *tg.StoriesGetPinnedStoriesRequest:
			if q.Peer.(*tg.InputPeerChannel).ChannelID != 91 || q.OffsetID != 10 || q.Limit != 2 {
				t.Fatal(q)
			}
			*out.(*tg.StoriesStories) = tg.StoriesStories{Count: 6, Stories: []tg.StoryItemClass{story, &tg.StoryItemDeleted{ID: 5}}}
		case *tg.StoriesGetStoriesArchiveRequest:
			if _, ok := q.Peer.(*tg.InputPeerSelf); !ok || q.OffsetID != 5 || q.Limit != 2 {
				t.Fatal(q)
			}
		case *tg.StoriesGetStoriesByIDRequest:
			if len(q.ID) != 1 || q.ID[0] != 8 || q.Peer.(*tg.InputPeerUser).UserID != 73 {
				t.Fatal(q)
			}
			out.(*tg.StoriesStories).Stories = []tg.StoryItemClass{story}
		default:
			t.Fatalf("unexpected RPC during story browsing: %T", in)
		}
		return nil
	})
	run := func(r runner.Request) runner.Result {
		res := runner.Execute(t.Context(), c, nil, r)
		if !res.OK || res.Action != r.Op {
			t.Fatal(res)
		}
		platformJSON(t, res)
		return res
	}
	r := chatRequest("story list", "@Alice")
	r.Limit = 2
	first := run(r)
	if first.Chat != 73 || len(first.Stories) != 2 || first.NextCursor != "7" || !first.Stories[1].Partial {
		t.Fatal(first)
	}
	s := first.Stories[0]
	if s.ID != 8 || !s.Protected || s.Media.Kind != "photo" || !s.Unread || s.Views.Count != 6 || s.Views.Reactions != 4 {
		t.Fatal(s)
	}
	r.Cursor = first.NextCursor
	if next := run(r); len(next.Stories) != 1 || next.Stories[0].ID != 6 || next.Stories[0].Unread || next.NextCursor != "" {
		t.Fatal(next)
	}
	owner = 42
	if res := runner.Execute(t.Context(), c, nil, r); res.OK || res.Stories != nil {
		t.Fatal("mismatched story owner", res)
	}
	r.Op, r.Cursor, r.Target = "story pinned", "10", "@Newsroom"
	if res := run(r); len(res.Stories) != 1 || res.NextCursor != "5" {
		t.Fatal(res)
	}
	r.Op, r.Cursor, r.Target = "story archive", "5", ""
	if res := run(r); !strings.Contains(platformJSON(t, res), `"stories":[]`) {
		t.Fatal(res)
	}
	r.Op, r.Cursor, r.Target, r.StoryID = "story get", "", "@Alice", 8
	if res := run(r); res.Story == nil || res.Story.Caption != "hello" {
		t.Fatal(res)
	}
}

func TestPlatformStoryChanges(t *testing.T) {
	var writes int
	var hide, self, ack bool
	var found tg.StoryItemClass = &tg.StoryItem{ID: 8}
	c := fakeClient(nil, func(in bin.Encoder, out bin.Decoder) error {
		switch q := in.(type) {
		case *tg.StoriesGetStoriesByIDRequest:
			_, gotSelf := q.Peer.(*tg.InputPeerSelf)
			if gotSelf != self || !gotSelf && q.Peer.(*tg.InputPeerUser).UserID != 73 || len(q.ID) != 1 || q.ID[0] != 8 {
				t.Fatal(q)
			}
			out.(*tg.StoriesStories).Stories = []tg.StoryItemClass{found}
		case *tg.StoriesReadStoriesRequest:
			writes++
			if q.Peer.(*tg.InputPeerUser).UserID != 73 || q.MaxID != 8 {
				t.Fatal(q)
			}
			out.(*tg.IntVector).Elems = []int{6, 8}
		case *tg.StoriesDeleteStoriesRequest:
			writes++
			if _, ok := q.Peer.(*tg.InputPeerSelf); !ok || len(q.ID) != 1 || q.ID[0] != 8 {
				t.Fatal(q)
			}
			out.(*tg.IntVector).Elems = []int{7}
			if ack {
				out.(*tg.IntVector).Elems = q.ID
			}
		case *tg.StoriesTogglePeerStoriesHiddenRequest:
			writes++
			if q.Peer.(*tg.InputPeerUser).UserID != 73 || q.Hidden != hide {
				t.Fatal(q)
			}
			out.(*tg.BoolBox).Bool = &tg.BoolTrue{}
		default:
			t.Fatalf("unexpected RPC %T", in)
		}
		return nil
	})
	r := chatRequest("story hide", "@Alice")
	for _, hide = range []bool{true, false} {
		if !hide {
			r.Op = "story unhide"
		}
		if res := runner.Execute(t.Context(), c, nil, r); !res.OK {
			t.Fatal(res)
		}
	}
	r.Op, r.StoryID = "story read", 8
	if res := runner.Execute(t.Context(), c, nil, r); !res.OK || res.StoryID != 8 || writes != 3 {
		t.Fatal(res)
	}
	r.Op, r.Target, self = "story delete", "", true
	if res := runner.Execute(t.Context(), c, nil, r); res.OK || res.Step != "validate" || writes != 3 {
		t.Fatal(res)
	}
	r.Confirm = true
	for _, found = range []tg.StoryItemClass{&tg.StoryItemDeleted{ID: 8}, &tg.StoryItemSkipped{ID: 8}, &tg.StoryItem{ID: 9}} {
		if res := runner.Execute(t.Context(), c, nil, r); res.OK || writes != 3 {
			t.Fatal("deleted an unverified story", res)
		}
	}
	found = &tg.StoryItem{ID: 8, Out: true}
	if res := runner.Execute(t.Context(), c, nil, r); res.OK || writes != 4 || !strings.Contains(res.Error, "unconfirmed") {
		t.Fatal(res)
	}
	ack = true
	if res := runner.Execute(t.Context(), c, nil, r); !res.OK || res.StoryID != 8 || writes != 5 {
		t.Fatal(res)
	}
}

func TestPlatformSecretRequestMetadataOnly(t *testing.T) {
	bus := new(runner.Events)
	handler := Options("", 11, bus).Handler
	request := &tg.EncryptedChatRequested{ID: 5, ParticipantID: 11, AdminID: 73, AccessHash: platformTestHash, Date: 21, GA: []byte("sensitive")}
	batch := &tg.Updates{Updates: []tg.UpdateClass{
		&tg.UpdateEncryption{Chat: request},
		&tg.UpdateEncryption{Chat: &tg.EncryptedChatRequested{ID: 6, ParticipantID: 42, AdminID: 11}},
		&tg.UpdateNewEncryptedMessage{Message: &tg.EncryptedMessage{ChatID: 5, Bytes: []byte("sensitive")}},
	}}
	if err := handler.Handle(t.Context(), batch); err != nil {
		t.Fatal(err)
	}
	r := chatRequest("secret requests", "")
	res := runner.Execute(t.Context(), nil, bus, r)
	if !res.OK || len(res.SecretRequests) != 1 || res.SecretRequests[0] != (runner.SecretChatRequest{ID: 5, From: 73, Date: 21}) {
		t.Fatal(res)
	}
	platformJSON(t, res)
	for _, chat := range []tg.EncryptedChatClass{&tg.EncryptedChat{ID: 5, KeyFingerprint: platformTestHash}, &tg.EncryptedChatDiscarded{ID: 5}} {
		if err := handler.Handle(t.Context(), &tg.Updates{Updates: []tg.UpdateClass{
			&tg.UpdateEncryption{Chat: request}, &tg.UpdateEncryption{Chat: chat},
		}}); err != nil {
			t.Fatal(err)
		}
		if res := runner.Execute(t.Context(), nil, bus, r); !res.OK || !strings.Contains(platformJSON(t, res), `"secret_requests":[]`) {
			t.Fatal(res)
		}
	}
}

func TestPlatformSanitizesErrors(t *testing.T) {
	c := fakeClient(nil, func(in bin.Encoder, out bin.Decoder) error {
		return errors.New("sensitive transport error containing AccessHash=817263549191")
	})
	for _, r := range []runner.Request{
		chatRequest("stars balance", ""), chatRequest("call info", "@Sandbox"),
		chatRequest("story list", "@Alice"), chatRequest("story list", "@sensitive"),
	} {
		r.Debug = true
		res := runner.Execute(t.Context(), c, nil, r)
		if res.OK || res.Error == "" || res.Step == "" {
			t.Fatal(res)
		}
		platformJSON(t, res)
	}
}
