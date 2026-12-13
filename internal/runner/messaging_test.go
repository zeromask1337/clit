package runner

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestMessagingScheduleBounds(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	at := now.Add(time.Hour)
	for _, raw := range []string{
		strconv.FormatInt(at.Unix(), 10), at.Format(time.RFC3339), "2026-01-02T04:04:05+00:00",
		"2026-01-02T07:04:05+03:00", "2026-01-01T23:04:05-05:00",
	} {
		got, err := parseSchedule(raw, now)
		if err != nil || got != int(at.Unix()) {
			t.Errorf("%s gave %d, %v", raw, got, err)
		}
	}
	for _, delta := range []time.Duration{30 * time.Second, 365 * 24 * time.Hour} {
		if _, err := parseSchedule(now.Add(delta).Format(time.RFC3339), now); err != nil {
			t.Errorf("rejected boundary %s: %v", delta, err)
		}
	}
	for _, raw := range []string{
		"", "0", "-1", "+0123456789", "2147483648", "1700000000000", "9999-12-31T23:59:59Z",
		"2026-01-02T04:04:05", "2026-01-02T04:04:05.5Z", "2026-01-02T04:04:05,0Z",
		"2026-01-02T04:04:05+00:60", "2026-01-04T04:04:05+24:00", "2026-02-29T04:04:05Z",
		"tomorrow", "2026-01-01T02:00:00Z", "2026-01-02T03:04:34Z", "2027-01-02T03:04:06Z",
	} {
		if _, err := parseSchedule(raw, now); err == nil {
			t.Errorf("accepted schedule %q", raw)
		}
	}
}

func TestMessagingIDList(t *testing.T) {
	got, err := parseMessageIDs("19,008,2147483647,4")
	if err != nil || !slices.Equal(got, []int{19, 8, 2147483647, 4}) {
		t.Fatal(got, err)
	}
	var parts []string
	for i := 1; i <= 20; i++ {
		parts = append(parts, strconv.Itoa(i))
	}
	maximum := strings.Join(parts, ",")
	if ids, err := parseMessageIDs(maximum); err != nil || len(ids) != 20 {
		t.Fatal(ids, err)
	}
	for _, raw := range []string{"", "0", "-1", "+2", "1, 2", "3,3", "08,8", "1-4", "1,,3", ",4", "4,", "2147483648",
		"0x10", "1.5", "1\n2", "all", strings.Repeat("1", 250), maximum + ",21"} {
		if _, err := parseMessageIDs(raw); err == nil {
			t.Errorf("accepted --messages %q", raw)
		}
	}
}

func TestMessagingWireValidation(t *testing.T) {
	r := req("message send")
	r.Text, r.Format, r.Schedule = "**private**", "markdown", time.Now().Add(time.Hour).UTC().Truncate(time.Second).Format(time.RFC3339)
	if err := r.Normalize(); err != nil {
		t.Fatal(err)
	}
	wire, err := json.Marshal(r)
	if err != nil || strings.Contains(string(wire), "scheduleDate") {
		t.Fatal(err, string(wire))
	}
	var received Request
	if err := json.Unmarshal(wire, &received); err != nil || received.scheduleDate != 0 {
		t.Fatal(err)
	}
	if err := received.Normalize(); err != nil || r.scheduleDate == 0 || received.scheduleDate != r.scheduleDate {
		t.Fatal(err, received)
	}
	received.Schedule = "1"
	if result := Execute(t.Context(), nil, nil, received); result.OK || result.Step != "validate" {
		t.Fatal("accepted expired wire schedule", result)
	}
	for _, op := range []string{"delete", "bulk delete", "draft clear", "scheduled cancel"} {
		r := req(op)
		switch op {
		case "bulk delete":
			r.Messages = "1,2"
		case "delete", "scheduled cancel":
			r.Message = 1
		}
		r.DryRun = true
		if result := Execute(t.Context(), nil, nil, r); !result.OK {
			t.Fatal(result)
		}
		r.DryRun = false
		if result := Execute(t.Context(), nil, nil, r); result.OK || result.Step != "validate" || !strings.Contains(result.Error, "--confirm") {
			t.Fatal("missing gate", op, result)
		}
	}
	for _, op := range []string{"send", "start", "edit", "forward", "draft set", "bulk forward", "history"} {
		r := req(op)
		r.Text, r.Schedule = "test", time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
		if result := Execute(t.Context(), nil, nil, r); result.OK || result.Step != "validate" || !strings.Contains(result.Error, "--schedule") {
			t.Fatal(op, result)
		}
	}
	for _, modify := range []func(*Request){
		func(r *Request) { r.Messages = "1,1" },
		func(r *Request) { r.Messages = "" },
		func(r *Request) { r.Message = 2 },
		func(r *Request) { r.Format = "plain" },
		func(r *Request) { r.Topic = 3 },
		func(r *Request) { r.ReplyTo = 4 },
		func(r *Request) { r.To = "@Other" },
		func(r *Request) { r.Op = "delete"; r.Message = 1 },
	} {
		r := req("bulk delete")
		r.Messages, r.Confirm = "1,2", true
		if err := r.Normalize(); err != nil {
			t.Fatal(err)
		}
		modify(&r)
		if got := Execute(t.Context(), nil, nil, r); got.OK || got.Step != "validate" {
			t.Fatalf("unexpected wire acceptance %+v", r)
		}
	}
}

func TestMessagingRenderedTextBounds(t *testing.T) {
	r := req("reply")
	r.File, r.Format, r.Message = "/not-opened", "html", 1
	r.Text = "<b>" + strings.Repeat("😀", 1024) + "</b>"
	r.DryRun = true
	if got := Execute(t.Context(), nil, nil, r); !got.OK || strings.Contains(got.Preview, "😀") {
		t.Fatal(got)
	}
	for _, body := range []string{"", "<b></b>", "<b>  </b>", strings.Repeat("x", 1025), strings.Repeat("<i>x</i>", 101)} {
		r.Text = body
		if got := Execute(t.Context(), nil, nil, r); got.OK || got.Step != "validate" {
			t.Fatal("accepted invalid caption", len(body), got)
		}
	}
	r = req("draft set")
	r.Format = "html"
	for _, body := range []string{"", " ", "<b></b>", "<secret>", "<a href=\"https://secret/%gg\">x</a>", "<b>secret</i>"} {
		r.Text = body
		if got := Execute(t.Context(), nil, nil, r); got.OK || got.Step != "validate" || strings.Contains(fmt.Sprint(got), "secret") {
			t.Fatal("unsafe or empty draft", got)
		}
	}
}
