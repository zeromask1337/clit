package runner

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// InboxOptions travels over IPC unchanged. Empty folder settings on an update
// mean "keep", while an explicit "none" clears the corresponding rules.
type InboxOptions struct {
	Folder                                                              int
	FolderTypes, FolderSkip, FolderInclude, FolderExclude, FolderRemove string
	Filter, MinDate, MaxDate, SearchType                                string
}

type InboxResult struct {
	Folders []Folder `json:"folders,omitzero"`
	Folder  *Folder  `json:"folder,omitempty"`
}

type Folder struct {
	ID       int      `json:"id"`
	Title    string   `json:"title"`
	Shared   bool     `json:"shared,omitempty"`
	Emoticon string   `json:"emoticon,omitempty"`
	Color    *int     `json:"color,omitempty"`
	Types    []string `json:"types,omitempty"`
	Skip     []string `json:"skip,omitempty"`
	Pinned   []int64  `json:"pinned,omitempty"`
	Include  []int64  `json:"include,omitempty"`
	Exclude  []int64  `json:"exclude,omitempty"`
}

type FolderEdit struct {
	Title                    string
	Types, Skip              []string
	Include, Exclude, Remove []Peer
}

type InboxAPI interface {
	ListFolders(context.Context) ([]Folder, error)
	// SaveFolder allocates a new ID only for a create (id == 0).
	SaveFolder(ctx context.Context, id int, edit FolderEdit) (Folder, error)
	DeleteFolder(ctx context.Context, id int) (Folder, error)
	PinChat(ctx context.Context, peer Peer, pinned bool) error
}

func (r Request) hasFolderEdits() bool {
	return r.FolderTypes != "" || r.FolderSkip != "" || r.FolderInclude != "" ||
		r.FolderExclude != "" || r.FolderRemove != ""
}

func (r Request) validateInbox() error {
	if r.Folder != 0 {
		switch r.Op {
		case "folder update", "folder delete", "dialogs", "search-all":
			if r.Folder < 2 || r.Folder > math.MaxInt32 {
				return errors.New("use a custom --folder ID from folder list")
			}
		default:
			return errors.New("unexpected --folder")
		}
	}
	if r.hasFolderEdits() && r.Op != "folder create" && r.Op != "folder update" {
		return errors.New("folder settings require folder create or folder update")
	}
	if r.SearchType != "" && r.Op != "search-all" {
		return errors.New("--search-type requires search-all")
	}
	if (r.Filter != "" || r.MinDate != "" || r.MaxDate != "") && r.Op != "search" && r.Op != "search-all" {
		return errors.New("message filters and dates require search or search-all")
	}
	return nil
}

func (r Request) validateInboxAction() error {
	if r.Message != 0 || r.Topic != 0 || r.ReplyTo != 0 || r.Before != 0 || r.After != 0 || r.Offset != 0 ||
		r.From != "" || r.To != "" || r.User != "" || r.Query != "" || r.Cursor != "" || r.Unread || r.Archived ||
		r.File != "" || r.Output != "" || r.Text != "" || r.Silent || r.NoPreview || r.Remove || r.Revoke ||
		r.Emoji != "" || r.Group != "" || r.Payload != "" || r.Button != "" || r.Expect != "" || r.NoWait || r.Fresh ||
		(r.Confirm && r.Op != "folder delete") || (r.Title != "" && r.Op != "folder create" && r.Op != "folder update") {
		return errors.New("unexpected options for inbox operation")
	}
	if r.Op == "chat pin" || r.Op == "chat unpin" {
		if !validPeer(r.Target) {
			return errors.New("expected me, a username or signed chat ID")
		}
		return nil
	}
	if r.Target != "" {
		return errors.New("folder commands take no positional target")
	}
	if (r.Op == "folder update" || r.Op == "folder delete") && r.Folder == 0 {
		return errors.New("provide a custom --folder ID")
	}
	switch r.Op {
	case "folder delete":
		if !r.Confirm && !r.DryRun {
			return errors.New("folder delete requires --confirm to execute")
		}
	case "folder create", "folder update":
		if r.Op == "folder create" {
			if r.FolderRemove != "" {
				return errors.New("--folder-remove requires folder update")
			}
			if r.FolderInclude == "" && (r.FolderTypes == "" || r.FolderTypes == "none") {
				return errors.New("folder create requires --folder-types or --folder-include")
			}
		} else if !r.hasFolderEdits() && r.Title == "" {
			return errors.New("provide at least one folder change")
		}
		if r.Op == "folder create" || r.Title != "" {
			if len(r.Title) > 48 || !utf8.ValidString(r.Title) || strings.TrimSpace(r.Title) == "" ||
				utf8.RuneCountInString(r.Title) > 12 || strings.IndexFunc(r.Title, unicode.IsControl) >= 0 {
				return errors.New("folder title must be 1–12 characters without control characters")
			}
		}
		if !validFolderRules(r.FolderTypes, "contacts", "non-contacts", "groups", "channels", "bots") {
			return errors.New("invalid or duplicate --folder-types value")
		}
		if !validFolderRules(r.FolderSkip, "muted", "read", "archived") {
			return errors.New("invalid or duplicate --folder-skip value")
		}
		seen := map[string]bool{}
		for _, raw := range []string{r.FolderInclude, r.FolderExclude, r.FolderRemove} {
			if len(raw) > 3400 {
				return errors.New("folder chat list too long")
			}
			for _, name := range folderCSV(raw) {
				key := strings.ToLower(strings.TrimPrefix(name, "@"))
				if !validPeer(name) || seen[key] || len(seen) == 100 {
					return errors.New("provide at most 100 distinct valid chats across folder options")
				}
				seen[key] = true
			}
		}
	}
	return nil
}

func folderCSV(raw string) []string {
	if raw == "" {
		return nil
	}
	return strings.Split(raw, ",")
}

func folderRules(raw string) []string {
	if raw == "none" {
		return []string{}
	}
	return folderCSV(raw)
}

func validFolderRules(raw string, allowed ...string) bool {
	if len(raw) > 64 {
		return false
	}
	values := folderRules(raw)
	for i, value := range values {
		if !slices.Contains(allowed, value) || slices.Contains(values[:i], value) {
			return false
		}
	}
	return true
}

func (res *Result) inbox(ctx context.Context, api API, r Request, step func(string)) error {
	var err error
	var folder Folder
	switch r.Op {
	case "chat pin", "chat unpin":
		step("resolve")
		p, err := api.Resolve(ctx, r.Target)
		if err != nil {
			return err
		}
		res.Chat = p.ID
		if err := ctx.Err(); err != nil {
			return err
		}
		step(r.Op)
		return api.PinChat(ctx, p, r.Op == "chat pin")
	case "folder list":
		step(r.Op)
		res.Folders, err = api.ListFolders(ctx)
		return err
	case "folder delete":
		step(r.Op)
		folder, err = api.DeleteFolder(ctx, r.Folder)
	case "folder create", "folder update":
		edit := FolderEdit{Title: r.Title, Types: folderRules(r.FolderTypes), Skip: folderRules(r.FolderSkip)}
		seen := map[int64]bool{}
		for _, group := range []struct {
			raw string
			dst *[]Peer
		}{{r.FolderInclude, &edit.Include}, {r.FolderExclude, &edit.Exclude}, {r.FolderRemove, &edit.Remove}} {
			for _, name := range folderCSV(group.raw) {
				step("resolve folder chat")
				p, err := api.Resolve(ctx, name)
				if err != nil {
					return errors.New("could not resolve folder chat")
				}
				if p.ID == 0 || seen[p.ID] {
					return errors.New("folder changes must refer to distinct chats")
				}
				seen[p.ID] = true
				*group.dst = append(*group.dst, p)
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		step(r.Op)
		folder, err = api.SaveFolder(ctx, r.Folder, edit)
	}
	if err == nil {
		res.Folder = &folder
	}
	return err
}

func (r Request) inboxPreview() string {
	var s strings.Builder
	switch r.Op {
	case "folder create", "folder update", "folder delete":
		if r.Folder != 0 {
			fmt.Fprintf(&s, " %d", r.Folder)
		}
		if r.Op == "folder update" && r.Title != "" {
			s.WriteString(" rename")
		}
		if r.FolderTypes != "" {
			s.WriteString(" types " + r.FolderTypes)
		}
		if r.FolderSkip != "" {
			s.WriteString(" skip " + r.FolderSkip)
		}
		for _, change := range []struct{ action, raw string }{
			{"include", r.FolderInclude}, {"exclude", r.FolderExclude}, {"clear rules for", r.FolderRemove},
		} {
			if change.raw != "" {
				fmt.Fprintf(&s, " %s %d", change.action, strings.Count(change.raw, ",")+1)
			}
		}
		return s.String()
	}
	if r.Folder != 0 {
		fmt.Fprintf(&s, " folder %d", r.Folder)
	}
	if r.Filter != "" {
		s.WriteString(" filter " + r.Filter)
	}
	if r.SearchType != "" {
		s.WriteString(" in " + r.SearchType)
	}
	if r.MinDate != "" {
		s.WriteString(" after " + r.MinDate)
	}
	if r.MaxDate != "" {
		s.WriteString(" before " + r.MaxDate)
	}
	return s.String()
}
