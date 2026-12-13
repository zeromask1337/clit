package mt

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"clit/internal/runner"
	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

func checkForumPeer(t *testing.T, peer tg.InputPeerClass) {
	t.Helper()
	p, ok := peer.(*tg.InputPeerChannel)
	if !ok || p.ChannelID != 90 || p.AccessHash != 99 {
		t.Fatal("wrong forum peer", peer)
	}
}

func TestForumToggle(t *testing.T) {
	for _, op := range []string{"forum enable", "forum disable"} {
		t.Run(op, func(t *testing.T) {
			enable := op == "forum enable"
			writes, applied := 0, 0
			client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
				switch req := in.(type) {
				case *tg.ChannelsGetChannelsRequest:
					out.(*tg.MessagesChatsBox).Chats = &tg.MessagesChats{Chats: []tg.ChatClass{
						&tg.Channel{ID: 90, AccessHash: 99, Megagroup: true, Forum: !enable},
					}}
				case *tg.ChannelsToggleForumRequest:
					ch := req.Channel.(*tg.InputChannel)
					if ch.ChannelID != 90 || ch.AccessHash != 99 || req.Enabled != enable || req.Tabs || req.Sidebar {
						t.Fatal(req)
					}
					writes++
					out.(*tg.UpdatesBox).Updates = &tg.Updates{}
				default:
					t.Fatalf("unexpected call %T", in)
				}
				return nil
			})
			client.apply = func(context.Context, tg.UpdatesClass) error { applied++; return nil }
			r := chatRequest(op, "-1000000000090")
			r.Confirm = !enable
			res := runner.Execute(t.Context(), client, nil, r)
			if !res.OK || res.Action != op || res.Chat != channelID(90) || applied != 1 || writes != 1 {
				t.Fatal(res, writes, applied)
			}
		})
	}
}

func TestForumTargetGuards(t *testing.T) {
	for _, tc := range []struct{ op, target string }{
		{"forum enable", "@Newsroom"}, {"forum enable", "@Sandbox"}, {"forum disable", "@Alice"},
		{"topic create", "-1000000000090"}, {"topic pin", "@Newsroom"}, {"topics", "@Alice"},
	} {
		client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
			if _, ok := in.(*tg.ChannelsGetChannelsRequest); !ok {
				t.Fatalf("unexpected call %T", in)
			}
			out.(*tg.MessagesChatsBox).Chats = &tg.MessagesChats{Chats: []tg.ChatClass{&tg.Channel{ID: 90, Megagroup: true}}}
			return nil
		})
		r := chatRequest(tc.op, tc.target)
		switch tc.op {
		case "topic pin":
			r.Topic = 3
		case "forum disable":
			r.Confirm = true
		case "topic create":
			r.Title = "News"
		}
		if res := runner.Execute(t.Context(), client, nil, r); res.OK || res.Step == "validate" {
			t.Fatal(tc, res)
		}
	}
}

func TestForumTopicWrites(t *testing.T) {
	for _, tc := range []struct {
		op          string
		id          int
		title, icon string
	}{
		{"topic edit", 1, "Lobby", ""}, {"topic edit", 8, "Work", "9212345678901234567"},
		{"topic edit", 8, "", "0"}, {"topic close", 8, "", ""}, {"topic reopen", 1, "", ""},
		{"topic hide", 1, "", ""}, {"topic unhide", 1, "", ""},
		{"topic pin", 8, "", ""}, {"topic unpin", 8, "", ""}, {"topic delete", 8, "", ""},
	} {
		t.Run(tc.op, func(t *testing.T) {
			checks, writes, applied := 0, 0, 0
			client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
				switch req := in.(type) {
				case *tg.MessagesGetForumTopicsByIDRequest:
					checkForumPeer(t, req.Peer)
					if !slices.Equal(req.Topics, []int{tc.id}) || writes != 0 {
						t.Fatal(req, writes)
					}
					checks++
					out.(*tg.MessagesForumTopics).Topics = []tg.ForumTopicClass{
						&tg.ForumTopic{ID: tc.id, Peer: &tg.PeerChannel{ChannelID: 90}},
					}
					return nil
				case *tg.MessagesEditForumTopicRequest:
					checkForumPeer(t, req.Peer)
					title, hasTitle := req.GetTitle()
					icon, hasIcon := req.GetIconEmojiID()
					closed, hasClosed := req.GetClosed()
					hidden, hasHidden := req.GetHidden()
					if req.TopicID != tc.id || hasTitle != (tc.title != "") || title != tc.title ||
						hasIcon != (tc.icon != "") || (tc.icon == "0" && icon != 0) || (tc.icon != "" && tc.icon != "0" && icon != 9212345678901234567) ||
						hasClosed != (tc.op == "topic close" || tc.op == "topic reopen") || closed != (tc.op == "topic close") ||
						hasHidden != (tc.op == "topic hide" || tc.op == "topic unhide") || hidden != (tc.op == "topic hide") {
						t.Fatal(req)
					}
				case *tg.MessagesUpdatePinnedForumTopicRequest:
					checkForumPeer(t, req.Peer)
					if req.TopicID != tc.id || req.Pinned != (tc.op == "topic pin") {
						t.Fatal(req)
					}
				case *tg.MessagesDeleteTopicHistoryRequest:
					checkForumPeer(t, req.Peer)
					if req.TopMsgID != tc.id || tc.op != "topic delete" {
						t.Fatal(req)
					}
					writes++
					if writes == 1 {
						out.(*tg.MessagesAffectedHistory).Offset = 5
					}
					return nil
				default:
					t.Fatalf("unexpected call %T", in)
				}
				writes++
				out.(*tg.UpdatesBox).Updates = &tg.Updates{}
				return nil
			})
			client.apply = func(context.Context, tg.UpdatesClass) error { applied++; return nil }
			r := chatRequest(tc.op, "@Sandbox")
			r.Title, r.TopicIcon, r.Topic, r.Confirm = tc.title, tc.icon, tc.id, tc.op == "topic delete"
			res := runner.Execute(t.Context(), client, nil, r)
			if !res.OK || res.TopicID != tc.id || res.Chat != channelID(90) || res.Action != tc.op || checks != 1 {
				t.Fatal(res, checks)
			}
			if tc.op == "topic delete" {
				if writes != 2 || applied != 0 {
					t.Fatal(writes, applied)
				}
			} else if writes != 1 || applied != 1 {
				t.Fatal(writes, applied)
			}
		})
	}
}

func TestForumMutationsRejectWrongTopic(t *testing.T) {
	for _, op := range []string{"topic edit", "topic hide", "topic close", "topic pin", "topic delete"} {
		t.Run(op, func(t *testing.T) {
			r := chatRequest(op, "@Sandbox")
			r.Topic, r.Confirm = 7, op == "topic delete"
			if op == "topic hide" {
				r.Topic = 1
			}
			if op == "topic edit" {
				r.Title = "Private"
			}
			client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
				if _, ok := in.(*tg.MessagesGetForumTopicsByIDRequest); !ok {
					t.Fatalf("unexpected write %T", in)
				}
				out.(*tg.MessagesForumTopics).Topics = []tg.ForumTopicClass{
					&tg.ForumTopic{Peer: &tg.PeerChannel{ChannelID: 91}, ID: r.Topic},
					&tg.ForumTopic{Peer: &tg.PeerChannel{ChannelID: 90}, ID: r.Topic + 1},
					&tg.ForumTopicDeleted{ID: r.Topic},
				}
				return nil
			})
			res := runner.Execute(t.Context(), client, nil, r)
			if res.OK || res.Step != "check topic" || res.TopicID != 0 || !strings.Contains(res.Error, "topic missing") {
				t.Fatal(res)
			}
		})
	}
}

func TestForumTopicCreate(t *testing.T) {
	created := func(id int, channel int64, outgoing bool) tg.UpdateClass {
		return &tg.UpdateNewChannelMessage{Message: &tg.MessageService{
			PeerID: &tg.PeerChannel{ChannelID: channel}, ID: id, Out: outgoing,
			Action: &tg.MessageActionTopicCreate{Title: "Private"},
		}}
	}
	for _, tc := range []struct {
		name      string
		updates   []tg.UpdateClass
		mapping   bool
		lookup    int64
		wantTopic int
	}{
		{"mapped", []tg.UpdateClass{created(8, 91, true), created(7, 90, false)}, true, 0, 7},
		{"service only", []tg.UpdateClass{created(7, 90, true)}, false, 0, 7},
		{"mapping verified", nil, true, 90, 7},
		{"mapping wrong peer", nil, true, 91, 0},
		{"foreign service", []tg.UpdateClass{created(7, 91, true)}, false, 0, 0},
		{"incoming service", []tg.UpdateClass{created(7, 90, false)}, false, 0, 0},
		{"ambiguous", []tg.UpdateClass{created(7, 90, true), created(8, 90, true)}, false, 0, 0},
		{"General", []tg.UpdateClass{created(1, 90, true)}, false, 0, 0},
		{"unrelated mapping", []tg.UpdateClass{created(7, 90, true), &tg.UpdateMessageID{ID: 8}}, false, 0, 0},
		{"no updates", nil, false, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var writes, lookups, applied int
			client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
				switch req := in.(type) {
				case *tg.MessagesCreateForumTopicRequest:
					checkForumPeer(t, req.Peer)
					color, hasColor := req.GetIconColor()
					icon, hasIcon := req.GetIconEmojiID()
					if !hasColor || color != 0x6FB9F0 || !hasIcon || icon != 9212345678901234567 || req.Title != "Private" || req.RandomID == 0 {
						t.Fatal(req)
					}
					writes++
					updates := tc.updates
					if tc.mapping {
						updates = append(updates, &tg.UpdateMessageID{RandomID: req.RandomID, ID: 7})
					}
					out.(*tg.UpdatesBox).Updates = &tg.UpdatesCombined{Updates: updates}
				case *tg.MessagesGetForumTopicsByIDRequest:
					checkForumPeer(t, req.Peer)
					if !slices.Equal(req.Topics, []int{7}) || tc.lookup == 0 {
						t.Fatal(req)
					}
					lookups++
					out.(*tg.MessagesForumTopics).Topics = []tg.ForumTopicClass{
						&tg.ForumTopic{Peer: &tg.PeerChannel{ChannelID: tc.lookup}, ID: 7},
					}
				default:
					t.Fatalf("unexpected call %T", in)
				}
				return nil
			})
			client.apply = func(context.Context, tg.UpdatesClass) error { applied++; return nil }
			r := chatRequest("topic create", "@Sandbox")
			r.Title, r.TopicIcon, r.TopicColor = "Private", "9212345678901234567", "6fb9f0"
			res := runner.Execute(t.Context(), client, nil, r)
			if res.OK != (tc.wantTopic > 0) || res.TopicID != tc.wantTopic || writes != 1 || applied != 1 || (lookups == 1) != (tc.lookup != 0) {
				t.Fatal(res, writes, applied, lookups)
			}
			data, err := json.Marshal(res)
			if err != nil || strings.Contains(string(data), "Private") || strings.Contains(string(data), "hash") {
				t.Fatal(err, string(data))
			}
		})
	}
}

func TestForumTopicPages(t *testing.T) {
	for _, orderByCreate := range []bool{false, true} {
		calls := 0
		date := 150
		if orderByCreate {
			date = 100
		}
		client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
			req := in.(*tg.MessagesGetForumTopicsRequest)
			checkForumPeer(t, req.Peer)
			if q, ok := req.GetQ(); !ok || q != "Work" || req.Limit != 2 {
				t.Fatal(req)
			}
			calls++
			list := out.(*tg.MessagesForumTopics)
			list.OrderByCreateDate, list.Count = orderByCreate, 3
			peer := &tg.PeerChannel{ChannelID: 90}
			switch calls {
			case 1:
				if req.OffsetID != 0 || req.OffsetDate != 0 || req.OffsetTopic != 0 {
					t.Fatal(req)
				}
				list.Topics = []tg.ForumTopicClass{&tg.ForumTopic{
					Peer: peer, ID: 7, Date: 100, TopMessage: 50, Title: "Work", Pinned: true, UnreadCount: 6,
					IconColor: 0x6FB9F0, IconEmojiID: 9212345678901234567,
				}}
				list.Messages = []tg.MessageClass{
					&tg.Message{PeerID: &tg.PeerChannel{ChannelID: 91}, ID: 50, Date: 199},
					&tg.MessageService{PeerID: peer, ID: 50, Date: 150},
				}
				list.Chats = []tg.ChatClass{&tg.Channel{ID: 90, AccessHash: 9876543210}}
				list.Users = []tg.UserClass{&tg.User{ID: 21, Phone: "secret"}}
			case 2:
				if req.OffsetID != 50 || req.OffsetDate != date || req.OffsetTopic != 7 {
					t.Fatal(req)
				}
				list.Topics = []tg.ForumTopicClass{
					&tg.ForumTopic{Peer: peer, ID: 1, Date: 91, TopMessage: 42, Title: "Work chat", Hidden: true, Closed: true},
					&tg.ForumTopicDeleted{ID: 6},
				}
				list.Messages = []tg.MessageClass{&tg.Message{PeerID: peer, ID: 42, Date: 135}}
			default:
				t.Fatal("unexpected page")
			}
			return nil
		})
		r := chatRequest("topics", "@Sandbox")
		r.Query, r.Limit = "Work", 2
		first := runner.Execute(t.Context(), client, nil, r)
		if !first.OK || len(first.Topics) != 1 || first.NextCursor == "" || !first.Topics[0].Pinned ||
			first.Topics[0].Unread != 6 || first.Topics[0].IconColor != "6FB9F0" || first.Topics[0].IconEmojiID != "9212345678901234567" {
			t.Fatal(first)
		}
		data, err := json.Marshal(first)
		if err != nil || strings.Contains(string(data), "9876543210") || strings.Contains(string(data), "secret") {
			t.Fatal(string(data), err)
		}
		r.Cursor = strings.Replace(first.NextCursor, "-1000000000090", "-1000000000091", 1)
		if res := runner.Execute(t.Context(), client, nil, r); res.OK || calls != 1 {
			t.Fatal("cross-chat cursor was accepted", res)
		}
		r.Cursor = first.NextCursor
		second := runner.Execute(t.Context(), client, nil, r)
		if !second.OK || len(second.Topics) != 1 || !second.Topics[0].Hidden || !second.Topics[0].Closed || second.NextCursor != "" || calls != 2 {
			t.Fatal(second)
		}
	}
}

func TestForumTopicPageSkipsForeignData(t *testing.T) {
	client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
		list := out.(*tg.MessagesForumTopics)
		list.Count = 9
		list.Topics = []tg.ForumTopicClass{
			&tg.ForumTopic{Peer: &tg.PeerChannel{ChannelID: 91}, ID: 7, Title: "foreign"},
			&tg.ForumTopic{Peer: &tg.PeerChannel{ChannelID: 90}, ID: 8, Date: 77, TopMessage: 22},
		}
		list.Messages = []tg.MessageClass{&tg.Message{PeerID: &tg.PeerChannel{ChannelID: 91}, ID: 22, Date: 88}}
		return nil
	})
	res := runner.Execute(t.Context(), client, nil, chatRequest("topics", "@Sandbox"))
	if !res.OK || len(res.Topics) != 1 || res.Topics[0].ID != 8 || res.NextCursor != "" {
		t.Fatal(res)
	}
}

func TestForumFailuresAreSafe(t *testing.T) {
	for _, tc := range []struct {
		rpcError error
		want     string
	}{
		{tgerr.New(400, "CHAT_ADMIN_REQUIRED"), "admin"},
		{errors.New("access hash 12345 for secret operation"), "failed"},
	} {
		client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
			return tc.rpcError
		})
		r := chatRequest("topic create", "@Sandbox")
		r.Title, r.Debug = "secret", true
		res := runner.Execute(t.Context(), client, nil, r)
		data, err := json.Marshal(res)
		if err != nil || res.OK || !strings.Contains(res.Error, tc.want) || strings.Contains(string(data), "secret") || strings.Contains(string(data), "12345") {
			t.Fatal(string(data), err)
		}
	}
}

func TestForumDeleteBound(t *testing.T) {
	calls := 0
	client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
		calls++
		if calls > 100 {
			t.Fatal("unbounded deletion")
		}
		out.(*tg.MessagesAffectedHistory).Offset = 1
		return nil
	})
	p := runner.Peer{Kind: "supergroup", Forum: true, ID: channelID(90)}
	if err := client.DeleteTopic(t.Context(), p, 1); err == nil || calls != 0 {
		t.Fatal(err, calls)
	}
	if err := client.DeleteTopic(t.Context(), p, 8); err == nil || calls == 0 {
		t.Fatal(err, calls)
	}
}

func TestForumDeleteCancellation(t *testing.T) {
	for _, cancelDuring := range []string{"lookup", "delete"} {
		t.Run(cancelDuring, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			writes := 0
			client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
				switch in.(type) {
				case *tg.MessagesGetForumTopicsByIDRequest:
					out.(*tg.MessagesForumTopics).Topics = []tg.ForumTopicClass{
						&tg.ForumTopic{Peer: &tg.PeerChannel{ChannelID: 90}, ID: 8},
					}
					if cancelDuring == "lookup" {
						cancel()
					}
				case *tg.MessagesDeleteTopicHistoryRequest:
					writes++
					out.(*tg.MessagesAffectedHistory).Offset = 1
					cancel()
				default:
					t.Fatalf("unexpected call %T", in)
				}
				return nil
			})
			r := chatRequest("topic delete", "@Sandbox")
			r.Confirm, r.Topic = true, 8
			res := runner.Execute(ctx, client, nil, r)
			if res.OK || (cancelDuring == "lookup" && writes != 0) ||
				(cancelDuring == "delete" && (writes != 1 || !strings.Contains(res.Error, "incomplete"))) {
				t.Fatal(res, writes)
			}
		})
	}
}
