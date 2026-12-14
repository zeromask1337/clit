package mt

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"clit/internal/runner"
	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

func chatRequest(op, target string) runner.Request {
	return runner.Request{Op: op, Target: target, Limit: 10, Timeout: time.Second}
}

func privateMessage(id int, text string) *tg.Message {
	return &tg.Message{PeerID: &tg.PeerUser{UserID: 73}, ID: id, Date: 1400000010, Message: text}
}

func TestOrdinarySendsAndSavedMessages(t *testing.T) {
	bus := new(runner.Events)
	sends := 0
	client := fakeClient(bus, func(in bin.Encoder, out bin.Decoder) error {
		switch r := in.(type) {
		case *tg.UsersGetUsersRequest:
			if _, ok := r.ID[0].(*tg.InputUserSelf); !ok {
				t.Fatal("expected current account")
			}
			out.(*tg.UserClassVector).Elems = []tg.UserClass{&tg.User{Self: true, ID: 11, FirstName: "Me", Phone: "private"}}
		case *tg.MessagesSendMessageRequest:
			sends++
			if r.Message != "hello" || !r.Silent || !r.NoWebpage || r.ReplyTo != nil {
				t.Fatal("wrong message", r)
			}
			switch sends {
			case 1:
				if p := r.Peer.(*tg.InputPeerUser); p.UserID != 73 || p.AccessHash != 173 {
					t.Fatal(p)
				}
			case 2:
				if _, ok := r.Peer.(*tg.InputPeerSelf); !ok {
					t.Fatal("wrong saved messages peer")
				}
			case 3:
				if r.Peer.(*tg.InputPeerChannel).ChannelID != 91 {
					t.Fatal("wrong broadcast channel")
				}
			}
			out.(*tg.UpdatesBox).Updates = &tg.UpdateShortSentMessage{ID: 222}
		default:
			return fmt.Errorf("unexpected RPC %T", in)
		}
		return nil
	})
	me := runner.Execute(t.Context(), client, bus, chatRequest("me", ""))
	if !me.OK || me.Peer == nil || !me.Peer.Self || me.Peer.ID != 11 {
		t.Fatal(me)
	}
	for i, target := range []string{"@Alice", "me", "@Newsroom"} {
		r := chatRequest("message send", target)
		r.Text, r.Silent, r.NoPreview = "hello", true, true
		res := runner.Execute(t.Context(), client, bus, r)
		if !res.OK || res.Action != "send" || res.Sent != 222 || res.Bot != 0 || res.Reply != nil || sends != i+1 {
			t.Fatal(res)
		}
	}
	// The separate bot test path still refuses ordinary users.
	r := chatRequest("send", "@Alice")
	r.Text = "hello"
	if res := runner.Execute(t.Context(), client, bus, r); res.OK || res.Step != "resolve bot" || sends != 3 {
		t.Fatal(res)
	}
}

func TestScopedQueriesAndWait(t *testing.T) {
	bus := new(runner.Events)
	item := groupMessage(75, "invoice")
	item.Date = 1440000124
	item.ReplyTo = &tg.MessageReplyHeader{ReplyToTopID: 5, ReplyToMsgID: 74, ForumTopic: true}
	count := tg.ReactionCount{Count: 2, Reaction: &tg.ReactionEmoji{Emoticon: "👍"}}
	count.SetChosenOrder(0)
	item.Reactions.Results = []tg.ReactionCount{count}
	other := privateMessage(75, "private")
	client := fakeClient(bus, func(in bin.Encoder, out bin.Decoder) error {
		switch r := in.(type) {
		case *tg.MessagesSearchRequest:
			if r.Q != "invoice" || r.TopMsgID != 5 || r.FromID.(*tg.InputPeerUser).UserID != 42 || r.OffsetID != 81 || r.Limit != 10 {
				t.Fatal(r)
			}
		case *tg.MessagesSearchGlobalRequest:
			if r.Q != "invoice" || r.Limit != 10 {
				t.Fatal(r)
			}
		case *tg.MessagesGetRepliesRequest:
			if r.MsgID != 5 || r.OffsetID != 81 {
				t.Fatal(r)
			}
		case *tg.MessagesGetHistoryRequest:
			if r.MinID != 70 || r.OffsetID != 70 || r.AddOffset != -r.Limit {
				t.Fatal(r)
			}
		default:
			return fmt.Errorf("unexpected RPC %T", in)
		}
		out.(*tg.MessagesMessagesBox).Messages = &tg.MessagesMessages{Messages: []tg.MessageClass{other, item}}
		return nil
	})
	for _, op := range []string{"search", "history", "history after", "search-all", "wait"} {
		r := chatRequest(op, "@Sandbox")
		switch op {
		case "history":
			r.Topic, r.Before = 5, 81
		case "history after":
			r.Op, r.After = "history", 70
		case "search":
			r.Query, r.From, r.Topic, r.Before = "invoice", "@ExampleBot", 5, 81
		case "search-all":
			r.Target, r.Query = "", "invoice"
		case "wait":
			r.After, r.Expect, r.Topic, r.From = 70, "invoice", 5, "@ExampleBot"
		}
		res := runner.Execute(t.Context(), client, bus, r)
		if !res.OK {
			t.Fatal(res)
		}
		switch op {
		case "search-all":
			if len(res.Messages) != 2 || res.Messages[0].Chat != 73 || res.Messages[1].Chat != channelID(90) {
				t.Fatal(res)
			}
		case "wait":
			if res.Message == nil || res.Message.ID != 75 {
				t.Fatal(res)
			}
		default:
			if len(res.Messages) != 1 || res.Messages[0].Chat != channelID(90) || res.Messages[0].Date != item.Date ||
				len(res.Messages[0].Reactions) != 1 || !res.Messages[0].Reactions[0].Chosen {
				t.Fatal(res)
			}
		}
	}
}

func TestMessageActionsCheckChatAndID(t *testing.T) {
	for _, op := range []string{"get", "reply", "message send", "edit", "forward", "react", "pin", "unpin", "delete", "read"} {
		t.Run(op, func(t *testing.T) {
			bus := new(runner.Events)
			wrong := true
			calls := 0
			client := fakeClient(bus, func(in bin.Encoder, out bin.Decoder) error {
				if r, ok := in.(*tg.MessagesGetMessagesRequest); ok {
					if len(r.ID) != 1 || r.ID[0].(*tg.InputMessageID).ID != 7 {
						t.Fatal(r)
					}
					msg := privateMessage(7, "old")
					if wrong {
						msg.PeerID = &tg.PeerUser{UserID: 42}
					}
					out.(*tg.MessagesMessagesBox).Messages = &tg.MessagesMessages{Messages: []tg.MessageClass{msg}}
					return nil
				}
				calls++
				switch r := in.(type) {
				case *tg.MessagesSendMessageRequest:
					if r.ReplyTo.(*tg.InputReplyToMessage).ReplyToMsgID != 7 || r.Message != "new" || r.Peer.(*tg.InputPeerUser).UserID != 73 {
						t.Fatal(r)
					}
					out.(*tg.UpdatesBox).Updates = &tg.UpdateShortSentMessage{ID: 8}
					return nil
				case *tg.MessagesEditMessageRequest:
					if r.ID != 7 || r.Message != "new" || r.Peer.(*tg.InputPeerUser).UserID != 73 {
						t.Fatal(r)
					}
				case *tg.MessagesForwardMessagesRequest:
					if !slices.Equal(r.ID, []int{7}) || r.FromPeer.(*tg.InputPeerUser).UserID != 73 || r.ToPeer.(*tg.InputPeerChannel).ChannelID != 90 {
						t.Fatal(r)
					}
					out.(*tg.UpdatesBox).Updates = &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateMessageID{RandomID: r.RandomID[0], ID: 9}}}
					return nil
				case *tg.MessagesSendReactionRequest:
					if r.MsgID != 7 || r.Reaction[0].(*tg.ReactionEmoji).Emoticon != "👍" {
						t.Fatal(r)
					}
				case *tg.MessagesUpdatePinnedMessageRequest:
					if r.ID != 7 || r.Unpin != (op == "unpin") {
						t.Fatal(r)
					}
				case *tg.MessagesDeleteMessagesRequest:
					if !slices.Equal(r.ID, []int{7}) || r.Revoke {
						t.Fatal(r)
					}
					return nil
				case *tg.MessagesReadHistoryRequest:
					if r.MaxID != 7 || r.Peer.(*tg.InputPeerUser).UserID != 73 {
						t.Fatal(r)
					}
					return nil
				default:
					return fmt.Errorf("unexpected RPC %T", in)
				}
				out.(*tg.UpdatesBox).Updates = &tg.Updates{}
				return nil
			})
			r := chatRequest(op, "@Alice")
			r.Message = 7
			switch op {
			case "reply", "edit":
				r.Text = "new"
			case "message send":
				r.Text, r.ReplyTo, r.Message = "new", 7, 0
			case "forward":
				r.To = "@Sandbox"
			case "react":
				r.Emoji = "👍"
			case "delete":
				r.Confirm = true
			}
			if res := runner.Execute(t.Context(), client, bus, r); res.OK || res.Step != "check message" || calls != 0 {
				t.Fatal("acted on the wrong chat", res, calls)
			}
			wrong = false
			res := runner.Execute(t.Context(), client, bus, r)
			if !res.OK || res.Chat != 73 {
				t.Fatal(res)
			}
			if op == "get" {
				if calls != 0 || res.Message == nil || res.Message.ID != 7 || res.Message.From != 73 {
					t.Fatal(res)
				}
			} else if calls != 1 || res.MessageID != 7 {
				t.Fatal(res, calls)
			}
			if op == "forward" && (res.To != channelID(90) || res.Sent != 9) {
				t.Fatal(res)
			}
		})
	}
}

func TestForumAndChannelActions(t *testing.T) {
	bus := new(runner.Events)
	writes := 0
	client := fakeClient(bus, func(in bin.Encoder, out bin.Decoder) error {
		switch r := in.(type) {
		case *tg.ChannelsGetMessagesRequest:
			msg := groupMessage(9, "old")
			msg.ReplyTo = &tg.MessageReplyHeader{ForumTopic: true, ReplyToMsgID: 5}
			out.(*tg.MessagesMessagesBox).Messages = &tg.MessagesChannelMessages{Messages: []tg.MessageClass{msg}}
		case *tg.MessagesSendMessageRequest:
			h := r.ReplyTo.(*tg.InputReplyToMessage)
			if h.ReplyToMsgID != 9 || h.TopMsgID != 5 {
				t.Fatal(h)
			}
			writes++
			out.(*tg.UpdatesBox).Updates = &tg.UpdateShortSentMessage{ID: 10}
		case *tg.ChannelsDeleteMessagesRequest:
			if r.Channel.(*tg.InputChannel).ChannelID != 90 || !slices.Equal(r.ID, []int{9}) {
				t.Fatal(r)
			}
			writes++
		case *tg.MessagesSendReactionRequest:
			if reactions, set := r.GetReaction(); !set || len(reactions) != 0 {
				t.Fatal(r)
			}
			writes++
			out.(*tg.UpdatesBox).Updates = &tg.Updates{}
		default:
			return fmt.Errorf("unexpected RPC %T", in)
		}
		return nil
	})
	r := chatRequest("reply", "@Sandbox")
	r.Message, r.Topic, r.Text = 9, 8, "answer"
	if res := runner.Execute(t.Context(), client, bus, r); res.OK || writes != 0 {
		t.Fatal(res)
	}
	r.Topic = 5
	if res := runner.Execute(t.Context(), client, bus, r); !res.OK || res.Sent != 10 || writes != 1 {
		t.Fatal(res)
	}
	r = chatRequest("delete", "@Sandbox")
	r.Message, r.Confirm = 9, true
	if res := runner.Execute(t.Context(), client, bus, r); res.OK || writes != 1 {
		t.Fatal(res)
	}
	r.Revoke = true
	if res := runner.Execute(t.Context(), client, bus, r); !res.OK || writes != 2 {
		t.Fatal(res)
	}
	r = chatRequest("react", "@Sandbox")
	r.Message, r.Remove = 9, true
	if res := runner.Execute(t.Context(), client, bus, r); !res.OK || writes != 3 {
		t.Fatal(res)
	}
}

func TestDialogPageAndDirectoryPrivacy(t *testing.T) {
	bus := new(runner.Events)
	alice := &tg.User{ID: 73, FirstName: "Alice", AccessHash: 456789, Phone: "private-phone"}
	bystander := &tg.User{ID: 19, FirstName: "bystander"}
	users := []tg.UserClass{bystander, alice}
	chats := []tg.ChatClass{&tg.Channel{ID: 90, Title: "Team", Megagroup: true, Forum: true, AccessHash: 456789}}
	client := fakeClient(bus, func(in bin.Encoder, out bin.Decoder) error {
		switch r := in.(type) {
		case *tg.MessagesGetDialogsRequest:
			if r.OffsetID != 0 {
				if r.OffsetID != 27 || r.OffsetDate != 88 || r.OffsetPeer.(*tg.InputPeerChannel).ChannelID != 90 || !r.ExcludePinned {
					t.Fatal(r)
				}
				out.(*tg.MessagesDialogsBox).Dialogs = &tg.MessagesDialogs{}
				return nil
			}
			msg := groupMessage(27, "private-content")
			msg.Date = 88
			out.(*tg.MessagesDialogsBox).Dialogs = &tg.MessagesDialogsSlice{
				Count: 1000, Users: users, Chats: chats, Messages: []tg.MessageClass{msg, privateMessage(5, "private-content")},
				Dialogs: []tg.DialogClass{
					&tg.Dialog{Peer: &tg.PeerUser{UserID: 73}, TopMessage: 5, Pinned: true},
					&tg.Dialog{Peer: &tg.PeerChannel{ChannelID: 90}, TopMessage: 27, UnreadCount: 2, UnreadMentionsCount: 1},
				},
			}
		case *tg.ContactsGetContactsRequest:
			out.(*tg.ContactsContactsBox).Contacts = &tg.ContactsContacts{Users: users, Contacts: []tg.Contact{{UserID: 73}}}
		case *tg.ContactsSearchRequest:
			out.(*tg.ContactsFound).Users = users
			out.(*tg.ContactsFound).MyResults = []tg.PeerClass{&tg.PeerUser{UserID: 73}}
			out.(*tg.ContactsFound).Results = []tg.PeerClass{&tg.PeerUser{UserID: 73}}
		case *tg.ChannelsGetParticipantsRequest:
			if r.Filter.(*tg.ChannelParticipantsSearch).Q != "ali" || r.Offset != 4 {
				t.Fatal(r)
			}
			out.(*tg.ChannelsChannelParticipantsBox).ChannelParticipants = &tg.ChannelsChannelParticipants{Users: users, Participants: []tg.ChannelParticipantClass{&tg.ChannelParticipant{UserID: 73}}}
		case *tg.MessagesGetForumTopicsRequest:
			out.(*tg.MessagesForumTopics).Topics = []tg.ForumTopicClass{&tg.ForumTopic{Peer: &tg.PeerChannel{ChannelID: 90}, ID: 7, Title: "Tasks", UnreadCount: 5}}
		default:
			return fmt.Errorf("unexpected RPC %T", in)
		}
		return nil
	})
	run := func(r runner.Request) runner.Result {
		res := runner.Execute(t.Context(), client, bus, r)
		data, err := json.Marshal(res)
		if !res.OK || err != nil || strings.Contains(string(data), "private") || strings.Contains(string(data), "bystander") || strings.Contains(string(data), "456789") {
			t.Fatal(r.Op, string(data), err)
		}
		return res
	}
	r := chatRequest("dialogs", "")
	r.Unread = true
	res := run(r)
	if len(res.Dialogs) != 1 || res.NextCursor == "" || res.Dialogs[0].LastID != 27 || res.Dialogs[0].Mentions != 1 || !res.Dialogs[0].Forum {
		t.Fatal(res)
	}
	r.Cursor = res.NextCursor
	if next := run(r); next.NextCursor != "" || next.Dialogs == nil || len(next.Dialogs) != 0 {
		t.Fatal(next)
	}
	for _, op := range []string{"find", "members", "contacts"} {
		r := chatRequest(op, "")
		r.Query = "ali"
		if op == "members" {
			r.Target, r.Offset = "@Sandbox", 4
		}
		if result := run(r); len(result.Peers) != 1 || result.Peers[0].ID != 73 {
			t.Fatal(result)
		}
	}
	if result := run(chatRequest("topics", "@Sandbox")); len(result.Topics) != 1 || result.Topics[0].ID != 7 {
		t.Fatal(result)
	}
}

func TestPublicJoinPending(t *testing.T) {
	client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
		if req, ok := in.(*tg.ChannelsJoinChannelRequest); !ok || req.Channel.(*tg.InputChannel).ChannelID != 91 {
			t.Fatalf("unexpected call %T", in)
		}
		return tgerr.New(400, "INVITE_REQUEST_SENT")
	})
	res := runner.Execute(t.Context(), client, nil, chatRequest("chat join", "@Newsroom"))
	if !res.OK || res.Membership != "pending" {
		t.Fatal(res)
	}
}

func TestChatChanges(t *testing.T) {
	bus := new(runner.Events)
	for _, op := range []string{"read", "unread", "mute", "unmute", "archive", "unarchive", "leave", "chat join"} {
		t.Run(op, func(t *testing.T) {
			changes := 0
			client := fakeClient(bus, func(in bin.Encoder, out bin.Decoder) error {
				if h, ok := in.(*tg.MessagesGetHistoryRequest); ok {
					if op != "read" || h.Limit != 1 {
						t.Fatal(h)
					}
					out.(*tg.MessagesMessagesBox).Messages = &tg.MessagesChannelMessages{Messages: []tg.MessageClass{groupMessage(18, "latest")}}
					return nil
				}
				changes++
				switch r := in.(type) {
				case *tg.ChannelsReadHistoryRequest:
					if r.MaxID != 18 || r.Channel.(*tg.InputChannel).ChannelID != 90 {
						t.Fatal(r)
					}
				case *tg.MessagesMarkDialogUnreadRequest:
					if !r.Unread || r.Peer.(*tg.InputDialogPeer).Peer.(*tg.InputPeerChannel).ChannelID != 90 {
						t.Fatal(r)
					}
				case *tg.AccountUpdateNotifySettingsRequest:
					until, ok := r.Settings.GetMuteUntil()
					if !ok || (until > 0) != (op == "mute") || r.Peer.(*tg.InputNotifyPeer).Peer.(*tg.InputPeerChannel).ChannelID != 90 {
						t.Fatal(r)
					}
				case *tg.FoldersEditPeerFoldersRequest:
					if len(r.FolderPeers) != 1 || (r.FolderPeers[0].FolderID == 1) != (op == "archive") {
						t.Fatal(r)
					}
					out.(*tg.UpdatesBox).Updates = &tg.Updates{}
					return nil
				case *tg.ChannelsLeaveChannelRequest:
					if r.Channel.(*tg.InputChannel).ChannelID != 90 {
						t.Fatal(r)
					}
					out.(*tg.UpdatesBox).Updates = &tg.Updates{}
					return nil
				case *tg.ChannelsJoinChannelRequest:
					out.(*tg.MessagesChatInviteJoinResultBox).ChatInviteJoinResult = &tg.MessagesChatInviteJoinResultOk{Updates: &tg.Updates{}}
					return nil
				default:
					return fmt.Errorf("unexpected RPC %T", in)
				}
				out.(*tg.BoolBox).Bool = &tg.BoolTrue{}
				return nil
			})
			r := chatRequest(op, "@Sandbox")
			if op == "leave" {
				if res := runner.Execute(t.Context(), client, bus, r); res.OK || changes != 0 {
					t.Fatal("leave without --confirm", res)
				}
				r.Confirm = true
			}
			res := runner.Execute(t.Context(), client, bus, r)
			if !res.OK || changes != 1 || res.Chat != channelID(90) || op == "read" && res.MessageID != 18 || op == "chat join" && res.Membership != "joined" {
				t.Fatal(res)
			}
		})
	}
}

func TestGroupMembership(t *testing.T) {
	bus := new(runner.Events)
	invites := 0
	client := fakeClient(bus, func(in bin.Encoder, out bin.Decoder) error {
		switch r := in.(type) {
		case *tg.MessagesCreateChatRequest:
			if r.Title != "Hike" || len(r.Users) != 1 || r.Users[0].(*tg.InputUser).UserID != 73 {
				t.Fatal(r)
			}
			out.(*tg.MessagesInvitedUsers).Updates = &tg.Updates{Chats: []tg.ChatClass{&tg.Chat{Title: "Hike", Creator: true, ID: 56}}}
		case *tg.MessagesGetFullChatRequest:
			if r.ChatID != 56 {
				t.Fatal(r)
			}
			out.(*tg.MessagesChatFull).FullChat = &tg.ChatFull{ID: 56, Participants: &tg.ChatParticipants{ChatID: 56, Participants: []tg.ChatParticipantClass{&tg.ChatParticipant{UserID: 73}}}}
		case *tg.ChannelsGetParticipantRequest:
			if invites == 0 {
				return tgerr.New(400, "USER_NOT_PARTICIPANT")
			}
			out.(*tg.ChannelsChannelParticipant).Participant = &tg.ChannelParticipant{UserID: 73}
		case *tg.ChannelsInviteToChannelRequest:
			if len(r.Users) != 1 || r.Users[0].(*tg.InputUser).UserID != 73 {
				t.Fatal(r)
			}
			invites++
			out.(*tg.MessagesInvitedUsers).Updates = &tg.Updates{}
		default:
			return fmt.Errorf("unexpected RPC %T", in)
		}
		return nil
	})
	r := chatRequest("group create", "")
	r.User, r.Title = "@Alice", "Hike"
	if res := runner.Execute(t.Context(), client, bus, r); !res.OK || res.Chat != -56 || res.Peer.ID != 73 || res.Membership != "added" {
		t.Fatal(res)
	}
	r = chatRequest("group add", "@Sandbox")
	r.User = "@Alice"
	for _, membership := range []string{"added", "existing"} {
		if res := runner.Execute(t.Context(), client, bus, r); !res.OK || res.Membership != membership || invites != 1 {
			t.Fatal(res)
		}
	}
}

func TestOnlySendToResolvedTopic(t *testing.T) {
	bus := new(runner.Events)
	writes := 0
	client := fakeClient(bus, func(in bin.Encoder, out bin.Decoder) error {
		switch r := in.(type) {
		case *tg.MessagesGetForumTopicsByIDRequest:
			if r.Peer.(*tg.InputPeerChannel).ChannelID != 90 || len(r.Topics) != 1 {
				t.Fatal(r)
			}
			out.(*tg.MessagesForumTopics).Topics = []tg.ForumTopicClass{&tg.ForumTopic{Peer: &tg.PeerChannel{ChannelID: 90}, ID: 5}}
		case *tg.MessagesSendMessageRequest:
			writes++
			h := r.ReplyTo.(*tg.InputReplyToMessage)
			if h.ReplyToMsgID != 5 || h.TopMsgID != 0 {
				t.Fatal(h)
			}
			out.(*tg.UpdatesBox).Updates = &tg.UpdateShortSentMessage{ID: 99}
		default:
			return fmt.Errorf("unexpected RPC %T", in)
		}
		return nil
	})
	r := chatRequest("message send", "@Sandbox")
	r.Topic, r.Text = 12, "hello"
	if res := runner.Execute(t.Context(), client, bus, r); res.OK || writes != 0 {
		t.Fatal(res)
	}
	r.Topic = 5
	if res := runner.Execute(t.Context(), client, bus, r); !res.OK || res.Sent != 99 || writes != 1 {
		t.Fatal(res)
	}
}

func TestUncertainSendIsNotRetried(t *testing.T) {
	bus := new(runner.Events)
	calls := 0
	client := fakeClient(bus, func(in bin.Encoder, out bin.Decoder) error {
		r, ok := in.(*tg.MessagesSendMessageRequest)
		if !ok {
			return fmt.Errorf("unexpected RPC %T", in)
		}
		calls++
		first, second := privateMessage(11, "other"), privateMessage(12, "other")
		first.Out, second.Out = true, true
		updates := []tg.UpdateClass{&tg.UpdateNewMessage{Message: first}, &tg.UpdateNewMessage{Message: second}}
		if calls == 2 {
			updates = append(updates, &tg.UpdateMessageID{ID: 13, RandomID: r.RandomID})
		}
		out.(*tg.UpdatesBox).Updates = &tg.Updates{Updates: updates}
		return nil
	})
	r := chatRequest("message send", "@Alice")
	r.Text = "hello"
	res := runner.Execute(t.Context(), client, bus, r)
	if res.OK || res.Step != "send" || res.Sent != 0 || !strings.Contains(res.Error, "before retrying") || calls != 1 {
		t.Fatal(res, calls)
	}
	// A correlated acknowledgement wins even when other messages arrived.
	res = runner.Execute(t.Context(), client, bus, r)
	if !res.OK || res.Sent != 13 || calls != 2 {
		t.Fatal(res, calls)
	}
}

func TestSentIDOnlyFallsBackWithoutAMapping(t *testing.T) {
	peer := runner.Peer{ID: 73}
	m := privateMessage(11, "hello")
	m.Out = true
	u := &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateNewMessage{Message: m}}}
	if id := sentID(peer, 123, u); id != 11 {
		t.Fatal(id)
	}
	u.Updates = append(u.Updates, &tg.UpdateMessageID{RandomID: 456, ID: 11})
	if id := sentID(peer, 123, u); id != 0 {
		t.Fatalf("attributed another request's message %d to this send", id)
	}
}

func TestBotStartWithOnlyIncomingReply(t *testing.T) {
	bus := new(runner.Events)
	client := fakeClient(bus, func(in bin.Encoder, out bin.Decoder) error {
		switch in.(type) {
		case *tg.MessagesGetHistoryRequest:
			out.(*tg.MessagesMessagesBox).Messages = &tg.MessagesMessages{}
		case *tg.MessagesStartBotRequest:
			reply := &tg.Message{ID: 42, PeerID: &tg.PeerUser{UserID: 42}, Message: "ready"}
			out.(*tg.UpdatesBox).Updates = &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateNewMessage{Message: reply}}}
		default:
			return fmt.Errorf("unexpected RPC %T", in)
		}
		return nil
	})
	r := chatRequest("start", "@ExampleBot")
	r.Expect, r.Payload = "ready", "run"
	res := runner.Execute(t.Context(), client, bus, r)
	if !res.OK || res.Sent != 0 || res.Reply == nil || res.Reply.Text != "ready" {
		t.Fatal(res)
	}
}

func TestPinnedDialogCursor(t *testing.T) {
	client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
		r := in.(*tg.MessagesGetDialogsRequest)
		page := &tg.MessagesDialogsSlice{Count: 3}
		for i := 1; i <= r.Limit && i <= 3; i++ {
			uid := int64(i)
			peer := &tg.PeerUser{UserID: uid}
			page.Dialogs = append(page.Dialogs, &tg.Dialog{Peer: peer, TopMessage: i, Pinned: i <= 2})
			page.Users = append(page.Users, &tg.User{ID: uid})
			page.Messages = append(page.Messages, &tg.Message{ID: i, PeerID: peer, Date: 100 + i})
		}
		out.(*tg.MessagesDialogsBox).Dialogs = page
		return nil
	})
	r := chatRequest("dialogs", "")
	r.Limit = 1
	for _, id := range []int64{1, 2, 3} {
		res := runner.Execute(t.Context(), client, nil, r)
		if !res.OK || len(res.Dialogs) != 1 || res.Dialogs[0].ID != id || (id == 3) != (res.NextCursor == "") {
			t.Fatal(res)
		}
		r.Cursor = res.NextCursor
	}
}

func TestChannelReadVerifiesFalseAcknowledgement(t *testing.T) {
	for _, tc := range []struct {
		name   string
		dialog *tg.Dialog
		wantOK bool
	}{
		{"already read outgoing history", &tg.Dialog{Peer: &tg.PeerChannel{ChannelID: 90}, TopMessage: 10}, true},
		{"newer unread messages", &tg.Dialog{Peer: &tg.PeerChannel{ChannelID: 90}, TopMessage: 12, ReadInboxMaxID: 10, UnreadCount: 2}, true},
		{"still unread", &tg.Dialog{Peer: &tg.PeerChannel{ChannelID: 90}, TopMessage: 10, ReadInboxMaxID: 9, UnreadCount: 1}, false},
		{"manual marker remains", &tg.Dialog{Peer: &tg.PeerChannel{ChannelID: 90}, TopMessage: 10, ReadInboxMaxID: 10, UnreadMark: true}, false},
		{"stale snapshot", &tg.Dialog{Peer: &tg.PeerChannel{ChannelID: 90}, TopMessage: 9}, false},
		{"wrong channel", &tg.Dialog{Peer: &tg.PeerChannel{ChannelID: 91}, TopMessage: 10, ReadInboxMaxID: 10}, false},
		{"missing dialog", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reads, checks := 0, 0
			client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
				switch r := in.(type) {
				case *tg.ChannelsReadHistoryRequest:
					reads++
					if r.Channel.(*tg.InputChannel).ChannelID != 90 || r.MaxID != 10 {
						t.Fatal(r)
					}
					out.(*tg.BoolBox).Bool = &tg.BoolFalse{}
				case *tg.MessagesGetPeerDialogsRequest:
					checks++
					if len(r.Peers) != 1 || r.Peers[0].(*tg.InputDialogPeer).Peer.(*tg.InputPeerChannel).ChannelID != 90 {
						t.Fatal(r)
					}
					if tc.dialog != nil {
						out.(*tg.MessagesPeerDialogs).Dialogs = []tg.DialogClass{tc.dialog}
					}
				default:
					t.Fatalf("unexpected call %T", in)
				}
				return nil
			})
			err := client.Read(t.Context(), runner.Peer{Kind: "supergroup", ID: channelID(90), Hash: 99}, 10)
			if (err == nil) != tc.wantOK || reads != 1 || checks != 1 {
				t.Fatalf("read: %v, writes: %d, checks: %d", err, reads, checks)
			}
		})
	}
}

func TestGroupCreateReportsMissingInviteeAfterCreation(t *testing.T) {
	bus := new(runner.Events)
	client := fakeClient(bus, func(in bin.Encoder, out bin.Decoder) error {
		if _, ok := in.(*tg.MessagesCreateChatRequest); !ok {
			t.Fatalf("unexpected call after rejected invite: %T", in)
		}
		*out.(*tg.MessagesInvitedUsers) = tg.MessagesInvitedUsers{
			Updates:         &tg.Updates{Chats: []tg.ChatClass{&tg.Chat{Title: "Hike", Creator: true, ID: 56}}},
			MissingInvitees: []tg.MissingInvitee{{UserID: 73}},
		}
		return nil
	})
	r := chatRequest("group create", "")
	r.User, r.Title = "@Alice", "Hike"
	res := runner.Execute(t.Context(), client, bus, r)
	if res.OK || res.Chat != -56 || res.Membership != "" || !slices.Equal(res.Done, []string{"created"}) ||
		!strings.Contains(res.Error, "not added") {
		t.Fatal(res)
	}
}
