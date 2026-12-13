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

func (c *Client) ChannelStats(ctx context.Context, chat runner.Peer) (*runner.ChannelStats, error) {
	// Keep only aggregate numbers. Graph tokens, top users and raw Telegram
	// objects must stay out of the result.
	stats := &runner.ChannelStats{Kind: chat.Kind}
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
	return stats, nil
}
