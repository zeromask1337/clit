package runner

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestGroupConfirmationAndIPC(t *testing.T) {
	for _, op := range []string{
		"group remove", "group ban", "group unban", "group restrict", "group unrestrict",
		"group admin grant", "group admin revoke", "invite create", "invite edit", "invite revoke",
		"invite approve", "invite decline",
	} {
		t.Run(op, func(t *testing.T) {
			r := req(op)
			r.Target, r.User = "@Sandbox", "@Alice"
			switch op {
			case "group admin grant":
				r.Rights = "pin_messages,ban_users"
			case "group restrict":
				r.Rights, r.Until = "send_polls,send_photos", int(time.Now().Add(time.Hour).Unix())
			case "invite create", "invite edit", "invite revoke":
				r.User = ""
				if op != "invite create" {
					r.InviteLink = "tg://join?invite=secret"
				}
				if op != "invite revoke" {
					r.Title, r.InviteApproval = "secret", "off"
				}
			}
			if got := Execute(t.Context(), nil, nil, r); got.OK || got.Step != "validate" || !strings.Contains(got.Error, "--confirm") {
				t.Fatal(got)
			}
			r.DryRun = true
			got := Execute(t.Context(), nil, nil, r)
			if !got.OK || !strings.HasPrefix(got.Preview, op) || strings.Contains(got.Preview, "secret") ||
				r.Rights != "" && !strings.Contains(got.Preview, r.Rights) {
				t.Fatal(got)
			}
			r.DryRun, r.Confirm = false, true
			if err := r.Normalize(); err != nil {
				t.Fatal(err)
			}
			data, err := json.Marshal(r)
			var decoded Request
			if err != nil || json.Unmarshal(data, &decoded) != nil || decoded.Normalize() != nil ||
				decoded.GroupsOptions != r.GroupsOptions || decoded.Op != op {
				t.Fatal("request did not survive daemon validation", err)
			}
		})
	}
}

func TestGroupsRejectInvalidDaemonRequests(t *testing.T) {
	for _, tc := range []struct {
		op, user string
		options  GroupsOptions
	}{
		{"group admin grant", "@Alice", GroupsOptions{}},
		{"group admin grant", "@Alice", GroupsOptions{Rights: "basic_admin,pin_messages"}},
		{"group admin grant", "@Alice", GroupsOptions{Rights: "post_messages"}},
		{"group admin grant", "@Alice", GroupsOptions{Rights: "ban_users,ban_users"}},
		{"group admin grant", "@Alice", GroupsOptions{Rights: "invite_users,"}},
		{"group admin grant", "@Alice", GroupsOptions{Rights: "other"}},
		{"group admin revoke", "@Alice", GroupsOptions{Rights: "ban_users"}},
		{"group ban", "me", GroupsOptions{}},
		{"group ban", "-12", GroupsOptions{}},
		{"group ban", "1", GroupsOptions{Until: -1}},
		{"group ban", "1", GroupsOptions{Until: int(time.Now().Add(25 * time.Second).Unix())}},
		{"group restrict", "1", GroupsOptions{Rights: "send_media", Until: int(time.Now().Add(367 * 24 * time.Hour).Unix())}},
		{"group restrict", "1", GroupsOptions{Rights: "ban_users"}},
		{"group restrict", "1", GroupsOptions{Rights: "view_messages"}},
		{"group unrestrict", "1", GroupsOptions{Until: 100}},
		{"group remove", "", GroupsOptions{}},
		{"group members", "", GroupsOptions{GroupFilter: "unknown"}},
		{"group add", "1", GroupsOptions{Rights: "basic_admin"}},
		{"invite revoke", "", GroupsOptions{}},
		{"invite revoke", "", GroupsOptions{InviteLink: "t.me/+secret", InviteLimit: 10}},
		{"invite create", "", GroupsOptions{InviteLink: "t.me/+secret"}},
		{"invite create", "", GroupsOptions{InviteLimit: -1}},
		{"invite create", "", GroupsOptions{InviteLimit: 100000}},
		{"invite create", "", GroupsOptions{InviteApproval: "true"}},
		{"invite create", "", GroupsOptions{InviteApproval: "on", InviteLimit: 1}},
		{"invite edit", "", GroupsOptions{InviteLink: "https://t.me/+secret"}},
		{"invite edit", "", GroupsOptions{InviteLink: "https://t.me/+secret?extra=1", InviteLimit: 2}},
		{"invite decline", "", GroupsOptions{}},
		{"invite approve", "12", GroupsOptions{InviteLink: "https://t.me/+secret"}},
	} {
		r := req(tc.op)
		r.Target, r.User, r.GroupsOptions, r.Confirm = "@Sandbox", tc.user, tc.options, tc.op != "group members"
		if got := Execute(t.Context(), nil, nil, r); got.OK || got.Step != "validate" || strings.Contains(got.Error, "secret") {
			t.Errorf("%s unexpectedly returned %+v", tc.op, got)
		}
	}
}

func TestGroupInviteBoundaries(t *testing.T) {
	r := req("invite list")
	r.Target, r.DryRun, r.Cursor = "@Sandbox", true, "1234:https://t.me/+secret"
	if got := Execute(t.Context(), nil, nil, r); !got.OK || strings.Contains(got.Preview, "secret") {
		t.Fatal(got)
	}
	r.Op = "invite requests"
	if err := r.Normalize(); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatal("accepted a link cursor for a user page", err)
	}
	r.Cursor = "1234:42"
	if err := r.Normalize(); err != nil {
		t.Fatal(err)
	}
	r.Op, r.Cursor = "invite create", ""
	for _, bad := range []string{" ", "hello\x00", "\xff", strings.Repeat("😀", 33)} {
		r.Title = bad
		if err := r.Normalize(); err == nil {
			t.Fatal("invalid title accepted")
		}
	}
	r.Title, r.InviteLimit = strings.Repeat("😀", 32), 99999
	if err := r.Normalize(); err != nil {
		t.Fatal(err)
	}
}
