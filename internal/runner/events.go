package runner

import (
	"context"
	"reflect"
	"strings"
	"sync"
)

// Events buffers messages only for the requested chat and optional sender.
// Handlers never wait on CLI consumers, even during RPC acknowledgement.
type Events struct {
	mu        sync.Mutex
	listeners map[*subscription]struct{}

	secretRequests []SecretChatRequest
}

type event struct {
	kind    string
	message Message
}

type subscription struct {
	chat, sender int64
	changes      bool
	messages     chan event
	gap          chan struct{}
}

func (e *Events) subscribe(chat, sender int64) (*subscription, func()) {
	return e.listen(chat, sender, false)
}

func (e *Events) listen(chat, sender int64, changes bool) (*subscription, func()) {
	s := &subscription{chat: chat, sender: sender, changes: changes, messages: make(chan event, 64), gap: make(chan struct{}, 1)}
	e.mu.Lock()
	if e.listeners == nil {
		e.listeners = make(map[*subscription]struct{})
	}
	e.listeners[s] = struct{}{}
	e.mu.Unlock()
	return s, func() { e.mu.Lock(); delete(e.listeners, s); e.mu.Unlock() }
}

func (s *subscription) signalGap() {
	select {
	case s.gap <- struct{}{}:
	default:
	}
}

func (e *Events) Gap(chat int64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if chat == 0 {
		e.secretRequests = nil
	}
	for s := range e.listeners {
		if chat == 0 || s.chat == chat {
			s.signalGap()
		}
	}
}

func (e *Events) Publish(m Message) {
	if m.Out || m.From == 0 {
		return
	}
	kind := "message"
	if m.Edited {
		kind = "edit"
	}
	e.publish(kind, m, false)
}

// Changes lack a reliable sender or message body. They must never satisfy
// a bot assertion or be routed to a different chat by a bare message ID.
func (e *Events) Delete(chat int64, id int) {
	e.publish("delete", Message{Chat: chat, ID: id}, true)
}

func (e *Events) Reactions(chat int64, id, topic int, counts []Reaction) {
	e.publish("reactions", Message{Chat: chat, ID: id, Topic: topic, Reactions: counts}, true)
}

func (e *Events) publish(kind string, m Message, change bool) {
	if m.Chat == 0 || m.ID <= 0 {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for s := range e.listeners {
		if (change && !s.changes) || m.Chat != s.chat || (s.sender != 0 && m.From != s.sender) {
			continue
		}
		select {
		case s.messages <- event{kind, m}:
		default:
			s.signalGap()
		}
	}
}

type match struct {
	chat, sender          int64
	after, topic, replyTo int
	menu                  *Message
	expect                string
	directReply           bool
}

func (f match) accepts(m Message, history bool) bool {
	if m.Out || m.Service || (f.sender != 0 && m.From != f.sender) || m.Chat != f.chat || (f.topic != 0 && m.Topic != f.topic) {
		return false
	}
	if !strings.Contains(m.Text, f.expect) {
		return false
	}
	if f.menu != nil && m.ID == f.menu.ID {
		return (history || m.Edited) && (f.menu.Text != m.Text || !reflect.DeepEqual(f.menu.Buttons, m.Buttons))
	}
	if m.ID <= f.after {
		return false
	}
	if f.directReply {
		return f.replyTo > 0 && m.ReplyTo == f.replyTo
	}
	// A top-level topic reference serves as the thread ID, not a direct reply.
	return f.replyTo == 0 || m.ReplyTo == 0 || m.ReplyTo == f.replyTo || (m.Topic != 0 && m.ReplyTo == m.Topic)
}

func (s *subscription) wait(ctx context.Context, api API, peer Peer, f match) (*Message, error) {
	// At most one history reconciliation per action, only on an explicit gap.
	gap := s.gap
	for {
		select {
		case <-ctx.Done():
			if ctx.Err() == context.DeadlineExceeded {
				return nil, ErrTimeout
			}
			return nil, ctx.Err()
		case incoming := <-s.messages:
			m := incoming.message.InForum(peer)
			if f.accepts(m, false) {
				return &m, nil
			}
		case <-gap:
			gap = nil
			messages, err := api.History(ctx, peer, 30)
			if err != nil {
				return nil, err
			}
			for _, m := range messages {
				if f.accepts(m, true) {
					return &m, nil
				}
			}
			if f.menu != nil {
				m, err := api.Get(ctx, peer, f.menu.ID)
				if err != nil {
					return nil, err
				}
				if f.accepts(m, true) {
					return &m, nil
				}
			}
		}
	}
}
