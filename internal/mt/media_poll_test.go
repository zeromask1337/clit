package mt

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"clit/internal/runner"
	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

func mediaPollMessage() *tg.Message {
	msg := groupMessage(35, "")
	msg.ReplyTo = &tg.MessageReplyHeader{ForumTopic: true, ReplyToMsgID: 7}
	msg.Media = &tg.MessageMediaPoll{Poll: tg.Poll{
		ID: 55555, Hash: 9876543, MultipleChoice: true, Question: tg.TextWithEntities{Text: "Which day?"},
		Answers: []tg.PollAnswerClass{
			&tg.PollAnswer{Text: tg.TextWithEntities{Text: "Monday"}, Option: []byte("private-token")},
			&tg.PollAnswer{Text: tg.TextWithEntities{Text: "Tuesday"}, Option: []byte{0, 0xff}},
		},
	}}
	return msg
}

func TestMediaPollWrites(t *testing.T) {
	bus := new(runner.Events)
	var steps []string
	var applied int
	client := fakeClient(bus, func(in bin.Encoder, out bin.Decoder) error {
		var buf bin.Buffer
		if err := in.Encode(&buf); err != nil {
			t.Fatal("invalid TL request", err)
		}
		switch req := in.(type) {
		case *tg.MessagesGetForumTopicsByIDRequest:
			steps = append(steps, "topic")
			out.(*tg.MessagesForumTopics).Topics = []tg.ForumTopicClass{&tg.ForumTopic{Peer: &tg.PeerChannel{ChannelID: 90}, ID: 7}}
			return nil
		case *tg.MessagesSendMediaRequest:
			steps = append(steps, "create")
			poll := req.Media.(*tg.InputMediaPoll).Poll
			if req.Message != "" || !req.Silent || req.Peer.(*tg.InputPeerChannel).ChannelID != 90 ||
				req.ReplyTo.(*tg.InputReplyToMessage).ReplyToMsgID != 7 || poll.Question.Text != "Which day?" ||
				poll.ID == 0 || !poll.MultipleChoice || !poll.PublicVoters || poll.Closed || len(poll.Answers) != 2 {
				t.Fatal(req)
			}
			a, b := poll.Answers[0].(*tg.PollAnswer), poll.Answers[1].(*tg.PollAnswer)
			if a.Text.Text != "Monday" || b.Text.Text != "Tuesday" || len(a.Option) == 0 || len(b.Option) == 0 || bytes.Equal(a.Option, b.Option) {
				t.Fatal(a, b)
			}
			out.(*tg.UpdatesBox).Updates = &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateMessageID{RandomID: req.RandomID, ID: 35}}}
			return nil
		case *tg.ChannelsGetMessagesRequest:
			steps = append(steps, "read")
			if req.Channel.(*tg.InputChannel).ChannelID != 90 || req.ID[0].(*tg.InputMessageID).ID != 35 {
				t.Fatal(req)
			}
			out.(*tg.MessagesMessagesBox).Messages = &tg.MessagesChannelMessages{Messages: []tg.MessageClass{mediaPollMessage()}}
			return nil
		case *tg.MessagesSendVoteRequest:
			steps = append(steps, "vote")
			if req.Peer.(*tg.InputPeerChannel).ChannelID != 90 || req.MsgID != 35 || len(req.Options) != 2 ||
				!bytes.Equal(req.Options[0], []byte{0, 0xff}) || string(req.Options[1]) != "private-token" {
				t.Fatal(req)
			}
		case *tg.MessagesEditMessageRequest:
			steps = append(steps, "stop")
			poll := req.Media.(*tg.InputMediaPoll).Poll
			if _, changed := req.GetMessage(); changed || req.ID != 35 || req.Peer.(*tg.InputPeerChannel).ChannelID != 90 ||
				!poll.Closed || poll.ID != 55555 {
				t.Fatal(req)
			}
		default:
			return fmt.Errorf("unexpected RPC %T", in)
		}
		out.(*tg.UpdatesBox).Updates = &tg.Updates{}
		return nil
	})
	client.apply = func(context.Context, tg.UpdatesClass) error { applied++; return nil }
	r := chatRequest("poll create", "@Sandbox")
	r.Topic, r.Text, r.PollAnswers = 7, "Which day?", []string{"Monday", "Tuesday"}
	r.Silent, r.PollMultiple, r.PollPublic = true, true, true
	res := runner.Execute(t.Context(), client, bus, r)
	if !res.OK || res.Sent != 35 || res.Action != "poll create" {
		t.Fatal(res)
	}
	r = chatRequest("poll vote", "@Sandbox")
	r.Message, r.Topic, r.PollChoices = res.Sent, 7, []int{2, 1}
	if got := runner.Execute(t.Context(), client, bus, r); !got.OK || got.MessageID != 35 || got.Action != r.Op {
		t.Fatal(got)
	}
	r.Op, r.PollChoices = "poll stop", nil
	if got := runner.Execute(t.Context(), client, bus, r); got.OK || got.Step != "validate" {
		t.Fatal("stopped without confirmation", got)
	}
	r.Confirm = true
	if got := runner.Execute(t.Context(), client, bus, r); !got.OK || got.MessageID != 35 || got.Action != r.Op {
		t.Fatal(got)
	}
	if !slices.Equal(steps, []string{"topic", "create", "read", "vote", "read", "stop"}) || applied != 3 {
		t.Fatal(steps, applied)
	}
}

func TestMediaPollResults(t *testing.T) {
	bus := new(runner.Events)
	msg := mediaPollMessage()
	media := msg.Media.(*tg.MessageMediaPoll)
	media.Results.Min = true
	calls := 0
	client := fakeClient(bus, func(in bin.Encoder, out bin.Decoder) error {
		switch req := in.(type) {
		case *tg.ChannelsGetMessagesRequest:
			out.(*tg.MessagesMessagesBox).Messages = &tg.MessagesChannelMessages{Messages: []tg.MessageClass{msg}}
		case *tg.MessagesGetPollResultsRequest:
			calls++
			if req.MsgID != 35 || req.Peer.(*tg.InputPeerChannel).ChannelID != 90 ||
				(calls == 1 && req.PollHash != 0) || (calls == 2 && req.PollHash != media.Poll.Hash) {
				t.Fatal(req)
			}
			if calls == 2 {
				out.(*tg.UpdatesBox).Updates = &tg.Updates{}
				return nil
			}
			voter := &tg.PeerUser{UserID: 456789}
			first := tg.PollAnswerVoters{Option: []byte("private-token")}
			first.SetVoters(0)
			second := tg.PollAnswerVoters{Option: []byte{0, 0xff}, Chosen: true}
			second.SetVoters(3)
			updated := media.Poll
			updated.Closed = true
			updated.RevotingDisabled = true
			current := &tg.UpdateMessagePoll{PollID: updated.ID, Peer: msg.PeerID, MsgID: 35, TopMsgID: 7, Poll: updated}
			current.Results.SetResults([]tg.PollAnswerVoters{second, first})
			current.Results.SetTotalVoters(3)
			current.Results.SetRecentVoters([]tg.PeerClass{voter})
			out.(*tg.UpdatesBox).Updates = &tg.UpdatesCombined{Updates: []tg.UpdateClass{
				current,
				&tg.UpdateMessagePoll{PollID: 812, Results: tg.PollResults{TotalVoters: 111}},
				&tg.UpdateMessagePoll{PollID: updated.ID, MsgID: 36, Results: tg.PollResults{TotalVoters: 222}},
				&tg.UpdateMessagePoll{PollID: updated.ID, Peer: voter, Results: tg.PollResults{TotalVoters: 333}},
			}}
		default:
			return fmt.Errorf("unexpected RPC %T", in)
		}
		return nil
	})
	r := chatRequest("poll results", "@Sandbox")
	r.Message, r.Topic = 35, 7
	res := runner.Execute(t.Context(), client, bus, r)
	data, _ := json.Marshal(res)
	poll := res.Poll
	if !res.OK || res.MessageID != 35 || poll == nil || !poll.Closed || poll.Question != "Which day?" ||
		poll.TotalVoters == nil || *poll.TotalVoters != 3 || !poll.MultipleChoice || !poll.RevotingDisabled || len(poll.Answers) != 2 {
		t.Fatal(string(data))
	}
	first, second := poll.Answers[0], poll.Answers[1]
	if first.Index != 1 || first.Text != "Monday" || first.Voters == nil || *first.Voters != 0 || first.Chosen ||
		second.Index != 2 || second.Text != "Tuesday" || second.Voters == nil || *second.Voters != 3 || !second.Chosen {
		t.Fatal(string(data))
	}
	for _, secret := range []string{"private-token", "cHJpdmF0ZS10b2tlbg", "9876543", "456789", "hash", "option", "recent_voters"} {
		if strings.Contains(string(data), secret) {
			t.Fatal("private poll data", string(data))
		}
	}

	// An unchanged response must retain the snapshot. No counts were visible.
	media.Results = tg.PollResults{Results: []tg.PollAnswerVoters{{Option: []byte("private-token"), Chosen: true}}}
	res = runner.Execute(t.Context(), client, bus, r)
	if !res.OK || res.Poll.TotalVoters != nil || res.Poll.Answers[0].Voters != nil || !res.Poll.Answers[0].Chosen || calls != 2 {
		t.Fatal(res)
	}
}

func TestMediaPollGuards(t *testing.T) {
	bus := new(runner.Events)
	var msg *tg.Message
	unexpected := 0
	client := fakeClient(bus, func(in bin.Encoder, out bin.Decoder) error {
		if _, ok := in.(*tg.ChannelsGetMessagesRequest); !ok {
			unexpected++
			return fmt.Errorf("unexpected RPC %T", in)
		}
		out.(*tg.MessagesMessagesBox).Messages = &tg.MessagesChannelMessages{Messages: []tg.MessageClass{msg}}
		return nil
	})
	for _, op := range []string{"poll vote", "poll stop", "poll results"} {
		r := chatRequest(op, "@Sandbox")
		r.Topic, r.Message, r.Confirm = 7, 35, op == "poll stop"
		if op == "poll vote" {
			r.PollChoices = []int{1}
		}
		for _, change := range []func(*tg.Message){
			func(m *tg.Message) { m.PeerID = &tg.PeerChannel{ChannelID: 91} },
			func(m *tg.Message) { m.ID++ },
			func(m *tg.Message) { m.ReplyTo = nil },
			func(m *tg.Message) { m.Media = &tg.MessageMediaPhoto{} },
		} {
			msg = mediaPollMessage()
			change(msg)
			if res := runner.Execute(t.Context(), client, bus, r); res.OK || unexpected != 0 {
				t.Fatal(op, res, unexpected)
			}
		}
		if op != "poll results" {
			msg = mediaPollMessage()
			msg.Media.(*tg.MessageMediaPoll).Poll.Closed = true
			if res := runner.Execute(t.Context(), client, bus, r); res.OK || unexpected != 0 {
				t.Fatal(op, res, unexpected)
			}
		}
	}
	r := chatRequest("poll vote", "@Sandbox")
	r.Message, r.PollChoices = 35, []int{1, 2}
	for _, change := range []func(*tg.Poll){
		func(p *tg.Poll) { p.MultipleChoice = false },
		func(p *tg.Poll) { p.ShuffleAnswers = true },
		func(p *tg.Poll) { p.OpenAnswers = true },
		func(p *tg.Poll) { p.Answers[1] = p.Answers[0] },
		func(p *tg.Poll) { p.Answers[1] = &tg.InputPollAnswer{} },
		func(p *tg.Poll) { p.Answers[1].(*tg.PollAnswer).Option = nil },
		func(p *tg.Poll) { r.PollChoices = []int{3} },
	} {
		msg = mediaPollMessage()
		change(&msg.Media.(*tg.MessageMediaPoll).Poll)
		if res := runner.Execute(t.Context(), client, bus, r); res.OK || unexpected != 0 {
			t.Fatal(res, unexpected)
		}
	}
}

func TestMediaPollSafeRPCFailure(t *testing.T) {
	bus := new(runner.Events)
	calls := 0
	client := fakeClient(bus, func(in bin.Encoder, out bin.Decoder) error {
		if _, ok := in.(*tg.MessagesSendMediaRequest); !ok {
			t.Fatalf("unexpected RPC %T", in)
		}
		calls++
		if calls == 1 {
			return fmt.Errorf("sensitive: %w", tgerr.New(403, "CHAT_SEND_POLL_FORBIDDEN"))
		}
		return errors.New("sensitive")
	})
	r := chatRequest("poll create", "@Alice")
	r.Text, r.PollAnswers = "Question", []string{"Yes", "No"}
	for i, want := range []string{"CHAT_SEND_POLL_FORBIDDEN", "before retrying"} {
		res := runner.Execute(t.Context(), client, bus, r)
		if res.OK || !strings.Contains(res.Error, want) || strings.Contains(res.Error, "sensitive") || calls != i+1 {
			t.Fatal(res, calls)
		}
	}
}
