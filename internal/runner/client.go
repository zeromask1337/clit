package runner

import (
	"context"
	"errors"
	"fmt"
	"math"
)

// Cursor contains only public identifiers. Access hashes stay in the daemon.
type Cursor struct {
	Peer                      int64
	Date, Message, SkipPinned int
}

func (c Cursor) String() string {
	return fmt.Sprintf("%d:%d:%d:%d", c.Peer, c.Date, c.Message, c.SkipPinned)
}

func ParseCursor(s string) (Cursor, error) {
	var c Cursor
	if s == "" {
		return c, nil
	}
	_, err := fmt.Sscanf(s, "%d:%d:%d:%d", &c.Peer, &c.Date, &c.Message, &c.SkipPinned)
	pinned := c.SkipPinned > 0 && c.SkipPinned <= 100 && c.Peer == 0 && c.Date == 0 && c.Message == 0
	normal := c.Peer != 0 && c.Date > 0 && c.Date <= math.MaxInt32 && c.Message > 0 && c.Message <= math.MaxInt32 && c.SkipPinned == 0
	if err != nil || c.String() != s || (!pinned && !normal) {
		return Cursor{}, errors.New("invalid --cursor, use next_cursor from dialogs")
	}
	return c, nil
}

type DialogQuery struct {
	Cursor           Cursor
	Folder           int
	Query            string
	Unread, Archived bool
	Limit            int
}

type Directory interface {
	ListDialogs(context.Context, DialogQuery) ([]Peer, string, error)
	Contacts(ctx context.Context, query string, offset, limit int) ([]Peer, error)
	Find(ctx context.Context, query string, limit int) ([]Peer, error)
	Members(ctx context.Context, chat Peer, query string, offset, limit int) ([]Peer, error)
	Topics(ctx context.Context, chat Peer, query string, limit int) ([]Topic, error)
}

type MessageQuery struct {
	Query                       string
	Filter                      string
	MinDate, MaxDate            int
	From                        Peer
	Topic, Before, After, Limit int
}

type Post struct {
	Text, File        string
	ReplyTo, Topic    int
	Silent, NoPreview bool
}

type Messaging interface {
	Messages(context.Context, Peer, MessageQuery) ([]Message, error)
	SearchAll(context.Context, GlobalSearchQuery) ([]Message, string, error)
	Post(context.Context, Peer, Post) (int, error)
	Edit(ctx context.Context, chat Peer, id int, text string, noPreview bool) error
	Forward(ctx context.Context, from, to Peer, id, topic int, silent bool) (int, error)
	React(ctx context.Context, chat Peer, id int, emoji string) error
	Pin(ctx context.Context, chat Peer, id int, unpin, silent bool) error
	Delete(ctx context.Context, chat Peer, id int, revoke bool) error
	Download(ctx context.Context, chat Peer, id int, path string) (int64, error)
}

type ChatManagement interface {
	Read(ctx context.Context, chat Peer, through int) error
	MarkUnread(context.Context, Peer) error
	Mute(ctx context.Context, chat Peer, mute bool) error
	Archive(ctx context.Context, chat Peer, archive bool) error
	Join(context.Context, Peer) (string, error)
	Leave(context.Context, Peer) error
	CreateGroup(ctx context.Context, title string, user Peer) (int64, error)
}
