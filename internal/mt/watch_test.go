package mt

import (
	"context"
	"slices"
	"testing"
	"time"

	"clit/internal/runner"
	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
)

func TestWatchChangesStayInChat(t *testing.T) {
	bus := new(runner.Events)
	client := fakeClient(bus, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	for _, changes := range []bool{false, true} {
		want := []string{"ready", "message", "end"}
		if changes {
			want = []string{"ready", "reactions", "delete", "message", "end"}
		}
		r := chatRequest("watch", "@Sandbox")
		r.Changes, r.After, r.Limit = changes, 10, len(want)-2
		var events []string
		err := runner.Watch(ctx, client, bus, r, func(frame runner.Result) error {
			events = append(events, frame.Event)
			switch frame.Event {
			case "ready":
				return Options("", 0, bus).Handler.Handle(ctx, &tg.Updates{Updates: []tg.UpdateClass{
					&tg.UpdateDeleteMessages{Messages: []int{50}}, // no peer
					&tg.UpdateDeleteChannelMessages{ChannelID: 91, Messages: []int{51}},
					&tg.UpdateMessageReactions{Peer: &tg.PeerChannel{ChannelID: 91}, MsgID: 52},
					&tg.UpdateMessageReactions{Peer: &tg.PeerChannel{ChannelID: 90}, MsgID: 11,
						Reactions: tg.MessageReactions{Results: []tg.ReactionCount{{Reaction: &tg.ReactionEmoji{Emoticon: "👍"}, Count: 3}}}},
					&tg.UpdateDeleteChannelMessages{ChannelID: 90, Messages: []int{10, 12}},
					&tg.UpdateNewChannelMessage{Message: groupMessage(13, "hello")},
				}})
			case "reactions":
				if frame.Message.ID != 11 || !slices.Equal(frame.Message.Reactions, []runner.Reaction{{Emoji: "👍", Count: 3}}) {
					t.Fatalf("wrong reactions %+v", frame.Message)
				}
			case "delete":
				if frame.Message.Chat != channelID(90) || frame.Message.ID != 12 {
					t.Fatalf("wrong deletion %+v", frame.Message)
				}
			}
			return nil
		})
		if err != nil || !slices.Equal(events, want) {
			t.Fatalf("watch changes=%v emitted %v, error %v", changes, events, err)
		}
	}
}

func TestOwnChannelDeleteUsesAcknowledgedSequence(t *testing.T) {
	bus := new(runner.Events)
	client := fakeClient(bus, func(in bin.Encoder, out bin.Decoder) error {
		req := in.(*tg.ChannelsDeleteMessagesRequest)
		if req.Channel.(*tg.InputChannel).ChannelID != 90 || len(req.ID) != 1 {
			t.Fatal("wrong channel or message count")
		}
		switch req.ID[0] {
		case 10:
			return context.Canceled
		case 11:
			*out.(*tg.MessagesAffectedMessages) = tg.MessagesAffectedMessages{Pts: 66}
		case 12:
			*out.(*tg.MessagesAffectedMessages) = tg.MessagesAffectedMessages{Pts: 67, PtsCount: 1}
		}
		return nil
	})
	var applied []tg.UpdateClass
	client.apply = func(ctx context.Context, batch tg.UpdatesClass) error {
		applied = append(applied, updatesOf(batch)...)
		return Options("", 0, bus).Handler.Handle(ctx, batch)
	}
	p := runner.Peer{Kind: "supergroup", ID: channelID(90), Hash: 99}
	if err := client.Delete(t.Context(), p, 10, true); err == nil {
		t.Fatal("ignored failed deletion")
	}
	if err := client.Delete(t.Context(), p, 11, true); err != nil {
		t.Fatal(err)
	}
	if len(applied) != 0 {
		t.Fatal("notified for failed or unchanged delete")
	}
	r := chatRequest("watch", "@Sandbox")
	r.Changes, r.Limit = true, 1
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	var events []string
	err := runner.Watch(ctx, client, bus, r, func(frame runner.Result) error {
		events = append(events, frame.Event)
		if frame.Event == "ready" {
			if err := client.Delete(ctx, p, 12, true); err != nil {
				return err
			}
			if len(applied) != 1 {
				t.Fatalf("expected one channel update, got %d", len(applied))
			}
			u := applied[0].(*tg.UpdateDeleteChannelMessages)
			if u.Pts != 67 || u.PtsCount != 1 || u.ChannelID != 90 || !slices.Equal(u.Messages, []int{12}) {
				t.Fatal(u)
			}
		}
		if frame.Event == "delete" && (frame.Message.ID != 12 || frame.Message.Chat != p.ID) {
			t.Fatal(frame.Message)
		}
		return nil
	})
	if err != nil || !slices.Equal(events, []string{"ready", "delete", "end"}) {
		t.Fatal(events, err)
	}
}
