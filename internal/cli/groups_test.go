package cli

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestGroupCommandPathsAndHelp(t *testing.T) {
	opt, err := parse(strings.Fields("group --rights delete_messages,pin_messages admin grant --user 42 -1000000000090 --confirm"))
	if err != nil || opt.request.Op != "group admin grant" || opt.request.Target != "-1000000000090" || !opt.request.Confirm {
		t.Fatal(opt.request, err)
	}
	opt, err = parse(strings.Fields("invite edit @Forum --invite-link t.me/+secret --invite-approval off --confirm"))
	if err != nil || opt.request.Op != "invite edit" || opt.request.InviteApproval != "off" {
		t.Fatal(opt.request.Op, err)
	}
	var out bytes.Buffer
	if Run(t.Context(), strings.Fields("group admin grant --help"), &out) != 0 ||
		!strings.Contains(out.String(), "delete_messages") || !strings.Contains(out.String(), "--confirm") ||
		strings.Contains(out.String(), "group admin revoke") {
		t.Fatal(&out)
	}
}

func TestGroupFlagSafety(t *testing.T) {
	t.Setenv("CLIT_HOME", t.TempDir())
	for _, args := range []string{
		"group admin grant @Forum --user @Alice --confirm",
		"group admin grant @Forum --user @Alice --rights all --dry-run",
		"group admin grant @Forum --user @Alice --rights ban_users --rights add_admins --dry-run",
		"group admin revoke @Forum --user @Alice --rights ban_users --confirm",
		"group restrict @Forum --user @Alice --rights view_messages --confirm",
		"group ban @Forum --user @Alice --until 0 --confirm",
		"group unban @Forum --user @Alice --confirm=false",
		"group members @Forum --group-filter bots --query name",
		"invite revoke @Forum --invite-link t.me/+secret",
		"invite revoke @Forum --invite-link --dry-run",
		"invite edit @Forum --invite-link t.me/+secret --confirm",
		"invite approve @Forum --invite-link t.me/+secret --user @Alice --confirm",
		"invite create @Forum --invite-limit 0 --confirm",
		"invite create @Forum --invite-limit 4 --invite-approval on --dry-run",
		"invite requests @Forum --invite-link t.me/+secret --query name",
		"invite list @Forum --cursor 11:https://other.example/+secret",
		"invite edit @Forum --invite-link https://other.example/+secret --title secret --dry-run",
	} {
		t.Run(args, func(t *testing.T) {
			var out bytes.Buffer
			if code := Run(t.Context(), strings.Fields(args), &out); code != 2 || !json.Valid(out.Bytes()) || strings.Contains(out.String(), "secret") {
				t.Fatalf("exit %d, %s", code, &out)
			}
		})
	}
}
