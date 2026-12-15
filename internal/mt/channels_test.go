package mt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"

	"clit/internal/runner"
	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

func checkChannelJSON(t *testing.T, res runner.Result) {
	t.Helper()
	data, err := json.Marshal(res)
	if err != nil || strings.Contains(string(data), "secret") || strings.Contains(string(data), "87654321") ||
		strings.Contains(strings.ToLower(string(data)), "hash") {
		t.Fatal(err, string(data))
	}
}

func TestChannelCreation(t *testing.T) {
	for _, op := range []string{"channel create", "supergroup create"} {
		t.Run(op, func(t *testing.T) {
			supergroup := op == "supergroup create"
			calls := 0
			client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
				calls++
				r := in.(*tg.ChannelsCreateChannelRequest)
				if r.Megagroup != supergroup || r.Broadcast == supergroup || r.Forum || r.Title != "Club" || r.About != "secret" {
					t.Fatal(r)
				}
				out.(*tg.UpdatesBox).Updates = &tg.UpdatesCombined{Chats: []tg.ChatClass{
					&tg.Channel{ID: 8, Title: "Club", Broadcast: !supergroup, Megagroup: supergroup},
					&tg.Channel{ID: 9, Title: "Club", Creator: true, Broadcast: supergroup, Megagroup: !supergroup},
					&tg.Channel{ID: 10, Title: "Club", Creator: true, Broadcast: !supergroup, Megagroup: supergroup, AccessHash: 87654321},
				}}
				return nil
			})
			r := chatRequest(op, "")
			r.Title, r.ChannelAbout = "Club", "secret"
			res := runner.Execute(t.Context(), client, nil, r)
			if !res.OK || res.Chat != channelID(10) || res.Action != op || calls != 1 {
				t.Fatal(res, calls)
			}
			checkChannelJSON(t, res)
			// A subsequent command can resolve the signed ID without a dialog scan.
			peer, err := client.ResolveChannel(t.Context(), fmt.Sprint(res.Chat))
			if err != nil || peer.Hash != 87654321 || peer.ID != res.Chat || (peer.Kind == "supergroup") != supergroup {
				t.Fatal(peer, err)
			}
		})
	}
}

func TestUncertainChannelCreation(t *testing.T) {
	for _, mode := range []string{"missing", "ambiguous", "apply", "transport"} {
		t.Run(mode, func(t *testing.T) {
			calls := 0
			client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
				calls++
				u := &tg.Updates{}
				switch mode {
				case "transport":
					return errors.New("secret input with access hash 87654321")
				case "ambiguous":
					u.Chats = append(u.Chats, &tg.Channel{ID: 1, Title: "Club", Creator: true, Broadcast: true})
					fallthrough
				case "apply":
					u.Chats = append(u.Chats, &tg.Channel{ID: 2, Title: "Club", Creator: true, Broadcast: true})
				}
				out.(*tg.UpdatesBox).Updates = u
				return nil
			})
			if mode == "apply" {
				client.apply = func(context.Context, tg.UpdatesClass) error { return errors.New("secret") }
			}
			r := chatRequest("channel create", "")
			r.Title = "Club"
			res := runner.Execute(t.Context(), client, nil, r)
			if res.OK || calls != 1 || !strings.Contains(res.Error, "before retrying") {
				t.Fatal(res, calls)
			}
			if mode == "apply" {
				if res.Chat != channelID(2) || len(res.Done) != 1 || res.Done[0] != "created" {
					t.Fatal(res)
				}
			} else if res.Chat != 0 {
				t.Fatal(res)
			}
			checkChannelJSON(t, res)
		})
	}
}

func TestChannelConfiguration(t *testing.T) {
	for _, tc := range []struct {
		setting, target, value string
	}{
		{"title", "@Sandbox", "New title"}, {"about", "@Sandbox", "New description"}, {"about", "@Newsroom", ""},
		{"username", "@Newsroom", "@NewName"}, {"username", "@Sandbox", ""},
		{"signatures", "@Newsroom", "off"}, {"signatures", "@Newsroom", "on"}, {"signatures", "@Newsroom", "profiles"},
	} {
		t.Run(tc.setting+"/"+tc.value, func(t *testing.T) {
			id, hash := int64(91), int64(199)
			if tc.target == "@Sandbox" {
				id, hash = 90, 99
			}
			writes, applied := 0, 0
			client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
				if r, ok := in.(*tg.ChannelsGetChannelsRequest); ok {
					if tc.setting != "username" || writes != 1 || len(r.ID) != 1 || r.ID[0].(*tg.InputChannel).ChannelID != id {
						t.Fatal(r)
					}
					ch := &tg.Channel{ID: id, Broadcast: id == 91, Megagroup: id == 90, AccessHash: hash, Username: strings.TrimPrefix(tc.value, "@")}
					out.(*tg.MessagesChatsBox).Chats = &tg.MessagesChats{Chats: []tg.ChatClass{ch}}
					return nil
				}
				writes++
				var ch tg.InputChannelClass
				switch r := in.(type) {
				case *tg.ChannelsEditTitleRequest:
					if tc.setting != "title" || r.Title != tc.value {
						t.Fatal(r)
					}
					ch = r.Channel
					out.(*tg.UpdatesBox).Updates = &tg.Updates{}
				case *tg.MessagesEditChatAboutRequest:
					p := r.Peer.(*tg.InputPeerChannel)
					if tc.setting != "about" || r.About != tc.value || p.ChannelID != id || p.AccessHash != hash {
						t.Fatal(r)
					}
					out.(*tg.BoolBox).Bool = &tg.BoolTrue{}
					return nil
				case *tg.ChannelsUpdateUsernameRequest:
					if tc.setting != "username" || r.Username != strings.TrimPrefix(tc.value, "@") {
						t.Fatal(r)
					}
					ch = r.Channel
					out.(*tg.BoolBox).Bool = &tg.BoolTrue{}
				case *tg.ChannelsToggleSignaturesRequest:
					if tc.setting != "signatures" || r.SignaturesEnabled != (tc.value != "off") || r.ProfilesEnabled != (tc.value == "profiles") {
						t.Fatal(r)
					}
					ch = r.Channel
					out.(*tg.UpdatesBox).Updates = &tg.Updates{}
				default:
					t.Fatalf("unexpected RPC %T", in)
				}
				if got := ch.(*tg.InputChannel); got.ChannelID != id || got.AccessHash != hash {
					t.Fatal(got)
				}
				return nil
			})
			client.apply = func(context.Context, tg.UpdatesClass) error { applied++; return nil }
			r := chatRequest("channel "+tc.setting, tc.target)
			r.Remove = tc.value == ""
			switch tc.setting {
			case "title":
				r.Title = tc.value
			case "about":
				r.ChannelAbout, r.Confirm = tc.value, r.Remove
			case "username":
				r.ChannelUsername, r.Confirm = tc.value, true
			case "signatures":
				r.ChannelSignatures, r.Confirm = tc.value, true
			}
			res := runner.Execute(t.Context(), client, nil, r)
			if !res.OK || res.Chat != channelID(id) || res.Action != r.Op || writes != 1 ||
				(applied == 1) != (tc.setting == "title" || tc.setting == "signatures") {
				t.Fatal(res, writes, applied)
			}
		})
	}
}

func TestChannelUsernameRefresh(t *testing.T) {
	writes := 0
	client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
		switch in.(type) {
		case *tg.ChannelsUpdateUsernameRequest:
			writes++
			out.(*tg.BoolBox).Bool = &tg.BoolTrue{}
		case *tg.ChannelsGetChannelsRequest:
			if writes == 2 {
				return errors.New("secret 87654321")
			}
			ch := &tg.Channel{ID: 91, Broadcast: true, AccessHash: 199, Username: "NewClub"}
			out.(*tg.MessagesChatsBox).Chats = &tg.MessagesChats{Chats: []tg.ChatClass{ch}}
		default:
			t.Fatalf("unexpected RPC %T", in)
		}
		return nil
	})
	old := &tg.Channel{ID: 91, Broadcast: true, AccessHash: 199, Username: "OldClub"}
	if err := client.peers.Apply(t.Context(), nil, []tg.ChatClass{old}); err != nil {
		t.Fatal(err)
	}
	r := chatRequest("channel username", fmt.Sprint(channelID(91)))
	r.Confirm, r.ChannelUsername = true, "NewClub"
	if res := runner.Execute(t.Context(), client, nil, r); !res.OK || writes != 1 {
		t.Fatal(res)
	}
	if _, err := client.peers.ResolveDomain(t.Context(), "@OldClub"); err == nil {
		t.Fatal("released public username still cached")
	}
	if peer, err := client.peers.ResolveDomain(t.Context(), "@NewClub"); err != nil || int64(peer.TDLibPeerID()) != channelID(91) {
		t.Fatal(peer, err)
	}
	r.Remove, r.ChannelUsername = true, ""
	res := runner.Execute(t.Context(), client, nil, r)
	if res.OK || writes != 2 || len(res.Done) != 1 || res.Done[0] != "username changed" {
		t.Fatal(res, writes)
	}
	checkChannelJSON(t, res)
}

func TestChannelWriteGuards(t *testing.T) {
	writes := 0
	client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
		writes++
		switch in.(type) {
		case *tg.MessagesEditChatAboutRequest, *tg.ChannelsUpdateUsernameRequest:
			out.(*tg.BoolBox).Bool = &tg.BoolFalse{}
		default:
			t.Fatalf("unexpected RPC %T", in)
		}
		return nil
	})
	for _, target := range []string{"@Alice", "@ExampleBot", "@Sandbox"} {
		r := chatRequest("channel signatures", target)
		r.ChannelSignatures, r.Confirm = "profiles", true
		if res := runner.Execute(t.Context(), client, nil, r); res.OK || writes != 0 {
			t.Fatal(res)
		}
	}
	for _, op := range []string{"channel about", "channel username"} {
		r := chatRequest(op, "@Newsroom")
		r.Confirm, r.Remove = true, true
		if res := runner.Execute(t.Context(), client, nil, r); res.OK || !strings.Contains(res.Error, "acknowledge") {
			t.Fatal(res)
		}
	}
	if writes != 2 {
		t.Fatal(writes)
	}
}

func TestChannelInspection(t *testing.T) {
	full := &tg.ChannelFull{ID: 91, About: "Updates", CanViewStats: true, LinkedChatID: 90,
		ExportedInvite: &tg.ChatInviteExported{Link: "secret"}}
	full.SetOnlineCount(0)
	full.SetParticipantsCount(123)
	ch := &tg.Channel{ID: 91, Title: "News", Username: "Newsroom", Broadcast: true,
		AccessHash: 87654321, Signatures: true, SignatureProfiles: true}
	client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
		selected := in.(*tg.ChannelsGetFullChannelRequest).Channel.(*tg.InputChannel)
		if selected.ChannelID != 91 || selected.AccessHash != 199 {
			t.Fatal(selected)
		}
		*out.(*tg.MessagesChatFull) = tg.MessagesChatFull{
			FullChat: full, Chats: []tg.ChatClass{&tg.Channel{ID: 90, Title: "secret"}, ch},
			Users: []tg.UserClass{&tg.User{ID: 1, Phone: "secret", AccessHash: 87654321}},
		}
		return nil
	})
	r := chatRequest("channel inspect", "@Newsroom")
	res := runner.Execute(t.Context(), client, nil, r)
	d := res.Channel
	if !res.OK || d == nil || d.Kind != "channel" || d.About != "Updates" || d.Username != "Newsroom" || d.Title != "News" ||
		d.LinkedChat != channelID(90) || !d.Signatures || !d.SignatureProfiles || !d.CanViewStats ||
		d.Participants == nil || *d.Participants != 123 || d.Online == nil || *d.Online != 0 || d.Admins != nil {
		t.Fatal(res, d)
	}
	checkChannelJSON(t, res)
	for _, id := range []int64{90, 91} {
		full.ID, ch.ID = id, 90
		if res := runner.Execute(t.Context(), client, nil, r); res.OK || res.Channel != nil {
			t.Fatal("accepted mismatched details", res)
		}
	}
}

func TestChannelInspectionRepeatedChannel(t *testing.T) {
	first := &tg.Channel{ID: 91, Broadcast: true, Title: "News", Username: "Newsroom", AccessHash: 199}
	repeated := *first
	client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
		if _, ok := in.(*tg.ChannelsGetFullChannelRequest); !ok {
			t.Fatalf("unexpected RPC %T", in)
		}
		*out.(*tg.MessagesChatFull) = tg.MessagesChatFull{
			FullChat: &tg.ChannelFull{ID: 91, CanViewStats: true},
			Chats:    []tg.ChatClass{first, &repeated},
		}
		return nil
	})
	r := chatRequest("channel inspect", "@Newsroom")
	res := runner.Execute(t.Context(), client, nil, r)
	if !res.OK || res.Chat != channelID(91) || res.Channel == nil || !res.Channel.CanViewStats || res.Channel.Username != "Newsroom" {
		t.Fatal(res.Error)
	}
	repeated.AccessHash++
	if res := runner.Execute(t.Context(), client, nil, r); res.OK || res.Channel != nil {
		t.Fatal("accepted conflicting channel records")
	}
}

func TestChannelStatistics(t *testing.T) {
	client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
		period := tg.StatsDateRangeDays{MinDate: 100, MaxDate: 200}
		metric := tg.StatsAbsValueAndPrev{Current: 42.5, Previous: 10}
		switch r := in.(type) {
		case *tg.StatsGetBroadcastStatsRequest:
			if p := r.Channel.(*tg.InputChannel); p.ChannelID != 91 || p.AccessHash != 199 {
				t.Fatal(p)
			}
			*out.(*tg.StatsBroadcastStats) = tg.StatsBroadcastStats{
				Period: period, ViewsPerPost: metric, GrowthGraph: &tg.StatsGraphAsync{Token: "secret"},
				EnabledNotifications: tg.StatsPercentValue{Part: 5, Total: 8},
			}
		case *tg.StatsGetMegagroupStatsRequest:
			if p := r.Channel.(*tg.InputChannel); p.ChannelID != 90 || p.AccessHash != 99 {
				t.Fatal(p)
			}
			*out.(*tg.StatsMegagroupStats) = tg.StatsMegagroupStats{
				Period: period, Viewers: metric, TopPosters: []tg.StatsGroupTopPoster{{UserID: 87654321}},
				Users: []tg.UserClass{&tg.User{ID: 1, Phone: "secret", AccessHash: 87654321}},
			}
		default:
			t.Fatalf("unexpected RPC %T", in)
		}
		return nil
	})
	for _, tc := range []struct{ target, kind, metric string }{
		{"@Newsroom", "channel", "views_per_post"}, {"@Sandbox", "supergroup", "viewers"},
	} {
		res := runner.Execute(t.Context(), client, nil, chatRequest("channel stats", tc.target))
		s := res.Stats
		if !res.OK || s == nil || s.Kind != tc.kind || s.MinDate != 100 || s.MaxDate != 200 ||
			s.Metrics[tc.metric].Current != 42.5 || s.Metrics[tc.metric].Previous != 10 {
			t.Fatal(res, s)
		}
		if tc.kind == "channel" {
			if s.EnabledNotifications == nil || s.EnabledNotifications.Part != 5 || s.EnabledNotifications.Total != 8 || len(s.Metrics) != 7 {
				t.Fatal(s)
			}
		} else if s.EnabledNotifications != nil || len(s.Metrics) != 4 {
			t.Fatal(s)
		}
		checkChannelJSON(t, res)
	}
}

func TestChannelStatsFailures(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{fmt.Errorf("secret: %w", tgerr.New(303, "STATS_MIGRATE_4")), "statistics data center"},
		{tgerr.New(403, "CHAT_ADMIN_REQUIRED"), "administrator rights"},
		{errors.New("secret 87654321"), "statistics unavailable"},
		{nil, "invalid channel statistics"},
	} {
		calls := 0
		client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
			calls++
			out.(*tg.StatsBroadcastStats).Followers.Current = math.NaN()
			return tc.err
		})
		res := runner.Execute(t.Context(), client, nil, chatRequest("channel stats", "@Newsroom"))
		if res.OK || res.Stats != nil || calls != 1 || !strings.Contains(res.Error, tc.want) {
			t.Fatal(res, calls)
		}
		checkChannelJSON(t, res)
	}
}
