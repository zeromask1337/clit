package mt

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"clit/internal/runner"
	"github.com/gotd/td/bin"
	"github.com/gotd/td/telegram/user"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

func checkAccountJSON(t *testing.T, res runner.Result) {
	t.Helper()
	data, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"private-value", "987654321", "access_hash", "future_auth_token", "cHJpdmF0ZS12YWx1ZQ=="} {
		if strings.Contains(strings.ToLower(string(data)), strings.ToLower(secret)) {
			t.Fatalf("private value in JSON: %s", data)
		}
	}
}

func TestAccountShowAndEdit(t *testing.T) {
	bus := new(runner.Events)
	me := &tg.User{ID: 11, Self: true, FirstName: "Alex", LastName: "Smith", Phone: "private-value", AccessHash: 987654321}
	me.SetUsername("alex_s")
	var edits []*tg.AccountUpdateProfileRequest
	var names []string
	client := fakeClient(bus, func(in bin.Encoder, out bin.Decoder) error {
		switch req := in.(type) {
		case *tg.UsersGetUsersRequest:
			if _, ok := req.ID[0].(*tg.InputUserSelf); !ok {
				t.Fatal(req)
			}
			out.(*tg.UserClassVector).Elems = []tg.UserClass{me}
		case *tg.UsersGetFullUserRequest:
			if _, ok := req.ID.(*tg.InputUserSelf); !ok {
				t.Fatal(req)
			}
			*out.(*tg.UsersUserFull) = tg.UsersUserFull{
				FullUser: tg.UserFull{ID: me.ID, About: "bio"},
				Users:    []tg.UserClass{&tg.User{ID: 22, FirstName: "private-value"}, me},
			}
		case *tg.AccountUpdateProfileRequest:
			// Check the actual TL flags, including explicitly empty fields.
			var buf bin.Buffer
			if err := req.Encode(&buf); err != nil {
				t.Fatal(err)
			}
			var decoded tg.AccountUpdateProfileRequest
			if err := decoded.Decode(&buf); err != nil {
				t.Fatal(err)
			}
			edits = append(edits, &decoded)
			out.(*tg.UserBox).User = me
		case *tg.AccountUpdateUsernameRequest:
			names = append(names, req.Username)
			out.(*tg.UserBox).User = me
		default:
			t.Fatalf("unexpected RPC %T", in)
		}
		return nil
	})
	run := func(r runner.Request) runner.Result {
		t.Helper()
		res := runner.Execute(t.Context(), client, bus, r)
		if !res.OK || res.Action != r.Op {
			t.Fatal(res)
		}
		checkAccountJSON(t, res)
		return res
	}
	before := run(chatRequest("me", ""))
	if before.Peer.Name != "Alex Smith" {
		t.Fatal(before)
	}
	res := run(chatRequest("account show", ""))
	if res.Account == nil || *res.Account != (runner.AccountProfile{ID: 11, FirstName: "Alex", LastName: "Smith", Username: "alex_s", About: "bio"}) {
		t.Fatal(res.Account)
	}
	r := chatRequest("account update", "")
	r.Confirm = true
	me = &tg.User{ID: 11, Self: true, FirstName: "Sam", LastName: "Smith"}
	r.AccountEdit = runner.AccountEdit{AccountFirstName: "Sam", AccountLastName: "Smith", About: "bio"}
	if got := run(r); got.Peer == nil || !got.Peer.Self || got.Peer.ID != 11 {
		t.Fatal(got)
	}
	if after := run(chatRequest("me", "")); after.Peer.Name != "Sam Smith" {
		t.Fatal("stale signed-in profile")
	}
	r.AccountEdit = runner.AccountEdit{AccountClearLastName: true, AccountClearAbout: true}
	run(r)
	r.AccountEdit = runner.AccountEdit{About: "new bio"}
	run(r)
	if len(edits) != 3 || edits[0].FirstName != "Sam" || edits[0].LastName != "Smith" || edits[0].About != "bio" ||
		edits[1].Flags.Has(0) || !edits[1].Flags.Has(1) || !edits[1].Flags.Has(2) || edits[1].LastName != "" || edits[1].About != "" ||
		edits[2].Flags.Has(0) || edits[2].Flags.Has(1) || edits[2].About != "new bio" {
		t.Fatal(edits)
	}
	r = chatRequest("account username", "")
	r.Confirm, r.Username = true, "@alex_s"
	run(r)
	r.Username, r.Remove = "", true
	run(r)
	if !slices.Equal(names, []string{"alex_s", ""}) {
		t.Fatal(names)
	}
}

func TestAccountPrivacy(t *testing.T) {
	bus := new(runner.Events)
	var writes []string
	client := fakeClient(bus, func(in bin.Encoder, out bin.Decoder) error {
		result := out.(*tg.AccountPrivacyRules)
		result.Users = []tg.UserClass{&tg.User{ID: 8, AccessHash: 987654321, FirstName: "private-value"}}
		result.Chats = []tg.ChatClass{&tg.Channel{ID: 13, Title: "private-value", AccessHash: 987654321}}
		switch r := in.(type) {
		case *tg.AccountGetPrivacyRequest:
			if _, ok := r.Key.(*tg.InputPrivacyKeyPhoneNumber); !ok {
				t.Fatal(r.Key)
			}
			result.Rules = []tg.PrivacyRuleClass{
				&tg.PrivacyValueDisallowUsers{Users: []int64{8, 9}}, &tg.PrivacyValueAllowUsers{Users: []int64{7}},
				&tg.PrivacyValueAllowChatParticipants{Chats: []int64{13}}, &tg.PrivacyValueDisallowChatParticipants{Chats: []int64{12}},
				&tg.PrivacyValueAllowCloseFriends{}, &tg.PrivacyValueAllowPremium{},
				&tg.PrivacyValueAllowBots{}, &tg.PrivacyValueDisallowBots{},
				&tg.PrivacyValueDisallowContacts{}, &tg.PrivacyValueAllowContacts{}, &tg.PrivacyValueDisallowAll{},
			}
		case *tg.AccountSetPrivacyRequest:
			if _, ok := r.Key.(*tg.InputPrivacyKeyStatusTimestamp); !ok || len(r.Rules) != 1 {
				t.Fatal(r)
			}
			writes = append(writes, r.Rules[0].TypeName())
			result.Rules = []tg.PrivacyRuleClass{&tg.PrivacyValueAllowAll{}}
		default:
			t.Fatalf("unexpected RPC %T", in)
		}
		return nil
	})
	keys := strings.Fields(runner.PrivacyKeys)
	if len(accountPrivacyKeys) != len(keys) {
		t.Fatal("privacy keys and command help differ")
	}
	for _, key := range keys {
		if accountPrivacyKeys[key] == nil {
			t.Fatal("missing key", key)
		}
	}
	r := chatRequest("privacy get", "")
	r.PrivacyKey = "phone-number"
	res := runner.Execute(t.Context(), client, bus, r)
	if !res.OK || res.Privacy == nil || res.Privacy.Key != r.PrivacyKey {
		t.Fatal(res)
	}
	checkAccountJSON(t, res)
	rules := res.Privacy.Rules
	var types []string
	for _, rule := range rules {
		types = append(types, rule.Type)
	}
	if !slices.Equal(types, strings.Fields("disallow_users allow_users allow_chat_participants disallow_chat_participants allow_close_friends allow_premium allow_bots disallow_bots disallow_contacts allow_contacts disallow_all")) ||
		!slices.Equal(rules[0].Users, []int64{8, 9}) || !slices.Equal(rules[2].Chats, []int64{13}) {
		t.Fatal(rules)
	}
	r.Op, r.PrivacyKey, r.Confirm = "privacy set", "last-seen", true
	for _, rule := range []string{"everyone", "contacts", "nobody"} {
		r.PrivacyRule = rule
		res = runner.Execute(t.Context(), client, bus, r)
		if !res.OK || res.Privacy == nil || res.Privacy.Key != r.PrivacyKey || len(res.Privacy.Rules) != 1 || res.Privacy.Rules[0].Type != "allow_all" {
			t.Fatal(res)
		}
		checkAccountJSON(t, res)
	}
	if !slices.Equal(writes, []string{"inputPrivacyValueAllowAll", "inputPrivacyValueAllowContacts", "inputPrivacyValueDisallowAll"}) {
		t.Fatal(writes)
	}
}

func TestAccountBlocklist(t *testing.T) {
	bus := new(runner.Events)
	writes := 0
	acknowledge := false
	client := fakeClient(bus, func(in bin.Encoder, out bin.Decoder) error {
		switch r := in.(type) {
		case *tg.ContactsGetBlockedRequest:
			if r.MyStoriesFrom || r.Limit != 4 || r.Offset != 5 {
				t.Fatal(r)
			}
			out.(*tg.ContactsBlockedBox).Blocked = &tg.ContactsBlockedSlice{
				Count: 20,
				Blocked: []tg.PeerBlocked{
					{PeerID: &tg.PeerUser{UserID: 42}}, {PeerID: &tg.PeerUser{UserID: 73}},
					{PeerID: &tg.PeerChannel{ChannelID: 91}}, {PeerID: &tg.PeerUser{UserID: 99}},
					{PeerID: &tg.PeerUser{UserID: 101}},
				},
				Users: []tg.UserClass{
					&tg.User{ID: 73, FirstName: "Alice", Phone: "private-value", AccessHash: 987654321},
					&tg.User{ID: 101, FirstName: "private-value"}, &tg.User{ID: 42, Bot: true, Username: "ExampleBot", AccessHash: 51},
				},
			}
		case *tg.UsersGetUsersRequest:
			id := r.ID[0].(*tg.InputUser)
			if id.UserID != 73 || id.AccessHash != 987654321 {
				t.Fatal("missing cached hash")
			}
			out.(*tg.UserClassVector).Elems = []tg.UserClass{&tg.User{ID: 73, AccessHash: id.AccessHash}}
		case *tg.ContactsUnblockRequest:
			p := r.ID.(*tg.InputPeerUser)
			if r.MyStoriesFrom || p.UserID != 73 || p.AccessHash != 987654321 {
				t.Fatal("wrong unblock target")
			}
			writes++
			out.(*tg.BoolBox).Bool = &tg.BoolTrue{}
		case *tg.ContactsBlockRequest:
			p := r.ID.(*tg.InputPeerUser)
			if r.MyStoriesFrom || p.UserID != 42 || p.AccessHash != 51 {
				t.Fatal("wrong block target")
			}
			writes++
			if acknowledge {
				out.(*tg.BoolBox).Bool = &tg.BoolTrue{}
			} else {
				out.(*tg.BoolBox).Bool = &tg.BoolFalse{}
			}
		default:
			t.Fatalf("unexpected RPC %T", in)
		}
		return nil
	})
	r := chatRequest("account blocked", "")
	r.Offset, r.Limit = 5, 4
	res := runner.Execute(t.Context(), client, bus, r)
	if !res.OK || len(res.Peers) != 3 || res.Peers[0].Kind != "bot" || res.Peers[1].Name != "Alice" || res.Peers[2].ID != 99 {
		t.Fatal(res)
	}
	checkAccountJSON(t, res)
	r = chatRequest("account unblock", "73")
	r.Confirm = true
	res = runner.Execute(t.Context(), client, bus, r)
	if !res.OK || res.Peer == nil || res.Peer.ID != 73 || writes != 1 {
		t.Fatal(res)
	}
	checkAccountJSON(t, res)
	for _, target := range []string{"@Newsroom", "@Sandbox", "@Unknown"} {
		r.Target = target
		if res := runner.Execute(t.Context(), client, bus, r); res.OK || writes != 1 {
			t.Fatal(res)
		}
	}
	r.Op, r.Target = "account block", "@ExampleBot"
	if res := runner.Execute(t.Context(), client, bus, r); res.OK || !strings.Contains(res.Error, "acknowledge") || writes != 2 {
		t.Fatal(res)
	}
	acknowledge = true
	res = runner.Execute(t.Context(), client, bus, r)
	if !res.OK || res.Peer == nil || res.Peer.ID != 42 || writes != 3 {
		t.Fatal(res)
	}
	checkAccountJSON(t, res)
}

func TestAccountLogoutRPC(t *testing.T) {
	bus := new(runner.Events)
	for _, tc := range []struct {
		err    error
		remote string
	}{
		{nil, "revoked"},
		{tgerr.New(401, "AUTH_KEY_UNREGISTERED"), "already_unauthorized"},
		{tgerr.New(401, "SESSION_REVOKED"), "already_unauthorized"},
		{fmt.Errorf("startup: %w", user.ErrNotAuthorized), "already_unauthorized"},
		{tgerr.New(401, "SESSION_EXPIRED"), "already_unauthorized"},
		{user.ErrSessionMismatch, "unconfirmed"},
		{tgerr.New(401, "SESSION_PASSWORD_NEEDED"), "unconfirmed"},
		{errors.New("private-value"), "unconfirmed"},
	} {
		client := fakeClient(bus, func(in bin.Encoder, out bin.Decoder) error {
			if _, ok := in.(*tg.AuthLogOutRequest); !ok {
				t.Fatalf("unexpected RPC %T", in)
			}
			out.(*tg.AuthLoggedOut).SetFutureAuthToken([]byte("private-value"))
			return tc.err
		})
		r := chatRequest("logout", "")
		r.Confirm = true
		res := runner.Execute(t.Context(), client, bus, r)
		if res.OK != (tc.remote != "unconfirmed") || res.Logout == nil || res.Logout.Remote != tc.remote {
			t.Fatal(res, tc.err)
		}
		checkAccountJSON(t, res)
	}
}

func TestAccountRedactErrors(t *testing.T) {
	bus := new(runner.Events)
	client := fakeClient(bus, func(bin.Encoder, bin.Decoder) error { return errors.New("private-value 987654321") })
	r := chatRequest("account update", "")
	r.Confirm, r.About = true, "private-value"
	res := runner.Execute(t.Context(), client, bus, r)
	if res.OK || res.Peer != nil || res.Error == "" {
		t.Fatal(res)
	}
	checkAccountJSON(t, res)
}
