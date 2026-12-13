package mt

import (
	"fmt"
	"os"
	"sync/atomic"
	"testing"

	"clit/internal/runner"
	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
)

func TestResolveUserBotAndSupergroup(t *testing.T) {
	bus := new(runner.Events)
	client := fakeClient(bus, func(in bin.Encoder, out bin.Decoder) error {
		switch r := in.(type) {
		case *tg.UsersGetUsersRequest:
			if len(r.ID) != 1 || r.ID[0].(*tg.InputUser).UserID != 73 {
				t.Fatalf("wrong user %v", r)
			}
			out.(*tg.UserClassVector).Elems = []tg.UserClass{&tg.User{ID: 73, FirstName: "Alice"}}
		case *tg.ChannelsGetChannelsRequest:
			if len(r.ID) != 1 || r.ID[0].(*tg.InputChannel).ChannelID != 90 {
				t.Fatalf("wrong channel %v", r)
			}
			out.(*tg.MessagesChatsBox).Chats = &tg.MessagesChats{Chats: []tg.ChatClass{&tg.Channel{ID: 90, Megagroup: true, AccessHash: 99, Title: "Sandbox"}}}
		default:
			return fmt.Errorf("unexpected RPC %T", in)
		}
		return nil
	})
	for _, test := range []struct {
		target, kind string
		id           int64
	}{{"73", "user", 73}, {"@ExampleBot", "bot", 42}, {"-1000000000090", "supergroup", channelID(90)}} {
		res := runner.Execute(t.Context(), client, bus, chatRequest("resolve", test.target))
		if !res.OK || res.Chat != test.id || res.Peer == nil || res.Peer.ID != test.id || res.Peer.Kind != test.kind {
			t.Fatalf("%s %v", test.target, res)
		}
	}
}

func TestBasicGroupLifecycle(t *testing.T) {
	bus := new(runner.Events)
	joined, left := false, false
	client := fakeClient(bus, func(in bin.Encoder, out bin.Decoder) error {
		switch r := in.(type) {
		case *tg.MessagesGetChatsRequest:
			if len(r.ID) != 1 || r.ID[0] != 56 {
				t.Fatalf("wrong group %v", r)
			}
			out.(*tg.MessagesChatsBox).Chats = &tg.MessagesChats{Chats: []tg.ChatClass{&tg.Chat{Title: "Group", ID: 56}}}
		case *tg.MessagesGetFullChatRequest:
			if r.ChatID != 56 {
				t.Fatalf("wrong participant query %v", r)
			}
			participants := &tg.ChatParticipants{ChatID: 56}
			result := out.(*tg.MessagesChatFull)
			if joined {
				participants.Participants = []tg.ChatParticipantClass{&tg.ChatParticipant{UserID: 73}}
				result.Users = []tg.UserClass{&tg.User{ID: 73, FirstName: "Alice"}}
			}
			result.FullChat = &tg.ChatFull{ID: 56, Participants: participants}
		case *tg.MessagesAddChatUserRequest:
			if joined || r.ChatID != 56 || r.UserID.(*tg.InputUser).UserID != 73 {
				t.Fatalf("invalid group add %v", r)
			}
			joined = true
			out.(*tg.MessagesInvitedUsers).Updates = &tg.Updates{}
		case *tg.MessagesDeleteChatUserRequest:
			if _, self := r.UserID.(*tg.InputUserSelf); !self || r.ChatID != 56 || left {
				t.Fatalf("invalid leave %v", r)
			}
			left = true
			out.(*tg.UpdatesBox).Updates = &tg.Updates{}
		default:
			return fmt.Errorf("unexpected RPC %T", in)
		}
		return nil
	})
	for _, op := range []string{"resolve", "group add", "members", "leave"} {
		r := chatRequest(op, "-56")
		if op == "group add" {
			r.User = "@Alice"
		}
		if op == "leave" {
			r.Confirm = true
		}
		res := runner.Execute(t.Context(), client, bus, r)
		if !res.OK || res.Chat != -56 {
			t.Fatalf("%s %+v", op, res)
		}
		switch op {
		case "resolve":
			if res.Peer == nil || res.Peer.Kind != "group" {
				t.Fatal(res)
			}
		case "group add":
			if !joined || res.Membership != "added" {
				t.Fatal(res)
			}
		case "members":
			if len(res.Peers) != 1 || res.Peers[0].ID != 73 {
				t.Fatal(res)
			}
		case "leave":
			if !left || res.Membership != "left" {
				t.Fatal(res)
			}
		}
	}
}

func TestLargeDocumentUpload(t *testing.T) {
	bus := new(runner.Events)
	var total atomic.Int64
	const size = 11 << 20
	file := t.TempDir() + "/sample.dat"
	if err := os.WriteFile(file, []byte{0}, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(file, size); err != nil {
		t.Fatal(err)
	}
	client := fakeClient(bus, func(in bin.Encoder, out bin.Decoder) error {
		switch r := in.(type) {
		case *tg.UploadSaveBigFilePartRequest:
			total.Add(int64(len(r.Bytes)))
			out.(*tg.BoolBox).Bool = &tg.BoolTrue{}
		case *tg.MessagesSendMediaRequest:
			doc := r.Media.(*tg.InputMediaUploadedDocument)
			if _, ok := doc.File.(*tg.InputFileBig); !ok || !doc.ForceFile {
				return fmt.Errorf("incorrect large document")
			}
			out.(*tg.UpdatesBox).Updates = &tg.UpdateShortSentMessage{ID: 99}
		default:
			return fmt.Errorf("unexpected RPC %T", in)
		}
		return nil
	})
	req := chatRequest("message send", "@Alice")
	req.File = file
	res := runner.Execute(t.Context(), client, bus, req)
	if !res.OK || res.Sent != 99 || total.Load() != size {
		t.Fatal(res, total.Load())
	}
}
