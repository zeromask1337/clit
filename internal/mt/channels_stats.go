package mt

import (
	"context"
	"errors"
	"fmt"
	"math"

	"clit/internal/runner"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

// The authenticated telegram.Client behind c.api follows STATS_MIGRATE via
// its secondary DC pool. Never migrate the profile's primary connection or
// loop on a redirect that the invoker could not satisfy.
func channelStatsError(err error) error {
	if tgerr.Is(err, "STATS_MIGRATE", "DC_ID_INVALID") {
		return errors.New("channel statistics unavailable, could not reach Telegram's statistics data center")
	}
	return fmt.Errorf("channel statistics unavailable: %w", channelRPCError(err))
}

func channelMetric(v tg.StatsAbsValueAndPrev) runner.ChannelMetric {
	return runner.ChannelMetric{Current: v.Current, Previous: v.Previous}
}

func (c *Client) ChannelStats(ctx context.Context, chat runner.Peer, history bool) (*runner.ChannelStats, error) {
	// The ordinary channel stats command remains a single aggregate request.
	stats := &runner.ChannelStats{Kind: chat.Kind}
	var graphs []dailyGraph
	switch chat.Kind {
	case "channel":
		s, err := c.api.StatsGetBroadcastStats(ctx, &tg.StatsGetBroadcastStatsRequest{Channel: channel(chat)})
		if err != nil {
			return nil, channelStatsError(err)
		}
		stats.MinDate, stats.MaxDate = s.Period.MinDate, s.Period.MaxDate
		stats.Metrics = map[string]runner.ChannelMetric{
			"followers":           channelMetric(s.Followers),
			"views_per_post":      channelMetric(s.ViewsPerPost),
			"shares_per_post":     channelMetric(s.SharesPerPost),
			"reactions_per_post":  channelMetric(s.ReactionsPerPost),
			"views_per_story":     channelMetric(s.ViewsPerStory),
			"shares_per_story":    channelMetric(s.SharesPerStory),
			"reactions_per_story": channelMetric(s.ReactionsPerStory),
		}
		stats.EnabledNotifications = &runner.ChannelNotifications{Part: s.EnabledNotifications.Part, Total: s.EnabledNotifications.Total}
		if history {
			graphs = []dailyGraph{
				{"growth", s.GrowthGraph}, {"followers", s.FollowersGraph}, {"mute", s.MuteGraph},
				{"interactions", s.InteractionsGraph}, {"instant_view", s.IvInteractionsGraph},
				{"views_by_source", s.ViewsBySourceGraph}, {"new_followers_by_source", s.NewFollowersBySourceGraph},
				{"languages", s.LanguagesGraph}, {"reactions", s.ReactionsByEmotionGraph},
				{"story_interactions", s.StoryInteractionsGraph}, {"story_reactions", s.StoryReactionsByEmotionGraph},
			}
			for _, post := range s.RecentPostsInteractions {
				switch p := post.(type) {
				case *tg.PostInteractionCountersMessage:
					stats.Posts = append(stats.Posts, runner.PostStat{Kind: "message", ID: p.MsgID, Views: p.Views, Forwards: p.Forwards, Reactions: p.Reactions})
				case *tg.PostInteractionCountersStory:
					stats.Posts = append(stats.Posts, runner.PostStat{Kind: "story", ID: p.StoryID, Views: p.Views, Forwards: p.Forwards, Reactions: p.Reactions})
				}
			}
		}
	case "supergroup":
		s, err := c.api.StatsGetMegagroupStats(ctx, &tg.StatsGetMegagroupStatsRequest{Channel: channel(chat)})
		if err != nil {
			return nil, channelStatsError(err)
		}
		stats.MinDate, stats.MaxDate = s.Period.MinDate, s.Period.MaxDate
		stats.Metrics = map[string]runner.ChannelMetric{
			"members":  channelMetric(s.Members),
			"messages": channelMetric(s.Messages),
			"viewers":  channelMetric(s.Viewers),
			"posters":  channelMetric(s.Posters),
		}
		if history {
			graphs = []dailyGraph{
				{"growth", s.GrowthGraph}, {"members", s.MembersGraph}, {"new_members_by_source", s.NewMembersBySourceGraph},
				{"languages", s.LanguagesGraph}, {"messages", s.MessagesGraph}, {"actions", s.ActionsGraph},
			}
		}
	default:
		return nil, errors.New("statistics require a broadcast channel or supergroup")
	}
	// A non-finite value would break JSON encoding and lose the IPC response.
	invalid := func(v float64) bool { return math.IsNaN(v) || math.IsInf(v, 0) }
	for _, v := range stats.Metrics {
		if invalid(v.Current) || invalid(v.Previous) {
			return nil, errors.New("Telegram returned invalid channel statistics")
		}
	}
	if v := stats.EnabledNotifications; v != nil && (invalid(v.Part) || invalid(v.Total)) {
		return nil, errors.New("Telegram returned invalid notification statistics")
	}
	for _, graph := range graphs {
		points, err := c.dailyPoints(ctx, graph)
		if err != nil {
			return nil, fmt.Errorf("%s graph: %w", graph.name, err)
		}
		if len(points) == 0 {
			stats.Unavailable = append(stats.Unavailable, graph.name)
		}
		stats.Daily = append(stats.Daily, points...)
	}
	return stats, nil
}
