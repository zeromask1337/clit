package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/pflag"
)

// The parser, human help and offline command catalog share this list.
type command struct {
	name, target, required, optional, description string
}

type section struct {
	title, effect string
	list          []command
}

var sections = []section{
	{"Session", "local", []command{
		{"login", "", "", "phone test-app", "Sign in interactively by QR or phone"},
		{"status", "", "", "", "Show local profile and daemon state"},
		{"daemon start", "", "", "", "Connect the profile"},
		{"daemon stop", "", "", "", "Disconnect and keep the login"},
		{"daemon run", "", "", "", "Serve in the foreground"},
		{"commands", "", "", "", "Print this command catalog as JSON"},
	}},
	{"Discover and read", "read", []command{
		{"me", "", "", "", "Show the signed-in user"},
		{"resolve", "CHAT", "", "", "Look up a chat and its signed ID"},
		{"dialogs", "", "", "query unread archived folder cursor limit", "List chats with unread counts and a page cursor"},
		{"contacts", "", "", "query offset limit", "List saved contacts without phone numbers"},
		{"find", "", "query", "limit", "Search Telegram for users and public chats"},
		{"members", "CHAT", "", "query offset limit", "List visible participants"},
		{"topics", "CHAT", "", "query cursor limit", "List forum topics with a page cursor"},
		{"history", "CHAT", "", "before after topic limit", "Read a page of messages, newest first"},
		{"get", "CHAT", "message", "", "Fetch one message"},
		{"search", "CHAT", "", "query filter min-date max-date from topic before limit", "Search one chat by text, message type or sender"},
		{"search-all", "", "", "query filter min-date max-date from search-type archived folder cursor limit", "Search across chats by text or message type, filtering sender and custom folder per page"},
		{"wait", "CHAT", "", "from expect topic after", "Wait for one incoming message"},
		{"watch", "CHAT", "", "from expect topic after limit changes", "Stream incoming messages and edits as JSON Lines until interrupted or limited. Timeout covers setup"},
		{"invite check", "LINK", "", "", "Preview a private invitation"},
	}},
	{"Files", "local-write", []command{
		{"download", "CHAT", "message output", "", "Save a photo or document to a new file"},
	}},
	{"Messages", "write", []command{
		{"send", "CHAT", "", "text stdin file format schedule reply-to topic silent no-preview", "Send or schedule text or a file with an optional caption"},
		{"reply", "CHAT", "message", "text stdin file format schedule topic silent no-preview", "Send or schedule a reply with text or a file"},
		{"edit", "CHAT", "message", "text stdin format no-preview", "Replace text or a caption"},
		{"forward", "CHAT", "message to", "topic silent", "Forward one message to another chat"},
		{"react", "CHAT", "message", "emoji remove", "Set an emoji or remove your reactions"},
		{"pin", "CHAT", "message", "silent", "Pin a message"},
		{"unpin", "CHAT", "message", "", "Unpin one message"},
		{"delete", "CHAT", "message", "revoke confirm", "Delete one message, requires --confirm to execute"},
	}},
	{"Chats", "write", []command{
		{"read", "CHAT", "", "message", "Mark read through a message or the latest one"},
		{"unread", "CHAT", "", "", "Mark a dialog unread"},
		{"mute", "CHAT", "", "", "Mute notifications"},
		{"unmute", "CHAT", "", "", "Enable notifications"},
		{"archive", "CHAT", "", "", "Move a dialog to the archive"},
		{"unarchive", "CHAT", "", "", "Move a dialog out of the archive"},
		{"join", "CHAT", "", "", "Join a public channel or supergroup"},
		{"invite join", "LINK", "", "", "Join or request access by private invitation"},
		{"leave", "CHAT", "", "confirm", "Leave a group or channel, requires --confirm to execute"},
		{"group create", "", "title user", "", "Create a private basic group with one other user"},
		{"group add", "CHAT", "user", "", "Invite a user to a group"},
	}},
	{"Bot tests", "write", []command{
		{"test start", "BOT", "", "payload expect no-wait", "Start a bot privately"},
		{"test startgroup", "BOT", "group", "payload fresh expect no-wait", "Add and verify a bot, optionally start it"},
		{"test send", "BOT", "text", "group topic expect no-wait", "Send and check a bot reply"},
		{"test press", "BOT", "message button", "group topic expect no-wait", "Press a callback and check the response"},
	}},
	{"Forums", "write", []command{
		{"forum enable", "CHAT", "", "", "Enable topics in a supergroup"},
		{"forum disable", "CHAT", "", "confirm", "Disable topics for the supergroup, requires --confirm to execute"},
		{"topic create", "CHAT", "title", "topic-color topic-icon", "Create a topic and return its ID"},
		{"topic edit", "CHAT", "topic", "title topic-icon", "Change a topic title or custom icon"},
		{"topic close", "CHAT", "topic", "", "Close a topic to new messages"},
		{"topic reopen", "CHAT", "topic", "", "Reopen a closed topic"},
		{"topic pin", "CHAT", "topic", "", "Pin a topic in the forum list"},
		{"topic unpin", "CHAT", "topic", "", "Unpin a topic from the forum list"},
		{"topic hide", "CHAT", "topic", "", "Hide General (--topic 1)"},
		{"topic unhide", "CHAT", "topic", "", "Show General (--topic 1)"},
		{"topic delete", "CHAT", "topic", "confirm", "Delete a topic and its history for everyone, requires --confirm to execute"},
	}},
	{"Stories", "read", []command{
		{"story list", "CHAT", "", "cursor limit", "List active stories, newest first"},
		{"story get", "CHAT", "story-id", "", "Inspect a story without marking it read"},
		{"story pinned", "CHAT", "", "cursor limit", "List stories pinned on a profile"},
		{"story archive", "", "", "cursor limit", "List your own archived stories"},
	}},
	{"Manage stories", "write", []command{
		{"story read", "CHAT", "story-id", "", "Mark stories read through this ID"},
		{"story hide", "CHAT", "", "", "Hide this peer's stories from your main story bar"},
		{"story unhide", "CHAT", "", "", "Restore this peer's stories to your main story bar"},
		{"story delete", "", "story-id", "confirm", "Delete one of your own stories, requires --confirm to execute"},
	}},
	{"Calls", "read", []command{
		{"call history", "", "", "call-missed before limit", "List private call records from service messages"},
		{"call info", "CHAT", "", "", "Inspect the current or scheduled group call"},
		{"call participants", "CHAT", "call-id", "cursor limit", "List visible participants in the selected group call"},
	}},
	{"Scheduled call reminders", "write", []command{
		{"call subscribe", "CHAT", "call-id", "", "Notify me when the scheduled call starts"},
		{"call unsubscribe", "CHAT", "call-id", "", "Turn off my scheduled call reminder"},
	}},
	{"Telegram Stars", "read", []command{
		{"stars balance", "", "", "", "Show your Telegram Stars balance"},
		{"stars history", "", "", "stars-direction cursor limit", "List your Telegram Stars transactions"},
	}},
	{"Secret chats", "read", []command{
		{"secret requests", "", "", "limit", "List incoming request metadata observed by this running daemon"},
	}},
	{"Channel information", "read", []command{
		{"channel inspect", "CHAT", "", "", "Show channel or supergroup details and available counts"},
		{"channel stats", "CHAT", "", "", "Get channel or supergroup statistics for the reporting period"},
	}},
	{"Statistics archive", "local-write", []command{
		{"stats collect", "CHAT", "", "db", "Poll one channel once using its configured archive mode, or stats only if untracked"},
		{"stats serve", "[CHAT]", "", "db interval backfill", "Poll tracked channels or only CHAT. Optionally backfill one tracked channel between polls. Streams JSON Lines"},
	}},
	{"Local statistics tools", "local", []command{
		{"stats backfill", "CHAT", "", "db interval timeout debug dry-run", "Finish one tracked channel's history and pending downloads, polling statistics independently. Streams JSON Lines"},
		{"stats track", "CHAT", "", "archive db timeout dry-run", "Resolve a broadcast channel and add its signed ID to the local tracking list"},
		{"stats update", "CHAT", "archive", "db dry-run", "Change one tracked channel's archive mode and keep saved data"},
		{"stats untrack", "CHAT", "", "db dry-run", "Stop tracking a channel and keep its archive"},
		{"stats list", "", "", "db dry-run", "List tracked channels and their archive modes offline"},
		{"stats status", "", "", "db", "Show saved coverage by chat and source without connecting to Telegram"},
		{"stats import-tgstat", "CHAT", "", "db start-date end-date metric file timeout dry-run", "Import daily TGStat data using @username, both dates and TGSTAT_TOKEN, or a signed ID and --file with a saved JSON response"},
	}},
	{"Channels and supergroups", "write", []command{
		{"channel create", "", "title", "channel-about", "Create a private broadcast channel"},
		{"supergroup create", "", "title", "channel-about", "Create a private supergroup"},
		{"channel title", "CHAT", "title", "", "Change the title of a channel or supergroup"},
		{"channel about", "CHAT", "", "channel-about remove confirm", "Set a description with --channel-about or clear it with --remove --confirm"},
		{"channel username", "CHAT", "", "channel-username remove confirm", "Set a public username with --channel-username or clear it with --remove, requires --confirm to execute"},
		{"channel signatures", "CHAT", "channel-signatures", "confirm", "Set broadcast post signatures, requires --confirm to execute"},
	}},
	{"Group membership", "read", []command{
		{"group member", "CHAT", "user", "", "Inspect one user's membership, role and permissions, including --user me"},
		{"group members", "CHAT", "", "group-filter query offset limit", "List group members, admins, bots, bans or restrictions"},
	}},
	{"Group moderation", "write", []command{
		{"group remove", "CHAT", "user", "confirm", "Remove a basic group member without deleting history, requires --confirm"},
		{"group ban", "CHAT", "user", "until confirm", "Ban a user from a supergroup, requires --confirm"},
		{"group unban", "CHAT", "user", "confirm", "Lift a supergroup ban without adding the user, requires --confirm"},
		{"group restrict", "CHAT", "user rights", "until confirm", groupRestrictHelp},
		{"group unrestrict", "CHAT", "user", "confirm", "Clear individual restrictions on a supergroup member, requires --confirm"},
		{"group admin grant", "CHAT", "user rights", "confirm", groupAdminGrantHelp},
		{"group admin revoke", "CHAT", "user", "confirm", "Remove admin rights from one user, requires --confirm"},
	}},
	{"Invitations and join requests", "read", []command{
		{"invite list", "CHAT", "", "invite-revoked cursor limit", "List your exported links, including private URLs"},
		{"invite requests", "CHAT", "", "invite-link query cursor limit", "List pending requests, optionally by link or search text"},
	}},
	{"Manage invitations", "write", []command{
		{"invite create", "CHAT", "", "title until invite-limit invite-approval confirm", "Create a new private link, requires --confirm"},
		{"invite edit", "CHAT", "invite-link", "title until invite-limit invite-approval confirm", "Update the specified link settings, requires --confirm"},
		{"invite revoke", "CHAT", "invite-link", "confirm", "Revoke a link, Telegram may replace a permanent link, requires --confirm"},
		{"invite approve", "CHAT", "user", "confirm", "Approve one pending join request, requires --confirm"},
		{"invite decline", "CHAT", "user", "confirm", "Dismiss one pending join request, requires --confirm"},
	}},
	{"Chat folders", "read", []command{
		{"folder list", "", "", "", "List custom chat folders, their rules and signed chat IDs"},
	}},
	{"Organize chats", "write", []command{
		{"folder create", "", "title", "folder-types folder-skip folder-include folder-exclude", "Create a folder with chat types or explicit chats"},
		{"folder update", "", "folder", "title folder-types folder-skip folder-include folder-exclude folder-remove", "Change only the specified folder settings or memberships"},
		{"folder delete", "", "folder", "confirm", "Delete a custom folder, requires --confirm to execute"},
		{"chat pin", "CHAT", "", "", "Pin a chat in its dialog list"},
		{"chat unpin", "CHAT", "", "", "Unpin a chat from its dialog list"},
	}},
	{"Scheduled messages and drafts", "read", []command{
		{"scheduled list", "CHAT", "", "limit", "List queued messages and their scheduled IDs"},
		{"draft get", "CHAT", "", "", "Read the chat draft"},
	}},
	{"Manage scheduled messages and drafts", "write", []command{
		{"scheduled send-now", "CHAT", "message", "", "Immediately send a queued message by scheduled ID"},
		{"scheduled cancel", "CHAT", "message", "confirm", "Cancel a queued message by scheduled ID, requires --confirm to execute"},
		{"draft set", "CHAT", "", "text stdin format no-preview", "Replace the chat draft with --text or --stdin"},
		{"draft clear", "CHAT", "", "confirm", "Clear the chat draft, requires --confirm to execute"},
	}},
	{"Bulk messages", "write", []command{
		{"bulk forward", "CHAT", "messages to", "topic silent", "Forward specific messages in order to another chat"},
		{"bulk delete", "CHAT", "messages", "revoke confirm", "Delete specific messages, requires --confirm to execute"},
	}},
	{"Media", "write", []command{
		{"media photo", "CHAT", "file", "text stdin reply-to topic silent media-spoiler", "Send a JPEG or PNG as a photo"},
		{"media voice", "CHAT", "file", "text stdin reply-to topic silent", "Send an Ogg Opus recording as a voice note"},
		{"media album", "CHAT", "file", "text stdin reply-to topic silent media-spoiler", "Send 2–10 photos as one album, repeating --file in order"},
	}},
	{"Polls", "write", []command{
		{"poll create", "CHAT", "poll-answer", "text stdin poll-multiple poll-public reply-to topic silent", "Ask a question with --text or --stdin and repeat --poll-answer for each answer"},
		{"poll vote", "CHAT", "message poll-choice", "topic", "Vote by answer number from poll results, starting at 1"},
		{"poll stop", "CHAT", "message", "topic confirm", "Permanently close a poll, requires --confirm to execute"},
	}},
	{"Poll results", "read", []command{
		{"poll results", "CHAT", "message", "topic", "Show numbered answers and visible vote counts"},
	}},
	{"Account and privacy", "read", []command{
		{"account show", "", "", "", "Show the signed-in user's name, username and bio"},
		{"account blocked", "", "", "offset limit", "List blocked users and bots on the main blocklist"},
		{"privacy get", "", "privacy-key", "", "Inspect a privacy setting and its ordered exceptions"},
	}},
	{"Account changes", "write", []command{
		{"account update", "", "", "account-first-name account-last-name account-clear-last-name about account-clear-about confirm", "Change only the specified name or bio fields, requires --confirm to execute"},
		{"account username", "", "", "username remove confirm", "Set or release the public username, requires --confirm to execute"},
		{"account block", "USER", "", "confirm", "Block another user or bot by username or ID, requires --confirm to execute"},
		{"account unblock", "USER", "", "confirm", "Unblock another user or bot by username or ID, requires --confirm to execute"},
		{"privacy set", "", "privacy-key privacy-rule", "confirm", "Replace all rules for one setting, including exceptions, requires --confirm to execute"},
		{"logout", "", "", "confirm", "Sign out this profile, stop its daemon and remove its saved login, requires --confirm to execute"},
	}},
}

// Select the longest command path from the same catalog used for help.
// A positional target following the command is never part of its name.
func lookupCommand(args []string) (command, string, int) {
	var match command
	var effect string
	var consumed int
	for _, s := range sections {
		for _, c := range s.list {
			words := strings.Count(c.name, " ") + 1
			if words > consumed && words <= len(args) && strings.Join(args[:words], " ") == c.name {
				match, effect, consumed = c, s.effect, words
			}
		}
	}
	return match, effect, consumed
}

func (c command) flags(effect string) string {
	flags := c.required + " " + c.optional + " profile"
	if effect != "local" {
		flags += " dry-run debug timeout"
	}
	if c.target == "CHAT" || c.target == "[CHAT]" {
		flags += " chat"
	}
	return flags
}

func (c command) usage(f *pflag.FlagSet) string {
	parts := []string{"clit", c.name}
	if c.target != "" {
		parts = append(parts, c.target)
	}
	for _, name := range strings.Fields(c.required + " " + c.optional) {
		flag := "--" + name
		switch name {
		case "limit", "offset", "poll-choice":
			flag += " N"
		case "message", "before", "after", "topic", "reply-to", "folder":
			flag += " ID"
		case "to", "group", "backfill":
			flag += " CHAT"
		case "from":
			flag += " PEER"
		case "file", "output", "db":
			flag += " PATH"
		case "interval":
			flag += " DURATION"
		case "archive":
			flag += " MODE"
		case "start-date", "end-date":
			flag += " YYYY-MM-DD"
		case "query", "expect", "poll-answer":
			flag += " TEXT"
		default:
			if f.Lookup(name).Value.Type() != "bool" {
				flag += " " + strings.ToUpper(name)
			}
		}
		if !oneOf(name, c.required) {
			flag = "[" + flag + "]"
		}
		parts = append(parts, flag)
	}
	return strings.Join(parts, " ")
}

func printHelp(w io.Writer, f *pflag.FlagSet, commandName string) {
	fmt.Fprintln(w, "clit — control Telegram as a signed-in user from a terminal or agent")
	for _, s := range sections {
		if commandName == "" {
			fmt.Fprintf(w, "\n%s\n", s.title)
		}
		for _, c := range s.list {
			if commandName == "" {
				fmt.Fprintln(w, "  "+c.usage(f))
			} else if c.name == commandName || strings.HasPrefix(c.name, commandName+" ") {
				fmt.Fprintf(w, "\n  %s\n  %s\n", c.usage(f), c.description)
				for _, name := range strings.Fields(c.flags(s.effect)) {
					fmt.Fprintf(w, "  --%-12s %s\n", name, f.Lookup(name).Usage)
				}
			}
		}
	}
	fmt.Fprint(w, `
CHAT is @username, a signed ID, or me for Saved Messages. Negative IDs also
work as --chat=-100… or after --. BOT accepts @username or a user ID.
Starts also accept t.me links. Only bot tests wait for a reply automatically.

Use --profile NAME to select an account (CLIT_PROFILE or default).
Data commands print one JSON result. Watch, stats serve and stats backfill stream JSON Lines. Use --dry-run
(offline), --timeout 10s (up to 5m) and --debug. Run clit COMMAND --help for details.

  clit dialogs --unread --limit 5
  clit send me --text "Remember this" --dry-run
  clit reply --chat=-12345 --message 42 --text "On it" --dry-run
`)
}

func catalog(f *pflag.FlagSet) any {
	type entry struct {
		Name        string   `json:"name"`
		Target      string   `json:"target,omitempty"`
		Effect      string   `json:"effect"`
		Description string   `json:"description"`
		Usage       string   `json:"usage"`
		Flags       []string `json:"flags"`
		Required    []string `json:"required,omitempty"`
	}
	var commands []entry
	for _, s := range sections {
		for _, c := range s.list {
			commands = append(commands, entry{c.name, c.target, s.effect, c.description, c.usage(f), strings.Fields(c.flags(s.effect)), strings.Fields(c.required)})
		}
	}
	flags := map[string]any{}
	f.VisitAll(func(v *pflag.Flag) {
		if v.Name != "help" && v.Name != "version" {
			flags[v.Name] = map[string]string{"type": v.Value.Type(), "description": v.Usage}
		}
	})
	return map[string]any{"ok": true, "version": version, "commands": commands, "flags": flags}
}
