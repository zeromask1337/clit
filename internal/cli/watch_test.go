package cli

import (
	"strings"
	"testing"
)

func TestWatchCount(t *testing.T) {
	for _, args := range []string{"watch @Forum --changes --from @Alice", "watch @Forum --changes --topic 1", "watch @Forum --changes --expect test", "watch @Forum --limit 0", "watch @Forum --limit 101", "watch @Forum --limit -1", "watch @Forum --before 1", "watch @Forum --from /no", "watch", "wait @Forum --limit 1"} {
		if _, err := parse(strings.Fields(args)); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
	for args, n := range map[string]int{"watch @Forum": 0, "watch -123 --limit 1": 1, "history -123": 10} {
		opts, err := parse(strings.Fields(args))
		if err != nil || opts.request.Limit != n {
			t.Errorf("%s got limit %d and error %v", args, opts.request.Limit, err)
		}
	}
}
