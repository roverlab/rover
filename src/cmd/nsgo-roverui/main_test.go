package main

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/toolplugin"
)

func TestNativeReleaseSplit(t *testing.T) {
	resp, err := hook(&toolplugin.Request{Hook: toolplugin.Build, Release: true, Dir: "../.."})
	if err != nil {
		t.Fatal(err)
	}
	code := resp.Files[0].Content
	if strings.Contains(code, "//# sourceMappingURL=data:") {
		t.Fatal("release includes inline source map")
	}
	chunks, entry, ok := strings.Cut(code, "tsxRoot = tsx.SplitApp(")
	if !ok {
		t.Fatal("missing split entry")
	}
	for _, name := range []string{"LivePages", "Policies", "WorkspacePages"} {
		if !strings.Contains(chunks, `"app:ui/pages/`+name+`.tsx":`) {
			t.Errorf("missing lazy module %s", name)
		}
	}
	for _, id := range []string{"logs-pause", "open-create", "profiles-add"} {
		if strings.Contains(entry, id) || !strings.Contains(chunks, id) {
			t.Errorf("%s should only occur in a lazy module", id)
		}
	}
}
