package mt

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"clit/internal/runner"
	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

func groupResultJSON(t *testing.T, res runner.Result) string {
	t.Helper()
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"private-phone", "bystander", "987654321", "AccessHash", "access_hash"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("private entity data in %s", raw)
		}
	}
	return string(raw)
}

func TestModerationRPCs(t *testing.T) {
	until := int(time.Now().Add(time.Hour).Unix())
	user := &tg.PeerUser{UserID: 73}
	member := &tg.ChannelParticipant{UserID: 73}
	admin := &tg.ChannelParticipantAdmin{UserID: 73, AdminRights: tg.ChatAdminRights{AddAdmins: true, BanUsers: true}}
	banned := &tg.ChannelParticipantBanned{Peer: user, Left: true, BannedRights: tg.ChatBannedRights{ViewMessages: true}}
	restricted := &tg.ChannelParticipantBanned{Peer: user, BannedRights: tg.ChatBannedRights{SendMedia: true}}
	for _, tc := range []struct {
		op, rights string
		before     tg.ChannelParticipantClass
		admin      tg.ChatAdminRights
		deny       tg.ChatBannedRights
	}{
		{op: "group admin grant", rights: "delete_messages,manage_topics", before: member, admin: tg.ChatAdminRights{DeleteMessages: true, ManageTopics: true}},
		{op: "group admin grant", rights: "pin_messages", before: admin, admin: tg.ChatAdminRights{PinMessages: true}},
		{op: "group admin revoke", before: admin},
		{op: "group ban", before: member, deny: tg.ChatBannedRights{ViewMessages: true, UntilDate: until}},
		{op: "group unban", before: banned},
		{op: "group restrict", before: restricted, rights: "send_plain,send_polls", deny: tg.ChatBannedRights{SendPlain: true, SendPolls: true, UntilDate: until}},
		{op: "group unrestrict", before: restricted},
	} {
		t.Run(tc.op, func(t *testing.T) {
			reads, writes := 0, 0
			client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
				switch req := in.(type) {
				case *tg.ChannelsGetParticipantRequest:
					reads++
					u := req.Participant.(*tg.InputPeerUser)
					if req.Channel.(*tg.InputChannel).ChannelID != 90 || u.UserID != 73 || u.AccessHash != 173 {
						t.Fatal("wrong inspection target")
					}
					out.(*tg.ChannelsChannelParticipant).Participant = tc.before
					return nil
				case *tg.ChannelsEditAdminRequest:
					u := req.UserID.(*tg.InputUser)
					if !strings.HasPrefix(tc.op, "group admin ") || req.Channel.(*tg.InputChannel).AccessHash != 99 || u.UserID != 73 || u.AccessHash != 173 || req.AdminRights != tc.admin {
						t.Fatal("unexpected admin grant", req)
					}
					if _, set := req.GetRank(); set {
						t.Fatal("unexpected rank change")
					}
				case *tg.ChannelsEditBannedRequest:
					u := req.Participant.(*tg.InputPeerUser)
					if strings.HasPrefix(tc.op, "group admin ") || req.Channel.(*tg.InputChannel).ChannelID != 90 || u.UserID != 73 || u.AccessHash != 173 || req.BannedRights != tc.deny {
						t.Fatal("unexpected banned rights", req)
					}
				default:
					t.Fatalf("unexpected RPC %T", in)
				}
				writes++
				out.(*tg.UpdatesBox).Updates = &tg.Updates{}
				return nil
			})
			r := chatRequest(tc.op, "@Sandbox")
			r.User, r.Confirm, r.Rights, r.Until = "@Alice", true, tc.rights, tc.deny.UntilDate
			result := runner.Execute(t.Context(), client, nil, r)
			if !result.OK || reads != 1 || writes != 1 || result.Action != r.Op || result.Chat != channelID(90) || result.Peer.ID != 73 {
				t.Fatal(result, reads, writes)
			}
			groupResultJSON(t, result)
		})
	}
}

func TestGroupChangesRequireMatchingPeerAndState(t *testing.T) {
	other := &tg.ChannelParticipant{UserID: 42}
	banned := &tg.ChannelParticipantBanned{Peer: &tg.PeerUser{UserID: 73}, BannedRights: tg.ChatBannedRights{ViewMessages: true}}
	for _, tc := range []struct {
		op, chat, user, rights string
		current                tg.ChannelParticipantClass
	}{
		{"group ban", "@Newsroom", "@Alice", "", nil},
		{"group admin grant", "@Newsroom", "@Alice", "ban_users", nil},
		{"group admin grant", "@Sandbox", "@Alice", "basic_admin", nil},
		{"group remove", "@Sandbox", "@Alice", "", nil},
		{"group ban", "@Sandbox", "@Newsroom", "", nil},
		{"group ban", "@Sandbox", "@Alice", "", other},
		{"group ban", "@Sandbox", "@Alice", "", &tg.ChannelParticipantSelf{UserID: 73}},
		{"group ban", "@Sandbox", "@Alice", "", &tg.ChannelParticipantCreator{UserID: 73}},
		{"group ban", "@Sandbox", "@Alice", "", &tg.ChannelParticipantAdmin{UserID: 73}},
		{"group unban", "@Sandbox", "@Alice", "", &tg.ChannelParticipantBanned{Peer: &tg.PeerUser{UserID: 73}, BannedRights: tg.ChatBannedRights{SendMedia: true}}},
		{"group unrestrict", "@Sandbox", "@Alice", "", banned},
		{"group restrict", "@Sandbox", "@Alice", "send_messages", banned},
		{"group admin grant", "@Sandbox", "@Alice", "add_admins", &tg.ChannelParticipantLeft{Peer: &tg.PeerUser{UserID: 73}}},
		{"group admin revoke", "@Sandbox", "@Alice", "", &tg.ChannelParticipant{UserID: 73}},
		{"invite approve", "@Sandbox", "@ExampleBot", "", nil},
		{"invite decline", "@Alice", "@Alice", "", nil},
	} {
		t.Run(tc.op, func(t *testing.T) {
			client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
				if _, ok := in.(*tg.ChannelsGetParticipantRequest); !ok || tc.current == nil {
					t.Fatalf("unexpected RPC %T", in)
				}
				out.(*tg.ChannelsChannelParticipant).Participant = tc.current
				return nil
			})
			r := chatRequest(tc.op, tc.chat)
			r.User, r.Confirm, r.Rights = tc.user, true, tc.rights
			if got := runner.Execute(t.Context(), client, nil, r); got.OK || got.Step == "validate" {
				t.Fatal(got)
			}
		})
	}
}

func TestBasicGroupMemberManagement(t *testing.T) {
	admin, removed := false, false
	client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
		switch req := in.(type) {
		case *tg.MessagesGetFullChatRequest:
			if req.ChatID != 56 {
				t.Fatal(req)
			}
			list := &tg.ChatParticipants{ChatID: 56, Participants: []tg.ChatParticipantClass{&tg.ChatParticipantCreator{UserID: 11}}}
			if admin {
				list.Participants = append(list.Participants, &tg.ChatParticipantAdmin{UserID: 73})
			} else if !removed {
				list.Participants = append(list.Participants, &tg.ChatParticipant{UserID: 73})
			}
			out.(*tg.MessagesChatFull).FullChat = &tg.ChatFull{ID: 56, Participants: list}
		case *tg.MessagesEditChatAdminRequest:
			if req.ChatID != 56 || req.UserID.(*tg.InputUser).UserID != 73 || req.IsAdmin == admin {
				t.Fatal(req)
			}
			admin = req.IsAdmin
			out.(*tg.BoolBox).Bool = &tg.BoolTrue{}
		case *tg.MessagesDeleteChatUserRequest:
			if admin || req.ChatID != 56 || req.UserID.(*tg.InputUser).UserID != 73 || req.RevokeHistory {
				t.Fatal(req)
			}
			removed = true
			out.(*tg.UpdatesBox).Updates = &tg.Updates{}
		default:
			t.Fatalf("unexpected RPC %T", in)
		}
		return nil
	})
	if err := client.peers.Apply(t.Context(), nil, []tg.ChatClass{&tg.Chat{ID: 56, Title: "Basic"}}); err != nil {
		t.Fatal(err)
	}
	r := chatRequest("group admin grant", "-56")
	r.User, r.Confirm, r.Rights = "@Alice", true, "invite_users"
	if got := runner.Execute(t.Context(), client, nil, r); got.OK || admin {
		t.Fatal("granted full rights for a granular request", got)
	}
	r.Rights = "basic_admin"
	if got := runner.Execute(t.Context(), client, nil, r); !got.OK || !admin {
		t.Fatal(got)
	}
	page := chatRequest("group members", "-56")
	page.Offset, page.GroupFilter = 1, "admins"
	if got := runner.Execute(t.Context(), client, nil, page); !got.OK || len(got.Members) != 1 || got.Members[0].Role != "admin" || got.Members[0].Peer.ID != 73 {
		t.Fatal(got)
	}
	r.Op, r.Rights = "group admin revoke", ""
	if got := runner.Execute(t.Context(), client, nil, r); !got.OK || admin {
		t.Fatal(got)
	}
	r.Op = "group remove"
	if got := runner.Execute(t.Context(), client, nil, r); !got.OK || !removed {
		t.Fatal(got)
	}
	r.Op, r.Confirm = "group member", false
	if got := runner.Execute(t.Context(), client, nil, r); !got.OK || got.Member.Present || got.Member.Role != "absent" {
		t.Fatal(got)
	}
}

func TestGroupMemberRolesAndPrivacy(t *testing.T) {
	current := &tg.ChannelParticipantBanned{Peer: &tg.PeerUser{UserID: 73}, BannedRights: tg.ChatBannedRights{SendMedia: true, UntilDate: 455}}
	client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
		switch req := in.(type) {
		case *tg.ChannelsGetParticipantRequest:
			if req.Participant.(*tg.InputPeerUser).UserID == 42 {
				return tgerr.New(400, "USER_NOT_PARTICIPANT")
			}
			out.(*tg.ChannelsChannelParticipant).Participant = current
		case *tg.ChannelsGetParticipantsRequest:
			if req.Offset != 5 || req.Limit != 1 {
				t.Fatal(req)
			}
			var row tg.ChannelParticipantClass
			switch f := req.Filter.(type) {
			case *tg.ChannelParticipantsKicked:
				if f.Q != "alice" {
					t.Fatal(f)
				}
				row = &tg.ChannelParticipantBanned{Peer: current.Peer, BannedRights: tg.ChatBannedRights{ViewMessages: true}}
			case *tg.ChannelParticipantsBanned:
				row = current
			case *tg.ChannelParticipantsAdmins:
				row = &tg.ChannelParticipantAdmin{UserID: 73, AdminRights: tg.ChatAdminRights{PinMessages: true, DeleteMessages: true}}
			default:
				t.Fatalf("unexpected filter %T", f)
			}
			out.(*tg.ChannelsChannelParticipantsBox).ChannelParticipants = &tg.ChannelsChannelParticipants{
				Participants: []tg.ChannelParticipantClass{row, &tg.ChannelParticipant{UserID: 12}},
				Users:        []tg.UserClass{&tg.User{ID: 73, FirstName: "Alice", AccessHash: 987654321, Phone: "private-phone"}, &tg.User{ID: 12, FirstName: "bystander"}},
			}
		default:
			t.Fatalf("unexpected RPC %T", in)
		}
		return nil
	})
	r := chatRequest("group member", "@Sandbox")
	r.User = "@Alice"
	if got := runner.Execute(t.Context(), client, nil, r); !got.OK || !got.Member.Present || got.Member.Role != "restricted" || got.Member.Until != 455 || !slices.Equal(got.Member.Restrictions, []string{"send_media"}) {
		t.Fatal(got)
	}
	r.User = "@ExampleBot"
	if got := runner.Execute(t.Context(), client, nil, r); !got.OK || got.Member.Present || got.Member.Role != "absent" {
		t.Fatal(got)
	}
	for _, filter := range []string{"admins", "restricted", "banned"} {
		r := chatRequest("group members", "@Sandbox")
		r.GroupFilter, r.Offset, r.Limit = filter, 5, 1
		if filter == "banned" {
			r.Query = "alice"
		}
		got := runner.Execute(t.Context(), client, nil, r)
		if !got.OK || len(got.Members) != 1 || got.Members[0].Peer.Name != "Alice" {
			t.Fatal(got)
		}
		m := got.Members[0]
		if filter == "admins" {
			if m.Role != "admin" || !slices.Equal(m.AdminRights, []string{"delete_messages", "pin_messages"}) {
				t.Fatal(m)
			}
		} else if m.Role != filter || m.Present != (filter == "restricted") {
			t.Fatal(m)
		}
		groupResultJSON(t, got)
	}
}

func TestGroupInspectOwnRightsOnly(t *testing.T) {
	client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
		switch req := in.(type) {
		case *tg.UsersGetUsersRequest:
			out.(*tg.UserClassVector).Elems = []tg.UserClass{&tg.User{Self: true, ID: 11, FirstName: "Me", AccessHash: 987654321}}
		case *tg.ChannelsGetParticipantRequest:
			if _, self := req.Participant.(*tg.InputPeerSelf); !self {
				t.Fatal(req)
			}
			out.(*tg.ChannelsChannelParticipant).Participant = &tg.ChannelParticipantAdmin{
				UserID: 11, Self: true, AdminRights: tg.ChatAdminRights{BanUsers: true},
			}
		default:
			t.Fatalf("unexpected RPC %T", in)
		}
		return nil
	})
	r := chatRequest("group member", "@Sandbox")
	r.User = "me"
	got := runner.Execute(t.Context(), client, nil, r)
	if !got.OK || !got.Member.Peer.Self || !slices.Equal(got.Member.AdminRights, []string{"ban_users"}) {
		t.Fatal(got)
	}
	groupResultJSON(t, got)
	r.Op, r.User, r.Confirm = "group admin revoke", "11", true
	if got := runner.Execute(t.Context(), client, nil, r); got.OK || got.Step != "resolve user" {
		t.Fatal(got)
	}
}
