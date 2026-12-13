package mt

import (
	"context"
	"slices"
	"testing"
	"time"

	"clit/internal/runner"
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
