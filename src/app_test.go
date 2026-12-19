package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"

	"roverlab.dev/rover/nsgo-tsx-rover/internal/rover"
	"roverlab.dev/rover/nsgo-tsx-rover/internal/store"
)

// TestMain gives the TSX tests and the tests below a throwaway database, so
// nothing ever touches the user's Rover data.
func TestMain(m *testing.M) {
	nsgotest.MainFunc(func() int {
		dir, err := os.MkdirTemp("", "nsgo-tsx-rover-test-")
		if err != nil {
			panic(err)
		}
		defer os.RemoveAll(dir)
		db, err := store.Open(filepath.Join(dir, "database.json"), "")
		if err != nil {
			panic(err)
		}
		restore := rover.UseTestState(db, store.LoadTemplates(store.PresetsDir()))
		defer restore()
		return m.Run()
	})
}

func freshState(t *testing.T) *rover.TestApp {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "database.json"), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ResetSample(); err != nil {
		t.Fatal(err)
	}
	st := rover.NewTestApp(db, store.LoadTemplates(store.PresetsDir()))
	t.Cleanup(st.Restore)
	return st
}

func TestPolicyPageCreatesPolicy(t *testing.T) {
	st := freshState(t)
	app := nsgotest.Start(t, Root, nsgotest.Size(1180, 760))
	app.Press("id:nav-policies")
	app.WaitFor("id:policy-sample03", 5*time.Second)
	if !app.Exists("id:policy-sample03") {
		t.Fatalf("sample policies missing: %v", app.Texts())
	}

	app.Press("id:open-create")
	app.WaitFor("id:editor-modal", 5*time.Second)
	app.Type("id:editor-name", "测试直连")
	app.Type("id:editor-rules", "geosite:google")
	app.Press("id:editor-save")
	app.WaitFor("text:测试直连", 5*time.Second)

	snap := st.DB.Snapshot()
	if len(snap.Policies) != 6 {
		t.Fatalf("policies = %d, want 6", len(snap.Policies))
	}
	created := snap.Policies[len(snap.Policies)-1]
	if created.Name != "测试直连" || created.Outbound != store.FinalSelector || !created.Enabled {
		t.Fatalf("created = %+v", created)
	}
	if len(created.RuleSet) != 1 || created.RuleSet[0] != "geosite:google" {
		t.Fatalf("rule sets = %v", created.RuleSet)
	}
}

func TestPolicyPageEmptyState(t *testing.T) {
	st := freshState(t)
	if err := st.DB.ReplacePolicies(nil); err != nil {
		t.Fatal(err)
	}
	app := nsgotest.Start(t, Root, nsgotest.Size(1180, 760))
	app.Press("id:nav-policies")
	app.WaitFor("text:暂无策略", 5*time.Second)
	if !app.Exists("text:暂无策略") {
		t.Fatalf("empty state missing: %v", app.Texts())
	}

	app.Press("id:empty-create")
	app.WaitFor("id:editor-modal", 5*time.Second)
	app.Type("id:editor-name", "空状态策略")
	app.Type("id:editor-rules", "geoip:cn")
	app.Press("id:editor-save")
	app.WaitFor("text:空状态策略", 5*time.Second)

	if got := st.DB.Snapshot().Policies; len(got) != 1 || got[0].Outbound != store.FinalSelector {
		t.Fatalf("stored %+v", got)
	}
}

func TestPolicyPageToggleMoveDeleteAndFinal(t *testing.T) {
	st := freshState(t)
	app := nsgotest.Start(t, Root, nsgotest.Size(1180, 760))
	app.Press("id:nav-policies")
	app.WaitFor("id:toggle-sample03", 5*time.Second)

	app.Press("id:toggle-sample03")
	if p := findPolicy(st, "sample03"); p == nil || p.Enabled {
		t.Fatalf("sample03 after toggle = %+v", p)
	}

	app.Press("id:handle-sample04")
	app.WaitFor("id:up-sample04", 5*time.Second)
	app.Press("id:up-sample04")
	ids := policyIDs(st)
	want := []string{"sample01", "sample02", "sample04", "sample03", "sample05"}
	for i := range want {
		if ids[i] != want[i] {
			t.Fatalf("order after move = %v, want %v", ids, want)
		}
	}

	app.Press("id:more-sample02")
	app.WaitFor("id:delete-sample02", 5*time.Second)
	app.Press("id:delete-sample02")
	app.WaitFor("id:delete-modal", 5*time.Second)
	if !app.Exists("text:确定要删除策略「私有网络」吗？") {
		t.Fatalf("delete confirmation missing: %v", app.Texts())
	}
	app.Press("id:delete-modal-confirm")
	app.WaitForGone("id:policy-sample02", 5*time.Second)
	if len(st.DB.Snapshot().Policies) != 4 {
		t.Fatalf("policies after delete = %d", len(st.DB.Snapshot().Policies))
	}

	app.Press("id:open-final")
	app.WaitFor("id:final-modal", 5*time.Second)
	app.Press("id:final-trigger")
	app.WaitFor("id:final-block_out", 5*time.Second)
	app.Press("id:final-block_out")
	app.Press("id:final-save")
	app.WaitForGone("id:final-modal", 5*time.Second)
	if got := st.DB.FinalOutbound(); got != store.FinalBlock {
		t.Fatalf("final outbound = %q, want %q", got, store.FinalBlock)
	}
}

func TestPolicyPageImportTemplate(t *testing.T) {
	st := freshState(t)
	if len(st.Templates) == 0 {
		t.Skip("no preset templates beside the test")
	}
	app := nsgotest.Start(t, Root, nsgotest.Size(1180, 760))
	app.Press("id:nav-policies")
	app.WaitFor("id:open-import", 5*time.Second)
	app.Press("id:open-import")
	app.WaitFor("id:import-modal", 5*time.Second)
	app.Press("id:template-0")
	app.WaitFor("id:import-confirm-modal", 5*time.Second)
	app.Press("id:import-confirm-ok")
	app.WaitForGone("id:import-modal", 5*time.Second)

	got := len(st.DB.Snapshot().Policies)
	if got != st.Templates[0].PolicyCount {
		t.Fatalf("imported %d policies, want %d", got, st.Templates[0].PolicyCount)
	}
	if got == 0 {
		t.Fatal("template imported no policies")
	}
}

func findPolicy(st *rover.TestApp, id string) *store.Policy {
	for _, p := range st.DB.Snapshot().Policies {
		if p.ID == id {
			copy := p
			return &copy
		}
	}
	return nil
}

func policyIDs(st *rover.TestApp) []string {
	policies := st.DB.Snapshot().Policies
	ids := make([]string, len(policies))
	for i, p := range policies {
		ids[i] = p.ID
	}
	return ids
}
