package cli

import (
	"errors"
	"path/filepath"

	"clit/internal/runner"
	"github.com/spf13/pflag"
)

func mediaFlags(f *pflag.FlagSet, r *runner.Request) {
	f.BoolVar(&r.MediaSpoiler, "media-spoiler", false, "Hide photos behind a spoiler until opened")
	f.StringArrayVar(&r.PollAnswers, "poll-answer", nil, "One literal answer, repeat for 2–12 answers")
	f.BoolVar(&r.PollMultiple, "poll-multiple", false, "Allow multiple selections")
	f.BoolVar(&r.PollPublic, "poll-public", false, "Make voter identities public (default anonymous)")
	f.IntSliceVar(&r.PollChoices, "poll-choice", nil, "Answer number from poll results, repeat or separate with commas for multiple selections")
}

func appendMediaFlag(f *pflag.FlagSet, r *runner.Request, name, value string) error {
	switch name {
	case "poll-answer":
		if len(r.PollAnswers) >= 12 {
			return errors.New("provide at most 12 poll answers")
		}
		return f.Set(name, value)
	case "poll-choice":
		// Avoid echoing invalid flag values via pflag's conversion errors.
		if len(value) > 400 || f.Set(name, value) != nil || len(r.PollChoices) > runner.MaxPollChoices {
			return errors.New("--poll-choice requires up to 100 decimal answer numbers")
		}
		return nil
	}
	// Keep the first path in Request.File like other uploads. Additional
	// paths must also travel over IPC as absolute paths.
	if value == "" || len(r.AlbumFiles) >= 9 {
		return errors.New("media album requires 2–10 non-empty --file paths")
	}
	path, err := filepath.Abs(value)
	if err != nil {
		return errors.New("cannot resolve album file path")
	}
	r.AlbumFiles = append(r.AlbumFiles, path)
	return nil
}
