package cli

import (
	"bytes"
	"strings"
	"testing"
)

func TestChannelHelpAndArguments(t *testing.T) {
	var help bytes.Buffer
	if Run(t.Context(), []string{"channel", "--help"}, &help) != 0 ||
		!strings.Contains(help.String(), "channel signatures CHAT --channel-signatures") ||
		!strings.Contains(help.String(), "channel stats CHAT") || strings.Contains(help.String(), "group create") {
		t.Fatal(&help)
	}
	opt, err := parse([]string{"channel", "username", "-1000000000090", "--channel-username", "@ClubNews", "--confirm"})
	if err != nil || opt.request.Op != "channel username" || opt.request.ChannelUsername != "ClubNews" || opt.request.Target != "-1000000000090" {
		t.Fatal(opt, err)
	}
	for _, args := range []string{
		"channel create --title --dry-run", "channel create --title Club --channel-about --help",
		"channel create --title News --channel-username name1", "channel create --title News --user @Alice",
		"supergroup create --title Club --chat @Alice", "supergroup create --title Club --channel-about=",
		"channel title @Newsroom", "channel title @Newsroom --title one --title two",
		"channel stats @Newsroom --limit 3", "channel inspect @Newsroom --confirm",
		"channel username @Newsroom --channel-username NewName --confirm=false",
		"channel username @Newsroom --remove", "channel about @Newsroom --remove --channel-about x --confirm",
		"channel signatures @Newsroom --confirm", "channel signatures @Newsroom --channel-signatures off",
		"send @Newsroom --text hi --channel-about x",
	} {
		if _, err := parse(strings.Fields(args)); err == nil {
			t.Errorf("accepted %s", args)
		}
	}
}
