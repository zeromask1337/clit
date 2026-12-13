package mt

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"clit/internal/runner"
	"github.com/gotd/td/bin"
	"github.com/gotd/td/telegram/peers"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

type fakeRPC func(bin.Encoder, bin.Decoder) error

func (f fakeRPC) Invoke(_ context.Context, in bin.Encoder, out bin.Decoder) error { return f(in, out) }

func fakeClient(bus *runner.Events, call fakeRPC) *Client {
	api := tg.NewClient(fakeRPC(func(in bin.Encoder, out bin.Decoder) error {
		if r, ok := in.(*tg.ContactsResolveUsernameRequest); ok {
			result := out.(*tg.ContactsResolvedPeer)
			switch r.Username {
			case "Alice":
				result.Peer = &tg.PeerUser{UserID: 73}
				result.Users = []tg.UserClass{&tg.User{ID: 73, FirstName: "Alice", Username: r.Username, AccessHash: 173}}
			case "Newsroom":
				result.Peer = &tg.PeerChannel{ChannelID: 91}
				result.Chats = []tg.ChatClass{&tg.Channel{ID: 91, Broadcast: true, Title: "Newsroom", AccessHash: 199}}
			case "ExampleBot":
				result.Peer = &tg.PeerUser{UserID: 42}
				result.Users = []tg.UserClass{&tg.User{ID: 42, Bot: true, Username: r.Username, AccessHash: 51}}
			case "Sandbox":
				result.Peer = &tg.PeerChannel{ChannelID: 90}
				result.Chats = []tg.ChatClass{&tg.Channel{ID: 90, Megagroup: true, Forum: true, Username: r.Username, AccessHash: 99}}
			default:
				return fmt.Errorf("unknown peer %s", r.Username)
			}
			return nil
		}
		return call(in, out)
	}))
	return &Client{api: api, peers: peers.Options{}.Build(api), apply: Options("", 0, bus).Handler.Handle}
}

func groupMessage(id int, text string) *tg.Message {
	return &tg.Message{ID: id, Message: text, FromID: &tg.PeerUser{UserID: 42}, PeerID: &tg.PeerChannel{ChannelID: 90}}
}

func TestGroupStart(t *testing.T) {
	bus := new(runner.Events)
	var steps []string
	var member bool
	api := fakeClient(bus, func(in bin.Encoder, out bin.Decoder) error {
		switch r := in.(type) {
		case *tg.ChannelsGetParticipantRequest:
			steps = append(steps, "membership")
			if r.Channel.(*tg.InputChannel).ChannelID != 90 || r.Participant.(*tg.InputPeerUser).UserID != 42 {
				t.Fatal("wrong identities")
			}
			if !member {
				return tgerr.New(400, "USER_NOT_PARTICIPANT")
			}
			out.(*tg.ChannelsChannelParticipant).Participant = &tg.ChannelParticipant{UserID: 42}
		case *tg.ChannelsInviteToChannelRequest:
			steps = append(steps, "add")
			if r.Channel.(*tg.InputChannel).AccessHash != 99 || r.Users[0].(*tg.InputUser).AccessHash != 51 {
				t.Fatal("missing access hashes")
			}
			member = true
			out.(*tg.MessagesInvitedUsers).Updates = &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateNewChannelMessage{Message: groupMessage(40, "Ready on join")}}}
		case *tg.MessagesGetHistoryRequest:
			steps = append(steps, "snapshot")
			out.(*tg.MessagesMessagesBox).Messages = &tg.MessagesChannelMessages{Messages: []tg.MessageClass{groupMessage(40, "Ready on join")}}
		case *tg.MessagesStartBotRequest:
			steps = append(steps, "start")
			if r.Peer.(*tg.InputPeerChannel).ChannelID != 90 || r.Bot.(*tg.InputUser).UserID != 42 || r.StartParam != "abc-1" {
				t.Fatalf("bad start %+v", r)
			}
			other := groupMessage(42, "Ready from someone else")
			other.FromID = &tg.PeerUser{UserID: 99}
			out.(*tg.UpdatesBox).Updates = &tg.Updates{Updates: []tg.UpdateClass{
				&tg.UpdateMessageID{ID: 41, RandomID: r.RandomID},
				&tg.UpdateNewChannelMessage{Message: other},
				&tg.UpdateNewChannelMessage{Message: groupMessage(43, "Ready abc-1")},
			}}
		default:
			return fmt.Errorf("unexpected call %T", in)
		}
		return nil
	})
	request := runner.Request{Op: "startgroup", Target: "https://t.me/ExampleBot?startgroup=abc-1", Group: "@Sandbox", Limit: 1, Timeout: time.Second, Fresh: true, Expect: "Ready"}
	result := runner.Execute(t.Context(), api, bus, request)
	if !result.OK || result.Membership != "added" || result.Sent != 41 || result.Reply == nil || result.Reply.ID != 43 || !slices.Equal(steps, []string{"membership", "add", "membership", "snapshot", "start"}) {
		t.Fatalf("group start %+v, calls %v", result, steps)
	}
	steps = nil
	result = runner.Execute(t.Context(), api, bus, request)
	if result.OK || result.Membership != "existing" || len(steps) != 1 {
		t.Fatalf("fresh %+v %v", result, steps)
	}
}

func TestMissingInvitees(t *testing.T) {
	for _, kind := range []string{"group", "supergroup"} {
		t.Run(kind, func(t *testing.T) {
			api := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
				switch in.(type) {
				case *tg.MessagesAddChatUserRequest:
					if kind != "group" {
						t.Fatal("wrong add")
					}
				case *tg.ChannelsInviteToChannelRequest:
					if kind != "supergroup" {
						t.Fatal("wrong invite")
					}
				default:
					return fmt.Errorf("unexpected method %T", in)
				}
				out.(*tg.MessagesInvitedUsers).MissingInvitees = []tg.MissingInvitee{{UserID: 42}}
				return nil
			})
			err := api.Add(t.Context(), runner.Peer{Kind: kind, ID: -90}, runner.Peer{Kind: "bot", ID: 42})
			if err == nil || !strings.Contains(err.Error(), "missing_invitees") {
				t.Fatal(err)
			}
		})
	}
}

func TestSupergroupButton(t *testing.T) {
	bus := new(runner.Events)
	presses := 0
	api := fakeClient(bus, func(in bin.Encoder, out bin.Decoder) error {
		switch r := in.(type) {
		case *tg.ChannelsGetMessagesRequest:
			if r.Channel.(*tg.InputChannel).ChannelID != 90 || r.ID[0].(*tg.InputMessageID).ID != 4 {
				t.Fatal("wrong group")
			}
			menu := groupMessage(4, "menu")
			menu.ReplyMarkup = &tg.ReplyInlineMarkup{Rows: []tg.KeyboardInlineButtonRow{{Buttons: []tg.KeyboardInlineButton{
				{Text: "Add", Type: &tg.InlineButtonTypeURL{URL: "https://t.me/ExampleBot?startgroup=demo"}},
				{Text: "Next", Type: &tg.InlineButtonTypeCallback{Data: []byte("private-data")}},
			}}}}
			out.(*tg.MessagesMessagesBox).Messages = &tg.MessagesChannelMessages{Messages: []tg.MessageClass{menu}}
		case *tg.MessagesGetHistoryRequest:
			out.(*tg.MessagesMessagesBox).Messages = &tg.MessagesChannelMessages{Messages: []tg.MessageClass{groupMessage(99, "Next page")}}
		case *tg.MessagesGetBotCallbackAnswerRequest:
			if string(r.Data) != "private-data" || r.Peer.(*tg.InputPeerChannel).ChannelID != 90 || r.MsgID != 4 {
				t.Fatal("incorrect callback")
			}
			presses++
			out.(*tg.MessagesBotCallbackAnswer).Message = "ack"
			// Both events race the completion of the press itself.
			return Options("", 0, bus).Handler.Handle(t.Context(), &tg.Updates{Updates: []tg.UpdateClass{
				&tg.UpdateNewChannelMessage{Message: groupMessage(99, "Next page")},
				&tg.UpdateEditChannelMessage{Message: groupMessage(4, "Next page")},
			}})
		default:
			return fmt.Errorf("unexpected RPC %T", in)
		}
		return nil
	})
	req := runner.Request{Op: "press", Group: "@Sandbox", Target: "@ExampleBot", Message: 4, Button: "Add", Limit: 1, Timeout: time.Second}
	res := runner.Execute(t.Context(), api, bus, req)
	if res.OK || !strings.Contains(res.Error, "URL") || presses != 0 {
		t.Fatalf("%+v", res)
	}
	req.Button = "Next"
	res = runner.Execute(t.Context(), api, bus, req)
	if !res.OK || presses != 1 || res.Answer.Text != "ack" || res.Reply.ID != 4 || !res.Reply.Edited {
		t.Fatalf("%+v", res)
	}
}

func TestInviteModes(t *testing.T) {
	for _, tc := range []struct {
		op, mode, status string
		ok               bool
	}{
		{"check", "public", "preview", true}, {"join", "member", "member", true}, {"join", "web", "webview_required", false},
		{"join", "approval", "pending", true}, {"join", "normal", "joined", true},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			api := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
				switch v := in.(type) {
				case *tg.MessagesCheckChatInviteRequest:
					if v.Hash != "demo" {
						t.Fatal("incorrect hash")
					}
					var preview tg.ChatInviteClass = &tg.ChatInvite{Title: "test"}
					if tc.mode == "member" {
						preview = &tg.ChatInviteAlready{Chat: &tg.Chat{ID: 1, Title: "test"}}
					}
					out.(*tg.ChatInviteBox).ChatInvite = preview
				case *tg.MessagesImportChatInviteRequest:
					if tc.op == "check" || tc.mode == "member" {
						t.Fatal("unexpected join")
					}
					switch tc.mode {
					case "web":
						out.(*tg.MessagesChatInviteJoinResultBox).ChatInviteJoinResult = &tg.MessagesChatInviteJoinResultWebView{}
					case "approval":
						return tgerr.New(400, "INVITE_REQUEST_SENT")
					default:
						out.(*tg.MessagesChatInviteJoinResultBox).ChatInviteJoinResult = &tg.MessagesChatInviteJoinResultOk{Updates: &tg.Updates{}}
					}
				default:
					t.Fatalf("unexpected call %T", in)
				}
				return nil
			})
			res := runner.Execute(t.Context(), api, nil, runner.Request{Op: tc.op, Target: "t.me/+demo", Timeout: time.Second, Limit: 1})
			if res.OK != tc.ok || res.Invite == nil || res.Invite.Status != tc.status {
				t.Fatalf("%+v", res)
			}
		})
	}
}

func TestPrivateAndTopicMetadata(t *testing.T) {
	p, _ := message(&tg.Message{ID: 2, PeerID: &tg.PeerUser{UserID: 54}, Message: "hello"})
	if p.From != 54 || p.Chat != 54 {
		t.Fatal(p)
	}
	raw := groupMessage(4, "test")
	raw.ReplyTo = &tg.MessageReplyHeader{ForumTopic: true, ReplyToTopID: 7, ReplyToMsgID: 8}
	m, _ := message(raw)
	if m.Topic != 7 || m.ReplyTo != 8 {
		t.Fatal(m)
	}
	m.Buttons = []runner.Button{{Data: []byte("hidden")}}
	encoded, _ := json.Marshal(m)
	if strings.Contains(string(encoded), "data") || strings.Contains(string(encoded), "aGlkZGVu") {
		t.Fatal(string(encoded))
	}
}

func TestColdSupergroup(t *testing.T) {
	bus := new(runner.Events)
	var tracked bool
	c := fakeClient(bus, func(in bin.Encoder, out bin.Decoder) error {
		switch r := in.(type) {
		case *tg.MessagesGetHistoryRequest:
			out.(*tg.MessagesMessagesBox).Messages = &tg.MessagesChannelMessages{Pts: 777}
		case *tg.MessagesGetForumTopicsByIDRequest:
			out.(*tg.MessagesForumTopics).Topics = []tg.ForumTopicClass{
				&tg.ForumTopic{Peer: &tg.PeerChannel{ChannelID: 90}, ID: 11},
			}
		case *tg.MessagesSendMessageRequest:
			if !tracked {
				t.Fatal("sent before tracking")
			}
			if r.ReplyTo.(*tg.InputReplyToMessage).ReplyToMsgID != 11 {
				t.Fatal("incorrect topic")
			}
			out.(*tg.UpdatesBox).Updates = &tg.UpdateShortSentMessage{ID: 40}
			m := groupMessage(41, "pong")
			m.ReplyTo = &tg.MessageReplyHeader{ReplyToTopID: 11, ForumTopic: true, ReplyToMsgID: 40}
			return Options("", 0, bus).Handler.Handle(t.Context(), &tg.UpdateShort{Update: &tg.UpdateNewChannelMessage{Message: m}})
		default:
			return fmt.Errorf("unexpected call %T", in)
		}
		return nil
	})
	c.track = func(_ context.Context, id, hash int64, pts int) error {
		if id != 90 || hash != 99 || pts != 777 {
			t.Fatalf("invalid channel %d %d %d", id, hash, pts)
		}
		tracked = true
		return nil
	}
	res := runner.Execute(t.Context(), c, bus, runner.Request{Op: "send", Target: "@ExampleBot", Group: "@Sandbox", Text: "/ping", Topic: 11, Expect: "pong", Timeout: time.Second, Limit: 1})
	if !res.OK || res.Reply == nil || res.Reply.ID != 41 || res.Sent != 40 {
		t.Fatal(res)
	}
}

func TestBotSendRejectsMissingTopic(t *testing.T) {
	bus := new(runner.Events)
	lookups := 0
	client := fakeClient(bus, func(in bin.Encoder, out bin.Decoder) error {
		q, ok := in.(*tg.MessagesGetForumTopicsByIDRequest)
		if !ok || q.Peer.(*tg.InputPeerChannel).ChannelID != 90 || !slices.Equal(q.Topics, []int{999}) {
			t.Fatalf("unexpected request %T", in)
		}
		lookups++
		return nil
	})
	r := chatRequest("send", "@ExampleBot")
	r.Group, r.Topic, r.Text, r.NoWait = "@Sandbox", 999, "/hello", true
	res := runner.Execute(t.Context(), client, bus, r)
	if res.OK || res.Step != "send" || lookups != 1 || !strings.Contains(res.Error, "topic missing") {
		t.Fatalf("wrong topic accepted: %+v, lookups %d", res, lookups)
	}
}
