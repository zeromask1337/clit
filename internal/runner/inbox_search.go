package runner

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gotd/td/constant"
)

const SearchFilters = "photo video photo-video document url gif voice music round-video round-voice chat-photo call mention geo contact pinned poll"

type GlobalSearchQuery struct {
	MessageQuery
	Cursor   SearchCursor
	Type     string
	Archived bool
	Folder   int
}

// SearchCursor contains the three offsets needed by messages.searchGlobal.
// It never stores the access hash of the last peer.
type SearchCursor struct {
	Peer          int64
	Rate, Message int
}

func (c SearchCursor) String() string {
	return fmt.Sprintf("s:%d:%d:%d", c.Peer, c.Rate, c.Message)
}

func parseSearchCursor(raw string) (SearchCursor, error) {
	var c SearchCursor
	if raw == "" {
		return c, nil
	}
	if len(raw) <= 64 {
		_, err := fmt.Sscanf(raw, "s:%d:%d:%d", &c.Peer, &c.Rate, &c.Message)
		id := constant.TDLibPeerID(c.Peer)
		if err == nil && c.String() == raw && (id.IsUser() || id.IsChat() || id.IsChannel()) &&
			c.Message > 0 && c.Message <= math.MaxInt32 && c.Rate >= 0 && c.Rate <= math.MaxInt32 {
			return c, nil
		}
	}
	return SearchCursor{}, errors.New("invalid --cursor, use next_cursor from search-all")
}

func searchDate(s string) (int, error) {
	if s == "" {
		return 0, nil
	}
	if len(s) <= 32 {
		if n, err := strconv.ParseInt(s, 10, 32); err == nil && n > 0 {
			return int(n), nil
		}
		for _, layout := range []string{time.DateOnly, time.RFC3339} {
			if t, err := time.Parse(layout, s); err == nil && t.Nanosecond() == 0 && t.Unix() > 0 && t.Unix() <= math.MaxInt32 {
				return int(t.Unix()), nil
			}
		}
	}
	return 0, errors.New("use a date from Unix second 1 through 2147483647 (seconds, YYYY-MM-DD or RFC3339)")
}

func (r Request) validateSearch() error {
	if r.Filter != "" && !slices.Contains(strings.Fields(SearchFilters), r.Filter) {
		return errors.New("invalid --filter, choose one of " + SearchFilters)
	}
	if !utf8.ValidString(r.Query) || strings.ContainsRune(r.Query, 0) || (r.Query != "" && strings.TrimSpace(r.Query) == "") {
		return errors.New("provide a non-empty, valid --query")
	}
	if r.Query == "" && r.Filter == "" && (r.Op == "search-all" || r.From == "") {
		return errors.New("provide --query or --filter, or --from for a single chat")
	}
	minDate, err := searchDate(r.MinDate)
	if err != nil {
		return fmt.Errorf("--min-date: %w", err)
	}
	maxDate, err := searchDate(r.MaxDate)
	if err != nil {
		return fmt.Errorf("--max-date: %w", err)
	}
	if maxDate != 0 && minDate >= maxDate {
		return errors.New("--min-date must precede --max-date")
	}
	if r.After != 0 || r.Offset != 0 || r.Message != 0 {
		return errors.New("use --before for search or --cursor for search-all")
	}
	if r.Op == "search" {
		if r.Cursor != "" || r.Archived {
			return errors.New("--cursor and --archived require search-all")
		}
		return nil
	}
	if r.Topic != 0 || r.Before != 0 {
		return errors.New("--topic and --before require a single chat")
	}
	switch r.SearchType {
	case "", "users", "groups", "channels":
	default:
		return errors.New("--search-type must be users, groups or channels")
	}
	_, err = parseSearchCursor(r.Cursor)
	return err
}

func (r Request) messageQuery(from Peer) MessageQuery {
	minDate, _ := searchDate(r.MinDate)
	maxDate, _ := searchDate(r.MaxDate)
	return MessageQuery{Query: r.Query, Filter: r.Filter, MinDate: minDate, MaxDate: maxDate,
		From: from, Before: r.Before, After: r.After, Topic: r.Topic, Limit: r.Limit}
}

func (res *Result) searchAll(ctx context.Context, api API, r Request, step func(string)) error {
	var from Peer
	var err error
	if r.From != "" {
		step("resolve sender")
		if from, err = api.Resolve(ctx, r.From); err != nil {
			return err
		}
	}
	step(r.Op)
	cursor, _ := parseSearchCursor(r.Cursor)
	res.Messages, res.NextCursor, err = api.SearchAll(ctx, GlobalSearchQuery{
		MessageQuery: r.messageQuery(from), Type: r.SearchType, Archived: r.Archived, Folder: r.Folder, Cursor: cursor,
	})
	return err
}
