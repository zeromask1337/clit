package mt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"clit/internal/runner"
	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

func inboxJSON(t *testing.T, res runner.Result) string {
	t.Helper()
	data, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"912345678", "secret", "AccessHash", "access_hash", "bystander"} {
		if strings.Contains(string(data), secret) {
			t.Fatalf("private material in result %s", data)
		}
	}
	return string(data)
}

func TestInboxFolderLifecycle(t *testing.T) {
	shared := &tg.DialogFilterChatlist{ID: 2, Title: tg.TextWithEntities{Text: "Shared"}, HasMyInvites: true,
		IncludePeers: []tg.InputPeerClass{&tg.InputPeerChannel{ChannelID: 90, AccessHash: 912345678}}}
	shared.SetColor(0)
	list := []tg.DialogFilterClass{&tg.DialogFilterDefault{}, shared, &tg.DialogFilter{ID: 4, Groups: true}}
	reads, writes := 0, 0
	client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
		switch v := in.(type) {
		case *tg.MessagesGetDialogFiltersRequest:
			reads++
			out.(*tg.MessagesDialogFilters).Filters = list
		case *tg.MessagesUpdateDialogFilterRequest:
			writes++
			raw, present := v.GetFilter()
			if v.ID != 3 {
				t.Fatalf("overwriting existing ID %d", v.ID)
			}
			switch writes {
			case 1:
				f, ok := raw.(*tg.DialogFilter)
				if !ok || !present || f.ID != v.ID || f.Title.Text != "Team" || !f.Groups || !f.Bots || !f.ExcludeMuted || f.ExcludeRead {
					t.Fatalf("wrong filter %+v", v)
				}
				if p := f.IncludePeers[0].(*tg.InputPeerUser); p.UserID != 73 || p.AccessHash != 173 {
					t.Fatal("wrong included user")
				}
				if p := f.ExcludePeers[0].(*tg.InputPeerChannel); p.ChannelID != 91 || p.AccessHash != 199 {
					t.Fatal("wrong excluded channel")
				}
				list = append(list, f)
			case 2:
				if present || raw != nil || v.Filter != nil {
					t.Fatal("delete must omit filter")
				}
				list = list[:len(list)-1]
			default:
				t.Fatal("unexpected write")
			}
			out.(*tg.BoolBox).Bool = &tg.BoolTrue{}
		default:
			return fmt.Errorf("unexpected RPC %T", in)
		}
		return nil
	})
	run := func(r runner.Request) runner.Result {
		res := runner.Execute(t.Context(), client, nil, r)
		inboxJSON(t, res)
		if !res.OK || res.Action != r.Op {
			t.Fatal(res)
		}
		return res
	}
	initial := run(chatRequest("folder list", ""))
	if len(initial.Folders) != 2 || !initial.Folders[0].Shared || initial.Folders[0].ID != 2 ||
		initial.Folders[0].Color == nil || *initial.Folders[0].Color != 0 || !slices.Equal(initial.Folders[0].Include, []int64{channelID(90)}) {
		t.Fatal(initial)
	}
	r := chatRequest("folder create", "")
	r.Title, r.FolderTypes, r.FolderSkip = "Team", "groups,bots", "muted"
	r.FolderInclude, r.FolderExclude = "@Alice", "@Newsroom"
	res := run(r)
	if res.Folder == nil || res.Folder.ID != 3 || !slices.Equal(res.Folder.Include, []int64{73}) ||
		!slices.Equal(res.Folder.Exclude, []int64{channelID(91)}) {
		t.Fatal(res)
	}
	r = chatRequest("folder delete", "")
	r.Folder = 3
	if bad := runner.Execute(t.Context(), client, nil, r); bad.OK || bad.Step != "validate" || reads != 2 {
		t.Fatal(bad)
	}
	r.Confirm = true
	if deleted := run(r); deleted.Folder == nil || deleted.Folder.ID != 3 || writes != 2 || reads != 3 || len(list) != 3 {
		t.Fatal(deleted)
	}
}

func TestInboxPatchPreservesDecodedSettings(t *testing.T) {
	pin := &tg.InputPeerChannel{ChannelID: 17, AccessHash: 912345678}
	keep := &tg.InputPeerUserFromMessage{UserID: 18, Peer: pin, MsgID: 44}
	excluded := &tg.InputPeerChat{ChatID: 72}
	orig := &tg.DialogFilter{ID: 8, Title: tg.TextWithEntities{Text: "Team", Entities: []tg.MessageEntityClass{
		&tg.MessageEntityBold{Offset: 0, Length: 4},
	}}, PinnedPeers: []tg.InputPeerClass{pin}, IncludePeers: []tg.InputPeerClass{keep, &tg.InputPeerUser{UserID: 73, AccessHash: 912345678}},
		ExcludePeers: []tg.InputPeerClass{excluded, &tg.InputPeerChannel{ChannelID: 90, AccessHash: 912345678}}}
	orig.SetContacts(true)
	orig.SetGroups(true)
	orig.SetExcludeRead(true)
	orig.SetExcludeArchived(true)
	orig.SetTitleNoanimate(true)
	orig.SetEmoticon("📁")
	orig.SetColor(0)
	writes := 0
	client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
		switch v := in.(type) {
		case *tg.MessagesGetDialogFiltersRequest:
			out.(*tg.MessagesDialogFilters).Filters = []tg.DialogFilterClass{orig}
		case *tg.MessagesUpdateDialogFilterRequest:
			writes++
			// A TL round trip catches stale flag bits and missing conditional fields.
			var buf bin.Buffer
			if err := v.Encode(&buf); err != nil {
				t.Fatal(err)
			}
			var req tg.MessagesUpdateDialogFilterRequest
			if err := req.Decode(&buf); err != nil {
				t.Fatal(err)
			}
			f := req.Filter.(*tg.DialogFilter)
			if f.ID != 8 || req.ID != 8 || !reflect.DeepEqual(f.Title, orig.Title) || !f.TitleNoanimate ||
				f.Emoticon != "📁" || !reflect.DeepEqual(f.PinnedPeers, orig.PinnedPeers) {
				t.Fatalf("lost properties %+v", f)
			}
			if color, set := f.GetColor(); color != 0 || !set {
				t.Fatal("lost explicit color 0")
			}
			switch writes {
			case 1:
				if !f.Contacts || !f.Groups || !f.ExcludeArchived || !f.ExcludeRead || len(f.IncludePeers) != 2 ||
					!reflect.DeepEqual(f.IncludePeers[0], keep) || f.IncludePeers[1].(*tg.InputPeerChannel).ChannelID != 90 ||
					len(f.ExcludePeers) != 2 || !reflect.DeepEqual(f.ExcludePeers[0], excluded) || f.ExcludePeers[1].(*tg.InputPeerUser).UserID != 73 {
					t.Fatal("unexpected membership update", f)
				}
			case 2:
				if !f.Bots || f.Contacts || f.Groups || f.ExcludeRead || f.ExcludeArchived ||
					!reflect.DeepEqual(f.IncludePeers, orig.IncludePeers) || !reflect.DeepEqual(f.ExcludePeers, orig.ExcludePeers) {
					t.Fatal("failed to replace rules without touching peers", f)
				}
			case 3:
				if len(f.IncludePeers) != 1 || !reflect.DeepEqual(f.IncludePeers[0], keep) || !reflect.DeepEqual(f.ExcludePeers, orig.ExcludePeers) {
					t.Fatal("removed unrelated memberships")
				}
			}
			out.(*tg.BoolBox).Bool = &tg.BoolTrue{}
		default:
			t.Fatalf("unexpected RPC %T", in)
		}
		return nil
	})
	for i, opts := range []runner.InboxOptions{
		{Folder: 8, FolderInclude: "@Sandbox", FolderExclude: "@Alice"},
		{Folder: 8, FolderTypes: "bots", FolderSkip: "none"},
		{Folder: 8, FolderRemove: "@Alice"},
	} {
		r := chatRequest("folder update", "")
		r.InboxOptions = opts
		res := runner.Execute(t.Context(), client, nil, r)
		inboxJSON(t, res)
		if !res.OK || writes != i+1 || res.Folder == nil || !slices.Equal(res.Folder.Pinned, []int64{channelID(17)}) {
			t.Fatal(res)
		}
	}
	if !orig.Contacts || !orig.ExcludeArchived || len(orig.IncludePeers) != 2 || orig.IncludePeers[1].(*tg.InputPeerUser).UserID != 73 {
		t.Fatal("mutated the decoded original")
	}
}

func TestInboxFolderWriteGuards(t *testing.T) {
	pinned := &tg.InputPeerUser{UserID: 73, AccessHash: 912345678}
	decorated := &tg.DialogFilter{ID: 3, PinnedPeers: []tg.InputPeerClass{pinned},
		Title: tg.TextWithEntities{Text: "A", Entities: []tg.MessageEntityClass{&tg.MessageEntityBold{Length: 1}}}}
	for _, tc := range []struct {
		name, op, title string
		opts            runner.InboxOptions
		list            []tg.DialogFilterClass
	}{
		{"missing update", "folder update", "X", runner.InboxOptions{Folder: 3}, nil},
		{"missing delete", "folder delete", "", runner.InboxOptions{Folder: 3}, nil},
		{"shared update", "folder update", "X", runner.InboxOptions{Folder: 3}, []tg.DialogFilterClass{&tg.DialogFilterChatlist{ID: 3}}},
		{"shared delete", "folder delete", "", runner.InboxOptions{Folder: 3}, []tg.DialogFilterClass{&tg.DialogFilterChatlist{ID: 3}}},
		{"duplicate ID", "folder create", "X", runner.InboxOptions{FolderTypes: "groups"}, []tg.DialogFilterClass{decorated, decorated}},
		{"formatted rename", "folder update", "X", runner.InboxOptions{Folder: 3}, []tg.DialogFilterClass{decorated}},
		{"pinned remove", "folder update", "", runner.InboxOptions{Folder: 3, FolderRemove: "@Alice"}, []tg.DialogFilterClass{decorated}},
		{"pinned exclude", "folder update", "", runner.InboxOptions{Folder: 3, FolderExclude: "@Alice"}, []tg.DialogFilterClass{decorated}},
		{"empty folder", "folder update", "", runner.InboxOptions{Folder: 3, FolderTypes: "none"}, []tg.DialogFilterClass{&tg.DialogFilter{ID: 3, Groups: true}}},
		{"unusable peer", "folder update", "X", runner.InboxOptions{Folder: 3}, []tg.DialogFilterClass{&tg.DialogFilter{ID: 3, Groups: true, IncludePeers: []tg.InputPeerClass{&tg.InputPeerEmpty{}}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
				if _, ok := in.(*tg.MessagesGetDialogFiltersRequest); !ok {
					t.Fatalf("unexpected RPC %T", in)
				}
				out.(*tg.MessagesDialogFilters).Filters = tc.list
				return nil
			})
			r := chatRequest(tc.op, "")
			r.InboxOptions, r.Title, r.Confirm = tc.opts, tc.title, tc.op == "folder delete"
			res := runner.Execute(t.Context(), client, nil, r)
			inboxJSON(t, res)
			if res.OK || res.Step != r.Op || res.Folder != nil {
				t.Fatal(res)
			}
		})
	}
}

func TestInboxAcknowledgmentAndErrors(t *testing.T) {
	for _, op := range []string{"chat pin", "chat unpin", "folder update"} {
		t.Run(op, func(t *testing.T) {
			writes := 0
			client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
				switch req := in.(type) {
				case *tg.MessagesGetDialogFiltersRequest:
					out.(*tg.MessagesDialogFilters).Filters = []tg.DialogFilterClass{&tg.DialogFilter{ID: 8, Bots: true}}
					return nil
				case *tg.MessagesToggleDialogPinRequest:
					p := req.Peer.(*tg.InputDialogPeer).Peer.(*tg.InputPeerChannel)
					if p.ChannelID != 90 || p.AccessHash != 99 || req.Pinned != (op == "chat pin") || op == "folder update" {
						t.Fatal("wrong pin operation", req)
					}
				case *tg.MessagesUpdateDialogFilterRequest:
					if op != "folder update" || req.Filter.(*tg.DialogFilter).Title.Text != "New" {
						t.Fatal("expected rename")
					}
				default:
					t.Fatalf("unexpected RPC %T", in)
				}
				writes++
				switch writes {
				case 1:
					out.(*tg.BoolBox).Bool = &tg.BoolTrue{}
				case 2:
					out.(*tg.BoolBox).Bool = &tg.BoolFalse{}
				case 3:
					return errors.New("secret 912345678")
				case 4:
					return fmt.Errorf("secret: %w", tgerr.New(400, "PEER_ID_INVALID"))
				}
				return nil
			})
			r := chatRequest(op, "@Sandbox")
			if op == "folder update" {
				r.Target, r.Folder, r.Title = "", 8, "New"
			}
			for i, want := range []string{"", "acknowledge", "request failed", "PEER_ID_INVALID"} {
				res := runner.Execute(t.Context(), client, nil, r)
				inboxJSON(t, res)
				if res.OK != (i == 0) || res.Action != op || !strings.Contains(res.Error, want) ||
					writes != i+1 || (op != "folder update" && res.Chat != channelID(90)) {
					t.Fatal(res, writes)
				}
			}
		})
	}
}

func TestInboxCanceledBeforeFolderWrite(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
		if _, ok := in.(*tg.MessagesGetDialogFiltersRequest); !ok {
			t.Fatalf("unexpected write after cancellation %T", in)
		}
		out.(*tg.MessagesDialogFilters).Filters = []tg.DialogFilterClass{&tg.DialogFilter{ID: 2, Groups: true}}
		cancel()
		return nil
	})
	r := chatRequest("folder delete", "")
	r.Folder, r.Confirm = 2, true
	if res := runner.Execute(ctx, client, nil, r); res.OK || res.Error != context.Canceled.Error() {
		t.Fatal(res)
	}
}
