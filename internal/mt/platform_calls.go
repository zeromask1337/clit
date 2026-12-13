package mt

import (
	"context"
	"strconv"

	"clit/internal/runner"
	"github.com/gotd/td/tg"
)

func callEndReason(reason tg.PhoneCallDiscardReasonClass) string {
	switch reason.(type) {
	case *tg.PhoneCallDiscardReasonMissed:
		return "missed"
	case *tg.PhoneCallDiscardReasonBusy:
		return "busy"
	case *tg.PhoneCallDiscardReasonDisconnect:
		return "disconnect"
	case *tg.PhoneCallDiscardReasonHangup:
		return "hangup"
	case *tg.PhoneCallDiscardReasonMigrateConferenceCall:
		return "conference"
	}
	return ""
}

func (c *Client) CallHistory(ctx context.Context, missed bool, before, limit int) ([]runner.CallRecord, error) {
	raw, err := c.api.MessagesSearch(ctx, &tg.MessagesSearchRequest{
		Peer: &tg.InputPeerEmpty{}, Filter: &tg.InputMessagesFilterPhoneCalls{Missed: missed},
		OffsetID: before, Limit: limit,
	})
	if err != nil {
		return nil, err
	}
	page, ok := raw.AsModified()
	if !ok {
		return nil, runner.PlatformError("missing call history")
	}
	peers, err := c.entities(ctx, page.GetUsers(), nil)
	if err != nil {
		return nil, err
	}
	calls := make([]runner.CallRecord, 0, limit)
	for _, raw := range page.GetMessages() {
		msg, ok := raw.(*tg.MessageService)
		if !ok || msg.ID <= 0 || before != 0 && msg.ID >= before {
			continue
		}
		call, ok := msg.Action.(*tg.MessageActionPhoneCall)
		id := peerID(msg.PeerID)
		if !ok || id <= 0 {
			continue
		}
		calls = append(calls, runner.CallRecord{MessageID: msg.ID, Chat: id, Name: peers[id].Name,
			Date: msg.Date, Out: msg.Out, Video: call.Video, Duration: call.Duration, Reason: callEndReason(call.Reason)})
		if len(calls) == limit {
			break
		}
	}
	return calls, nil
}

// Always obtain the call reference from the selected chat. The access hash
// stays here and an old call ID can never target a replacement call.
func (c *Client) currentCall(ctx context.Context, p runner.Peer, expected string) (*tg.InputGroupCall, error) {
	var raw tg.InputGroupCallClass
	switch p.Kind {
	case "group":
		page, err := c.api.MessagesGetFullChat(ctx, -p.ID)
		if err != nil {
			return nil, err
		}
		full, ok := page.FullChat.(*tg.ChatFull)
		if !ok || full.ID != -p.ID {
			return nil, runner.PlatformError("group does not match the selected chat")
		}
		raw = full.Call
	case "supergroup", "channel":
		ch := channel(p)
		page, err := c.api.ChannelsGetFullChannel(ctx, ch)
		if err != nil {
			return nil, err
		}
		full, ok := page.FullChat.(*tg.ChannelFull)
		if !ok || full.ID != ch.ChannelID {
			return nil, runner.PlatformError("channel does not match the selected chat")
		}
		raw = full.Call
	default:
		return nil, runner.PlatformError("group calls require a group or channel")
	}
	ref, ok := raw.(*tg.InputGroupCall)
	if !ok || ref.ID == 0 {
		return nil, runner.PlatformError("no accessible active or scheduled group call")
	}
	if expected != "" && strconv.FormatInt(ref.ID, 10) != expected {
		return nil, runner.PlatformError("call changed, check call info for the current ID")
	}
	return ref, nil
}

func (c *Client) inspectGroupCall(ctx context.Context, ref *tg.InputGroupCall) (*tg.GroupCall, error) {
	page, err := c.api.PhoneGetGroupCall(ctx, &tg.PhoneGetGroupCallRequest{Call: ref, Limit: 1})
	if err != nil {
		return nil, err
	}
	call, ok := page.Call.(*tg.GroupCall)
	if !ok || call.ID != ref.ID || call.Conference {
		return nil, runner.PlatformError("group call unavailable, check call info again")
	}
	return call, nil
}

func (c *Client) GroupCall(ctx context.Context, p runner.Peer) (*runner.GroupCall, error) {
	ref, err := c.currentCall(ctx, p, "")
	if err != nil {
		return nil, err
	}
	call, err := c.inspectGroupCall(ctx, ref)
	if err != nil {
		return nil, err
	}
	return &runner.GroupCall{
		ID: strconv.FormatInt(call.ID, 10), Title: call.Title, Participants: call.ParticipantsCount,
		ScheduleDate: call.ScheduleDate, Subscribed: call.ScheduleStartSubscribed, JoinMuted: call.JoinMuted,
		ListenersHidden: call.ListenersHidden, RecordStartDate: call.RecordStartDate,
	}, nil
}

func (c *Client) CallParticipants(ctx context.Context, p runner.Peer, callID, cursor string, limit int) ([]runner.CallParticipant, string, error) {
	ref, err := c.currentCall(ctx, p, callID)
	if err != nil {
		return nil, "", err
	}
	page, err := c.api.PhoneGetGroupParticipants(ctx, &tg.PhoneGetGroupParticipantsRequest{
		Call: ref, Offset: cursor, Limit: limit,
	})
	if err != nil {
		return nil, "", err
	}
	peers, err := c.entities(ctx, page.Users, page.Chats)
	if err != nil {
		return nil, "", err
	}
	items := make([]runner.CallParticipant, 0, limit)
	for _, v := range page.Participants {
		id := peerID(v.Peer)
		if id == 0 || v.Left {
			continue
		}
		items = append(items, runner.CallParticipant{Peer: id, Name: peers[id].Name, Date: v.Date,
			Muted: v.Muted, Self: v.Self, Video: v.VideoJoined})
		if len(items) == limit {
			break
		}
	}
	return items, page.NextOffset, nil
}

func (c *Client) SetCallReminder(ctx context.Context, p runner.Peer, callID string, subscribed bool) error {
	ref, err := c.currentCall(ctx, p, callID)
	if err != nil {
		return err
	}
	call, err := c.inspectGroupCall(ctx, ref)
	if err != nil {
		return err
	}
	if call.ScheduleDate <= 0 {
		return runner.PlatformError("reminders require a scheduled call that has not started")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return applyResult(ctx, c, c.api.PhoneToggleGroupCallStartSubscription,
		&tg.PhoneToggleGroupCallStartSubscriptionRequest{Call: ref, Subscribed: subscribed})
}
