package stats

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func reply(body string) *http.Response {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}
}

func TestTGStatBothMetrics(t *testing.T) {
	day := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	q := TGStatQuery{Username: "@Newsroom", Metric: "both", Start: day, End: day}
	calls := 0
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		v := r.URL.Query()
		if r.URL.Scheme != "https" || r.URL.Host != "api.tgstat.ru" || r.Method != "GET" || v.Get("token") != "test+secret" {
			t.Fatal("unexpected request")
		}
		if r.URL.Path == "/channels/get" {
			if v.Get("channelId") != "@Newsroom" {
				t.Fatal("bad username")
			}
			return reply(`{"status":"ok","response":{"id":27,"tg_id":91,"username":"@newsroom"}}`), nil
		}
		if v.Get("channelId") != "27" || v.Get("startDate") != "1767225600" || v.Get("endDate") != "1767311999" || v.Get("group") != "day" {
			t.Fatal("bad TGStat parameters")
		}
		switch r.URL.Path {
		case "/channels/subscribers":
			return reply(`{"status":"ok","response":[{"period":"2026-01-01","participants_count":10},{"period":"2026-01-02","participants_count":20}]}`), nil
		case "/channels/views":
			return reply(`{"status":"ok","response":[{"period":"2026-01-01","views_count":0}]}`), nil
		default:
			t.Fatal("unexpected method")
		}
		return nil, nil
	})
	chat, data, err := fetchTGStat(t.Context(), q, "test+secret", rt)
	if err != nil || calls != 3 || chat != chatID || len(data) != 2 || data[0].Graph != "subscribers" || data[0].Value != 10 || data[1].Series != "views_count" || data[1].Value != 0 {
		t.Fatal(chat, data, calls, err)
	}
}

func TestTGStatRejectsBadResponses(t *testing.T) {
	for _, body := range []string{
		`{"status":"error","error":"secret"}`,
		`{"status":"ok","response":[]}`,
		`{"status":"ok","response":[{"period":"2025-02-29","views_count":1}]}`,
		`{"status":"ok","response":[{"period":"2025-02-01 09:00","views_count":1}]}`,
		`{"status":"ok","response":[{"period":"2025-02-01","views_count":-1}]}`,
		`{"status":"ok","response":[{"period":"2025-02-01","views_count":null}]}`,
		`{"status":"ok","response":[{"period":"2025-02-01","views_count":3},{"period":"2025-02-01","views_count":1}]}`,
		`{"status":"ok","response":[{"period":"2025-02-01","views_count":3},{"period":"2025-02-02","participants_count":1}]}`,
		`{"status":"ok","response":[{"period":"2025-02-01","views_count":3,"participants_count":9}]}`,
		`{"status":"ok","response":[{"period":"2025-02-01","views_count":3}]} trailing`,
	} {
		if p, err := ReadTGStat(strings.NewReader(body)); err == nil || p != nil || strings.Contains(err.Error(), "secret") {
			t.Fatal(p, err)
		}
	}
}

func TestTGStatNoTokenLeaksOrPartialImports(t *testing.T) {
	q := TGStatQuery{Username: "@Newsroom", Metric: "both", Start: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	q.End = q.Start
	for _, mode := range []string{"redirect", "transport", "mismatch", "last metric"} {
		t.Run(mode, func(t *testing.T) {
			calls := 0
			rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				switch mode {
				case "redirect":
					if calls > 1 {
						t.Fatal("followed redirect")
					}
					return &http.Response{StatusCode: 302, Header: http.Header{"Location": {"https://example.com/secret"}}, Body: http.NoBody}, nil
				case "transport":
					return nil, errors.New("request failed " + r.URL.String())
				case "mismatch":
					return reply(`{"status":"ok","response":{"id":2,"tg_id":11,"username":"@other"}}`), nil
				}
				switch calls {
				case 1:
					return reply(`{"status":"ok","response":{"id":2,"tg_id":11,"username":"@Newsroom"}}`), nil
				case 2:
					return reply(`{"status":"ok","response":[{"period":"2026-01-01","participants_count":4}]}`), nil
				default:
					return reply(`{"status":"error","error":"quota_requests_reached"}`), nil
				}
			})
			chat, p, err := fetchTGStat(t.Context(), q, "secret", rt)
			if chat != 0 || p != nil || err == nil || strings.Contains(err.Error(), "secret") {
				t.Fatal(chat, p, err)
			}
			if mode == "last metric" && (calls != 3 || !strings.Contains(err.Error(), "quota_requests_reached")) {
				t.Fatal(calls, err)
			}
		})
	}
}
