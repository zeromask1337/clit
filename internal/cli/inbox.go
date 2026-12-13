package cli

import (
	"clit/internal/runner"
	"github.com/spf13/pflag"
)

func inboxFlags(f *pflag.FlagSet, r *runner.Request) {
	f.IntVar(&r.Folder, "folder", 0, "Custom folder ID from folder list")
	f.StringVar(&r.FolderTypes, "folder-types", "", "Set chat types (contacts,non-contacts,groups,channels,bots) or none to clear")
	f.StringVar(&r.FolderSkip, "folder-skip", "", "Set exclusions for automatic matches (muted,read,archived) or none to clear")
	f.StringVar(&r.FolderInclude, "folder-include", "", "Always include these comma-separated chats")
	f.StringVar(&r.FolderExclude, "folder-exclude", "", "Always exclude these comma-separated chats")
	f.StringVar(&r.FolderRemove, "folder-remove", "", "Remove explicit rules for these comma-separated chats")
	f.StringVar(&r.Filter, "filter", "", "Message type ("+runner.SearchFilters+")")
	f.StringVar(&r.MinDate, "min-date", "", "After this time, exclusive (Unix seconds, UTC YYYY-MM-DD or RFC3339)")
	f.StringVar(&r.MaxDate, "max-date", "", "Before this time, exclusive (Unix seconds, UTC YYYY-MM-DD or RFC3339)")
	f.StringVar(&r.SearchType, "search-type", "", "Search only users, groups or channels")
}
