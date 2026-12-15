package mt

import (
	"strings"
	"testing"

	"clit/internal/runner"
	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
)

func sampleSandbox() *tg.MessagesChatFull {
	return &tg.MessagesChatFull{
		FullChat: &tg.ChatFull{ID: 73, Participants: &tg.ChatParticipants{
			ChatID: 73, Participants: []tg.ChatParticipantClass{
				&tg.ChatParticipantCreator{UserID: 11}, &tg.ChatParticipant{UserID: 42},
			},
		}, BotInfo: []tg.BotInfo{{UserID: 42, Commands: []tg.BotCommand{{Command: "help"}}}}},
		Chats: []tg.ChatClass{&tg.Chat{ID: 73, Creator: true, ParticipantsCount: 2}},
		Users: []tg.UserClass{&tg.User{ID: 11, Self: true}, &tg.User{ID: 42, Username: "ExampleBot", Bot: true}},
	}
}

func TestSandboxRequiresExactlySelfAndBot(t *testing.T) {
	if !sandboxMembers(sampleSandbox(), 73, 11, 42) {
		t.Fatal("expected a valid basic group")
	}
	for _, change := range []func(*tg.MessagesChatFull){
		func(r *tg.MessagesChatFull) { r.FullChat.(*tg.ChatFull).ID++ },
		func(r *tg.MessagesChatFull) { r.FullChat.(*tg.ChatFull).Participants = &tg.ChatParticipantsForbidden{} },
		func(r *tg.MessagesChatFull) { r.Chats = []tg.ChatClass{&tg.Channel{ID: 73, Megagroup: true}} },
		func(r *tg.MessagesChatFull) { r.Chats[0].(*tg.Chat).MigratedTo = &tg.InputChannel{ChannelID: 22} },
		func(r *tg.MessagesChatFull) { r.Chats[0].(*tg.Chat).ParticipantsCount++ },
		func(r *tg.MessagesChatFull) { r.Chats[0].(*tg.Chat).Left = true },
		func(r *tg.MessagesChatFull) { r.Chats[0].(*tg.Chat).Creator = false },
	} {
		full := sampleSandbox()
		change(full)
		if sandboxMembers(full, 73, 11, 42) {
			t.Fatal("accepted inconsistent chat information")
		}
	}
	for _, p := range []tg.ChatParticipantClass{
		&tg.ChatParticipant{UserID: 99}, &tg.ChatParticipantAdmin{UserID: 42}, &tg.ChatParticipantCreator{UserID: 11},
	} {
		full := sampleSandbox()
		full.FullChat.(*tg.ChatFull).Participants.(*tg.ChatParticipants).Participants[1] = p
		if sandboxMembers(full, 73, 11, 42) {
			t.Fatalf("unexpected participant accepted: %T", p)
		}
	}
}

func TestSandboxRejectNonBotAndAmbiguousNames(t *testing.T) {
	for _, candidate := range []*tg.User{
		{ID: 42, Username: "ExampleBot", AccessHash: 1},
		{ID: 42, Bot: true, Username: "MismatchBot", AccessHash: 1},
		{ID: 42, Bot: true, Deleted: true, Username: "ExampleBot", AccessHash: 1},
		{ID: 42, Bot: true, BotNochats: true, Username: "ExampleBot", AccessHash: 1},
		{ID: 43, Bot: true, Username: "ExampleBot", AccessHash: 1},
	} {
		api := &Client{self: 11, api: tg.NewClient(fakeRPC(func(in bin.Encoder, out bin.Decoder) error {
			if _, ok := in.(*tg.ContactsResolveUsernameRequest); !ok {
				t.Fatalf("unexpected RPC: %T", in)
			}
			*out.(*tg.ContactsResolvedPeer) = tg.ContactsResolvedPeer{Peer: &tg.PeerUser{UserID: 42}, Users: []tg.UserClass{candidate}}
			return nil
		}))}
		if _, err := api.Sandbox(t.Context(), "@ExampleBot", 0, true); err == nil {
			t.Fatal("invalid invite target accepted")
		}
	}
}

func TestSandboxInspectAndHistory(t *testing.T) {
	bus := new(runner.Events)
	full := sampleSandbox()
	reads := 0
	api := fakeClient(bus, func(in bin.Encoder, out bin.Decoder) error {
		switch r := in.(type) {
		case *tg.MessagesGetFullChatRequest:
			if r.ChatID != 73 {
				t.Fatal("wrong group")
			}
			*out.(*tg.MessagesChatFull) = *full
		case *tg.MessagesGetHistoryRequest:
			reads++
			if r.Peer.(*tg.InputPeerChat).ChatID != 73 || r.Limit != 4 {
				t.Fatal("wrong history request")
			}
			out.(*tg.MessagesMessagesBox).Messages = &tg.MessagesMessages{Messages: []tg.MessageClass{
				&tg.Message{ID: 85, PeerID: &tg.PeerChat{ChatID: 73}, FromID: &tg.PeerUser{UserID: 42}},
			}}
		default:
			t.Fatalf("unexpected RPC: %T", in)
		}
		return nil
	})
	api.self = 11
	r := chatRequest("sandbox inspect", "@ExampleBot")
	got := runner.Execute(t.Context(), api, bus, r)
	if !got.OK || got.Bot != 42 || got.Chat != 0 || got.Sandbox == nil || !got.Sandbox.CanJoin || got.Sandbox.Verified {
		t.Fatal(got)
	}
	r.Group = "-73"
	got = runner.Execute(t.Context(), api, bus, r)
	if !got.OK || got.Chat != -73 || !got.Sandbox.Verified || reads != 0 {
		t.Fatal(got)
	}
	r.Op, r.Limit = "sandbox history", 4
	got = runner.Execute(t.Context(), api, bus, r)
	if !got.OK || len(got.Messages) != 1 || got.Messages[0].ID != 85 || reads != 1 {
		t.Fatal(got)
	}
	full.Chats[0].(*tg.Chat).ParticipantsCount++
	got = runner.Execute(t.Context(), api, bus, r)
	if got.OK || reads != 1 || len(got.Messages) != 0 {
		t.Fatal("read history after membership changed", got)
	}
}

func TestSandboxCreateKeepsChatOnFailedInvite(t *testing.T) {
	bus := new(runner.Events)
	api := fakeClient(bus, func(in bin.Encoder, out bin.Decoder) error {
		r, ok := in.(*tg.MessagesCreateChatRequest)
		if !ok {
			t.Fatalf("unexpected RPC: %T", in)
		}
		*out.(*tg.MessagesInvitedUsers) = tg.MessagesInvitedUsers{
			Updates:         &tg.Updates{Chats: []tg.ChatClass{&tg.Chat{Title: r.Title, Creator: true, ID: 73}}},
			MissingInvitees: []tg.MissingInvitee{{UserID: 42}},
		}
		return nil
	})
	api.self = 11
	got := runner.Execute(t.Context(), api, bus, chatRequest("sandbox create", "@ExampleBot"))
	if got.OK || got.Chat != -73 || got.Bot != 42 || got.Sandbox.Verified || len(got.Done) != 1 || got.Done[0] != "created" {
		t.Fatal(got)
	}
}

func TestSandboxOnlyInvitesBotAndRechecksBeforeSend(t *testing.T) {
	bus := new(runner.Events)
	var creates, reads, sends int
	api := fakeClient(bus, func(in bin.Encoder, out bin.Decoder) error {
		switch r := in.(type) {
		case *tg.MessagesCreateChatRequest:
			creates++
			if len(r.Users) != 1 || r.Users[0].(*tg.InputUser).UserID != 42 || r.Users[0].(*tg.InputUser).AccessHash != 51 {
				t.Fatal("unexpected invitees")
			}
			out.(*tg.MessagesInvitedUsers).Updates = &tg.Updates{Chats: []tg.ChatClass{&tg.Chat{ID: 73, Creator: true, Title: r.Title}}}
		case *tg.MessagesGetFullChatRequest:
			if r.ChatID != 73 {
				t.Fatal("wrong group")
			}
			reads++
			info := sampleSandbox()
			if reads == 3 {
				list := info.FullChat.(*tg.ChatFull).Participants.(*tg.ChatParticipants)
				list.Participants = append(list.Participants, &tg.ChatParticipant{UserID: 99})
			}
			*out.(*tg.MessagesChatFull) = *info
		case *tg.MessagesSendMessageRequest:
			sends++
			if r.Peer.(*tg.InputPeerChat).ChatID != 73 || r.Message != "test" {
				t.Fatal("wrong message destination")
			}
			out.(*tg.UpdatesBox).Updates = &tg.UpdateShortSentMessage{ID: 101}
		default:
			t.Fatalf("unexpected RPC: %T", r)
		}
		return nil
	})
	api.self = 11
	r := chatRequest("sandbox create", "@ExampleBot")
	got := runner.Execute(t.Context(), api, bus, r)
	if !got.OK || got.Chat != -73 || got.Bot != 42 || !got.Sandbox.Verified || len(got.Sandbox.Commands) != 1 || creates != 1 || sends != 0 {
		t.Fatal(got)
	}
	r.Op, r.Group, r.Text, r.NoWait = "sandbox send", "-73", "test", true
	got = runner.Execute(t.Context(), api, bus, r)
	if got.OK || !strings.Contains(got.Error, "only you") || got.Sandbox.Verified || sends != 0 || got.Step != "verify sandbox" {
		t.Fatalf("must fail when another participant joins: %+v", got)
	}
	got = runner.Execute(t.Context(), api, bus, r)
	if !got.OK || got.Sent != 101 || sends != 1 || reads != 5 || creates != 1 {
		t.Fatal(got)
	}
}

func TestSandboxReplyOnlyToThisBotAndIgnoreUnthreadedNotice(t *testing.T) {
	bus := new(runner.Events)
	sends := 0
	api := fakeClient(bus, func(in bin.Encoder, out bin.Decoder) error {
		switch r := in.(type) {
		case *tg.MessagesGetFullChatRequest:
			*out.(*tg.MessagesChatFull) = *sampleSandbox()
		case *tg.MessagesGetHistoryRequest:
			if r.Peer.(*tg.InputPeerChat).ChatID != 73 {
				t.Fatal("wrong history peer")
			}
			out.(*tg.MessagesMessagesBox).Messages = &tg.MessagesMessages{Messages: []tg.MessageClass{
				&tg.Message{ID: 85, PeerID: &tg.PeerChat{ChatID: 73}, FromID: &tg.PeerUser{UserID: 42}},
				&tg.Message{ID: 84, PeerID: &tg.PeerChat{ChatID: 73}, FromID: &tg.PeerUser{UserID: 11}, Out: true},
				&tg.Message{ID: 83, PeerID: &tg.PeerChat{ChatID: 72}, FromID: &tg.PeerUser{UserID: 42}},
			}}
		case *tg.MessagesSendMessageRequest:
			sends++
			if r.Peer.(*tg.InputPeerChat).ChatID != 73 || r.ReplyTo.(*tg.InputReplyToMessage).ReplyToMsgID != 85 {
				t.Fatal("wrong reply destination")
			}
			bus.Publish(runner.Message{ID: 87, Chat: -73, From: 42, Text: "Setup notice"})
			bus.Publish(runner.Message{ID: 88, Chat: -73, From: 42, ReplyTo: 86, Text: "Actual answer"})
			out.(*tg.UpdatesBox).Updates = &tg.UpdateShortSentMessage{ID: 86}
		default:
			t.Fatalf("unexpected RPC: %T", r)
		}
		return nil
	})
	api.self = 11
	r := chatRequest("sandbox send", "@ExampleBot")
	r.Group, r.Text = "-73", "question"
	for _, id := range []int{82, 83, 84} {
		r.Message = id
		got := runner.Execute(t.Context(), api, bus, r)
		if got.OK || got.Step != "check reply target" || sends != 0 {
			t.Fatal("accepted invalid reply", got)
		}
	}
	r.Message = 85
	got := runner.Execute(t.Context(), api, bus, r)
	if !got.OK || got.Reply == nil || got.Reply.ID != 88 || sends != 1 {
		t.Fatal(got)
	}
}

func TestSandboxRejectsUnexpectedBotInGroup(t *testing.T) {
	for _, u := range []*tg.User{
		{ID: 42, Username: "ExampleBot"},
		{ID: 42, Username: "OtherBot", Bot: true},
		{ID: 43, Username: "ExampleBot", Bot: true},
	} {
		api := &Client{self: 11, api: tg.NewClient(fakeRPC(func(in bin.Encoder, out bin.Decoder) error {
			if _, ok := in.(*tg.MessagesGetFullChatRequest); !ok {
				t.Fatalf("unexpected RPC: %T", in)
			}
			full := sampleSandbox()
			full.Users[1] = u
			*out.(*tg.MessagesChatFull) = *full
			return nil
		}))}
		if _, err := api.Sandbox(t.Context(), "@ExampleBot", -73, false); err == nil {
			t.Fatal("accepted unverified user")
		}
	}
}
