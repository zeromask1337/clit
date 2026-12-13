package mt

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"clit/internal/runner"
	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

func TestMessagingBulkPreflightAndPartialFailure(t *testing.T) {
	for _, op := range []string{"bulk forward", "bulk delete"} {
		t.Run(op, func(t *testing.T) {
			var checked, writes []int
			ids := []int{9, 7, 8}
			wrongChat, partial := true, true
			client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
				var id int
				switch r := in.(type) {
				case *tg.MessagesGetMessagesRequest:
					id = r.ID[0].(*tg.InputMessageID).ID
					checked = append(checked, id)
					m := privateMessage(id, "message")
					if wrongChat && id == 8 {
						m.PeerID = &tg.PeerUser{UserID: 42}
					}
					out.(*tg.MessagesMessagesBox).Messages = &tg.MessagesMessages{Messages: []tg.MessageClass{m}}
					return nil
				case *tg.MessagesGetForumTopicsByIDRequest:
					if !slices.Equal(r.Topics, []int{5}) || r.Peer.(*tg.InputPeerChannel).ChannelID != 90 {
						t.Fatal(r)
					}
					out.(*tg.MessagesForumTopics).Topics = []tg.ForumTopicClass{&tg.ForumTopic{Peer: &tg.PeerChannel{ChannelID: 90}, ID: 5}}
					return nil
				case *tg.MessagesForwardMessagesRequest:
					if op != "bulk forward" || r.FromPeer.(*tg.InputPeerUser).UserID != 73 || r.ToPeer.(*tg.InputPeerChannel).ChannelID != 90 ||
						r.TopMsgID != 5 || !r.Silent || len(r.ID) != 1 || len(r.RandomID) != 1 {
						t.Fatal(r)
					}
					id = r.ID[0]
					out.(*tg.UpdatesBox).Updates = &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateMessageID{RandomID: r.RandomID[0], ID: id + 100}}}
				case *tg.MessagesDeleteMessagesRequest:
					if op != "bulk delete" || len(r.ID) != 1 || !r.Revoke {
						t.Fatal(r)
					}
					id = r.ID[0]
				default:
					return fmt.Errorf("unexpected RPC %T", in)
				}
				if !slices.Equal(checked, ids) {
					t.Fatal("write before checking the entire selection", checked)
				}
				writes = append(writes, id)
				if partial && id == 7 {
					return tgerr.New(400, "MESSAGE_ID_INVALID")
				}
				return nil
			})
			r := chatRequest(op, "@Alice")
			r.Messages = "9,7,8"
			if op == "bulk forward" {
				r.To, r.Topic, r.Silent = "@Sandbox", 5, true
			} else {
				r.Revoke = true
				if got := runner.Execute(t.Context(), client, nil, r); got.OK || got.Step != "validate" || len(checked) != 0 || len(writes) != 0 {
					t.Fatal(got)
				}
				r.Confirm = true
			}
			got := runner.Execute(t.Context(), client, nil, r)
			if got.OK || got.Step != "check messages" || got.MessageID != 8 || len(writes) != 0 || len(got.Bulk) != 0 {
				t.Fatal("acted on a cross-chat ID", got, writes)
			}
			wrongChat, checked = false, nil
			got = runner.Execute(t.Context(), client, nil, r)
			if got.OK || got.Step != op || got.MessageID != 7 || !slices.Equal(writes, []int{9, 7}) || len(got.Bulk) != 2 ||
				!got.Bulk[0].OK || got.Bulk[0].MessageID != 9 || got.Bulk[1].OK || got.Bulk[1].MessageID != 7 {
				t.Fatal("incorrect partial failure", got, writes)
			}
			if op == "bulk forward" && (got.To != channelID(90) || got.Bulk[0].Sent != 109) {
				t.Fatal(got)
			}
			partial, checked, writes = false, nil, nil
			got = runner.Execute(t.Context(), client, nil, r)
			if !got.OK || got.MessageID != 0 || !slices.Equal(writes, ids) || len(got.Bulk) != 3 || !got.Bulk[2].OK || got.Bulk[2].MessageID != 8 {
				t.Fatal(got, writes)
			}
		})
	}
}

func TestMessagingBulkChannelGates(t *testing.T) {
	var deleted []int
	client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
		switch r := in.(type) {
		case *tg.ChannelsGetMessagesRequest:
			id := r.ID[0].(*tg.InputMessageID).ID
			out.(*tg.MessagesMessagesBox).Messages = &tg.MessagesChannelMessages{Messages: []tg.MessageClass{groupMessage(id, "original")}}
		case *tg.ChannelsDeleteMessagesRequest:
			if r.Channel.(*tg.InputChannel).ChannelID != 90 {
				t.Fatal(r)
			}
			deleted = append(deleted, r.ID...)
		default:
			t.Fatalf("unexpected RPC %T", in)
		}
		return nil
	})
	r := chatRequest("bulk delete", "@Sandbox")
	r.Messages, r.Confirm = "7,8", true
	if got := runner.Execute(t.Context(), client, nil, r); got.OK || !strings.Contains(got.Error, "--revoke") || len(deleted) != 0 {
		t.Fatal(got)
	}
	r.Revoke = true
	if got := runner.Execute(t.Context(), client, nil, r); !got.OK || !slices.Equal(deleted, []int{7, 8}) {
		t.Fatal(got)
	}
	r = chatRequest("bulk forward", "@Sandbox")
	r.To, r.Topic, r.Messages = "@Alice", 5, "1,2"
	if got := runner.Execute(t.Context(), client, nil, r); got.OK || !strings.Contains(got.Error, "destination topics") {
		t.Fatal(got)
	}
}
