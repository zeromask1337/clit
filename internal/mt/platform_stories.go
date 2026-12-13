package mt

import (
	"cmp"
	"context"
	"slices"
	"strconv"

	"clit/internal/runner"
	"github.com/gotd/td/tg"
)

func platformStory(raw tg.StoryItemClass) (runner.Story, bool) {
	switch v := raw.(type) {
	case *tg.StoryItem:
		s := runner.Story{ID: v.ID, Date: v.Date, ExpireDate: v.ExpireDate, Caption: v.Caption,
			Pinned: v.Pinned, Edited: v.Edited, Out: v.Out, Protected: v.Noforwards, Partial: v.Min}
		s.Media, _ = media(v.Media)
		if views, ok := v.GetViews(); ok {
			s.Views = &runner.StoryViews{Count: views.ViewsCount, Reactions: views.ReactionsCount, Forwards: views.ForwardsCount}
		}
		return s, v.ID > 0
	case *tg.StoryItemSkipped:
		return runner.Story{ID: v.ID, Date: v.Date, ExpireDate: v.ExpireDate, Partial: true, Live: v.Live}, v.ID > 0
	}
	return runner.Story{}, false
}

func (c *Client) Stories(ctx context.Context, p runner.Peer, q runner.StoryQuery) ([]runner.Story, string, error) {
	if !q.Archive && !q.Pinned {
		// getPeerStories always returns the full active set. Page locally by
		// descending ID so new posts don't shift the next page.
		reply, err := c.api.StoriesGetPeerStories(ctx, input(p))
		if err != nil {
			return nil, "", err
		}
		if peerID(reply.Stories.Peer) != p.ID {
			return nil, "", runner.PlatformError("stories belong to a different peer")
		}
		items := make([]runner.Story, 0, q.Limit)
		for _, raw := range reply.Stories.Stories {
			s, ok := platformStory(raw)
			if !ok || q.Before != 0 && s.ID >= q.Before {
				continue
			}
			s.Unread = !p.Self && !s.Out && s.ID > reply.Stories.MaxReadID
			items = append(items, s)
		}
		slices.SortFunc(items, func(a, b runner.Story) int { return cmp.Compare(b.ID, a.ID) })
		if len(items) > q.Limit {
			return items[:q.Limit], strconv.Itoa(items[q.Limit-1].ID), nil
		}
		return items, "", nil
	}

	var page *tg.StoriesStories
	var err error
	if q.Archive {
		page, err = c.api.StoriesGetStoriesArchive(ctx, &tg.StoriesGetStoriesArchiveRequest{
			Peer: &tg.InputPeerSelf{}, OffsetID: q.Before, Limit: q.Limit,
		})
	} else {
		page, err = c.api.StoriesGetPinnedStories(ctx, &tg.StoriesGetPinnedStoriesRequest{
			Peer: input(p), OffsetID: q.Before, Limit: q.Limit,
		})
	}
	if err != nil {
		return nil, "", err
	}
	// Preserve the server's order, including any pins at the top. A deleted
	// story still consumes an offset in this page.
	items := make([]runner.Story, 0, q.Limit)
	rawPage := page.Stories[:min(len(page.Stories), q.Limit)]
	for _, raw := range rawPage {
		if s, ok := platformStory(raw); ok {
			items = append(items, s)
		}
	}
	var next string
	if len(rawPage) == q.Limit && (q.Before != 0 || page.Count > q.Limit || len(page.Stories) > q.Limit) {
		if last := rawPage[len(rawPage)-1].GetID(); last > 0 && last != q.Before {
			next = strconv.Itoa(last)
		}
	}
	return items, next, nil
}

func (c *Client) GetStory(ctx context.Context, p runner.Peer, id int) (*runner.Story, error) {
	raw, err := c.api.StoriesGetStoriesByID(ctx, &tg.StoriesGetStoriesByIDRequest{Peer: input(p), ID: []int{id}})
	if err != nil {
		return nil, err
	}
	if len(raw.Stories) == 1 {
		if item, ok := platformStory(raw.Stories[0]); ok && item.ID == id && !item.Partial {
			return &item, nil
		}
	}
	return nil, runner.PlatformError("story unavailable on the selected profile")
}

func (c *Client) ReadStories(ctx context.Context, p runner.Peer, through int) error {
	if _, err := c.GetStory(ctx, p, through); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	_, err := c.api.StoriesReadStories(ctx, &tg.StoriesReadStoriesRequest{Peer: input(p), MaxID: through})
	return err
}

func (c *Client) HideStories(ctx context.Context, p runner.Peer, hide bool) error {
	return acknowledged(c.api.StoriesTogglePeerStoriesHidden(ctx, &tg.StoriesTogglePeerStoriesHiddenRequest{
		Peer: input(p), Hidden: hide,
	}))
}

func (c *Client) DeleteOwnStory(ctx context.Context, id int) error {
	if _, err := c.GetStory(ctx, runner.Peer{Self: true}, id); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	deleted, err := c.api.StoriesDeleteStories(ctx, &tg.StoriesDeleteStoriesRequest{Peer: &tg.InputPeerSelf{}, ID: []int{id}})
	if err != nil {
		return err
	}
	if len(deleted) != 1 || deleted[0] != id {
		return runner.PlatformError("story deletion unconfirmed, check your profile before retrying")
	}
	return nil
}
