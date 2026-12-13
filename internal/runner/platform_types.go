package runner

import "context"

// IDs of calls are TL longs. Keep them as decimal strings through JSON,
// including when copied by tools that parse JSON numbers as float64.
type PlatformOptions struct {
	StoryID        int
	CallID         string
	CallMissed     bool
	StarsDirection string
}

type PlatformResult struct {
	Story            *Story              `json:"story,omitempty"`
	Stories          []Story             `json:"stories,omitzero"`
	StoryID          int                 `json:"story_id,omitempty"`
	Calls            []CallRecord        `json:"calls,omitzero"`
	GroupCall        *GroupCall          `json:"group_call,omitempty"`
	CallID           string              `json:"call_id,omitempty"`
	CallParticipants []CallParticipant   `json:"call_participants,omitzero"`
	Balance          *StarsAmount        `json:"balance,omitempty"`
	Transactions     []StarsTransaction  `json:"transactions,omitzero"`
	SecretRequests   []SecretChatRequest `json:"secret_requests,omitzero"`
}

type Story struct {
	ID         int         `json:"id"`
	Date       int         `json:"date"`
	ExpireDate int         `json:"expire_date"`
	Caption    string      `json:"caption,omitempty"`
	Media      *Media      `json:"media,omitempty"`
	Partial    bool        `json:"partial,omitempty"`
	Live       bool        `json:"live,omitempty"`
	Pinned     bool        `json:"pinned,omitempty"`
	Out        bool        `json:"out,omitempty"`
	Edited     bool        `json:"edited,omitempty"`
	Protected  bool        `json:"protected,omitempty"`
	Unread     bool        `json:"unread,omitempty"`
	Views      *StoryViews `json:"views,omitempty"`
}

type StoryViews struct {
	Count     int `json:"count"`
	Reactions int `json:"reactions"`
	Forwards  int `json:"forwards"`
}

type StoryQuery struct {
	Pinned, Archive bool
	Before, Limit   int
}

type CallRecord struct {
	MessageID int    `json:"message_id"`
	Chat      int64  `json:"chat"`
	Name      string `json:"name,omitempty"`
	Date      int    `json:"date"`
	Out       bool   `json:"out"`
	Video     bool   `json:"video"`
	Duration  int    `json:"duration,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

type GroupCall struct {
	ID              string `json:"id"`
	Title           string `json:"title,omitempty"`
	Participants    int    `json:"participants"`
	ScheduleDate    int    `json:"schedule_date,omitempty"`
	Subscribed      bool   `json:"subscribed"`
	JoinMuted       bool   `json:"join_muted"`
	ListenersHidden bool   `json:"listeners_hidden,omitempty"`
	RecordStartDate int    `json:"record_start_date,omitempty"`
}

type CallParticipant struct {
	Peer  int64  `json:"peer"`
	Name  string `json:"name,omitempty"`
	Date  int    `json:"date"`
	Muted bool   `json:"muted"`
	Self  bool   `json:"self,omitempty"`
	Video bool   `json:"video,omitempty"`
}

// StarsAmount preserves the two signed components, including sub-Star debits.
type StarsAmount struct {
	Units int64 `json:"units,string"`
	Nanos int   `json:"nanos"`
}

type StarsTransaction struct {
	ID           string      `json:"id"`
	Date         int         `json:"date"`
	Amount       StarsAmount `json:"amount"`
	Counterparty string      `json:"counterparty"`
	Peer         int64       `json:"peer,omitempty"`
	Title        string      `json:"title,omitempty"`
	Refund       bool        `json:"refund,omitempty"`
	Pending      bool        `json:"pending,omitempty"`
	Failed       bool        `json:"failed,omitempty"`
	Gift         bool        `json:"gift,omitempty"`
	Reaction     bool        `json:"reaction,omitempty"`
}

type SecretChatRequest struct {
	ID   int   `json:"id"`
	From int64 `json:"from"`
	Date int   `json:"date"`
}

type PlatformAPI interface {
	Stories(context.Context, Peer, StoryQuery) ([]Story, string, error)
	GetStory(context.Context, Peer, int) (*Story, error)
	ReadStories(ctx context.Context, peer Peer, through int) error
	HideStories(ctx context.Context, peer Peer, hide bool) error
	DeleteOwnStory(context.Context, int) error
	CallHistory(ctx context.Context, missed bool, before, limit int) ([]CallRecord, error)
	GroupCall(context.Context, Peer) (*GroupCall, error)
	CallParticipants(ctx context.Context, peer Peer, callID, cursor string, limit int) ([]CallParticipant, string, error)
	SetCallReminder(ctx context.Context, peer Peer, callID string, subscribed bool) error
	StarsBalance(context.Context) (*StarsAmount, error)
	StarsHistory(ctx context.Context, direction, cursor string, limit int) ([]StarsTransaction, string, error)
}
