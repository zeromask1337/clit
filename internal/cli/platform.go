package cli

import (
	"clit/internal/runner"
	"github.com/spf13/pflag"
)

func platformFlags(f *pflag.FlagSet, r *runner.Request) {
	f.IntVar(&r.StoryID, "story-id", 0, "Positive story ID on the selected profile")
	f.StringVar(&r.CallID, "call-id", "", "Exact group call ID from call info")
	f.BoolVar(&r.CallMissed, "call-missed", false, "Only missed calls")
	f.StringVar(&r.StarsDirection, "stars-direction", "", "Filter transactions by direction (inbound or outbound)")
}
