package stats

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"clit/internal/runner"
	"github.com/gotd/td/constant"
)

type TGStatQuery struct {
	Username   string
	Start, End time.Time
	Metric     string
}

type tgstatRow struct {
	Period       string `json:"period"`
	Participants *int64 `json:"participants_count"`
	Views        *int64 `json:"views_count"`
}

// API errors and transport errors can echo the request URL, including its
// token. Report only known status codes, never raw bodies or wrapped URLs.
func decodeTGStat(r io.Reader, dst any) error {
	const maxSize = 8 << 20
	data, err := io.ReadAll(io.LimitReader(r, maxSize+1))
	if err != nil || len(data) > maxSize {
		return errors.New("cannot read TGStat response (maximum 8 MiB)")
	}
	var envelope struct {
		Status   string
		Error    string
		Response json.RawMessage
	}
	if json.Unmarshal(data, &envelope) != nil {
		return errors.New("invalid TGStat JSON")
	}
	if envelope.Status != "ok" {
		switch envelope.Error {
		case "token_invalid", "empty_token", "no_active_subscription", "quota_requests_reached", "quota_channel_reached",
			"quota_foreign_channel", "outdated_statistics", "channel_not_found", "flood_control_10", "flood_control_60":
			return fmt.Errorf("TGStat error: %s", envelope.Error)
		}
		return errors.New("TGStat did not return a successful response")
	}
	if json.Unmarshal(envelope.Response, dst) != nil {
		return errors.New("unexpected TGStat response format")
	}
	return nil
}

// ReadTGStat accepts an unmodified group=day API response for one metric.
// A downloaded time series has no channel identity. The caller must supply it.
func ReadTGStat(r io.Reader) ([]runner.DailyStat, error) {
	var rows []tgstatRow
	if err := decodeTGStat(r, &rows); err != nil {
		return nil, err
	}
	return tgstatPoints(rows, "", time.Time{}, time.Time{})
}

func tgstatPoints(rows []tgstatRow, metric string, start, end time.Time) ([]runner.DailyStat, error) {
	points := make([]runner.DailyStat, 0, len(rows))
	seen := map[string]bool{}
	for _, row := range rows {
		date, err := time.Parse(time.DateOnly, row.Period)
		if err != nil || seen[row.Period] {
			return nil, errors.New("expected unique TGStat daily periods (YYYY-MM-DD)")
		}
		seen[row.Period] = true
		name, key, value := "subscribers", "participants_count", row.Participants
		if row.Views != nil {
			name, key, value = "views", "views_count", row.Views
		}
		if metric == "" {
			metric = name
		}
		if name != metric || row.Participants != nil && row.Views != nil || value == nil || *value < 0 {
			return nil, errors.New("expected one TGStat daily count per row for the same metric")
		}
		if !start.IsZero() && (date.Before(start) || date.After(end)) {
			continue
		}
		points = append(points, runner.DailyStat{Graph: name, Series: key, Day: row.Period, Value: float64(*value)})
	}
	if len(points) == 0 {
		return nil, errors.New("TGStat returned no daily data for this period")
	}
	return points, nil
}

// FetchTGStat is used only by the explicit import command. Resolve the name
// once, then request all metrics by the same numeric TGStat ID.
func FetchTGStat(ctx context.Context, q TGStatQuery, token string) (int64, []runner.DailyStat, error) {
	return fetchTGStat(ctx, q, token, nil)
}

func fetchTGStat(ctx context.Context, q TGStatQuery, token string, transport http.RoundTripper) (int64, []runner.DailyStat, error) {
	if strings.TrimSpace(token) == "" {
		return 0, nil, errors.New("set TGSTAT_TOKEN for a live TGStat import, or use --file with a signed chat ID")
	}
	client := http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	get := func(method, channel string, dst any) error {
		params := url.Values{"token": {token}, "channelId": {channel}}
		if method != "get" {
			params.Set("group", "day")
			params.Set("startDate", strconv.FormatInt(q.Start.Unix(), 10))
			params.Set("endDate", strconv.FormatInt(q.End.AddDate(0, 0, 1).Unix()-1, 10))
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.tgstat.ru/channels/"+method+"?"+params.Encode(), nil)
		if err != nil {
			return errors.New("cannot construct TGStat request")
		}
		resp, err := client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return errors.New("TGStat request failed")
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("TGStat returned HTTP %d", resp.StatusCode)
		}
		return decodeTGStat(resp.Body, dst)
	}
	var info struct {
		ID         int64    `json:"id"`
		TelegramID int64    `json:"tg_id"`
		Username   string   `json:"username"`
		Active     []string `json:"active_usernames"`
	}
	if err := get("get", "@"+strings.TrimPrefix(q.Username, "@"), &info); err != nil {
		return 0, nil, err
	}
	match := false
	for _, name := range append(info.Active, info.Username) {
		if strings.EqualFold(strings.TrimPrefix(name, "@"), strings.TrimPrefix(q.Username, "@")) {
			match = true
			break
		}
	}
	if !match || info.ID <= 0 || info.TelegramID <= 0 || info.TelegramID > constant.MaxTDLibChannelID {
		return 0, nil, errors.New("could not verify the TGStat channel identity")
	}
	var chat constant.TDLibPeerID
	chat.Channel(info.TelegramID)
	metrics := []string{q.Metric}
	if q.Metric == "both" {
		metrics = []string{"subscribers", "views"}
	}
	var points []runner.DailyStat
	for _, metric := range metrics {
		if metric != "subscribers" && metric != "views" {
			return 0, nil, errors.New("unknown TGStat metric")
		}
		var rows []tgstatRow
		if err := get(metric, strconv.FormatInt(info.ID, 10), &rows); err != nil {
			return 0, nil, fmt.Errorf("%s: %w", metric, err)
		}
		data, err := tgstatPoints(rows, metric, q.Start, q.End)
		if err != nil {
			return 0, nil, fmt.Errorf("%s: %w", metric, err)
		}
		points = append(points, data...)
	}
	return int64(chat), points, nil
}
