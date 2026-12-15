package runner

import (
	"errors"
	"math"
	"path/filepath"
	"strings"
)

// ArchiveQuery is internal to the local socket. Stats-only reads never
// request post bodies, and transfers are pinned to an observed media ID.
type ArchiveQuery struct {
	Content bool
	After   int
	IDs     []int
	MediaID int64
	Size    int64
	Offset  int64
}

// Range requests must start on a gotd part boundary (512 KiB). Bound the
// socket response and return control to the scheduler between ranges.
const ArchivePartSize = 2 << 20

type ArchivePage struct {
	Posts   []ArchivePost
	Deleted []int
	Oldest  int // includes service messages for history pagination
	Newest  int
}

type ArchivePost struct {
	ID, Date                             int
	GroupedID                            int64
	Views, Forwards, Reactions, Comments *int
	ReactionCounts                       map[string]int
	Content                              *PostContent `json:",omitempty"`
}

type PostContent struct {
	Text         string
	Links        []string
	EditedAt     int
	Media        *Media
	MediaID      int64
	Downloadable bool
}

func (r Request) validateArchive() error {
	q := r.Archive
	if q == nil || !ValidChannelTarget(r.Target) || !strings.HasPrefix(r.Target, "-") ||
		r.After != 0 || r.Confirm || r.Remove || r.Title != "" || r.ChannelsOptions != (ChannelsOptions{Archive: q}) {
		return errors.New("expected a signed channel ID and archive options")
	}
	switch r.Op {
	case "stats posts":
		if r.Message != 0 || r.Output != "" || q.MediaID != 0 || q.Size != 0 || q.Offset != 0 || len(q.IDs) > 100 ||
			q.After < 0 || q.After > math.MaxInt32 || q.After != 0 && r.Before != 0 ||
			len(q.IDs) > 0 && (r.Before != 0 || q.After != 0) {
			return errors.New("invalid archive page")
		}
		for _, id := range q.IDs {
			if id <= 0 || id > math.MaxInt32 {
				return errors.New("invalid archive post ID")
			}
		}
	case "stats media", "stats part":
		if r.Message <= 0 || q.MediaID == 0 || q.Content || len(q.IDs) > 0 || r.Before != 0 || q.After != 0 {
			return errors.New("invalid archive download")
		}
		if r.Op == "stats media" {
			if !filepath.IsAbs(r.Output) || q.Size != 0 || q.Offset != 0 {
				return errors.New("invalid archive output")
			}
		} else if r.Output != "" || q.Size <= 0 || q.Offset < 0 || q.Offset >= q.Size || q.Offset%ArchivePartSize != 0 {
			return errors.New("invalid archive range")
		}
	default:
		return errors.New("unexpected archive options")
	}
	return nil
}
