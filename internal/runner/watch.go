package runner

import (
	"context"
	"errors"
	"time"
)

// Watch subscribes before sending the ready frame. Only peer resolution is
// bounded by the request timeout. The caller owns the subscription lifetime.
func Watch(ctx context.Context, api API, events *Events, r Request, emit func(Result) error) error {
	if r.Op != "watch" || r.DryRun {
		return errors.New("expected a live watch request")
	}
	if err := r.Normalize(); err != nil {
		return err
	}
	start := time.Now()
	setup, cancel := context.WithTimeout(ctx, r.Timeout)
	defer cancel()
	peer, err := api.Resolve(setup, r.Target)
	if err != nil {
		return err
	}
	if r.Topic != 0 && !peer.Forum {
		return errors.New("watch --topic requires a forum")
	}
	filter := match{chat: peer.ID, after: r.After, expect: r.Expect, topic: r.Topic}
	if r.From != "" {
		sender, err := api.Resolve(setup, r.From)
		if err != nil {
			return err
		}
		filter.sender = sender.ID
	}
	if err := setup.Err(); err != nil {
		return err
	}
	cancel()
	sub, unsubscribe := events.listen(peer.ID, filter.sender, r.Changes)
	defer unsubscribe()
	send := func(event string, msg *Message) error {
		frame := Result{OK: true, Action: "watch", Chat: peer.ID, Event: event, Message: msg, MS: time.Since(start).Milliseconds()}
		if r.Debug && event == "ready" {
			frame.Trace = []string{"resolved chat and subscribed"}
		}
		return emit(frame)
	}
	if err := send("ready", nil); err != nil {
		return err
	}
	// The stream is live-only. On a gap the client must reconcile history
	// explicitly, since replaying a fixed window could silently lose updates.
	for n := 0; r.Limit == 0 || n < r.Limit; {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-sub.gap:
			return errors.New("watch lost updates, reconcile with history before restarting")
		case incoming := <-sub.messages:
			msg := incoming.message
			if incoming.kind == "message" || incoming.kind == "edit" {
				msg = msg.InForum(peer)
				if !filter.accepts(msg, false) {
					continue
				}
			} else if msg.ID <= r.After {
				continue
			}
			if err := send(incoming.kind, &msg); err != nil {
				return err
			}
			n++
		}
	}
	return send("end", nil)
}
