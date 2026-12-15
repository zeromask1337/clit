package mt

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"clit/internal/runner"
	"github.com/gotd/td/tg"
)

type dailyGraph struct {
	name string
	data tg.StatsGraphClass
}

func (c *Client) dailyPoints(ctx context.Context, g dailyGraph) ([]runner.DailyStat, error) {
	if async, ok := g.data.(*tg.StatsGraphAsync); ok {
		v, err := c.api.StatsLoadAsyncGraph(ctx, &tg.StatsLoadAsyncGraphRequest{Token: async.Token})
		if err != nil {
			return nil, channelStatsError(err)
		}
		g.data = v
	}
	switch v := g.data.(type) {
	case nil, *tg.StatsGraphError:
		// Telegram often has too little data for a particular chart.
		return nil, nil
	case *tg.StatsGraph:
		return parseDailyGraph(g.name, v.JSON.Data)
	default:
		return nil, errors.New("unexpected Telegram graph response")
	}
}

var errInvalidGraph = errors.New("invalid Telegram daily graph")

// Telegram's graph columns start with a series key. The x column can be
// anywhere. Do not mix the hour-of-day and weekday histograms with dates.
func parseDailyGraph(graph, raw string) ([]runner.DailyStat, error) {
	var data struct {
		Columns [][]json.RawMessage
		Types   map[string]string
		Names   map[string]string
	}
	if json.Unmarshal([]byte(raw), &data) != nil {
		return nil, errInvalidGraph
	}
	var days []string
	var points []runner.DailyStat
	series := make(map[string][]json.RawMessage)
	for _, column := range data.Columns {
		var key string
		if len(column) == 0 || json.Unmarshal(column[0], &key) != nil || key == "" {
			return nil, errInvalidGraph
		}
		if key != "x" && data.Types[key] != "x" {
			label := data.Names[key]
			if label == "" {
				label = key
			}
			if _, duplicate := series[label]; duplicate || len(label) > 512 || strings.ContainsRune(label, 0) {
				return nil, errInvalidGraph
			}
			series[label] = column[1:]
			continue
		}
		if days != nil {
			return nil, errInvalidGraph
		}
		days = make([]string, len(column)-1)
		for i, rawDate := range column[1:] {
			var ts int64
			if json.Unmarshal(rawDate, &ts) != nil {
				return nil, errInvalidGraph
			}
			if ts >= 1e12 {
				ts /= 1000
			}
			if ts < 1e9 || ts > 253402300799 {
				return nil, errInvalidGraph
			}
			days[i] = time.Unix(ts, 0).UTC().Format(time.DateOnly)
			if i > 0 && days[i] <= days[i-1] {
				return nil, errInvalidGraph
			}
		}
	}
	if days == nil {
		return nil, errInvalidGraph
	}
	for label, values := range series {
		if len(values) != len(days) {
			return nil, errInvalidGraph
		}
		for i, rawValue := range values {
			if string(rawValue) == "null" {
				continue
			}
			var value float64
			if json.Unmarshal(rawValue, &value) != nil {
				return nil, errInvalidGraph
			}
			points = append(points, runner.DailyStat{Day: days[i], Graph: graph, Series: label, Value: value})
		}
	}
	return points, nil
}
