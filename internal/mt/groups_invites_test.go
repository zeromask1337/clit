package mt

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"clit/internal/runner"
	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

func TestManageExportedInvites(t *testing.T) {
	const link = "https://t.me/+secret"
	until := int(time.Now().Add(time.Hour).Unix())
	calls := 0
	client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
		calls++
		record := &tg.ChatInviteExported{Link: link, AdminID: 11, Date: 125, Title: "Team", RequestNeeded: true, ExpireDate: until}
		switch req := in.(type) {
		case *tg.MessagesExportChatInviteRequest:
			p := req.Peer.(*tg.InputPeerChannel)
			if p.ChannelID != 91 || p.AccessHash != 199 || req.LegacyRevokePermanent || !req.GetRequestNeeded() || req.Title != record.Title || req.ExpireDate != until {
				t.Fatal(req)
			}
			if _, set := req.GetUsageLimit(); set {
				t.Fatal("unexpected usage limit")
			}
			out.(*tg.ExportedChatInviteBox).ExportedChatInvite = record
		case *tg.MessagesEditExportedChatInviteRequest:
			if req.Link != link || req.Peer.(*tg.InputPeerChannel).ChannelID != 91 {
				t.Fatal(req)
			}
			approval, set := req.GetRequestNeeded()
			if req.Revoked {
				if set || req.Title != "" || req.UsageLimit != 0 || req.ExpireDate != 0 {
					t.Fatal("revoke changed other attributes", req)
				}
				record.Revoked = true
				out.(*tg.MessagesExportedChatInviteBox).ExportedChatInvite = &tg.MessagesExportedChatInviteReplaced{
					Invite: record, NewInvite: &tg.ChatInviteExported{Link: "https://t.me/+replacement_secret"},
				}
				return nil
			}
			if !set || approval || req.UsageLimit != 2 {
				t.Fatal("explicit approval off lost", req)
			}
			if _, set := req.GetExpireDate(); set {
				t.Fatal("unspecified expiry sent")
			}
			if _, set := req.GetTitle(); set {
				t.Fatal("unspecified title sent")
			}
			record.RequestNeeded, record.UsageLimit = false, 2
			out.(*tg.MessagesExportedChatInviteBox).ExportedChatInvite = &tg.MessagesExportedChatInvite{Invite: record}
		default:
			t.Fatalf("unexpected RPC %T", in)
		}
		return nil
	})
	r := chatRequest("invite create", "@Newsroom")
	r.Title, r.InviteApproval, r.Until, r.Confirm = "Team", "on", until, true
	got := runner.Execute(t.Context(), client, nil, r)
	if !got.OK || got.InviteLink.Link != link || !got.InviteLink.Approval || got.InviteLink.Expires != until || calls != 1 {
		t.Fatal(got)
	}
	r = chatRequest("invite edit", "@Newsroom")
	r.InviteLink, r.InviteApproval, r.InviteLimit, r.Confirm = "tg://join?invite=secret", "off", 2, true
	got = runner.Execute(t.Context(), client, nil, r)
	if !got.OK || got.InviteLink.Approval || got.InviteLink.UsageLimit != 2 || calls != 2 {
		t.Fatal(got)
	}
	r.Op, r.InviteApproval, r.InviteLimit = "invite revoke", "", 0
	got = runner.Execute(t.Context(), client, nil, r)
	if !got.OK || !got.Replaced || strings.Contains(groupResultJSON(t, got), "secret") || calls != 3 {
		t.Fatal(got)
	}
}

func TestInviteListPagination(t *testing.T) {
	first := &tg.ChatInviteExported{Link: "https://t.me/+secret", Revoked: true, Date: 800, Usage: 3}
	client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
		req := in.(*tg.MessagesGetExportedChatInvitesRequest)
		if _, self := req.AdminID.(*tg.InputUserSelf); !self || req.Peer.(*tg.InputPeerChannel).ChannelID != 90 || !req.Revoked || req.Limit != 10 {
			t.Fatal(req)
		}
		result := out.(*tg.MessagesExportedChatInvites)
		if req.OffsetLink == "" {
			result.Count = 2
			result.Invites = []tg.ExportedChatInviteClass{first}
			result.Users = []tg.UserClass{&tg.User{FirstName: "bystander", AccessHash: 987654321}}
		} else if req.OffsetLink != first.Link || req.OffsetDate != first.Date {
			t.Fatal(req)
		}
		return nil
	})
	r := chatRequest("invite list", "@Sandbox")
	r.InviteRevoked = true
	res := runner.Execute(t.Context(), client, nil, r)
	if !res.OK || len(res.InviteLinks) != 1 || !res.InviteLinks[0].Revoked || res.InviteLinks[0].Usage != 3 || res.NextCursor == "" {
		t.Fatal(res)
	}
	groupResultJSON(t, res)
	r.Cursor = res.NextCursor
	res = runner.Execute(t.Context(), client, nil, r)
	if !res.OK || !strings.Contains(groupResultJSON(t, res), `"invite_links":[]`) || res.NextCursor != "" {
		t.Fatal(res)
	}
}

func TestPendingRequestsAndSingleDecisions(t *testing.T) {
	const link = "https://t.me/+secret"
	decisions := 0
	client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
		switch req := in.(type) {
		case *tg.MessagesGetChatInviteImportersRequest:
			if !req.Requested || req.SubscriptionExpired || req.Link != link || req.Limit != 2 || req.Peer.(*tg.InputPeerChannel).ChannelID != 90 {
				t.Fatal(req)
			}
			if req.OffsetDate != 0 {
				u := req.OffsetUser.(*tg.InputUser)
				if u.UserID != 73 || u.AccessHash != 987654321 || req.OffsetDate != 500 {
					t.Fatal(req)
				}
				return nil
			}
			if _, empty := req.OffsetUser.(*tg.InputUserEmpty); !empty {
				t.Fatal(req)
			}
			result := out.(*tg.MessagesChatInviteImporters)
			result.Count = 3
			result.Importers = []tg.ChatInviteImporter{
				{UserID: 55, Date: 501}, {Requested: true, UserID: 73, About: "private bio", Date: 500},
			}
			result.Users = []tg.UserClass{
				&tg.User{ID: 73, FirstName: "Alice", AccessHash: 987654321, Phone: "private-phone"},
				&tg.User{ID: 55, FirstName: "bystander"},
			}
		case *tg.MessagesHideChatJoinRequestRequest:
			u := req.UserID.(*tg.InputUser)
			if req.Peer.(*tg.InputPeerChannel).ChannelID != 90 || u.UserID != 73 || u.AccessHash != 987654321 || req.Approved != (decisions == 0) {
				t.Fatal(req)
			}
			decisions++
			out.(*tg.UpdatesBox).Updates = &tg.Updates{}
		default:
			t.Fatalf("unexpected RPC %T", in)
		}
		return nil
	})
	r := chatRequest("invite requests", "@Sandbox")
	r.InviteLink, r.Limit = link, 2
	res := runner.Execute(t.Context(), client, nil, r)
	data := groupResultJSON(t, res)
	if !res.OK || len(res.JoinRequests) != 1 || res.JoinRequests[0].Peer.ID != 73 || res.NextCursor != "500:73" || strings.Contains(data, "secret") || strings.Contains(data, "private bio") {
		t.Fatal(data)
	}
	r.Cursor = res.NextCursor
	res = runner.Execute(t.Context(), client, nil, r)
	if !res.OK || !strings.Contains(groupResultJSON(t, res), `"join_requests":[]`) || res.NextCursor != "" {
		t.Fatal(res)
	}
	for i, op := range []string{"invite approve", "invite decline"} {
		r = chatRequest(op, "@Sandbox")
		r.User, r.Confirm = "73", true
		res = runner.Execute(t.Context(), client, nil, r)
		if !res.OK || decisions != i+1 || res.Peer.ID != 73 || res.Action != op {
			t.Fatal(res)
		}
		groupResultJSON(t, res)
	}
}

func TestInviteErrorsArePrivate(t *testing.T) {
	const link = "https://t.me/+secret"
	for _, op := range []string{"invite create", "invite edit", "invite revoke", "invite list", "invite requests", "check", "join"} {
		t.Run(op, func(t *testing.T) {
			client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
				switch in.(type) {
				case *tg.MessagesCheckChatInviteRequest:
					if op == "join" {
						out.(*tg.ChatInviteBox).ChatInvite = &tg.ChatInvite{Title: "Test"}
						return nil
					}
				case *tg.MessagesEditExportedChatInviteRequest:
					if op == "invite revoke" {
						wrong := &tg.ChatInviteExported{Link: "https://t.me/+other_secret", Revoked: true}
						out.(*tg.MessagesExportedChatInviteBox).ExportedChatInvite = &tg.MessagesExportedChatInvite{Invite: wrong}
						return nil
					}
				case *tg.MessagesGetChatInviteImportersRequest:
					return fmt.Errorf("RPC %s: %w", link, tgerr.New(400, "INVITE_HASH_EXPIRED"))
				}
				return fmt.Errorf("private URL %s with token secret", link)
			})
			r := chatRequest(op, "@Sandbox")
			r.Debug = true
			switch op {
			case "check", "join":
				r.Target = link
			case "invite create":
				r.Title, r.Confirm = "secret", true
			case "invite edit", "invite revoke":
				r.InviteLink, r.Confirm = link, true
				if op == "invite edit" {
					r.Title = "secret"
				}
			case "invite list":
				r.Cursor = "1234:" + link
			case "invite requests":
				r.InviteLink = link
			}
			got := runner.Execute(t.Context(), client, nil, r)
			if got.OK || got.Step == "validate" || strings.Contains(groupResultJSON(t, got), "secret") ||
				op == "invite requests" && !strings.Contains(got.Error, "INVITE_HASH_EXPIRED") {
				t.Fatal(got)
			}
		})
	}
}
