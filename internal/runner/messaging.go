package runner

import (
	"context"
	"errors"
)

type MessagingAPI interface {
	ListScheduled(ctx context.Context, chat Peer, limit int) ([]Message, error)
	GetScheduled(ctx context.Context, chat Peer, id int) (Message, error)
	SendScheduled(ctx context.Context, chat Peer, id int) (int, error)
	CancelScheduled(ctx context.Context, chat Peer, id int) error
	GetDraft(context.Context, Peer) (Draft, error)
	SaveDraft(context.Context, Peer, Post) error
}

type Draft struct {
	Present   bool   `json:"present"`
	Text      string `json:"text,omitempty"`
	Date      int    `json:"date,omitempty"`
	NoPreview bool   `json:"no_preview,omitempty"`
	ReplyTo   int    `json:"reply_to,omitempty"`
	HasMedia  bool   `json:"has_media,omitempty"`
}

type BulkMessage struct {
	MessageID int  `json:"message_id"`
	Sent      int  `json:"sent,omitempty"`
	OK        bool `json:"ok"`
}

type MessagingResult struct {
	ScheduledID  int           `json:"scheduled_id,omitempty"`
	ScheduleDate int           `json:"schedule_date,omitempty"`
	Draft        *Draft        `json:"draft,omitempty"`
	Bulk         []BulkMessage `json:"bulk,omitempty"`
}

func (r Request) messagePost() Post {
	return Post{Text: r.Text, File: r.File, Format: r.Format, ScheduleDate: r.scheduleDate,
		Topic: r.Topic, Silent: r.Silent, NoPreview: r.NoPreview}
}

func (res *Result) post(ctx context.Context, api API, peer Peer, r Request, reply int) error {
	post := r.messagePost()
	post.ReplyTo = reply
	id, err := api.Post(ctx, peer, post)
	if post.ScheduleDate != 0 {
		res.ScheduleDate, res.ScheduledID = post.ScheduleDate, id
	} else {
		res.Sent = id
	}
	return err
}

func (res *Result) messaging(ctx context.Context, api API, peer Peer, r Request, step func(string)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	step(r.Op)
	var err error
	switch r.Op {
	case "scheduled list":
		res.Messages, err = api.ListScheduled(ctx, peer, r.Limit)
	case "scheduled send-now", "scheduled cancel":
		// Scheduled IDs and ordinary message IDs are separate namespaces.
		step("check scheduled message")
		item, err := api.GetScheduled(ctx, peer, r.Message)
		if err != nil {
			return err
		}
		if item.ID != r.Message || item.Chat != peer.ID {
			return errors.New("scheduled message missing in selected chat")
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		res.ScheduledID = r.Message
		step(r.Op)
		if r.Op == "scheduled cancel" {
			return api.CancelScheduled(ctx, peer, r.Message)
		}
		res.Sent, err = api.SendScheduled(ctx, peer, r.Message)
		return err
	case "draft get":
		draft, err := api.GetDraft(ctx, peer)
		if err == nil {
			res.Draft = &draft
		}
		return err
	case "draft set", "draft clear":
		return api.SaveDraft(ctx, peer, r.messagePost())
	case "bulk forward", "bulk delete":
		return res.bulkMessages(ctx, api, peer, r, step)
	default:
		return errors.New("unknown messaging operation")
	}
	return err
}

func (res *Result) forwardDestination(ctx context.Context, api API, r Request, step func(string)) (Peer, error) {
	step("resolve destination")
	to, err := api.Resolve(ctx, r.To)
	if err != nil {
		return Peer{}, err
	}
	res.To = to.ID
	if r.Topic != 0 && to.Kind != "supergroup" {
		return Peer{}, errors.New("destination topics require a supergroup")
	}
	return to, nil
}

func checkDeleteScope(peer Peer, revoke bool) error {
	if (peer.Kind == "channel" || peer.Kind == "supergroup") && !revoke {
		return errors.New("channel and supergroup deletion affects everyone, use --revoke --confirm")
	}
	return nil
}

func (res *Result) bulkMessages(ctx context.Context, api API, peer Peer, r Request, step func(string)) error {
	var to Peer
	if r.Op == "bulk forward" {
		var err error
		to, err = res.forwardDestination(ctx, api, r, step)
		if err != nil {
			return err
		}
	} else if err := checkDeleteScope(peer, r.Revoke); err != nil {
		return err
	}

	// Non-channel IDs can address another chat. Check the entire selection
	// before the first write, then preserve input order and stop on failure.
	step("check messages")
	for _, id := range r.messageIDs {
		res.MessageID = id
		if err := ctx.Err(); err != nil {
			return err
		}
		item, err := api.Get(ctx, peer, id)
		if err != nil {
			return err
		}
		if item.ID != id || item.Chat != peer.ID {
			return errors.New("message missing in selected chat")
		}
	}
	step(r.Op)
	for _, id := range r.messageIDs {
		res.MessageID = id
		if err := ctx.Err(); err != nil {
			return err
		}
		var err error
		item := BulkMessage{MessageID: id}
		if r.Op == "bulk forward" {
			item.Sent, err = api.Forward(ctx, peer, to, id, r.Topic, r.Silent)
		} else {
			err = api.Delete(ctx, peer, id, r.Revoke)
		}
		item.OK = err == nil
		res.Bulk = append(res.Bulk, item)
		if err != nil {
			return err
		}
	}
	res.MessageID = 0
	return nil
}
