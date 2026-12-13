package runner

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Execute runs a single bounded operation. Preview needs no client or login.
func Execute(ctx context.Context, api API, events *Events, r Request) (res Result) {
	start := time.Now()
	res.Step = "validate"
	if err := r.Normalize(); err != nil {
		res.finish(start, err)
		return
	}
	if r.DryRun {
		res.Preview = r.action()
		if r.Op != "check" && r.Op != "join" && r.Target != "" {
			res.Preview += " " + r.Target
		}
		if (r.Op == "press" || r.Op == "send") && r.Group != "" {
			res.Preview += " in " + r.Group
		}
		if r.Op == "startgroup" && r.Payload != "" {
			res.Preview = "add " + r.Target + " to " + r.Group + " + verify + start"
		}
		if r.Op == "startgroup" && r.Payload == "" {
			res.Preview = "add " + r.Target + " to " + r.Group + " + verify"
		}
		if r.groupsCommand() {
			res.Preview += r.groupsPreview()
		} else {
			res.Preview += r.previewDetails()
		}
		res.Preview += r.mediaPreview()
		res.Preview += r.accountPreview()
		res.finish(start, nil)
		return
	}
	ctx, cancel := context.WithTimeout(ctx, r.Timeout)
	defer cancel()
	step := func(name string) {
		res.Step = name
		if r.Debug {
			res.Trace = append(res.Trace, fmt.Sprintf("%dms %s", time.Since(start).Milliseconds(), name))
		}
	}
	var err error
	switch r.Op {
	case "media photo", "media voice", "media album", "poll create", "poll vote", "poll results", "poll stop":
		res.Action = r.Op
		err = res.media(ctx, api, r, step)
	case "account show", "account update", "account username", "account blocked", "account block", "account unblock", "privacy get", "privacy set", "logout":
		res.Action = r.Op
		err = res.account(ctx, api, r, step)
	case "check", "join":
		step(r.Op)
		hash, _ := InviteHash(r.Target)
		var invite Invite
		invite, err = api.Invite(ctx, hash, r.Op == "join")
		if invite.Status != "" {
			res.Invite = &invite
		}
	case "start", "startgroup", "send", "press":
		err = res.test(ctx, api, events, r, step)
	default:
		res.Action = r.action()
		if r.isPlatform() {
			err = res.platform(ctx, api, events, r, step)
		} else if r.isChannelCommand() {
			err = res.runChannel(ctx, api, r, step)
		} else if r.groupsCommand() {
			err = res.groups(ctx, api, r, step)
		} else {
			err = res.chat(ctx, api, events, r, step)
		}
	}
	res.finish(start, err)
	return
}

func (res *Result) test(ctx context.Context, api API, events *Events, r Request, step func(string)) error {
	step("resolve bot")
	bot, err := api.Resolve(ctx, r.Target)
	if err != nil {
		return err
	}
	if bot.Kind != "bot" {
		return errors.New("target is not a bot")
	}
	res.Bot = bot.ID
	peer := bot
	if r.Group != "" {
		step("resolve group")
		peer, err = api.Resolve(ctx, r.Group)
		if err != nil {
			return err
		}
		if peer.Kind != "group" && peer.Kind != "supergroup" {
			return errors.New("destination must be a group or supergroup")
		}
		if r.Topic != 0 && peer.Kind != "supergroup" {
			return errors.New("topics require a supergroup")
		}
	}
	res.Chat = peer.ID
	var already bool
	if r.Op == "startgroup" {
		step("membership")
		already, err = api.Member(ctx, peer, bot)
		if err != nil {
			return err
		}
		if already {
			res.Membership = "existing"
			if r.Fresh {
				return errors.New("bot already belongs to this group")
			}
			if r.Payload == "" && r.Expect != "" {
				return errors.New("existing member and no payload, no action would trigger a reply")
			}
		}
	}
	filter := match{chat: peer.ID, sender: bot.ID, topic: r.Topic, expect: r.Expect}
	var data []byte
	if r.Op == "press" {
		step("inspect button")
		menu, err := api.Get(ctx, peer, r.Message)
		if err != nil {
			return err
		}
		if menu.Chat != peer.ID || menu.ID != r.Message || menu.From != bot.ID || menu.Out || (r.Topic != 0 && menu.Topic != r.Topic) {
			return errors.New("menu does not belong to this bot, chat and topic")
		}
		data, err = callback(menu.Buttons, r.Button)
		if err != nil {
			return err
		}
		filter.menu = &menu
		filter.topic = menu.Topic
		filter.replyTo = menu.ID
	}

	// An automatic welcome on join must never count as the result of a
	// payload start. Snapshot after membership verification for that case.
	add := r.Op == "startgroup" && !already
	if add && r.Payload != "" {
		if err := res.add(ctx, api, peer, bot, step); err != nil {
			return err
		}
	}
	var stream *subscription
	if r.wait() {
		step("snapshot")
		latest, err := api.History(ctx, peer, 1)
		if err != nil {
			return err
		}
		if len(latest) > 0 {
			filter.after = latest[0].ID
		}
		if filter.menu != nil {
			filter.after = max(filter.after, filter.menu.ID)
		}
		var cancel func()
		stream, cancel = events.subscribe(peer.ID, bot.ID)
		defer cancel()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if add && r.Payload == "" {
		if err := res.add(ctx, api, peer, bot, step); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	switch {
	case r.Op == "start" || (r.Op == "startgroup" && r.Payload != ""):
		step("start")
		res.Sent, err = api.Start(ctx, peer, bot, r.Payload)
	case r.Op == "send":
		step("send")
		res.Sent, err = api.Send(ctx, peer, r.Text, r.Topic)
	case r.Op == "press":
		step("press")
		var answer Answer
		answer, err = api.Press(ctx, peer, r.Message, data)
		if err == nil {
			res.Answer = &answer
		}
	}
	if err != nil {
		return err
	}
	if res.Step == "press" || res.Step == "send" || res.Step == "start" {
		res.Done = append(res.Done, res.Step)
	}
	if stream != nil {
		if res.Sent > 0 {
			filter.after = max(filter.after, res.Sent)
			filter.replyTo = res.Sent
		}
		step("wait")
		res.Reply, err = stream.wait(ctx, api, peer, filter)
	}
	return err
}

func callback(buttons []Button, label string) ([]byte, error) {
	var selected *Button
	for i := range buttons {
		if buttons[i].Label != label {
			continue
		}
		if selected != nil {
			return nil, errors.New("more than one button matches the label")
		}
		selected = &buttons[i]
	}
	if selected == nil {
		return nil, errors.New("button not found")
	}
	if selected.Kind == "url" {
		return nil, errors.New("URL button, inspect its link and choose the intended start or invite command")
	}
	if selected.Kind != "callback" {
		return nil, fmt.Errorf("unsupported button type %s", selected.Kind)
	}
	return selected.Data, nil
}

func (res *Result) add(ctx context.Context, api API, peer, bot Peer, step func(string)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	step("add")
	if err := api.Add(ctx, peer, bot); err != nil {
		return err
	}
	res.Done = append(res.Done, "invite accepted")
	step("verify")
	present, err := api.Member(ctx, peer, bot)
	if err != nil {
		return err
	}
	if !present {
		return errors.New("membership was not confirmed")
	}
	res.Membership = "added"
	return nil
}
