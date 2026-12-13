package runner

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"clit/internal/mt/messagingtext"
)

// Only the original options cross the socket. Rebuild the derived values
// whenever a request is validated, including on the daemon.
type MessagingOptions struct {
	Format, Schedule, Messages string
	scheduleDate               int
	messageIDs                 []int
}

func (r Request) messagingCommand() bool {
	switch r.Op {
	case "scheduled list", "scheduled send-now", "scheduled cancel",
		"draft get", "draft set", "draft clear", "bulk forward", "bulk delete":
		return true
	}
	return false
}

func (r *Request) normalizeMessaging() error {
	r.scheduleDate, r.messageIDs = 0, nil
	send := r.Op == "message send" || r.Op == "reply"
	if r.Format != "" && !send && r.Op != "edit" && r.Op != "draft set" {
		return errors.New("--format requires send, reply, edit or draft set")
	}
	if r.Schedule != "" {
		if !send {
			return errors.New("--schedule requires send or reply")
		}
		date, err := parseSchedule(r.Schedule, time.Now())
		if err != nil {
			return err
		}
		r.scheduleDate = date
	}
	if r.Op == "bulk forward" || r.Op == "bulk delete" {
		ids, err := parseMessageIDs(r.Messages)
		if err != nil {
			return err
		}
		r.messageIDs = ids
	} else if r.Messages != "" {
		return errors.New("--messages requires bulk forward or bulk delete")
	}
	return nil
}

func (r Request) validateMessagingCommand() error {
	single := r.Op == "scheduled send-now" || r.Op == "scheduled cancel"
	if single != (r.Message > 0) {
		return errors.New("provide a single --message ID only for scheduled send-now or scheduled cancel")
	}
	destructive := r.Op == "scheduled cancel" || r.Op == "draft clear" || r.Op == "bulk delete"
	if destructive && !r.DryRun && !r.Confirm {
		return fmt.Errorf("%s requires --confirm to execute", r.Op)
	}
	if r.ReplyTo != 0 || r.From != "" || r.Group != "" || r.Query != "" || r.Before != 0 || r.After != 0 ||
		r.User != "" || r.Title != "" || r.Payload != "" || r.Button != "" || r.Expect != "" || r.Fresh || r.NoWait ||
		r.Cursor != "" || r.Offset != 0 || r.Unread || r.Archived || r.Emoji != "" || r.Remove ||
		(r.Op != "bulk forward" && (r.To != "" || r.Topic != 0 || r.Silent)) ||
		(r.Op != "draft set" && (r.Text != "" || r.NoPreview)) ||
		(r.Op != "bulk delete" && r.Revoke) || (!destructive && r.Confirm) {
		return errors.New("incompatible messaging options")
	}
	switch r.Op {
	case "bulk forward":
		if !validPeer(r.To) {
			return errors.New("bulk forward requires a valid --to chat")
		}
	case "draft set":
		return r.validateMessageText(false)
	}
	return nil
}

func (r Request) validateMessageText(caption bool) error {
	if r.Format != "" && r.Text == "" {
		return errors.New("--format requires text or a caption")
	}
	text, _, err := messagingtext.Parse(r.Text, r.Format)
	if err != nil {
		return err
	}
	if strings.TrimSpace(text) == "" && (r.File == "" || r.Format != "") {
		return errors.New("provide non-empty --text or --stdin, or attach a file to send or reply")
	}
	if caption && (r.NoPreview || utf8.RuneCountInString(text) > 1024) {
		return errors.New("file captions allow up to 1024 characters and no --no-preview")
	}
	return nil
}

func parseMessageIDs(raw string) ([]int, error) {
	const maxIDs = 20
	if len(raw) > maxIDs*11-1 || strings.Count(raw, ",") >= maxIDs {
		return nil, errors.New("--messages accepts at most 20 IDs")
	}
	seen := make(map[int]bool)
	var ids []int
	for part := range strings.SplitSeq(raw, ",") {
		n, err := strconv.ParseUint(part, 10, 31)
		if err != nil || n == 0 || len(part) > 10 {
			return nil, errors.New("--messages requires comma-separated decimal IDs from 1 to 2147483647")
		}
		if seen[int(n)] {
			return nil, errors.New("duplicate ID in --messages")
		}
		seen[int(n)] = true
		ids = append(ids, int(n))
	}
	return ids, nil
}

func parseSchedule(raw string, now time.Time) (int, error) {
	const invalid = "--schedule requires Unix seconds or an RFC3339 timestamp with a time zone and whole seconds"
	if len(raw) > 25 {
		return 0, errors.New(invalid)
	}
	seconds, err := strconv.ParseUint(raw, 10, 31)
	if err != nil {
		// time.Parse also accepts fractional seconds and some out-of-range
		// offsets. Require the exact whole-second representation.
		at, err := time.Parse(time.RFC3339, raw)
		_, offset := at.Zone()
		if err != nil || offset <= -24*3600 || offset >= 24*3600 ||
			(raw != at.Format(time.RFC3339) && raw != at.Format("2006-01-02T15:04:05-07:00")) ||
			at.Unix() <= 0 || at.Unix() > math.MaxInt32 {
			return 0, errors.New(invalid)
		}
		seconds = uint64(at.Unix())
	}
	if err := CheckScheduleDate(int(seconds), now); err != nil {
		return 0, err
	}
	return int(seconds), nil
}

// CheckScheduleDate is repeated immediately before the send RPC. A slow
// resolution or upload can otherwise turn a scheduled post into a live one.
func CheckScheduleDate(date int, now time.Time) error {
	ahead := time.Unix(int64(date), 0).Sub(now)
	if ahead < 30*time.Second || ahead > 365*24*time.Hour || date >= math.MaxInt32-1 {
		return errors.New("--schedule must be 30 seconds to 365 days ahead")
	}
	return nil
}

func (r Request) messagingPreview() string {
	var s strings.Builder
	if r.Messages != "" {
		s.WriteString(" messages " + r.Messages)
	}
	if r.Format != "" {
		s.WriteString(" format " + r.Format)
	}
	if r.scheduleDate != 0 {
		s.WriteString(" scheduled for " + time.Unix(int64(r.scheduleDate), 0).UTC().Format(time.RFC3339))
	}
	return s.String()
}
