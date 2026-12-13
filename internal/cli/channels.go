package cli

import (
	"clit/internal/runner"
	"github.com/spf13/pflag"
)

func channelFlags(f *pflag.FlagSet, r *runner.Request) {
	f.StringVar(&r.ChannelAbout, "channel-about", "", "Channel or supergroup description (1–255 characters)")
	f.StringVar(&r.ChannelUsername, "channel-username", "", "Public username (5–32 characters, optional leading @)")
	f.StringVar(&r.ChannelSignatures, "channel-signatures", "", "Sign posts with author names (on), link profiles (profiles), or disable (off)")
}
