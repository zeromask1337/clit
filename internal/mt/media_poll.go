package mt

import (
	"context"
	"errors"
	"strconv"

	"clit/internal/runner"
	"github.com/gotd/td/tg"
)

func (c *Client) CreatePoll(ctx context.Context, p runner.Peer, send runner.MediaSend, answers []string, multiple, public bool) (int, error) {
	if err := c.checkMediaTopic(ctx, p, send.Topic); err != nil {
		return 0, err
	}
	poll := tg.Poll{ID: randomID(), Question: tg.TextWithEntities{Text: send.Text}, MultipleChoice: multiple, PublicVoters: public}
	for i, text := range answers {
		poll.Answers = append(poll.Answers, &tg.PollAnswer{
			Text: tg.TextWithEntities{Text: text}, Option: []byte(strconv.Itoa(i)),
		})
	}
	send.Text = "" // The question is already in the poll.
	return c.sendNative(ctx, p, send, &tg.InputMediaPoll{Poll: poll})
}

// getRaw verifies both the message ID and peer even for account-wide lookups.
// Keep the original poll and opaque answer tokens inside this adapter.
func (c *Client) pollMessage(ctx context.Context, p runner.Peer, id, topic int) (*tg.MessageMediaPoll, error) {
	raw, err := c.getRaw(ctx, p, id)
	if err != nil {
		return nil, mediaRPCError(err, "could not find poll message in selected chat")
	}
	m, ok := raw.(*tg.Message)
	if !ok {
		return nil, errors.New("expected a poll message")
	}
	if topic != 0 {
		item, _ := message(m)
		if item.InForum(p).Topic != topic {
			return nil, errors.New("poll message is outside the selected topic")
		}
	}
	poll, ok := m.Media.(*tg.MessageMediaPoll)
	if !ok || poll.Poll.ID == 0 {
		return nil, errors.New("message has no poll")
	}
	return poll, nil
}

func pollOptions(poll tg.Poll) ([]*tg.PollAnswer, error) {
	if len(poll.Answers) < 2 || len(poll.Answers) > runner.MaxPollChoices {
		return nil, errors.New("unsupported number of poll answers")
	}
	seen := make(map[string]bool)
	options := make([]*tg.PollAnswer, len(poll.Answers))
	for i, raw := range poll.Answers {
		answer, ok := raw.(*tg.PollAnswer)
		if !ok || len(answer.Option) == 0 || len(answer.Option) > 256 || seen[string(answer.Option)] {
			return nil, errors.New("missing or ambiguous poll answer identifiers")
		}
		seen[string(answer.Option)] = true
		options[i] = answer
	}
	return options, nil
}

func (c *Client) VotePoll(ctx context.Context, p runner.Peer, id, topic int, choices []int) error {
	// Sending an empty options vector would retract the user's vote.
	if len(choices) == 0 {
		return errors.New("choose at least one poll answer")
	}
	media, err := c.pollMessage(ctx, p, id, topic)
	if err != nil {
		return err
	}
	poll := media.Poll
	if poll.Closed {
		return errors.New("poll is closed")
	}
	if poll.OpenAnswers || poll.ShuffleAnswers {
		return errors.New("cannot vote by number when poll answers can change or shuffle")
	}
	if !poll.MultipleChoice && len(choices) > 1 {
		return errors.New("this poll allows only one selection")
	}
	answers, err := pollOptions(poll)
	if err != nil {
		return err
	}
	req := &tg.MessagesSendVoteRequest{Peer: input(p), MsgID: id}
	for _, n := range choices {
		if n < 1 || n > len(answers) {
			return errors.New("no such poll answer, check poll results")
		}
		req.Options = append(req.Options, answers[n-1].Option)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	err = applyResult(ctx, c, c.api.MessagesSendVote, req)
	return mediaRPCError(err, "could not confirm vote, check poll results before retrying")
}

func (c *Client) StopPoll(ctx context.Context, p runner.Peer, id, topic int) error {
	media, err := c.pollMessage(ctx, p, id, topic)
	if err != nil {
		return err
	}
	if media.Poll.Closed {
		return errors.New("poll is already closed")
	}
	req := &tg.MessagesEditMessageRequest{Peer: input(p), ID: id}
	req.SetMedia(&tg.InputMediaPoll{Poll: tg.Poll{ID: media.Poll.ID, Closed: true}})
	if err := ctx.Err(); err != nil {
		return err
	}
	err = applyResult(ctx, c, c.api.MessagesEditMessage, req)
	return mediaRPCError(err, "could not confirm poll closure, check poll results before retrying")
}

func (c *Client) PollResults(ctx context.Context, p runner.Peer, id, topic int) (*runner.Poll, error) {
	media, err := c.pollMessage(ctx, p, id, topic)
	if err != nil {
		return nil, err
	}
	poll, results := media.Poll, media.Results
	req := &tg.MessagesGetPollResultsRequest{Peer: input(p), MsgID: id}
	if !results.Min {
		req.PollHash = poll.Hash
	}
	updates, err := c.api.MessagesGetPollResults(ctx, req)
	if err != nil {
		return nil, mediaRPCError(err, "could not refresh poll results")
	}
	if err := c.apply(ctx, updates); err != nil {
		return nil, mediaRPCError(err, "could not process poll updates")
	}
	// The server may omit unchanged results or send just the new tally. Ignore
	// updates for other polls, even when they arrive in the same response.
	for _, raw := range updatesOf(updates) {
		u, ok := raw.(*tg.UpdateMessagePoll)
		if !ok || u.PollID != poll.ID || (u.Peer != nil && peerID(u.Peer) != p.ID) ||
			(u.MsgID != 0 && u.MsgID != id) || (topic != 0 && u.TopMsgID != 0 && u.TopMsgID != topic) {
			continue
		}
		if u.Poll.ID != 0 {
			if u.Poll.ID != poll.ID {
				return nil, errors.New("inconsistent poll update")
			}
			poll = u.Poll
		}
		results = u.Results
	}
	return displayPoll(poll, results)
}

func displayPoll(poll tg.Poll, results tg.PollResults) (*runner.Poll, error) {
	answers, err := pollOptions(poll)
	if err != nil {
		return nil, err
	}
	out := &runner.Poll{
		Question: poll.Question.Text, Closed: poll.Closed, MultipleChoice: poll.MultipleChoice,
		PublicVoters: poll.PublicVoters, Quiz: poll.Quiz, Answers: make([]runner.PollAnswer, len(answers)),
		OpenAnswers: poll.OpenAnswers, ShuffleAnswers: poll.ShuffleAnswers,
		RevotingDisabled: poll.RevotingDisabled, HideResultsUntilClose: poll.HideResultsUntilClose,
	}
	if _, ok := results.GetTotalVoters(); ok || results.TotalVoters != 0 {
		out.TotalVoters = &results.TotalVoters
	}
	// Result order can differ from answer order. Missing counts (including
	// results containing only recent voter identities) must stay absent.
	byOption := make(map[string]*runner.PollAnswer)
	for i, a := range answers {
		out.Answers[i] = runner.PollAnswer{Index: i + 1, Text: a.Text.Text}
		byOption[string(a.Option)] = &out.Answers[i]
	}
	for _, tally := range results.Results {
		answer := byOption[string(tally.Option)]
		if answer == nil {
			return nil, errors.New("inconsistent poll results")
		}
		delete(byOption, string(tally.Option))
		answer.Chosen, answer.Correct = tally.Chosen, tally.Correct
		if _, ok := tally.GetVoters(); ok || tally.Voters != 0 {
			answer.Voters = &tally.Voters
		}
	}
	return out, nil
}
