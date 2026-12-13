package mt

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"clit/internal/runner"
	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
)

func TestMessagingScheduledReplyAndCaption(t *testing.T) {
	when := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	date := int(when.Unix())
	path := filepath.Join(t.TempDir(), "note.txt")
	if err := os.WriteFile(path, []byte("doc"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"message send", "reply"} {
		t.Run(op, func(t *testing.T) {
			writes := 0
			client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
				var key int64
				var reply tg.InputReplyToClass
				var text string
				var entities []tg.MessageEntityClass
				switch r := in.(type) {
				case *tg.ChannelsGetMessagesRequest:
					if r.Channel.(*tg.InputChannel).ChannelID != 90 || r.ID[0].(*tg.InputMessageID).ID != 9 {
						t.Fatal(r)
					}
					msg := groupMessage(9, "original")
					msg.ReplyTo = &tg.MessageReplyHeader{ReplyToMsgID: 5, ForumTopic: true}
					out.(*tg.MessagesMessagesBox).Messages = &tg.MessagesChannelMessages{Messages: []tg.MessageClass{msg}}
					return nil
				case *tg.UploadSaveFilePartRequest:
					if op != "reply" {
						t.Fatal("unexpected upload")
					}
					out.(*tg.BoolBox).Bool = &tg.BoolTrue{}
					return nil
				case *tg.MessagesSendMediaRequest:
					if d, ok := r.GetScheduleDate(); !ok || d != date || !r.Silent || r.Peer.(*tg.InputPeerChannel).ChannelID != 90 || op != "reply" {
						t.Fatal(r)
					}
					key, reply, text = r.RandomID, r.ReplyTo, r.Message
					entities, _ = r.GetEntities()
				case *tg.MessagesSendMessageRequest:
					if d, ok := r.GetScheduleDate(); !ok || d != date || !r.Silent || !r.NoWebpage || r.Peer.(*tg.InputPeerChannel).ChannelID != 90 || op != "message send" {
						t.Fatal(r)
					}
					key, reply, text = r.RandomID, r.ReplyTo, r.Message
					entities, _ = r.GetEntities()
				default:
					return fmt.Errorf("unexpected RPC %T", in)
				}
				h := reply.(*tg.InputReplyToMessage)
				if h.ReplyToMsgID != 9 || h.TopMsgID != 5 || text != "🚀 A😀B" || len(entities) != 1 {
					t.Fatal(h, text, entities)
				}
				if bold, ok := entities[0].(*tg.MessageEntityBold); !ok || bold.Offset != 3 || bold.Length != 4 {
					t.Fatal(entities)
				}
				writes++
				msg := groupMessage(52, text)
				msg.Date, msg.Out = date, true
				out.(*tg.UpdatesBox).Updates = &tg.Updates{Updates: []tg.UpdateClass{
					&tg.UpdateMessageID{RandomID: key, ID: 52}, &tg.UpdateNewScheduledMessage{Message: msg},
				}}
				return nil
			})
			r := chatRequest(op, "@Sandbox")
			r.Topic, r.Silent = 8, true
			if op == "reply" {
				r.Message, r.File, r.Format, r.Text, r.Schedule = 9, path, "html", "🚀 <b>A😀B</b>", strconv.Itoa(date)
			} else {
				r.ReplyTo, r.Format, r.Text, r.NoPreview, r.Schedule = 9, "markdown", "🚀 **A😀B**", true, when.Format(time.RFC3339)
			}
			if got := runner.Execute(t.Context(), client, nil, r); got.OK || got.Step != "check message" || writes != 0 {
				t.Fatalf("wrong topic %+v", got)
			}
			r.Topic = 0 // The checked reply supplies the topic.
			got := runner.Execute(t.Context(), client, nil, r)
			if !got.OK || got.ScheduledID != 52 || got.ScheduleDate != date || got.Sent != 0 || got.MessageID != 9 || writes != 1 {
				t.Fatal(got)
			}
		})
	}
}

func TestMessagingScheduleCannotFallBackToImmediateSend(t *testing.T) {
	date := int(time.Now().Add(time.Hour).Unix())
	scheduled := func(id int) *tg.UpdateNewScheduledMessage {
		m := privateMessage(id, "hello")
		m.Out, m.Date = true, date
		return &tg.UpdateNewScheduledMessage{Message: m}
	}
	otherPeer := groupMessage(11, "other")
	otherPeer.Date = date
	for _, reply := range []tg.UpdatesClass{
		&tg.UpdateShortSentMessage{ID: 11},
		&tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateNewMessage{Message: privateMessage(11, "hello")}}},
		&tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateNewScheduledMessage{Message: otherPeer}}},
		&tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateNewScheduledMessage{Message: privateMessage(11, "old")}}},
		&tg.Updates{Updates: []tg.UpdateClass{scheduled(11), scheduled(12)}},
		&tg.Updates{Updates: []tg.UpdateClass{scheduled(11), &tg.UpdateMessageID{ID: 11, RandomID: 9}}},
	} {
		calls := 0
		client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
			send := in.(*tg.MessagesSendMessageRequest)
			if d, ok := send.GetScheduleDate(); !ok || d != date {
				t.Fatal("unscheduled fallback")
			}
			calls++
			out.(*tg.UpdatesBox).Updates = reply
			return nil
		})
		r := chatRequest("message send", "@Alice")
		r.Schedule, r.Text = strconv.Itoa(date), "hello"
		got := runner.Execute(t.Context(), client, nil, r)
		if got.OK || got.Sent != 0 || got.ScheduledID != 0 || calls != 1 || !strings.Contains(got.Error, "before retrying") {
			t.Fatal(got, calls)
		}
	}
	client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
		t.Fatalf("expired schedule issued %T", in)
		return nil
	})
	_, err := client.Post(t.Context(), runner.Peer{ID: 73}, runner.Post{Text: "hello", ScheduleDate: int(time.Now().Unix()) + 15})
	if err == nil {
		t.Fatal("missing pre-send schedule check")
	}
}

func TestMessagingScheduledManagement(t *testing.T) {
	for _, op := range []string{"scheduled send-now", "scheduled cancel"} {
		t.Run(op, func(t *testing.T) {
			var writes int
			wrongPeer := true
			item := privateMessage(17, "queued")
			item.Date = int(time.Now().Add(time.Hour).Unix())
			client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
				update := &tg.UpdateDeleteScheduledMessages{Peer: &tg.PeerUser{UserID: 73}, Messages: []int{14, 17}}
				switch r := in.(type) {
				case *tg.MessagesGetScheduledHistoryRequest:
					if r.Peer.(*tg.InputPeerUser).UserID != 73 || r.Hash != 0 {
						t.Fatal(r)
					}
					out.(*tg.MessagesMessagesBox).Messages = &tg.MessagesMessages{
						Messages: []tg.MessageClass{groupMessage(17, "private"), item, privateMessage(18, "next")},
						Users:    []tg.UserClass{&tg.User{ID: 73, AccessHash: 76454321, Phone: "private"}},
					}
					return nil
				case *tg.MessagesGetScheduledMessagesRequest:
					if r.Peer.(*tg.InputPeerUser).UserID != 73 || !slices.Equal(r.ID, []int{17}) {
						t.Fatal(r)
					}
					msg := item
					if wrongPeer {
						msg = groupMessage(17, "other")
					}
					out.(*tg.MessagesMessagesBox).Messages = &tg.MessagesMessages{Messages: []tg.MessageClass{msg}}
					return nil
				case *tg.MessagesSendScheduledMessagesRequest:
					if op != "scheduled send-now" || r.Peer.(*tg.InputPeerUser).UserID != 73 || !slices.Equal(r.ID, []int{17}) {
						t.Fatal(r)
					}
					update.SetSentMessages([]int{102, 105})
				case *tg.MessagesDeleteScheduledMessagesRequest:
					if op != "scheduled cancel" || r.Peer.(*tg.InputPeerUser).UserID != 73 || !slices.Equal(r.ID, []int{17}) {
						t.Fatal(r)
					}
				default:
					return fmt.Errorf("unexpected RPC %T", in)
				}
				writes++
				out.(*tg.UpdatesBox).Updates = &tg.UpdateShort{Update: update}
				return nil
			})
			r := chatRequest("scheduled list", "@Alice")
			r.Limit = 1
			got := runner.Execute(t.Context(), client, nil, r)
			wire, _ := json.Marshal(got)
			if !got.OK || len(got.Messages) != 1 || got.Messages[0].ID != 17 || got.Messages[0].Date != item.Date ||
				strings.Contains(string(wire), "private") || strings.Contains(string(wire), "76454321") {
				t.Fatal(string(wire))
			}
			r.Op, r.Message = op, 17
			if op == "scheduled cancel" {
				if got := runner.Execute(t.Context(), client, nil, r); got.OK || got.Step != "validate" || writes != 0 {
					t.Fatal(got)
				}
				r.Confirm = true
			}
			if got := runner.Execute(t.Context(), client, nil, r); got.OK || got.Step != "check scheduled message" || writes != 0 {
				t.Fatal(got)
			}
			wrongPeer = false
			got = runner.Execute(t.Context(), client, nil, r)
			if !got.OK || got.ScheduledID != 17 || writes != 1 || (op == "scheduled send-now" && got.Sent != 105) || (op == "scheduled cancel" && got.Sent != 0) {
				t.Fatal(got)
			}
		})
	}
}

func TestMessagingFormattedEditsAndPlainSends(t *testing.T) {
	edits := 0
	client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
		switch r := in.(type) {
		case *tg.MessagesGetMessagesRequest:
			m := privateMessage(4, "old")
			m.Media = &tg.MessageMediaPhoto{}
			out.(*tg.MessagesMessagesBox).Messages = &tg.MessagesMessages{Messages: []tg.MessageClass{m}}
		case *tg.MessagesEditMessageRequest:
			edits++
			entities, ok := r.GetEntities()
			if !ok || r.Message != "π & see" || r.ID != 4 || len(entities) != 2 {
				t.Fatal(r)
			}
			italic := entities[0].(*tg.MessageEntityItalic)
			link := entities[1].(*tg.MessageEntityTextURL)
			if italic.Offset != 0 || italic.Length != 7 || link.URL != "https://example.com" || link.Offset != 4 || link.Length != 3 {
				t.Fatal(entities)
			}
			out.(*tg.UpdatesBox).Updates = &tg.Updates{}
		case *tg.MessagesSendMessageRequest:
			if r.Message != "<i>literal</i>" || r.Entities != nil || r.ScheduleDate != 0 {
				t.Fatal(r)
			}
			out.(*tg.UpdatesBox).Updates = &tg.UpdateShortSentMessage{ID: 10}
		default:
			return fmt.Errorf("unexpected RPC %T", in)
		}
		return nil
	})
	r := chatRequest("edit", "@Alice")
	r.Message, r.Format = 4, "html"
	r.Text = "<i>" + strings.Repeat("x", 1025) + "</i>"
	if got := runner.Execute(t.Context(), client, nil, r); got.OK || edits != 0 {
		t.Fatal("oversized edited caption", got)
	}
	r.Text = `<i>π &amp; <a href="https://example.com">see</a></i>`
	if got := runner.Execute(t.Context(), client, nil, r); !got.OK || got.MessageID != 4 || edits != 1 {
		t.Fatal(got)
	}
	r = chatRequest("message send", "@Alice")
	r.Text, r.Format = "<i>literal</i>", "plain"
	if got := runner.Execute(t.Context(), client, nil, r); !got.OK || got.Sent != 10 {
		t.Fatal(got)
	}
}

func TestMessagingDraftScopeAndAcknowledgement(t *testing.T) {
	writes := 0
	var draft tg.DraftMessageClass = &tg.DraftMessage{
		Message: "note", Date: 456, NoWebpage: true,
		ReplyTo:  &tg.InputReplyToMessage{ReplyToMsgID: 9},
		Media:    &tg.InputMediaDocument{ID: &tg.InputDocument{ID: 42, AccessHash: 98765321}},
		Entities: []tg.MessageEntityClass{&tg.InputMessageEntityMentionName{UserID: &tg.InputUser{UserID: 99, AccessHash: 98765321}}},
	}
	client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
		switch r := in.(type) {
		case *tg.MessagesGetPeerDialogsRequest:
			if len(r.Peers) != 1 || r.Peers[0].(*tg.InputDialogPeer).Peer.(*tg.InputPeerUser).UserID != 73 {
				t.Fatal(r)
			}
			out.(*tg.MessagesPeerDialogs).Dialogs = []tg.DialogClass{
				&tg.Dialog{Peer: &tg.PeerUser{UserID: 42}, Draft: &tg.DraftMessage{Message: "private"}},
				&tg.Dialog{Peer: &tg.PeerUser{UserID: 73}, Draft: draft},
			}
		case *tg.MessagesSaveDraftRequest:
			writes++
			if r.Peer.(*tg.InputPeerUser).UserID != 73 {
				t.Fatal(r)
			}
			if writes == 1 {
				entities, ok := r.GetEntities()
				if !ok || len(entities) != 1 || entities[0].(*tg.MessageEntityBold).Length != 4 || r.Message != "note" || !r.NoWebpage {
					t.Fatal(r)
				}
			} else if r.Message != "" || r.NoWebpage || r.Entities != nil {
				t.Fatal("expected scoped clear", r)
			}
			if writes == 2 {
				out.(*tg.BoolBox).Bool = &tg.BoolFalse{}
			} else {
				out.(*tg.BoolBox).Bool = &tg.BoolTrue{}
			}
		default:
			return fmt.Errorf("unexpected RPC %T", in)
		}
		return nil
	})
	r := chatRequest("draft get", "@Alice")
	got := runner.Execute(t.Context(), client, nil, r)
	wire, _ := json.Marshal(got)
	want := runner.Draft{Present: true, Text: "note", Date: 456, ReplyTo: 9, HasMedia: true, NoPreview: true}
	if !got.OK || got.Draft == nil || *got.Draft != want || strings.Contains(string(wire), "98765321") || strings.Contains(string(wire), "private") {
		t.Fatal(string(wire))
	}
	draft = &tg.DraftMessageEmpty{}
	if got := runner.Execute(t.Context(), client, nil, r); !got.OK || got.Draft == nil || got.Draft.Present {
		t.Fatal(got)
	}
	r = chatRequest("draft set", "@Alice")
	r.Format, r.Text, r.NoPreview = "markdown", "**note**", true
	if got := runner.Execute(t.Context(), client, nil, r); !got.OK || writes != 1 {
		t.Fatal(got)
	}
	r = chatRequest("draft clear", "@Alice")
	if got := runner.Execute(t.Context(), client, nil, r); got.OK || got.Step != "validate" || writes != 1 {
		t.Fatal(got)
	}
	r.Confirm = true
	if got := runner.Execute(t.Context(), client, nil, r); got.OK || writes != 2 {
		t.Fatal("accepted false acknowledgement", got)
	}
	if got := runner.Execute(t.Context(), client, nil, r); !got.OK || writes != 3 {
		t.Fatal(got)
	}
}

func TestMessagingErrorsDoNotEchoRPCData(t *testing.T) {
	for _, op := range []string{"message send", "draft set", "scheduled list", "bulk delete"} {
		calls := 0
		client := fakeClient(new(runner.Events), func(in bin.Encoder, _ bin.Decoder) error {
			calls++
			return fmt.Errorf("private message in %T, AccessHash=76454321", in)
		})
		r := chatRequest(op, "@Alice")
		switch op {
		case "message send":
			r.Schedule = strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10)
			r.Text = "private"
		case "draft set":
			r.Text, r.Format = "**private**", "markdown"
		case "bulk delete":
			r.Confirm, r.Messages = true, "7,8"
		}
		got := runner.Execute(t.Context(), client, nil, r)
		data, _ := json.Marshal(got)
		if got.OK || got.Error == "" || calls != 1 || strings.Contains(string(data), "private") || strings.Contains(string(data), "76454321") {
			t.Fatal(string(data), calls)
		}
	}
}

func TestMessagingQueueChangesNeedMatchingAcknowledgement(t *testing.T) {
	client := fakeClient(new(runner.Events), func(in bin.Encoder, _ bin.Decoder) error {
		t.Fatalf("unexpected RPC %T", in)
		return nil
	})
	peer := runner.Peer{Kind: "user", ID: 73}
	removed := func(chat int64, ids, sent []int) tg.UpdateClass {
		return &tg.UpdateDeleteScheduledMessages{Peer: &tg.PeerUser{UserID: chat}, Messages: ids, SentMessages: sent}
	}
	delivered := removed(73, []int{9}, []int{109})
	cancelled := removed(73, []int{9}, nil)
	for _, tc := range []struct {
		send    bool
		updates []tg.UpdateClass
	}{
		{true, nil},
		{true, []tg.UpdateClass{cancelled}},
		{false, []tg.UpdateClass{delivered}},
		{false, []tg.UpdateClass{cancelled, delivered}},
		{false, []tg.UpdateClass{removed(72, []int{9}, nil)}},
		{false, []tg.UpdateClass{removed(73, []int{8}, nil)}},
		{true, []tg.UpdateClass{removed(73, []int{9, 8}, []int{109})}},
	} {
		got, err := client.scheduledChange(t.Context(), peer, 9, tc.send, &tg.Updates{Updates: tc.updates})
		if err == nil || got != 0 {
			t.Fatal("accepted uncertain acknowledgement", tc, got, err)
		}
	}
}
