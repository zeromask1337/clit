package runner

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// MediaOptions travels over the socket. AlbumFiles follows the first --file.
type MediaOptions struct {
	AlbumFiles   []string `json:",omitempty"`
	MediaSpoiler bool     `json:",omitempty"`
	PollAnswers  []string `json:",omitempty"`
	PollChoices  []int    `json:",omitempty"`
	PollMultiple bool     `json:",omitempty"`
	PollPublic   bool     `json:",omitempty"`
}

type MediaResult struct {
	SentIDs []int `json:"sent_ids,omitempty"`
	Poll    *Poll `json:"poll,omitempty"`
}

// Only display fields leave the daemon. A missing count differs from zero.
type Poll struct {
	Question              string       `json:"question"`
	Answers               []PollAnswer `json:"answers"`
	Closed                bool         `json:"closed"`
	PublicVoters          bool         `json:"public_voters"`
	MultipleChoice        bool         `json:"multiple_choice"`
	Quiz                  bool         `json:"quiz,omitempty"`
	OpenAnswers           bool         `json:"open_answers,omitempty"`
	ShuffleAnswers        bool         `json:"shuffle_answers,omitempty"`
	RevotingDisabled      bool         `json:"revoting_disabled,omitempty"`
	HideResultsUntilClose bool         `json:"hide_results_until_close,omitempty"`
	TotalVoters           *int         `json:"total_voters,omitempty"`
}

type PollAnswer struct {
	Index   int    `json:"index"`
	Text    string `json:"text"`
	Voters  *int   `json:"voters,omitempty"`
	Chosen  bool   `json:"chosen,omitempty"`
	Correct bool   `json:"correct,omitempty"`
}

type MediaSend struct {
	Text           string
	ReplyTo, Topic int
	Silent         bool
}

type MediaAPI interface {
	SendPhoto(ctx context.Context, chat Peer, send MediaSend, path string, spoiler bool) (int, error)
	SendVoice(ctx context.Context, chat Peer, send MediaSend, path string) (int, error)
	SendAlbum(ctx context.Context, chat Peer, send MediaSend, paths []string, spoiler bool) ([]int, error)
	CreatePoll(ctx context.Context, chat Peer, send MediaSend, answers []string, multiple, public bool) (int, error)
	VotePoll(ctx context.Context, chat Peer, message, topic int, choices []int) error
	PollResults(ctx context.Context, chat Peer, message, topic int) (*Poll, error)
	StopPoll(ctx context.Context, chat Peer, message, topic int) error
}

func (r Request) validateMediaOptions() error {
	if r.Op != "poll create" && (len(r.PollAnswers) != 0 || r.PollMultiple || r.PollPublic) {
		return errors.New("poll creation options require poll create")
	}
	if r.Op != "poll vote" && len(r.PollChoices) != 0 {
		return errors.New("--poll-choice requires poll vote")
	}
	if r.Op != "media album" && len(r.AlbumFiles) > 0 {
		return errors.New("only media album accepts multiple files")
	}
	if r.Op != "media album" && r.Op != "media photo" && r.MediaSpoiler {
		return errors.New("--media-spoiler requires media photo or media album")
	}
	return nil
}

func (r Request) mediaCommand() bool {
	switch r.Op {
	case "media photo", "media voice", "media album", "poll create", "poll vote", "poll results", "poll stop":
		return true
	}
	return false
}

func (r Request) validateMedia() error {
	if !validPeer(r.Target) {
		return errors.New("expected me, a username or signed chat ID")
	}
	if r.Output != "" || r.NoPreview || r.From != "" || r.To != "" || r.User != "" || r.Group != "" ||
		r.Revoke || r.Remove || r.Unread || r.Archived || r.Before != 0 || r.After != 0 || r.Offset != 0 ||
		r.Query != "" || r.Title != "" || r.Cursor != "" || r.Emoji != "" || r.Payload != "" ||
		r.Button != "" || r.Expect != "" || r.NoWait || r.Fresh || r.Confirm && r.Op != "poll stop" {
		return errors.New("unexpected options for media or poll command")
	}

	switch r.Op {
	case "media photo", "media voice", "media album":
		if r.Message != 0 {
			return errors.New("use --reply-to to reply with media")
		}
		if r.Op == "media album" && (len(r.AlbumFiles) < 1 || len(r.AlbumFiles) > 9) {
			return errors.New("media album requires 2–10 files")
		}
		for _, path := range append([]string{r.File}, r.AlbumFiles...) {
			if !filepath.IsAbs(path) || len(path) > 4096 || !utf8.ValidString(path) || strings.ContainsRune(path, 0) {
				return errors.New("media requires valid absolute upload paths")
			}
		}
		if utf8.RuneCountInString(r.Text) > 1024 {
			return errors.New("media captions allow up to 1024 characters")
		}
		return nil
	case "poll create":
		if r.File != "" || r.Message != 0 {
			return errors.New("poll create does not accept --file or --message")
		}
		if strings.TrimSpace(r.Text) == "" || utf8.RuneCountInString(r.Text) > 300 {
			return errors.New("provide a question of 1–300 characters with --text or --stdin")
		}
		return validatePollAnswers(r.PollAnswers)
	}

	if r.Message == 0 || r.ReplyTo != 0 || r.File != "" || r.Text != "" || r.Silent {
		return fmt.Errorf("%s requires a positive --message ID and no send options", r.Op)
	}
	switch r.Op {
	case "poll stop":
		if !r.Confirm && !r.DryRun {
			return errors.New("poll stop requires --confirm to execute")
		}
	case "poll vote":
		if len(r.PollChoices) == 0 || len(r.PollChoices) > MaxPollChoices {
			return errors.New("provide 1–100 selections with --poll-choice")
		}
		seen := make(map[int]bool)
		for _, n := range r.PollChoices {
			if n < 1 || n > MaxPollChoices || seen[n] {
				return errors.New("--poll-choice requires distinct answer numbers from 1 through 100")
			}
			seen[n] = true
		}
	}
	return nil
}

// MaxPollChoices bounds reads of existing polls, which can have more answers
// than clit creates.
const MaxPollChoices = 100

func validatePollAnswers(answers []string) error {
	if len(answers) < 2 || len(answers) > 12 {
		return errors.New("provide 2–12 answers by repeating --poll-answer")
	}
	seen := make(map[string]bool)
	for _, text := range answers {
		key := strings.TrimSpace(text)
		if key == "" || !utf8.ValidString(text) || strings.ContainsRune(text, 0) || utf8.RuneCountInString(text) > 100 {
			return errors.New("each --poll-answer must contain 1–100 valid characters")
		}
		if seen[key] {
			return errors.New("duplicate poll answer")
		}
		seen[key] = true
	}
	return nil
}

func (r Request) mediaPreview() string {
	var details string
	if r.MediaSpoiler {
		details = " with spoiler"
	}
	switch r.Op {
	case "media album":
		details += fmt.Sprintf(" (%d photos)", 1+len(r.AlbumFiles))
	case "poll vote":
		if len(r.PollChoices) > 1 {
			details = fmt.Sprintf(" (%d selections)", len(r.PollChoices))
		}
	case "poll create":
		visibility := "anonymous"
		if r.PollPublic {
			visibility = "public voters"
		}
		if r.PollMultiple {
			visibility += ", multiple choice"
		}
		details = fmt.Sprintf(" (%d answers, %s)", len(r.PollAnswers), visibility)
	}
	return details
}

func (res *Result) media(ctx context.Context, api API, r Request, step func(string)) error {
	step("resolve")
	peer, err := api.Resolve(ctx, r.Target)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("could not resolve chat")
	}
	res.Chat = peer.ID
	if r.Topic != 0 && (peer.Kind != "supergroup" || !peer.Forum) {
		return errors.New("topics require a forum supergroup")
	}
	if r.ReplyTo != 0 {
		step("check message")
		item, err := api.Get(ctx, peer, r.ReplyTo)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil || item.ID != r.ReplyTo || item.Chat != peer.ID {
			return errors.New("could not verify reply target in selected chat")
		}
		if r.Topic != 0 && r.Topic != item.Topic {
			return errors.New("reply target is outside the selected topic")
		}
		r.Topic = item.Topic
		res.MessageID = r.ReplyTo
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	step(r.Op)
	send := MediaSend{Text: r.Text, ReplyTo: r.ReplyTo, Topic: r.Topic, Silent: r.Silent}
	switch r.Op {
	case "media photo":
		res.Sent, err = api.SendPhoto(ctx, peer, send, r.File, r.MediaSpoiler)
	case "media voice":
		res.Sent, err = api.SendVoice(ctx, peer, send, r.File)
	case "media album":
		res.SentIDs, err = api.SendAlbum(ctx, peer, send, append([]string{r.File}, r.AlbumFiles...), r.MediaSpoiler)
	case "poll create":
		res.Sent, err = api.CreatePoll(ctx, peer, send, r.PollAnswers, r.PollMultiple, r.PollPublic)
	case "poll vote":
		res.MessageID = r.Message
		err = api.VotePoll(ctx, peer, r.Message, r.Topic, r.PollChoices)
	case "poll results":
		res.MessageID = r.Message
		res.Poll, err = api.PollResults(ctx, peer, r.Message, r.Topic)
	case "poll stop":
		res.MessageID = r.Message
		err = api.StopPoll(ctx, peer, r.Message, r.Topic)
	}
	return err
}
