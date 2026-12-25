package stats

import (
	"testing"
	"time"
)

// chainedConnection 组一条带出站链路的连接。内核把链路倒着排：chains[0] 是
// 真正出网的节点，后面依次是包住它的分组。
func chainedConnection(id string, up, down int64, chains ...string) map[string]any {
	raw := make([]any, 0, len(chains))
	for _, chain := range chains {
		raw = append(raw, chain)
	}
	return map[string]any{
		"id": id, "upload": float64(up), "download": float64(down),
		"chains":   raw,
		"metadata": map[string]any{"processPath": `C:\Apps\chrome.exe`, "host": "cdn.example.com"},
	}
}

// TestRouteOfParsesChain 链路要解析出「节点分组」与「具体节点」：节点是链路
// 的第一跳，分组是直接选中它的那个组；直连与拦截不是节点，但也是一条真实
// 的出站路径，归到同名分组里。
func TestRouteOfParsesChain(t *testing.T) {
	cases := []struct {
		name   string
		chains []string
		group  string
		node   string
	}{
		{"节点在分组里", []string{"🇭🇰 HK", "🚀 节点选择", "selector_out"}, "🚀 节点选择", "🇭🇰 HK"},
		{"没有用户分组", []string{"🇭🇰 HK", "selector_out"}, "代理", "🇭🇰 HK"},
		{"直接命中节点", []string{"🇭🇰 HK"}, "", "🇭🇰 HK"},
		{"直连", []string{"direct_out"}, "直连", ""},
		{"拦截", []string{"block_out"}, "拦截", ""},
		{"嵌套分组取最内层", []string{"🇭🇰 HK", "♻️ 自动选择", "🌍 国外媒体", "selector_out"}, "♻️ 自动选择", "🇭🇰 HK"},
		{"没有链路", nil, "", ""},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			group, node := routeOf(chainedConnection("c1", 1, 1, item.chains...))
			if group != item.group || node != item.node {
				t.Fatalf("route mismatch: group=%q node=%q, want %q / %q", group, node, item.group, item.node)
			}
		})
	}
	// 单个字符串形式的链路也要认。
	group, node := routeOf(map[string]any{"chain": "🇭🇰 HK"})
	if group != "" || node != "🇭🇰 HK" {
		t.Fatalf("string chain mismatch: group=%q node=%q", group, node)
	}
}

// TestIngestAttributesGroupsAndNodes 明细要同时归因到节点分组与具体节点。
func TestIngestAttributesGroupsAndNodes(t *testing.T) {
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	s := fixedStore(t, now)
	s.Ingest(snapshotOf([]map[string]any{
		chainedConnection("c1", 100, 200, "🇭🇰 HK", "🚀 节点选择", "selector_out"),
		chainedConnection("c2", 50, 50, "🇯🇵 JP", "🚀 节点选择", "selector_out"),
		chainedConnection("c3", 10, 10, "🇭🇰 HK", "♻️ 自动选择", "selector_out"),
		chainedConnection("c4", 5, 5, "direct_out"),
	}))
	view := s.Snapshot("1h")
	if len(view.Groups) != 3 {
		t.Fatalf("group ranking mismatch: %+v", view.Groups)
	}
	if view.Groups[0].Name != "🚀 节点选择" || view.Groups[0].Total != 400 {
		t.Fatalf("group ranking not sorted by traffic: %+v", view.Groups)
	}
	if view.Groups[1].Name != "♻️ 自动选择" || view.Groups[1].Total != 20 {
		t.Fatalf("second group mismatch: %+v", view.Groups[1])
	}
	if view.Groups[2].Name != "直连" || view.Groups[2].Total != 10 {
		t.Fatalf("direct traffic not grouped: %+v", view.Groups[2])
	}
	if len(view.Nodes) != 2 {
		t.Fatalf("node ranking mismatch: %+v", view.Nodes)
	}
	if view.Nodes[0].Name != "🇭🇰 HK" || view.Nodes[0].Total != 320 {
		t.Fatalf("node ranking mismatch: %+v", view.Nodes[0])
	}
	if view.Nodes[1].Name != "🇯🇵 JP" || view.Nodes[1].Total != 100 {
		t.Fatalf("second node mismatch: %+v", view.Nodes[1])
	}
	// 直连不是节点，不该混进节点排名。
	for _, item := range view.Nodes {
		if item.Name == "直连" {
			t.Fatalf("direct traffic listed as node: %+v", view.Nodes)
		}
	}
}

// TestIngestKeepsNodeAttributionOnDelta 已知连接只记增量时，节点归属跟着一起
// 记到同一个分组与节点上。
func TestIngestKeepsNodeAttributionOnDelta(t *testing.T) {
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	s := fixedStore(t, now)
	s.Ingest(snapshotOf([]map[string]any{
		chainedConnection("c1", 100, 100, "🇭🇰 HK", "🚀 节点选择", "selector_out"),
	}))
	s.Ingest(snapshotOf([]map[string]any{
		chainedConnection("c1", 150, 150, "🇭🇰 HK", "🚀 节点选择", "selector_out"),
	}))
	view := s.Snapshot("1h")
	if len(view.Groups) != 1 || view.Groups[0].Total != 300 {
		t.Fatalf("group total mismatch: %+v", view.Groups)
	}
	if len(view.Nodes) != 1 || view.Nodes[0].Total != 300 {
		t.Fatalf("node total mismatch: %+v", view.Nodes)
	}
}

// TestPersistenceKeepsGroupAndNodeAttribution 节点分组与具体节点的归因要跟
// 桶一起落盘，重开应用后排名还在。
func TestPersistenceKeepsGroupAndNodeAttribution(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)

	first, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	first.now = func() time.Time { return base }
	first.Ingest(snapshotOf([]map[string]any{
		chainedConnection("c1", 100, 200, "🇭🇰 HK", "🚀 节点选择", "selector_out"),
	}))
	if err := first.Flush(); err != nil {
		t.Fatal(err)
	}
	_ = first.Close()

	second, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	second.now = func() time.Time { return base }
	view := second.Snapshot("1h")
	if len(view.Groups) != 1 || view.Groups[0].Name != "🚀 节点选择" || view.Groups[0].Total != 300 {
		t.Fatalf("persisted group ranking mismatch: %+v", view.Groups)
	}
	if len(view.Nodes) != 1 || view.Nodes[0].Name != "🇭🇰 HK" || view.Nodes[0].Total != 300 {
		t.Fatalf("persisted node ranking mismatch: %+v", view.Nodes)
	}
}
