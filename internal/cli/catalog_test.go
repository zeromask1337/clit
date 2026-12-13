package cli

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"clit/internal/runner"
)

// The same command must be discoverable through both help forms and carry
// every advertised flag through the parser. New groups share one flag set.
func TestCatalogRoutes(t *testing.T) {
	opts, err := parse([]string{"commands"})
	if err != nil {
		t.Fatal(err)
	}
	names := make(map[string]bool)
	for _, section := range sections {
		for _, cmd := range section.list {
			if names[cmd.name] || cmd.name == "" || cmd.description == "" {
				t.Fatalf("duplicate or incomplete command %+v", cmd)
			}
			names[cmd.name] = true
			flags := make(map[string]bool)
			for _, name := range strings.Fields(cmd.flags(section.effect)) {
				f := opts.flags.Lookup(name)
				if f == nil || f.Usage == "" || flags[name] {
					t.Fatalf("%s has a missing or duplicate flag --%s", cmd.name, name)
				}
				flags[name] = true
			}
			for _, invocation := range []string{"help " + cmd.name, cmd.name + " --help"} {
				var out bytes.Buffer
				if Run(t.Context(), strings.Fields(invocation), &out) != 0 ||
					!strings.Contains(out.String(), cmd.usage(opts.flags)+"\n") || !strings.Contains(out.String(), cmd.description) {
					t.Errorf("missing help for %s", invocation)
				}
			}
		}
	}
}

// An offline preview alone would miss fields dropped at the socket boundary,
// and requests that change when the daemon validates a second time.
func checkWireRequest(t *testing.T, args []string) {
	t.Helper()
	opts, err := parse(args)
	if err != nil {
		t.Errorf("parse %s: %v", args, err)
		return
	}
	data, err := json.Marshal(opts.request)
	if err != nil {
		t.Fatal(err)
	}
	var received runner.Request
	if err := json.Unmarshal(data, &received); err != nil {
		t.Fatal(err)
	}
	if err := received.Normalize(); err != nil || !reflect.DeepEqual(received, opts.request) {
		t.Errorf("request changed after daemon validation for %s (error %v)", opts.request.Op, err)
	}
}
