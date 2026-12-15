package mt

import (
	"fmt"
	"strings"
	"testing"

	"clit/internal/runner"
	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

func TestArchiveTelegramGraphs(t *testing.T) {
	graph := &tg.StatsGraph{
		JSON:      tg.DataJSON{Data: `{"columns":[["y",0,15,null],["date",1767225600000,1767312000000,1767398400000]],"types":{"date":"x","y":"line"},"names":{"y":"Followers"},"ignored":"secret"}`},
		ZoomToken: "secret",
	}
	loads := 0
	client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
		switch v := in.(type) {
		case *tg.StatsGetBroadcastStatsRequest:
			*out.(*tg.StatsBroadcastStats) = tg.StatsBroadcastStats{
				Period:      tg.StatsDateRangeDays{MinDate: 1, MaxDate: 2},
				GrowthGraph: &tg.StatsGraphAsync{Token: "secret"}, MuteGraph: &tg.StatsGraphError{Error: "secret"},
				TopHoursGraph: &tg.StatsGraphAsync{Token: "not daily"},
				RecentPostsInteractions: []tg.PostInteractionCountersClass{
					&tg.PostInteractionCountersMessage{MsgID: 42, Views: 8, Forwards: 3, Reactions: 5},
					&tg.PostInteractionCountersStory{StoryID: 42, Views: 2},
				},
			}
		case *tg.StatsLoadAsyncGraphRequest:
			if v.Token != "secret" {
				t.Fatal("unexpected graph load")
			}
			loads++
			out.(*tg.StatsGraphBox).StatsGraph = graph
		case *tg.StatsGetMegagroupStatsRequest:
			*out.(*tg.StatsMegagroupStats) = tg.StatsMegagroupStats{GrowthGraph: graph,
				TopPosters: []tg.StatsGroupTopPoster{{UserID: 87654321}}, Users: []tg.UserClass{&tg.User{Phone: "secret"}}}
		default:
			t.Fatalf("unexpected RPC %T", in)
		}
		return nil
	})
	for _, tc := range []struct{ op, target string }{{"stats collect", "@Newsroom"}, {"stats serve", "@Sandbox"}} {
		res := runner.Execute(t.Context(), client, nil, chatRequest(tc.op, tc.target))
		checkChannelJSON(t, res)
		s := res.Stats
		if !res.OK || s == nil || len(s.Daily) != 2 || s.Daily[0] != (runner.DailyStat{Graph: "growth", Series: "Followers", Day: "2026-01-01", Value: 0}) || s.Daily[1].Value != 15 || s.Daily[1].Day != "2026-01-02" {
			t.Fatal(res, s)
		}
		if tc.target == "@Newsroom" && (len(s.Posts) != 2 || s.Posts[0] != (runner.PostStat{Kind: "message", ID: 42, Views: 8, Forwards: 3, Reactions: 5}) || s.Posts[1].Kind != "story" || len(s.Unavailable) != 10) {
			t.Fatal(s.Posts, s.Unavailable)
		}
	}
	res := runner.Execute(t.Context(), client, nil, chatRequest("channel stats", "@Newsroom"))
	if !res.OK || loads != 1 || len(res.Stats.Daily) != 0 || len(res.Stats.Posts) != 0 {
		t.Fatal(loads, res)
	}
}

func TestGraphRateLimitIsSafeToRetry(t *testing.T) {
	client := fakeClient(new(runner.Events), func(in bin.Encoder, out bin.Decoder) error {
		switch in.(type) {
		case *tg.StatsGetBroadcastStatsRequest:
			out.(*tg.StatsBroadcastStats).GrowthGraph = &tg.StatsGraphAsync{Token: "secret"}
			return nil
		default:
			return fmt.Errorf("secret: %w", tgerr.New(420, "FLOOD_WAIT_180"))
		}
	})
	res := runner.Execute(t.Context(), client, nil, chatRequest("stats serve", "@Newsroom"))
	if res.OK || res.Stats != nil || res.RetryAfter != 180 || !strings.Contains(res.Error, "rate limit") {
		t.Fatal(res)
	}
	checkChannelJSON(t, res)
}

func TestGraphRejectsMalformedColumns(t *testing.T) {
	for _, columns := range []string{
		`[["y",1]]`, `[["x",0],["y",7]]`, `[["x",1767225600,1767225600],["y",1,2]]`,
		`[["x",1767225600],["y",1,2]]`, `[["x",1767225600],["y","secret"]]`,
		`[["x",1767225600],["y",1],["y",2]]`, `[["x",1767225600],[]]`,
	} {
		if _, err := parseDailyGraph("graph", `{"columns":`+columns+`}`); err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatal(columns, err)
		}
	}
}
