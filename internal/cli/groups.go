package cli

import (
	"clit/internal/runner"
	"github.com/spf13/pflag"
)

const (
	groupAdminGrantHelp = "Replace a member's admin rights, requires --confirm. Supergroup rights include " + runner.GroupAdminRights + ". Use basic_admin alone for full basic group admin access"
	groupRestrictHelp   = "Replace a supergroup member's denied permissions, requires --confirm. Choose from " + runner.GroupRestrictions
)

func groupFlags(f *pflag.FlagSet, r *runner.Request) {
	f.StringVar(&r.GroupFilter, "group-filter", "", "Choose recent (default), admins, bots, banned or restricted")
	f.StringVar(&r.Rights, "rights", "", "Explicit comma-separated permission names without spaces, duplicates or wildcards")
	f.IntVar(&r.Until, "until", 0, "Expiry in Unix seconds. Bans and restrictions last over 30s plus timeout and up to 365 days, or indefinitely if omitted")
	f.StringVar(&r.InviteLink, "invite-link", "", "Private Telegram invite URL")
	f.IntVar(&r.InviteLimit, "invite-limit", 0, "Maximum uses of the invitation (1–99999), incompatible with approval on")
	f.StringVar(&r.InviteApproval, "invite-approval", "", "Require admin approval to join (on or off)")
	f.BoolVar(&r.InviteRevoked, "invite-revoked", false, "List revoked links instead of active links")
}
