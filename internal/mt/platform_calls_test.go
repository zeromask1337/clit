package mt

import (
	"context"
	"slices"
	"strings"
	"testing"

	"clit/internal/runner"
	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
)

func TestPlatformCallHistory(t *testing.T) {
	c := fakeClient(nil, func(in bin.Encoder, out bin.Decoder) error {
		q := in.(*tg.MessagesSearchRequest)
		if _, ok := q.Peer.(*tg.InputPeerEmpty); !ok || !q.Filter.(*tg.InputMessagesFilterPhoneCalls).Missed ||
			q.OffsetID != 99 || q.Limit != 1 || q.Q != "" {
			t.Fatal(q)
		}
		caller := &tg.PeerUser{UserID: 73}
		action := &tg.MessageActionPhoneCall{Video: true, CallID: platformTestHash, Reason: &tg.PhoneCallDiscardReasonMissed{}}
		out.(*tg.MessagesMessagesBox).Messages = &tg.MessagesMessagesSlice{
			Users: []tg.UserClass{&tg.User{ID: 73, FirstName: "Alice", AccessHash: platformTestHash, Phone: "sensitive"}},
			Messages: []tg.MessageClass{
				privateMessage(95, "sensitive"),
				&tg.MessageService{ID: 99, PeerID: caller, Action: action},
				&tg.MessageService{ID: 96, PeerID: caller, Action: &tg.MessageActionChatDeletePhoto{}},
				&tg.MessageService{ID: 91, PeerID: caller, Action: action, Date: 600},
				&tg.MessageService{ID: 90, PeerID: caller, Action: action},
			},
		}
		return nil
	})
	r := chatRequest("call history", "")
	r.Before, r.Limit, r.CallMissed = 99, 1, true
	res := runner.Execute(t.Context(), c, nil, r)
	if !res.OK || len(res.Calls) != 1 || res.Calls[0] != (runner.CallRecord{
		MessageID: 91, Chat: 73, Name: "Alice", Date: 600, Video: true, Reason: "missed",
	}) {
		t.Fatal(res)
	}
	platformJSON(t, res)
}

func TestPlatformScheduledGroupCall(t *testing.T) {
	const callID = 9007199254740993
	const id = "9007199254740993"
	ref := &tg.InputGroupCall{ID: callID, AccessHash: platformTestHash}
	call := &tg.GroupCall{ID: callID, Title: "Weekly", ScheduleDate: 2100000000, InviteLink: "sensitive",
		AccessHash: platformTestHash, ParticipantsCount: 3, JoinMuted: true}
	full := &tg.ChannelFull{ID: 90, Call: ref}
	var changes []bool
	var applied int
	c := fakeClient(nil, func(in bin.Encoder, out bin.Decoder) error {
		switch q := in.(type) {
		case *tg.ChannelsGetFullChannelRequest:
			if p := q.Channel.(*tg.InputChannel); p.ChannelID != 90 || p.AccessHash != 99 {
				t.Fatal(p)
			}
			out.(*tg.MessagesChatFull).FullChat = full
		case *tg.PhoneGetGroupCallRequest:
			if q.Call != ref || q.Limit != 1 {
				t.Fatal(q)
			}
			*out.(*tg.PhoneGroupCall) = tg.PhoneGroupCall{Call: call, ParticipantsNextOffset: "sensitive"}
		case *tg.PhoneGetGroupParticipantsRequest:
			if q.Call != ref || q.Offset != "second" || q.Limit != 1 {
				t.Fatal(q)
			}
			*out.(*tg.PhoneGroupParticipants) = tg.PhoneGroupParticipants{
				Participants: []tg.GroupCallParticipant{
					{Peer: &tg.PeerUser{UserID: 42}, Left: true},
					{Peer: &tg.PeerUser{UserID: 73}, Date: 22, Muted: true, About: "sensitive", Source: 777},
					{Peer: &tg.PeerUser{UserID: 74}},
				},
				Users:      []tg.UserClass{&tg.User{ID: 73, FirstName: "Alice", AccessHash: platformTestHash, Phone: "sensitive"}},
				NextOffset: "third",
			}
		case *tg.PhoneToggleGroupCallStartSubscriptionRequest:
			if q.Call != ref {
				t.Fatal(q)
			}
			changes = append(changes, q.Subscribed)
			out.(*tg.UpdatesBox).Updates = &tg.Updates{}
		default:
			t.Fatalf("unexpected call RPC %T", in)
		}
		return nil
	})
	c.apply = func(_ context.Context, batch tg.UpdatesClass) error {
		applied++
		if _, ok := batch.(*tg.Updates); !ok {
			t.Fatalf("unexpected updates %T", batch)
		}
		return nil
	}
	r := chatRequest("call info", "@Sandbox")
	res := runner.Execute(t.Context(), c, nil, r)
	if !res.OK || res.GroupCall == nil || res.GroupCall.ID != id || res.GroupCall.Title != "Weekly" ||
		res.GroupCall.Participants != 3 || !strings.Contains(platformJSON(t, res), `"id":"9007199254740993"`) {
		t.Fatal(res)
	}
	r.Op, r.CallID, r.Cursor, r.Limit = "call participants", res.GroupCall.ID, "second", 1
	res = runner.Execute(t.Context(), c, nil, r)
	if !res.OK || res.NextCursor != "third" || len(res.CallParticipants) != 1 ||
		res.CallParticipants[0] != (runner.CallParticipant{Peer: 73, Name: "Alice", Muted: true, Date: 22}) {
		t.Fatal(res)
	}
	platformJSON(t, res)
	r.Cursor = ""
	for _, op := range []string{"call subscribe", "call unsubscribe"} {
		r.Op = op
		if res := runner.Execute(t.Context(), c, nil, r); !res.OK || res.CallID != id {
			t.Fatal(res)
		}
	}
	blocked := func() {
		t.Helper()
		if res := runner.Execute(t.Context(), c, nil, r); res.OK {
			t.Fatal("expected unavailable call", res)
		}
	}
	r.CallID = "9"
	blocked()
	r.CallID = id
	call.ScheduleDate = 0
	blocked()
	call.ScheduleDate, call.ID = 2100000000, 100
	blocked()
	call.ID, full.ID = callID, 91
	blocked()
	full.ID, full.Call = 90, nil
	blocked()
	r.Target = "@Alice"
	blocked()
	if !slices.Equal(changes, []bool{true, false}) || applied != 2 {
		t.Fatal(changes, applied)
	}
}

func TestPlatformBasicGroupDiscardedCall(t *testing.T) {
	c := fakeClient(nil, func(in bin.Encoder, out bin.Decoder) error {
		switch q := in.(type) {
		case *tg.MessagesGetFullChatRequest:
			if q.ChatID != 50 {
				t.Fatal(q)
			}
			out.(*tg.MessagesChatFull).FullChat = &tg.ChatFull{ID: 50, Call: &tg.InputGroupCall{ID: 13, AccessHash: 19}}
		case *tg.PhoneGetGroupCallRequest:
			if q.Call.(*tg.InputGroupCall).ID != 13 {
				t.Fatal(q)
			}
			out.(*tg.PhoneGroupCall).Call = &tg.GroupCallDiscarded{ID: 13}
		default:
			t.Fatalf("unexpected call RPC %T", in)
		}
		return nil
	})
	if call, err := c.GroupCall(t.Context(), runner.Peer{Kind: "group", ID: -50}); err == nil || call != nil {
		t.Fatal(call, err)
	}
}
