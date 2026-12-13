package mt

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"clit/internal/runner"
	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
)

func TestInboxScopedSearchFilters(t *testing.T) {
	calls := 0
	client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
		req, ok := in.(*tg.MessagesSearchRequest)
		if !ok {
			t.Fatalf("unexpected RPC %T", in)
		}
		calls++
		if req.Peer.(*tg.InputPeerChannel).ChannelID != 90 || req.FromID.(*tg.InputPeerUser).UserID != 42 ||
			req.MinDate != 86400 || req.MaxDate != 172800 || req.OffsetID != 70 || req.TopMsgID != 5 || req.Limit != 9 || req.Q != "" {
			t.Fatal(req)
		}
		switch calls {
		case 1:
			if _, ok := req.Filter.(*tg.InputMessagesFilterDocument); !ok {
				t.Fatal(req)
			}
		case 2:
			if _, ok := req.Filter.(*tg.InputMessagesFilterEmpty); !ok {
				t.Fatal(req)
			}
		}
		var messages []tg.MessageClass
		for i, date := range []int{172800, 172799, 86401, 86400} {
			m := groupMessage(65-i, "match")
			m.Date = date
			m.ReplyTo = &tg.MessageReplyHeader{ReplyToTopID: 5, ReplyToMsgID: 30, ForumTopic: true}
			messages = append(messages, m)
		}
		out.(*tg.MessagesMessagesBox).Messages = &tg.MessagesChannelMessages{Messages: messages}
		return nil
	})
	r := chatRequest("search", "@Sandbox")
	r.From, r.Topic, r.Before, r.Limit = "@ExampleBot", 5, 70, 9
	r.MinDate, r.MaxDate = "1970-01-02", "1970-01-03T02:00:00+02:00"
	for _, filter := range []string{"document", ""} {
		r.Filter = filter
		res := runner.Execute(t.Context(), client, nil, r)
		if !res.OK || len(res.Messages) != 2 || res.Messages[0].ID != 64 || res.Messages[1].ID != 63 {
			t.Fatal(res)
		}
	}
	for _, name := range strings.Fields(runner.SearchFilters) {
		if filter, err := inboxMessageFilter(name); err != nil || filter == nil {
			t.Errorf("missing filter %q", name)
		}
	}
	if _, err := inboxMessageFilter("unknown"); err == nil {
		t.Error("unknown filter accepted")
	}
}

func TestInboxGlobalSearchPaging(t *testing.T) {
	calls := 0
	client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
		req, ok := in.(*tg.MessagesSearchGlobalRequest)
		if !ok {
			t.Fatalf("unexpected RPC %T", in)
		}
		calls++
		if _, ok := req.Filter.(*tg.InputMessagesFilterPhotos); !ok || req.Q != "invoice" || req.MinDate != 50 ||
			req.MaxDate != 200 || !req.GroupsOnly || req.UsersOnly || req.BroadcastsOnly || req.Limit != 2 {
			t.Fatal(req)
		}
		if id, ok := req.GetFolderID(); !ok || id != 1 {
			t.Fatal("expected archive scope")
		}
		page := &tg.MessagesMessagesSlice{Count: 30, Chats: []tg.ChatClass{&tg.Channel{ID: 90, AccessHash: 912345678, Megagroup: true, Title: "Team"}}}
		switch calls {
		case 1:
			if _, ok := req.OffsetPeer.(*tg.InputPeerEmpty); !ok || req.OffsetID != 0 || req.OffsetRate != 0 {
				t.Fatal("wrong first page")
			}
			// Every hit is excluded locally. The cursor must use the last
			// raw hit and Telegram's opaque next_rate anyway.
			for _, id := range []int{48, 47} {
				m := groupMessage(id, "secret")
				m.Date, m.FromID = 140, &tg.PeerUser{UserID: 73}
				page.Messages = append(page.Messages, m)
			}
			page.SetNextRate(550)
		case 2:
			if p := req.OffsetPeer.(*tg.InputPeerChannel); p.ChannelID != 90 || p.AccessHash != 0 || req.OffsetRate != 550 || req.OffsetID != 47 {
				t.Fatal(req)
			}
			m := groupMessage(46, "yes")
			m.Date = 125
			other := &tg.Message{ID: 110, Date: 110, PeerID: &tg.PeerChat{ChatID: 18}, FromID: &tg.PeerUser{UserID: 73}, Message: "secret"}
			page.Messages = []tg.MessageClass{m, other}
		case 3:
			if req.OffsetPeer.(*tg.InputPeerChat).ChatID != 18 || req.OffsetRate != 110 || req.OffsetID != 110 {
				t.Fatal(req)
			}
		default:
			t.Fatal("paging must be explicit")
		}
		out.(*tg.MessagesMessagesBox).Messages = page
		return nil
	})
	r := chatRequest("search-all", "")
	r.Query, r.Filter, r.MinDate, r.MaxDate = "invoice", "photo", "50", "200"
	r.From, r.SearchType, r.Limit, r.Archived = "@ExampleBot", "groups", 2, true
	for i, cursor := range []string{"s:-1000000000090:550:47", "s:-18:110:110", ""} {
		res := runner.Execute(t.Context(), client, nil, r)
		data := inboxJSON(t, res)
		if !res.OK || calls != i+1 || res.NextCursor != cursor {
			t.Fatal(data)
		}
		if i == 1 {
			if len(res.Messages) != 1 || res.Messages[0].ChatName != "Team" || res.Messages[0].ID != 46 {
				t.Fatal(data)
			}
		} else if !strings.Contains(data, `"messages":[]`) {
			t.Fatal(data)
		}
		r.Cursor = res.NextCursor
	}
}

func TestInboxSearchDefaultsAndEnd(t *testing.T) {
	for _, scope := range []string{"", "users", "groups", "channels"} {
		t.Run(scope, func(t *testing.T) {
			client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
				req := in.(*tg.MessagesSearchGlobalRequest)
				if _, set := req.GetFolderID(); set || req.GroupsOnly != (scope == "groups") ||
					req.BroadcastsOnly != (scope == "channels") || req.UsersOnly != (scope == "users") {
					t.Fatal(req)
				}
				if scope == "" {
					if _, ok := req.Filter.(*tg.InputMessagesFilterEmpty); !ok || req.Q != "old" {
						t.Fatal("default text search changed", req)
					}
				} else if _, ok := req.Filter.(*tg.InputMessagesFilterVideo); !ok || req.Q != "" {
					t.Fatal("filter-only global search", req)
				}
				out.(*tg.MessagesMessagesBox).Messages = &tg.MessagesMessagesSlice{Count: 1, Messages: []tg.MessageClass{privateMessage(5, "ok")}}
				return nil
			})
			r := chatRequest("search-all", "")
			r.SearchType = scope
			if scope == "" {
				r.Query = "old"
			} else {
				r.Filter = "video"
			}
			res := runner.Execute(t.Context(), client, nil, r)
			if !res.OK || res.NextCursor != "" || len(res.Messages) != 1 {
				t.Fatal(res)
			}
		})
	}
	page := &tg.MessagesMessagesSlice{Count: 9, Messages: []tg.MessageClass{privateMessage(7, "hit"), &tg.MessageEmpty{ID: 6}}}
	cur := runner.SearchCursor{Peer: 73, Message: 7, Rate: 1400000010}
	if next := nextSearchCursor(page, runner.SearchCursor{}); next != cur.String() {
		t.Fatal(next)
	}
	if next := nextSearchCursor(page, cur); next != "" {
		t.Fatal("non-advancing cursor", next)
	}
}

func TestInboxDialogFolderPaging(t *testing.T) {
	folder := &tg.DialogFilter{ID: 6, Contacts: true, Groups: true, ExcludeRead: true, ExcludeMuted: true, ExcludeArchived: true,
		IncludePeers: []tg.InputPeerClass{&tg.InputPeerUser{UserID: 12, AccessHash: 912345678}},
		PinnedPeers:  []tg.InputPeerClass{&tg.InputPeerUser{UserID: 13, AccessHash: 912345678}},
		ExcludePeers: []tg.InputPeerClass{&tg.InputPeerUser{UserID: 11, AccessHash: 912345678}}}
	calls := 0
	client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
		switch req := in.(type) {
		case *tg.MessagesGetDialogFiltersRequest:
			out.(*tg.MessagesDialogFilters).Filters = []tg.DialogFilterClass{folder}
		case *tg.MessagesGetDialogsRequest:
			calls++
			if _, set := req.GetFolderID(); set || req.Limit != 100 {
				t.Fatalf("custom ID used as a peer folder %+v", req)
			}
			page := &tg.MessagesDialogsSlice{Count: 50}
			switch calls {
			case 1:
				for i := 10; i <= 16; i++ {
					id := int64(i)
					user := &tg.User{ID: id, Contact: i != 10, AccessHash: 912345678}
					d := &tg.Dialog{Peer: &tg.PeerUser{UserID: id}, TopMessage: i, UnreadCount: 1}
					switch i {
					case 12, 14:
						d.FolderID = 1
					case 13, 15:
						d.UnreadCount = 0
					case 16:
						d.NotifySettings.MuteUntil = 2147483647
					}
					page.Users = append(page.Users, user)
					page.Dialogs = append(page.Dialogs, d)
					page.Messages = append(page.Messages, &tg.Message{ID: i, Date: 100 + i, PeerID: d.Peer, Message: "secret"})
				}
			case 2:
				if req.OffsetPeer.(*tg.InputPeerUser).UserID != 16 || req.OffsetID != 16 || req.OffsetDate != 116 || !req.ExcludePinned {
					t.Fatal(req)
				}
				d := &tg.Dialog{Peer: &tg.PeerUser{UserID: 17}, TopMessage: 50, UnreadMark: true}
				page.Users = []tg.UserClass{&tg.User{ID: 17, Contact: true}}
				page.Dialogs = []tg.DialogClass{d}
				page.Messages = []tg.MessageClass{&tg.Message{ID: 50, Date: 110, PeerID: d.Peer}}
				page.Count = 1
			}
			out.(*tg.MessagesDialogsBox).Dialogs = page
		default:
			t.Fatalf("unexpected RPC %T", in)
		}
		return nil
	})
	r := chatRequest("dialogs", "")
	r.Folder = 6
	first := runner.Execute(t.Context(), client, nil, r)
	inboxJSON(t, first)
	if !first.OK || len(first.Dialogs) != 2 || first.Dialogs[0].ID != 12 || first.Dialogs[1].ID != 13 || first.NextCursor == "" {
		t.Fatal(first)
	}
	r.Cursor = first.NextCursor
	last := runner.Execute(t.Context(), client, nil, r)
	if !last.OK || len(last.Dialogs) != 1 || last.Dialogs[0].ID != 17 || last.NextCursor != "" {
		t.Fatal(last)
	}
	r.Folder = 7
	if bad := runner.Execute(t.Context(), client, nil, r); bad.OK || calls != 2 {
		t.Fatal("missing filter must never fall back to all dialogs")
	}
}

func TestInboxGlobalCustomFolder(t *testing.T) {
	f := &tg.DialogFilter{ID: 3, Groups: true, ExcludeRead: true, IncludePeers: []tg.InputPeerClass{&tg.InputPeerUser{UserID: 73}}}
	team := &tg.Channel{ID: 90, AccessHash: 912345678, Megagroup: true}
	lookups := 0
	client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
		switch req := in.(type) {
		case *tg.MessagesGetDialogFiltersRequest:
			out.(*tg.MessagesDialogFilters).Filters = []tg.DialogFilterClass{f}
		case *tg.MessagesSearchGlobalRequest:
			if _, set := req.GetFolderID(); set {
				t.Fatal("custom folders are local filters")
			}
			out.(*tg.MessagesMessagesBox).Messages = &tg.MessagesMessages{Chats: []tg.ChatClass{team},
				Messages: []tg.MessageClass{groupMessage(40, "hit"), privateMessage(7, "OK"), groupMessage(38, "hit")}}
		case *tg.MessagesGetPeerDialogsRequest:
			lookups++
			if len(req.Peers) != 1 || req.Peers[0].(*tg.InputDialogPeer).Peer.(*tg.InputPeerChannel).AccessHash != 912345678 {
				t.Fatal("expected one deduplicated lookup")
			}
			page := out.(*tg.MessagesPeerDialogs)
			page.Chats = []tg.ChatClass{team}
			page.Dialogs = []tg.DialogClass{&tg.Dialog{Peer: &tg.PeerChannel{ChannelID: 90}, UnreadCount: lookups - 1}}
		default:
			return fmt.Errorf("unexpected RPC %T", in)
		}
		return nil
	})
	r := chatRequest("search-all", "")
	r.Folder, r.Query = 3, "test"
	for i, want := range [][]int{{7}, {40, 7, 38}, {7}} {
		if i == 2 {
			f.Groups = false
		}
		res := runner.Execute(t.Context(), client, nil, r)
		inboxJSON(t, res)
		var ids []int
		for _, m := range res.Messages {
			ids = append(ids, m.ID)
		}
		if !res.OK || !slices.Equal(ids, want) || lookups != min(i+1, 2) {
			t.Fatal(res, lookups)
		}
	}
}

func TestInboxGlobalSenderIncludingServiceAndOutgoing(t *testing.T) {
	client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
		switch in.(type) {
		case *tg.UsersGetUsersRequest:
			out.(*tg.UserClassVector).Elems = []tg.UserClass{&tg.User{ID: 11, Self: true}}
		case *tg.MessagesSearchGlobalRequest:
			outgoing := privateMessage(7, "mine")
			outgoing.Out = true
			out.(*tg.MessagesMessagesBox).Messages = &tg.MessagesMessages{Messages: []tg.MessageClass{
				outgoing,
				&tg.MessageService{ID: 6, PeerID: &tg.PeerChannel{ChannelID: 90}, FromID: &tg.PeerUser{UserID: 73}},
				groupMessage(5, "secret"),
			}}
		default:
			t.Fatalf("unexpected RPC %T", in)
		}
		return nil
	})
	for _, tc := range []struct {
		from string
		id   int
	}{{"me", 7}, {"@Alice", 6}} {
		r := chatRequest("search-all", "")
		r.Query, r.From = "example", tc.from
		res := runner.Execute(t.Context(), client, nil, r)
		inboxJSON(t, res)
		if !res.OK || len(res.Messages) != 1 || res.Messages[0].ID != tc.id {
			t.Fatal(res)
		}
	}
}
