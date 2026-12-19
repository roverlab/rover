import { computed, effect, Overlay, Scroll, signal, View } from "nsgo";
import { Icon, Spinner } from "nsgo/ui";
import { runtimeAction, selectProxy, proxyLatency, setSetting, snapshot, snapshotAsync, closeConnection, closeAllConnections, saveProviderLogic, ruleSetGroups as fetchRuleSetGroups, policies as fetchPolicies, readKernelLog } from "app/rover";
import { Btn, Card, Chip, EmptyState, InputBox, Modal, PAGE_BG, PageHeader, SearchInput, StatusDot, Text, isDark, mutedIcon } from "../ui";

function formatBytes(value: any): string {
  const bytes = Number(value ?? 0);
  if (!Number.isFinite(bytes) || bytes <= 0) return "0B";
  const units = ["B", "K", "M", "G"];
  const index = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1);
  const amount = bytes / Math.pow(1024, index);
  return `${Number(amount.toFixed(2))}${units[index]}`;
}

/** 捕获快照时显示的本地时间 */
function clockText(): string {
  const now = new Date();
  const pad = (value: number) => String(value).padStart(2, "0");
  return `${pad(now.getHours())}:${pad(now.getMinutes())}:${pad(now.getSeconds())}`;
}

/** 暂停时显示的快照标记：包含固定的“快照”文案和捕获时间 */
function SnapshotBadge(props: { testID: string; time: string }) {
  return (
    <View testID={props.testID} class="flex-row items-center gap-1 rounded-full border border-[rgba(217,165,22,0.3)] bg-[rgba(217,165,22,0.12)] px-2 py-[2px]">
      <Text class="text-[10px] font-semibold text-[#a85a12] dark:text-[#e6c15e]">快照</Text>
      {props.time ? <Text class="font-mono text-[10px] text-[#a85a12] dark:text-[#e6c15e]">{props.time}</Text> : null}
    </View>
  );
}

type ProxyGroup = {
  name: string;
  type: string;
  now: string;
  all: string[];
};

// 顶部 tab 只展示 selector_out 下挂的分组：它是配置里唯一的顶层 selector，
// 它的成员才是用户真正会切换的分组。Clash API 的 /proxies 还会返回 GLOBAL
// （包含全部出站的兜底分组）、selector_out 本身以及被上层引用的子组，照单全收
// 会让分组数量远多于配置里声明的顶层分组。
const ROOT_GROUP_TAG = "selector_out";
const HIDDEN_GROUP_TAGS = ["selector_out", "GLOBAL"];
const HIDDEN_NODE_TAGS = ["DIRECT", "REJECT"];

function isGroupType(type: string): boolean {
  const normalized = type.toLowerCase();
  return normalized === "selector" || normalized === "urltest";
}

// 协议名按官方写法显示，未知协议保留原值。
const NODE_TYPE_LABELS: Record<string, string> = {
  shadowsocks: "Shadowsocks",
  shadowsocksr: "ShadowsocksR",
  vmess: "VMess",
  vless: "VLESS",
  trojan: "Trojan",
  hysteria: "Hysteria",
  hysteria2: "Hysteria2",
  tuic: "TUIC",
  wireguard: "WireGuard",
  anytls: "AnyTLS",
  ssh: "SSH",
  http: "HTTP",
  socks: "SOCKS",
  selector: "Selector",
  urltest: "URLTest",
};

function formatNodeType(type: string): string {
  const raw = String(type ?? "");
  return NODE_TYPE_LABELS[raw.toLowerCase()] ?? raw;
}

// 页面组件会随父级重渲染被重新调用（应用每秒取一次快照），组件体内声明的信号
// 每次都是新的：测速结果、排队状态和进行中的测速必须放在模块级，重渲染才不会丢。
const MAX_CONCURRENT_TESTS = 20;
const delayStore: Record<string, string> = {};
// 自己测出来的结果：滞后的 history 轮询不能覆盖它。
const measuredStore: Record<string, boolean> = {};
const stateStore: Record<string, "queued" | "testing"> = {};
const delays = signal<Record<string, string>>({});
const nodeStates = signal<Record<string, "queued" | "testing">>({});
const testing = signal(false);

function publishDelays() {
  delays.set({ ...delayStore });
}

function publishStates() {
  nodeStates.set({ ...stateStore });
}

function setDelay(node: string, value: string, measured: boolean) {
  delayStore[node] = value;
  if (measured) measuredStore[node] = true;
  publishDelays();
}

function setNodeState(node: string, state: "queued" | "testing" | null) {
  if (state === null) delete stateStore[node];
  else stateStore[node] = state;
  publishStates();
}

// historyDelay 取内核记录的最近一次延迟：没有 history 或延迟无效时返回空串，
// 页面先显示节点，等有速度再显示速度，而不是一上来就标成超时。
function historyDelay(item: Record<string, any>): string {
  const history = item?.history;
  if (!Array.isArray(history) || history.length === 0) return "";
  const latest = history[history.length - 1] as Record<string, any>;
  const delay = Number(latest?.delay);
  if (!Number.isFinite(delay) || delay <= 0) return "";
  return String(delay);
}

function proxyGroups(items: Array<Record<string, any>>): ProxyGroup[] {
  const groups = items
    .filter((item) => Array.isArray(item.all) && item.all.length > 0)
    .filter((item) => isGroupType(String(item.type ?? "")) && !HIDDEN_GROUP_TAGS.includes(String(item.name ?? "")))
    .map((item) => ({
      name: String(item.name ?? "代理组"),
      type: String(item.type ?? "selector"),
      now: String(item.now ?? ""),
      all: (item.all as any[]).map(String).filter((node) => !HIDDEN_NODE_TAGS.includes(node)),
    }))
    .filter((group) => group.all.length > 0);
  // selector_out 不在数据里时没有可判定的层级，直接不显示分组。
  const root = items.find((item) => String(item.name ?? "") === ROOT_GROUP_TAG);
  if (!root || !Array.isArray(root.all)) return [];
  const byName = new Map(groups.map((group) => [group.name, group]));
  const ordered: ProxyGroup[] = [];
  const seen = new Set<string>();
  // 沿用 selector_out 的成员顺序，与配置里的声明顺序一致。
  for (const member of (root.all as any[]).map(String)) {
    const group = byName.get(member);
    if (!group || seen.has(member)) continue;
    seen.add(member);
    ordered.push(group);
  }
  return ordered;
}

export function ProxiesPage(props: { items: () => Array<Record<string, any>>; onRefresh?: () => void }) {
  const message = signal("");
  const query = signal("");
  const activeGroup = signal("");
  const groupsMenuOpen = signal(false);
  const groupsMenuAnchor = signal<any>(null);
  let groupsMenuTrigger: any = null;
  const toggleGroupsMenu = () => {
    if (groupsMenuOpen()) {
      groupsMenuOpen.set(false);
      return;
    }
    groupsMenuAnchor.set(groupsMenuTrigger);
    groupsMenuOpen.set(true);
  };
  const layout = signal("grid");
  const sortBy = signal("default");
  const dark = isDark();
  try {
    const s = JSON.parse(snapshot()).settings;
    layout.set(s?.["proxy-layout"] ?? "grid");
  } catch {}
  const groups = computed(() => proxyGroups(props.items()));
  // 节点卡片显示节点自己的协议类型（与 Tauri 一致），而不是所属分组的类型。
  const nodeTypes = computed(() => {
    const map: Record<string, string> = {};
    for (const item of props.items()) {
      const name = String(item.name ?? "");
      if (name) map[name] = String(item.type ?? "").toLowerCase();
    }
    return map;
  });
  // 进入页面即显示内核已有的测速结果（与 Tauri 版读取 history 一致），不用手动点击；
  // 正在测速和自己测出来的结果不被滞后的 history 覆盖。没有速度的节点不写入，
  // 卡片上先只显示节点名，等有速度再显示速度。
  effect(() => {
    const items = props.items();
    let changed = false;
    for (const item of items) {
      const name = String(item.name ?? "");
      if (!name || stateStore[name] || measuredStore[name]) continue;
      const value = historyDelay(item);
      if (value === "" || delayStore[name] === value) continue;
      delayStore[name] = value;
      changed = true;
    }
    if (changed) publishDelays();
  });
  const filteredGroups = () => {
    const needle = query().trim().toLowerCase();
    return groups().filter((g) => !needle || g.name.toLowerCase().includes(needle) || g.all.some((node) => node.toLowerCase().includes(needle)));
  };
  // Pin the selection to a group name: falling back to shown[0] on every
  // render lets a refreshed/reordered list silently switch the active tab.
  effect(() => {
    const shown = filteredGroups();
    if (shown.length > 0 && !shown.some((g) => g.name === activeGroup())) {
      activeGroup.set(shown[0].name);
    }
  });
  const active = () => {
    const shown = filteredGroups();
    const chosen = activeGroup();
    if (chosen && shown.some((g) => g.name === chosen)) return shown.find((g) => g.name === chosen)!;
    return shown[0];
  };
  const displayedNodes = () => {
    const group = active();
    if (!group) return [] as Array<{ node: string; group: string }>;
    const needle = query().trim().toLowerCase();
    let nodes = needle ? group.all.filter((node) => node.toLowerCase().includes(needle) || group.name.toLowerCase().includes(needle)) : group.all.slice();
    if (sortBy() === "name") nodes = nodes.slice().sort((a, b) => a.localeCompare(b));
    if (sortBy() === "delay") {
      // 还没有速度的节点排在最后，不因为空值被当成 0ms 排到最前。
      const rank = (node: string) => {
        const value = delays()[node];
        if (!value) return 99999;
        const ms = Number(value);
        return Number.isFinite(ms) && ms > 0 ? ms : 99999;
      };
      nodes = nodes.slice().sort((a, b) => rank(a) - rank(b));
    }
    return nodes.map((node) => ({ node, group: group.name }));
  };
  const choose = async (group: string, node: string) => {
    try {
      await selectProxy(group, node);
      await runtimeAction("refresh");
      // 页面不再自动轮询，选完要主动重取一次快照，当前节点标记才会更新。
      props.onRefresh?.();
      message.set(`已选择 ${node}`);
    } catch (error) {
      message.set(String(error));
    }
  };
  // 单个节点测速：只更新这个节点的结果，等待期间显示加载动画。
  const measure = async (node: string) => {
    if (stateStore[node]) return;
    setNodeState(node, "testing");
    try {
      setDelay(node, String(await proxyLatency(node)), true);
    } catch {
      setDelay(node, "超时", true);
    } finally {
      setNodeState(node, null);
    }
  };
  // 全部测速：排队并发测速，每个节点测完就单独更新自己的结果。
  const testAll = async () => {
    if (testing()) return;
    const names = [...new Set<string>(displayedNodes().map((entry) => entry.node))].filter((node) => !stateStore[node]);
    if (names.length === 0) return;
    testing.set(true);
    for (const node of names) {
      delete delayStore[node];
      delete measuredStore[node];
      stateStore[node] = "queued";
    }
    publishDelays();
    publishStates();
    let cursor = 0;
    const worker = async () => {
      while (cursor < names.length) {
        const node = names[cursor++];
        setNodeState(node, "testing");
        try {
          setDelay(node, String(await proxyLatency(node)), true);
        } catch {
          setDelay(node, "超时", true);
        } finally {
          setNodeState(node, null);
        }
      }
    };
    try {
      const workers: Array<Promise<void>> = [];
      for (let i = 0; i < Math.min(MAX_CONCURRENT_TESTS, names.length); i++) workers.push(worker());
      for (const pending of workers) await pending;
    } finally {
      testing.set(false);
    }
  };
  const toggleLayout = () => {
    const next = layout() === "list" ? "grid" : "list";
    layout.set(next);
    setSetting("proxy-layout", next);
  };
  const messageIsError = () => /^Error\b|失败|超时|错误/i.test(message().trim());
  const delayTone = (node: string) => {
    const value = delays()[node];
    // 还没有速度：中性样式，不标红。
    if (!value) return "neutral";
    const ms = Number(value);
    if (!Number.isFinite(ms) || ms <= 0) return "danger";
    if (ms < 200) return "success";
    if (ms < 500) return "warning";
    return "danger";
  };
  const sortOptions: Array<[string, string]> = [
    ["default", "默认"],
    ["delay", "延迟"],
    ["name", "名称"],
  ];
  return (
    <View class={PAGE_BG}>
      <PageHeader
        title="代理"
        right={
          <View class="flex-row items-center gap-2">
            <Btn testID="proxies-test-all" text={testing() ? "测速中" : "全部测速"} icon="zap" variant="primary" loading={testing()} onPress={testAll} />
          </View>
        }
      >
        <View class="flex-row flex-wrap items-center gap-2">
          <StatusDot on={groups().length > 0} tone={groups().length > 0 ? "green" : "gray"} />
          <Text class="text-[12px] text-[#636e81] dark:text-[#8d99ab]">{groups().length > 0 ? "代理分组" : "暂无代理分组"}</Text>
          <View class="h-5 min-w-[22px] flex-row items-center justify-center rounded-full bg-[rgba(63,95,240,0.12)] px-1.5">
            <Text class="text-[10px] font-semibold text-[#3450d4] dark:text-[#aec1ff]">{groups().length}</Text>
          </View>
        </View>
      </PageHeader>
      <View class="flex-1 overflow-hidden px-7 pb-8 pt-1">
        {groups().length === 0 ? (
          <View class="flex-1 flex-col items-center justify-center gap-2 rounded-[12px] border border-[#d9dde5] px-6 py-10 dark:border-[rgba(255,255,255,0.08)]" style={{ minHeight: 260 }}>
            <View class="mb-1 size-[50px] flex-row items-center justify-center rounded-[10px] border border-[rgba(63,95,240,0.16)] bg-[rgba(63,95,240,0.10)] dark:border-[rgba(63,95,240,0.28)] dark:bg-[rgba(63,95,240,0.14)]">
              <Icon name="inbox" size={22} color={dark ? "#a7bcff" : "#3450d4"} />
            </View>
            <Text class="text-[15px] font-semibold text-[#161b24] dark:text-[#e8ecf3]">暂无代理组</Text>
            <Text class="max-w-[420px] text-center text-[12px] leading-relaxed text-[#636e81] dark:text-[#8d99ab]">启动端口模式内核并连接 Clash API 后，代理组与节点会显示在这里。</Text>
          </View>
        ) : (
          <View class="flex-1 gap-3" style={{ minHeight: 0 }}>
            <View class="shrink-0 overflow-hidden rounded-[12px] border border-[#dfe3ea] bg-white shadow-[0_1px_2px_rgba(16,24,40,0.03)] dark:border-[#262d3a] dark:bg-[#161b24] dark:shadow-[0_1px_2px_rgba(0,0,0,0.16)]">
              <View testID="proxies-toolbar" class="flex-row items-center gap-2.5 bg-[#fafbfc] px-3 py-2.5 dark:bg-[#141922]" style={{ minWidth: 0 }}>
                <View ref={(r) => { groupsMenuTrigger = r; }} class="shrink-0">
                  <Btn
                    testID="proxies-groups-more"
                    text={active()?.name ?? "选择分组"}
                    icon="chevrons-up-down"
                    size="sm"
                    variant="secondary"
                    accessibilityLabel="切换代理分组"
                    onPress={toggleGroupsMenu}
                    class="max-w-[190px]"
                  />
                </View>
                <View class="flex-1 flex-row items-center gap-2" style={{ minWidth: 0 }}>
                  <View class="flex-row items-center gap-1.5 rounded-[7px] bg-[#f1f3f7] px-2 py-1 dark:bg-[rgba(255,255,255,0.05)]">
                    <Icon name="globe" size={12} color={mutedIcon()} />
                    <Text class="shrink-0 text-[11px] font-medium text-[#636e81] dark:text-[#8d99ab]">当前节点</Text>
                  </View>
                  <Text
                    class={`text-[12px] font-semibold ${active()?.now ? "text-[#161b24] dark:text-[#e8ecf3]" : "text-[#8b96a8] dark:text-[#5f6a7d]"}`}
                    style={{ minWidth: 0, numberOfLines: 1, textOverflow: "ellipsis" }}
                  >
                    {active()?.now || "未选择"}
                  </Text>
                  {message() !== "" ? (
                    <View
                      class={`flex-row items-center gap-1 rounded-full px-2 py-[2px] ${messageIsError() ? "bg-[rgba(224,65,65,0.10)] dark:bg-[rgba(224,65,65,0.16)]" : "bg-[#eef1fc] dark:bg-[rgba(63,95,240,0.2)]"}`}
                      style={{ minWidth: 0, flexShrink: 1 }}
                    >
                      <Icon name={messageIsError() ? "circle-alert" : "check"} size={11} color={messageIsError() ? (dark ? "#f09d9d" : "#d03434") : dark ? "#aec1ff" : "#3450d4"} />
                      <Text
                        testID="proxies-message"
                        class={`text-[11px] font-medium ${messageIsError() ? "text-[#d03434] dark:text-[#f09d9d]" : "text-[#3450d4] dark:text-[#aec1ff]"}`}
                        style={{ minWidth: 0, numberOfLines: 1, textOverflow: "ellipsis" }}
                      >
                        {message()}
                      </Text>
                    </View>
                  ) : null}
                </View>
                <SearchInput testID="proxies-group-filter" value={query()} set={query.set} placeholder="搜索节点或分组" width={200} height={32} />
                <View class="flex-row items-center gap-[2px] rounded-[8px] bg-[#e9ebf0] p-[3px] dark:bg-[rgba(255,255,255,0.05)]">
                  {sortOptions.map(([id, label]) => (
                    <View
                      testID={`proxies-sort-${id}`}
                      role="tab"
                      accessibilityLabel={label}
                      accessibilityState={{ selected: sortBy() === id }}
                      onPress={() => sortBy.set(id)}
                      class={`h-[26px] flex-row items-center rounded-[6px] px-[9px] ${sortBy() === id ? "bg-white shadow-[0_1px_2px_rgba(16,24,40,0.08)] dark:bg-[rgba(63,95,240,0.26)]" : ""}`}
                    >
                      <Text class={`text-[11px] font-semibold ${sortBy() === id ? (dark ? "text-[#aec1ff]" : "text-[#3450d4]") : "text-[#4f5a6d] dark:text-[#8d99ab]"}`}>{label}</Text>
                    </View>
                  ))}
                </View>
                <Btn
                  testID="proxies-layout-toggle"
                  icon={layout() === "list" ? "layout-grid" : "list"}
                  variant="secondary"
                  size="icon"
                  accessibilityLabel={layout() === "list" ? "切换为网格布局" : "切换为列表布局"}
                  onPress={toggleLayout}
                />
              </View>
              {groupsMenuOpen() ? (
                <Overlay
                  testID="proxies-groups-menu"
                  anchor={groupsMenuAnchor()}
                  placement="bottom"
                  align="start"
                  offset={4}
                  margin={8}
                  onPressOutside={() => groupsMenuOpen.set(false)}
                  onCancel={() => groupsMenuOpen.set(false)}
                  style={{ width: 240 }}
                  class="overflow-hidden rounded-[10px] border border-[#d9dde5] bg-white p-1 shadow-[0_12px_30px_rgba(16,24,40,0.16)] dark:border-[rgba(255,255,255,0.10)] dark:bg-[#1c222e]"
                >
                  <Scroll style={{ maxHeight: 520 }}>
                    <View class="gap-[2px]">
                      {filteredGroups().map((group, index) => {
                        const on = active()?.name === group.name;
                        return (
                          <View
                            testID={`proxies-groups-option-${index}`}
                            role="option"
                            accessibilityLabel={group.name}
                            accessibilityState={{ selected: on }}
                            onPress={() => {
                              activeGroup.set(group.name);
                              groupsMenuOpen.set(false);
                            }}
                            class={`flex-row items-center justify-between gap-2 rounded-[7px] px-2.5 py-2 ${on ? "bg-[#eef1fc] dark:bg-[rgba(63,95,240,0.24)]" : "hover:bg-[#f1f2f5] dark:hover:bg-[rgba(255,255,255,0.06)]"}`}
                          >
                            <Text class={`flex-1 text-[12.5px] ${on ? "font-semibold text-[#3450d4] dark:text-[#aec1ff]" : "text-[#374254] dark:text-[#b9c3d2]"}`} style={{ minWidth: 0, numberOfLines: 1, textOverflow: "ellipsis" }}>
                              {group.name}
                            </Text>
                            <View class={`h-[18px] min-w-[18px] flex-row items-center justify-center rounded-full px-1.5 ${on ? "bg-[rgba(63,95,240,0.14)] dark:bg-[rgba(140,165,255,0.28)]" : "bg-[rgba(141,153,171,0.14)] dark:bg-[rgba(255,255,255,0.08)]"}`}>
                              <Text class={`text-[10px] font-semibold ${on ? "text-[#3450d4] dark:text-[#aec1ff]" : "text-[#646f82] dark:text-[#8d99ab]"}`}>{group.all.length}</Text>
                            </View>
                          </View>
                        );
                      })}
                    </View>
                  </Scroll>
                </Overlay>
              ) : null}
            </View>

            <Scroll class="flex-1" style={{ minHeight: 0 }}>
              <View class="pb-2">
                {displayedNodes().length === 0 ? (
                  <View class="items-center justify-center gap-2 py-16">
                    <Icon name="search-x" size={20} color={mutedIcon()} />
                    <Text class="text-[12px] text-[#646f82] dark:text-[#8d99ab]">没有匹配的节点</Text>
                    <Btn text="重置筛选" variant="soft" size="sm" onPress={() => query.set("")} />
                  </View>
                ) : (
                  <View style={{ display: "grid", gridTemplateColumns: layout() === "list" ? "1fr" : "repeat(auto-fill, minmax(205px, 1fr))", columnGap: 12, rowGap: 12 }}>
                    {displayedNodes().map(({ node, group }, i) => {
                      const selected = node === (active()?.now ?? "");
                      const delay = delays()[node];
                      const state = nodeStates()[node];
                      const tone = state ? "neutral" : delayTone(node);
                      const card = layout() !== "list";
                      const type = nodeTypes()[node] || active()?.type || "selector";
                      const groupIndex = Math.max(0, groups().findIndex((g) => g.name === group));
                      return (
                        <View
                          testID={`proxy-node-${groupIndex}-${i}`}
                          class={`relative overflow-hidden border ${selected ? "border-[rgba(63,95,240,0.45)] bg-[#f6f8ff] dark:border-[rgba(140,165,255,0.45)] dark:bg-[rgba(63,95,240,0.12)]" : "border-[#e4e7ee] bg-white hover:border-[rgba(63,95,240,0.28)] dark:border-[rgba(255,255,255,0.07)] dark:bg-[#161b24] dark:hover:border-[rgba(140,165,255,0.35)]"}`}
                          style={{ borderRadius: 11, paddingTop: card ? 12 : 9, paddingBottom: card ? 12 : 9, paddingLeft: 14, paddingRight: 10, minHeight: card ? 64 : 50 }}
                          onPress={() => { void choose(group, node); }}
                        >
                          {selected ? <View style={{ position: "absolute", left: 0, top: "50%", marginTop: -12, width: 3.5, height: 24, borderTopRightRadius: 999, borderBottomRightRadius: 999, backgroundColor: dark ? "#5c9aff" : "#146dff" }} /> : null}
                          <View class="flex-row items-center justify-between gap-2">
                            <View class="flex-1 gap-1" style={{ minWidth: 0 }}>
                              <View
                                class="flex-row items-center gap-1.5"
                                style={{ minWidth: 0 }}
                                tooltip={<Text class="text-[11px]">{node}</Text>}
                              >
                                <Text
                                  class={`flex-1 text-[13px] font-semibold ${selected ? (dark ? "text-[#aec1ff]" : "text-[#3450d4]") : "text-[#161b24] dark:text-[#e8ecf3]"}`}
                                  style={{ minWidth: 0, numberOfLines: 1, textOverflow: "ellipsis" }}
                                >
                                  {node}
                                </Text>
                              </View>
                              <View class="flex-row items-center gap-1.5">
                                <Text class="text-[10.5px] text-[#768193] dark:text-[#8d99ab]" style={{ numberOfLines: 1 }}>{formatNodeType(type)}</Text>
                                {selected ? (
                                  <View class="rounded-[4px] bg-[rgba(63,95,240,0.12)] px-1.5 py-[1px] dark:bg-[rgba(63,95,240,0.22)]">
                                    <Text class="text-[9.5px] font-semibold text-[#3450d4] dark:text-[#aec1ff]">当前</Text>
                                  </View>
                                ) : null}
                              </View>
                            </View>
                            <View
                              testID={`proxy-latency-${groupIndex}-${i}`}
                              role="button"
                              accessibilityLabel={`测速 ${node}`}
                              tooltip={<Text class="text-[11px]">{state ? "正在测速" : `点击测速 ${node}`}</Text>}
                              onPress={() => measure(node)}
                              class={`h-[24px] min-w-[52px] flex-row items-center justify-center rounded-[7px] border px-2 ${tone === "success" ? "border-[rgba(31,169,127,0.20)] bg-[rgba(31,169,127,0.10)]" : tone === "warning" ? "border-[rgba(217,165,22,0.22)] bg-[rgba(217,165,22,0.12)]" : tone === "danger" ? "border-[rgba(224,65,65,0.18)] bg-[rgba(224,65,65,0.09)]" : "border-[#e5e8ee] bg-[#f5f6f8] dark:border-[rgba(255,255,255,0.08)] dark:bg-[rgba(255,255,255,0.05)]"}`}
                            >
                              {state === "testing" ? (
                                <Spinner size={12} tint={dark ? "#aec1ff" : "#3450d4"} />
                              ) : state === "queued" ? (
                                <Text class="text-[11px] font-semibold text-[#3450d4] dark:text-[#aec1ff]">···</Text>
                              ) : (
                                <Text class={`text-[11px] font-semibold ${tone === "success" ? "text-[#0d8f6c] dark:text-[#45cfa6]" : tone === "warning" ? "text-[#a85a12] dark:text-[#e6c15e]" : tone === "danger" ? "text-[#d03434] dark:text-[#f09d9d]" : "text-[#3450d4] dark:text-[#aec1ff]"}`}>
                                  {delay ? (/^\d+$/.test(delay) ? `${delay} ms` : delay) : "测速"}
                                </Text>
                              )}
                            </View>
                          </View>
                        </View>
                      );
                    })}
                  </View>
                )}
              </View>
            </Scroll>
          </View>
        )}
      </View>
    </View>
  );
}

type LogRow = { time: string; level: string; message: string; hint: string };

// 单条消息上限：sing-box 的配置解析错误会把整份 JSON 贴进日志里。
const MAX_MESSAGE_LENGTH = 4096;
// 搜索完整 sing-box 日志文件时最多返回的匹配条数（从文件末尾向前扫描）。
const MAX_LOG_SEARCH_RESULTS = 200;
const LOG_SEARCH_DEBOUNCE_MS = 300;
// 日志页正在搜索时置为 true，App 停止日志页的自动快照轮询。
export const logsSearchActive = signal(false);
// 暂停状态与快照放在模块级：父级每秒取快照重渲染页面时不会丢失暂停状态。
const logsPaused = signal(false);
const logsFrozen = signal<Array<Record<string, any>>>([]);
const logsSnapshotAt = signal("");
let logSearchRun = 0;
let logSearchTimer: any = null;

/** 移除 ANSI 转义序列，sing-box 输出到文件时仍可能带上颜色码 */
function stripAnsi(text: string): string {
  return text
    .replace(/\x1b\[[0-9;]*m/g, "") // 标准 ANSI 颜色/样式
    .replace(/\x1b\[[0-9;]*[a-zA-Z]/g, "") // 光标控制等
    .replace(/\x1b\]8;;[^\x07]*\x07/g, "") // OSC 8 超链接
    .replace(/\x1b\][^\x07\x1b]*[\x07\x1b]?/g, "") // 其他 OSC
    // 已经失去 \x1b 前缀的残留 CSI 码（如 [36m、[0m、[1;31m）；必须带数字/
    // 分号，否则会把 [APP]、[Kernel] 这类正常文本也当成控制序列删掉。
    .replace(/\[[0-9;]+[mKHfABCDsJu]/g, "");
}

/** 级别归一：徽章只区分 info / warning / error / debug 四档 */
function normalizeLevel(raw: string): string {
  const level = raw.toLowerCase();
  if (level === "warn" || level === "warning") return "warning";
  if (level === "fatal" || level === "panic" || level === "error") return "error";
  if (level === "debug") return "debug";
  return "info";
}

/** 从配置解析错误消息中提取友好提示，没有可提取内容时返回空串 */
function configErrorHint(message: string): string {
  const unknownField = message.match(/unknown field ["']([^"']+)["']/i);
  const pathMatch = message.match(/(?:route\.rules\[\d+\]\.|route\.|dns\.)[\w.\[\]]*/);
  if (unknownField) {
    const field = unknownField[1];
    const path = pathMatch ? pathMatch[0] : "配置";
    if (field === "rule_set") return `route.rules 中的 rule_set 字段需要 sing-box 1.8.0+，请升级内核或检查策略规则（${path}）`;
    return `配置解析失败：${path} 包含不支持的字段 "${field}"`;
  }
  if (message.includes("decode config") || message.includes("decode error")) {
    return "配置解析失败，请检查 config.json 格式或前往「策略」页修正规则";
  }
  return "";
}

function parseLog(item: Record<string, any>): LogRow {
  let raw = String(item?.message ?? item?.text ?? "").trim();
  try {
    // 保留换行和常见符号，去掉其余不可打印字符
    raw = stripAnsi(raw).replace(/[\x00-\x08\x0b\x0c\x0e-\x1f\x7f]/g, "");
  } catch {
    raw = String(item?.message ?? "").slice(0, 200);
  }

  // EXIT 行没有时间戳和级别
  if (raw.startsWith("EXIT:")) return { time: "—", level: "info", message: raw, hint: "" };

  let time = "";
  // sing-box: +0800 2026-03-14 20:36:17 ERROR [id duration] message
  const kernel = raw.match(/^(\+\d{4}\s+\d{4}-\d{2}-\d{2}\s+\d{2}:\d{2}:\d{2})\s+(.+)$/);
  if (kernel) {
    time = kernel[1].replace(/^\+\d{4}\s+/, ""); // 去掉时区
    raw = kernel[2];
  } else {
    const iso = raw.match(/^(\d{4}[\/-]\d{2}[\/-]\d{2}[ T]\d{2}:\d{2}:\d{2}(?:\.\d+)?)\s*(.*)$/);
    if (iso) {
      time = iso[1].replace("T", " ").replace(/\.\d+$/, "");
      raw = iso[2];
    }
  }

  // 级别: FATAL|ERROR|WARN|INFO|DEBUG|TRACE|PANIC，可能带 [0000] 或 [id duration]
  const kernelLevel = raw.match(/^(FATAL|ERROR|WARN|INFO|DEBUG|TRACE|PANIC)(?:\[\d+\])?\s+(?:\[\d+\s+[\d.]+(?:ms|s)\]\s+)?(.*)$/);
  const plainLevel = kernelLevel ? null : raw.match(/^\[?(DEBUG|INFO|WARN|WARNING|ERROR|FATAL|TRACE|PANIC)\]?[:\s]+(.*)$/i);
  let level = "info";
  if (kernelLevel) {
    level = normalizeLevel(kernelLevel[1]);
    raw = kernelLevel[2];
  } else if (plainLevel) {
    level = normalizeLevel(plainLevel[1]);
    raw = plainLevel[2];
  } else if (item?.level) {
    level = normalizeLevel(String(item.level));
  }

  // 行内没有时间戳时退回后端给的采集时间
  if (!time) {
    const fallback = String(item?.time ?? "");
    time = fallback ? fallback.slice(0, 19).replace("T", " ") : "—";
  }

  let message = raw.trim();
  if (message.length > MAX_MESSAGE_LENGTH) message = `${message.slice(0, MAX_MESSAGE_LENGTH)}…`;

  const hint = level === "error" && (message.includes("decode config") || message.includes("unknown field")) ? configErrorHint(message) : "";
  return { time, level, message, hint };
}

function TableEmpty(props: { icon: string; title: string; detail: string; actionLabel?: string; onAction?: () => void }) {
  return (
    <View class="flex-1 items-center justify-center gap-2 px-6" style={{ minHeight: 180 }}>
      <View class="mb-1 size-[50px] flex-row items-center justify-center rounded-[10px] border border-[rgba(63,95,240,0.16)] bg-[rgba(63,95,240,0.10)] dark:border-[rgba(63,95,240,0.28)] dark:bg-[rgba(63,95,240,0.14)]">
        <Icon name={props.icon} size={22} color={isDark() ? "#aec1ff" : "#3450d4"} />
      </View>
      <Text class="text-[15px] font-semibold text-[#161b24] dark:text-[#e8ecf3]">{props.title}</Text>
      <Text class="max-w-[420px] text-center text-[12px] leading-relaxed text-[#5f6b7e] dark:text-[#8d99ab]">{props.detail}</Text>
      {props.onAction ? (
        <View class="mt-2">
          <Btn text={props.actionLabel ?? "重置"} variant="soft" size="sm" onPress={props.onAction} />
        </View>
      ) : null}
    </View>
  );
}

export function LogsPage(props: { items: () => Array<Record<string, any>> }) {
  const query = signal("");
  const searchRows = signal<LogRow[]>([]);
  const searching = signal(false);
  const paused = logsPaused;
  const frozen = logsFrozen;
  const snapshotAt = logsSnapshotAt;
  // 离开日志页时恢复实时轮询并丢弃未完成的搜索请求，暂停状态随页面重置。
  effect(() => {
    logsSearchActive.set(false);
    paused.set(false);
    frozen.set([]);
    snapshotAt.set("");
    return () => {
      logsSearchActive.set(false);
      paused.set(false);
      frozen.set([]);
      snapshotAt.set("");
      logSearchRun += 1;
      if (logSearchTimer) {
        clearTimeout(logSearchTimer);
        logSearchTimer = null;
      }
    };
  });
  const runLogSearch = async (text: string, run: number) => {
    try {
      const raw = await readKernelLog(JSON.stringify({ search: text, maxResults: MAX_LOG_SEARCH_RESULTS }));
      if (run !== logSearchRun) return;
      let lines: string[] = [];
      try {
        const parsed = JSON.parse(String(raw ?? "{}"));
        if (Array.isArray(parsed?.lines)) lines = parsed.lines.map((line: any) => String(line ?? ""));
      } catch {}
      searchRows.set(lines.map((line) => parseLog({ message: line })));
    } catch {
      if (run === logSearchRun) searchRows.set([]);
    } finally {
      if (run === logSearchRun) searching.set(false);
    }
  };
  const cancelLiveSearch = () => {
    logsSearchActive.set(false);
    logSearchRun += 1;
    if (logSearchTimer) {
      clearTimeout(logSearchTimer);
      logSearchTimer = null;
    }
    searching.set(false);
    searchRows.set([]);
  };
  const startLiveSearch = (text: string) => {
    logsSearchActive.set(text !== "");
    const run = ++logSearchRun;
    if (logSearchTimer) {
      clearTimeout(logSearchTimer);
      logSearchTimer = null;
    }
    if (!text) {
      searching.set(false);
      searchRows.set([]);
      return;
    }
    searching.set(true);
    searchRows.set([]);
    logSearchTimer = setTimeout(() => {
      logSearchTimer = null;
      void runLogSearch(text, run);
    }, LOG_SEARCH_DEBOUNCE_MS);
  };
  const setQuery = (value: string) => {
    query.set(value);
    // 暂停期间直接过滤快照，不扫描完整日志文件，也不显示搜索加载状态。
    if (paused()) {
      cancelLiveSearch();
      return;
    }
    startLiveSearch(value.trim());
  };
  const pause = () => {
    if (!paused()) {
      // 冻结当前日志列表作为快照；之后的刷新不会改动快照内容。
      cancelLiveSearch();
      frozen.set(props.items().map((item) => ({ ...item })));
      snapshotAt.set(clockText());
      paused.set(true);
      return;
    }
    paused.set(false);
    frozen.set([]);
    snapshotAt.set("");
    const text = query().trim();
    if (text !== "") startLiveSearch(text);
    else logsSearchActive.set(false);
  };
  const clear = () => {
    void runtimeAction("clearLogs");
    frozen.set([]);
    searchRows.set([]);
  };
  const snapshotRows = computed<LogRow[]>(() => {
    const needle = query().trim().toLowerCase();
    if (!needle) return frozen().map(parseLog).reverse();
    const words = needle.split(/\s+/).filter(Boolean);
    return frozen()
      .filter((item) => {
        const row = parseLog(item);
        const raw = String(item?.message ?? item?.text ?? "");
        const hay = `${row.time} ${row.level} ${row.message} ${raw}`.toLowerCase();
        return words.every((word) => hay.includes(word));
      })
      .map(parseLog)
      .reverse();
  });
  const rows = computed<LogRow[]>(() => {
    if (paused()) return snapshotRows();
    if (query().trim() !== "") return searchRows();
    return props.items().map(parseLog).reverse();
  });
  const searchingText = () => !paused() && query().trim() !== "" && searching();
  const count = () => rows().length;
  const dark = isDark();
  const levelClass = (level: string) => {
    if (level.startsWith("err") || level.startsWith("fatal")) return dark ? "border-[rgba(224,65,65,0.3)] bg-[rgba(224,65,65,0.14)] text-[#f09d9d]" : "border-[rgba(224,65,65,0.2)] bg-[rgba(224,65,65,0.10)] text-[#d03434]";
    if (level.startsWith("warn")) return dark ? "border-[rgba(217,165,22,0.3)] bg-[rgba(217,165,22,0.14)] text-[#e6c15e]" : "border-[rgba(217,165,22,0.2)] bg-[rgba(217,165,22,0.12)] text-[#a85a12]";
    if (level.startsWith("debug")) return dark ? "border-[rgba(141,153,171,0.2)] bg-[rgba(141,153,171,0.10)] text-[#b9c3d2]" : "border-[rgba(111,122,140,0.2)] bg-[rgba(111,122,140,0.10)] text-[#64748b]";
    return dark ? "border-[rgba(140,165,255,0.3)] bg-[rgba(63,95,240,0.16)] text-[#aec1ff]" : "border-[rgba(63,95,240,0.18)] bg-[rgba(63,95,240,0.10)] text-[#3f5ff0]";
  };
  return (
    <View class={PAGE_BG}>
      <PageHeader
        title="日志"
        right={<SearchInput testID="logs-search" value={query()} set={setQuery} placeholder="搜索日志" width={220} height={36} />}
      >
        <View class="flex-row flex-wrap items-center gap-2">
          <StatusDot on={!paused()} tone={paused() || searchingText() ? "yellow" : "green"} />
          <Text class="text-[12px] text-[#636e81] dark:text-[#8d99ab]">{paused() ? "已暂停" : query().trim() ? (searching() ? "搜索中" : "搜索结果") : "实时"}</Text>
          {paused() ? <SnapshotBadge testID="logs-snapshot" time={snapshotAt()} /> : null}
          {searchingText() ? <Spinner testID="logs-searching-spinner" size={12} tint={mutedIcon()} /> : null}
          <View class="h-3 w-px bg-[#d9dde5] dark:bg-[rgba(255,255,255,0.12)]" />
          <Text class="text-[12px] text-[#374254] dark:text-[#b9c3d2]">日志条数</Text>
          <View class="h-5 min-w-[22px] flex-row items-center justify-center rounded-full bg-[rgba(63,95,240,0.12)] px-1.5">
            <Text class="text-[10px] font-mono font-semibold text-[#3450d4] dark:text-[#aec1ff]">{count()}</Text>
          </View>
          <View class="h-3 w-px bg-[#d9dde5] dark:bg-[rgba(255,255,255,0.12)]" />
          <Btn testID="logs-pause" text={paused() ? "继续" : "暂停"} icon={paused() ? "play" : "pause"} variant="secondary" size="sm" disabled={!paused() && query().trim() !== ""} onPress={pause} />
          <Btn testID="logs-clear" text="清空" icon="trash" variant="secondary" size="sm" onPress={clear} />
        </View>
      </PageHeader>

      <View class="flex-1 overflow-hidden px-7 pb-8 pt-2">
        <Card class="flex-1 overflow-hidden">
          <View
            class="items-center border-b border-[#e2e5ec] bg-[#f8f9fb] px-4 dark:border-[rgba(255,255,255,0.06)] dark:bg-[#141922]"
            style={{ display: "grid", gridTemplateColumns: "130px 80px minmax(0, 1fr)", columnGap: 16, minHeight: 36 }}
          >
            <Text class="text-[11px] font-semibold text-[#646f82] dark:text-[#8d99ab]">时间</Text>
            <Text class="text-[11px] font-semibold text-[#646f82] dark:text-[#8d99ab]">级别</Text>
            <Text class="text-[11px] font-semibold text-[#646f82] dark:text-[#8d99ab]">消息</Text>
          </View>
          {rows().length === 0 ? (
            searchingText() ? (
              <TableEmpty
                icon="search"
                title="正在搜索日志"
                detail={`从当前 sing-box 日志文件末尾向前扫描，最多返回 ${MAX_LOG_SEARCH_RESULTS} 条匹配。`}
              />
            ) : (
              <TableEmpty
                icon={query().trim() ? "search-x" : "history"}
                title={query().trim() ? "没有匹配的日志" : "暂无日志"}
                detail={query().trim() ? "试试其他关键词。" : "启动内核后，日志会实时显示在这里。"}
                actionLabel="清空搜索"
                onAction={query().trim() ? () => setQuery("") : undefined}
              />
            )
          ) : (
            <Scroll class="flex-1" style={{ minHeight: 0 }}>
              <View class="gap-1 p-2">
                {rows().map((row, i) => (
                  <View
                    testID={`log-row-${i}`}
                    class="items-center rounded-[8px] border border-transparent bg-white/50 px-4 hover:border-[rgba(63,95,240,0.18)] hover:bg-[#f5f6f9] dark:bg-[rgba(22,27,36,0.6)] dark:hover:border-[rgba(140,165,255,0.24)] dark:hover:bg-[rgba(63,95,240,0.10)]"
                    style={{ display: "grid", gridTemplateColumns: "130px 80px minmax(0, 1fr)", columnGap: 16, paddingTop: 8, paddingBottom: 8 }}
                  >
                    <Text class="font-mono text-[11px] text-[#768193] dark:text-[#8d99ab]">{row.time || "—"}</Text>
                    <View class="flex-row items-center">
                      <View class={`rounded-[5px] border px-1.5 py-[1px] ${levelClass(row.level)}`}>
                        <Text class="text-[9px] font-bold uppercase">{row.level.toUpperCase()}</Text>
                      </View>
                    </View>
                    <View class="gap-0.5" style={{ minWidth: 0 }}>
                      <Text class="font-mono text-[11px] text-[#374254] dark:text-[#b9c3d2]">{row.message}</Text>
                      {row.hint ? (
                        <View class="self-start rounded-[4px] bg-[rgba(217,165,22,0.12)] px-1.5 py-[2px]">
                          <Text class="text-[10px] leading-relaxed text-[#a85a12] dark:text-[#e6c15e]">💡 {row.hint}</Text>
                        </View>
                      ) : null}
                    </View>
                  </View>
                ))}
              </View>
            </Scroll>
          )}
        </Card>
      </View>
    </View>
  );
}

function connectionFields(item: Record<string, any>) {
  const meta = (item.metadata ?? {}) as Record<string, any>;
  const host = String(item.host ?? meta.host ?? meta.sniffHost ?? item.destination ?? meta.destinationIP ?? "未知目标");
  const ip = String(meta.destinationIP ?? item.destinationIP ?? "");
  const port = String(meta.destinationPort ?? item.port ?? "");
  const network = String(meta.network ?? item.network ?? "");
  const type = String(item.type ?? meta.type ?? "");
  const rawProcess = String(meta.processPath ?? item.process ?? meta.process ?? "");
  const process = rawProcess ? (rawProcess.split(/[\\/]/).pop() || rawProcess) : "";
  const rule = String(item.rule ?? item.rulePayload ?? "");
  const chainsRaw = item.chains ?? item.chain ?? [];
  const chains = Array.isArray(chainsRaw) ? chainsRaw.map(String) : chainsRaw ? [String(chainsRaw)] : [];
  const download = Number(item.download ?? 0);
  const upload = Number(item.upload ?? 0);
  const start = String(item.start ?? item.time ?? "");
  return { host, ip, port, network, type, process, rule, chains, download, upload, start };
}

// 链路里的内部出站 tag 显示成可读名称，节点名原样显示。
const CHAIN_LABELS: Record<string, string> = {
  selector_out: "代理",
  direct_out: "直连",
  block_out: "拦截",
  final: "当前选择",
  chain_front_out: "前置代理链",
  chain_back_out: "后置代理链",
};

function chainLabel(tag: string): string {
  return CHAIN_LABELS[tag] ?? tag;
}

/** 完整链路文本，用于悬停提示 */
function chainTitle(chains: string[]): string {
  return chains
    .map((chain) => {
      const label = chainLabel(chain);
      return label !== chain ? `${label} (${chain})` : chain;
    })
    .join(" → ");
}

type RuleIndex = { names: Record<string, string>; policyByRuleSets: Map<string, string> };

// 规则集名称与策略映射要各读一次原生接口；页面每秒重渲染一次，缓存一小段时间即可。
const RULE_INDEX_TTL = 15000;
let ruleIndexCache: RuleIndex | null = null;
let ruleIndexAt = 0;
let ruleIndexLoading = false;
const ruleIndexState = signal<RuleIndex>({ names: {}, policyByRuleSets: new Map() });

function ruleSetsFromRule(rule: any): string[] {
  if (!rule || typeof rule !== "object") return [];
  const fromSelf = Array.isArray(rule.rule_set) ? rule.rule_set.map(String) : [];
  if (rule.type === "logical" && Array.isArray(rule.rules)) {
    return [...fromSelf, ...rule.rules.flatMap(ruleSetsFromRule)];
  }
  return fromSelf;
}

/** 策略引用的规则集：优先 ruleSet，兼容 logical_rule 与内置/ACL 规则集的旧数据 */
function policyRuleSets(policy: Record<string, any>): string[] {
  if (Array.isArray(policy?.ruleSet) && policy.ruleSet.length > 0) return policy.ruleSet.map(String);
  let logical = policy?.logical_rule;
  if (typeof logical === "string") {
    try {
      logical = JSON.parse(logical);
    } catch {
      logical = null;
    }
  }
  if (logical) {
    const fromLogical = ruleSetsFromRule(logical).filter(Boolean);
    if (fromLogical.length > 0) return fromLogical;
  }
  const buildIn = policy?.ruleSetBuildIn ?? policy?.rule_set_build_in ?? [];
  const acl = policy?.ruleSetAcl ?? [];
  return [...(Array.isArray(buildIn) ? buildIn : []), ...(Array.isArray(acl) ? acl : [])].map(String);
}

// 规则集名称与策略映射通过异步绑定在后台读取，读完后写入信号触发重绘，
// 避免在渲染路径上同步读取规则集目录。
async function ensureRuleIndex(force = false): Promise<void> {
  const now = Date.now();
  if (!force && ruleIndexCache && now - ruleIndexAt < RULE_INDEX_TTL) {
    if (ruleIndexState() !== ruleIndexCache) ruleIndexState.set(ruleIndexCache);
    return;
  }
  if (ruleIndexLoading) return;
  ruleIndexLoading = true;
  try {
    const names: Record<string, string> = {};
    try {
      const groups = JSON.parse(await fetchRuleSetGroups()) as Array<Record<string, any>>;
      for (const group of groups ?? []) {
        for (const item of (group?.items ?? []) as Array<Record<string, any>>) {
          const id = String(item?.id ?? "");
          const name = String(item?.name ?? "");
          if (id && name) names[id] = name;
        }
      }
    } catch {
      // 规则集名称拿不到时原样显示 id
    }
    const policyByRuleSets = new Map<string, string>();
    try {
      const policies = JSON.parse(await fetchPolicies()) as Array<Record<string, any>>;
      // 启用中的策略优先
      const ordered = [...(policies ?? [])].sort((a, b) => Number(b?.enabled !== false) - Number(a?.enabled !== false));
      for (const policy of ordered) {
        const name = String(policy?.name ?? "");
        if (!name) continue;
        const ruleSets = policyRuleSets(policy);
        if (ruleSets.length === 0) continue;
        const key = [...new Set(ruleSets.filter(Boolean))].sort().join("\u0000");
        if (key && !policyByRuleSets.has(key)) policyByRuleSets.set(key, name);
      }
    } catch {
      // 策略拿不到时只显示规则集名称
    }
    ruleIndexCache = { names, policyByRuleSets };
    ruleIndexAt = Date.now();
    ruleIndexState.set(ruleIndexCache);
  } finally {
    ruleIndexLoading = false;
  }
}

/** 把 sing-box 连接规则文本里的 rule_set id / 内部出站 tag 换成可读名称 */
function formatRule(rule: string, index: RuleIndex): string {
  if (!rule) return "";
  // rule_set 列表与某条策略完整匹配时直接显示策略名，不再显示规则集列表与 => route(...)
  const exact = rule.match(/^rule_set=\[([^\]]*)\]\s*(?:=>\s*route\([^)]*\))?\s*$/);
  if (exact) {
    const tokens = exact[1].trim().split(/[\s,]+/).filter(Boolean);
    const key = [...new Set(tokens)].sort().join("\u0000");
    const policyName = index.policyByRuleSets.get(key);
    if (policyName) return policyName;
  }
  const label = (tag: string) => index.names[tag] || tag;
  let text = rule.replace(/rule_set=\[([^\]]*)\]/g, (_match, inner: string) => {
    const tokens = inner.trim().split(/[\s,]+/).filter(Boolean);
    return `rule_set=[${tokens.map(label).join(" / ")}]`;
  });
  text = text.replace(/rule_set=(?!\[)([^\s\]]+)/g, (_match, tag: string) => `rule_set=${label(tag)}`);
  text = text.replace(/route\(([^)]+)\)/g, (_match, tag: string) => `route(${chainLabel(tag.trim())})`);
  return text;
}

type ExtractableRule = { type: string; key: string; label: string; value: string };

function isIpLike(value: string): boolean {
  const text = value.trim();
  if (/^\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}$/.test(text)) return true;
  return text.includes(":") && /^[0-9a-fA-F:.[\]]+$/.test(text);
}

function extractConnectionRules(item: Record<string, any>): ExtractableRule[] {
  const f = connectionFields(item);
  const rules: ExtractableRule[] = [];
  const processValue = f.process.trim();
  if (processValue && processValue !== "-" && processValue !== "—") {
    rules.push({ type: "processNames", key: "process_name", label: "进程", value: processValue });
  }
  const host = f.host.trim();
  const destinationIP = f.ip.trim();
  if (host && host !== "unknown" && host !== "未知目标" && host !== "—" && !isIpLike(host) && host !== destinationIP) {
    rules.push({ type: "domain", key: "domain", label: "域名", value: host });
  }
  let ip = destinationIP;
  if (!ip && host && host !== "unknown" && host !== "未知目标" && isIpLike(host)) ip = host;
  if (ip) {
    let cidr = ip;
    if (isIpLike(ip) && !ip.includes("/")) cidr = ip.includes(":") ? `${ip}/128` : `${ip}/32`;
    rules.push({ type: "ipCidr", key: "ip_cidr", label: "IP", value: cidr });
  }
  return rules;
}

function mergeConnectionRules(existing: any, newRules: ExtractableRule[]): Record<string, any> {
  const headless: Array<Record<string, any>> = [];
  for (const rule of newRules) {
    const values = rule.value.split(",").map((value) => value.trim()).filter(Boolean);
    if (values.length === 0) continue;
    headless.push({ [rule.key]: values });
  }
  if (!existing || !Array.isArray(existing.rules) || existing.rules.length === 0) {
    return { type: "logical", mode: "or", rules: headless };
  }
  if (existing.mode === "or" && !existing.invert) {
    return { ...existing, rules: [...existing.rules, ...headless] };
  }
  return { type: "logical", mode: "or", rules: [existing, ...headless] };
}

// 连接页暂停状态和快照放在模块级，父级重渲染时不会丢失；离开页面时重置。
export const connectionsPaused = signal(false);
const connectionsFrozen = signal<Array<Record<string, any>>>([]);
const connectionsSnapshotAt = signal("");

export function ConnectionsPage(props: { items: () => Array<Record<string, any>> }) {
  const query = signal("");
  const ruleDialog = signal<Record<string, any> | null>(null);
  const ruleSelected = signal(0);
  const ruleMode = signal<"existing" | "new">("existing");
  const ruleProviderId = signal("");
  const ruleSetSearch = signal("");
  const ruleNewName = signal("");
  const ruleMessage = signal("");
  const ruleProviders = signal<Array<Record<string, any>>>([]);
  const ruleSaving = signal(false);
  const status = signal("");
  const paused = connectionsPaused;
  const frozen = connectionsFrozen;
  const snapshotAt = connectionsSnapshotAt;
  effect(() => {
    paused.set(false);
    frozen.set([]);
    snapshotAt.set("");
    void ensureRuleIndex();
    return () => {
      paused.set(false);
      frozen.set([]);
      snapshotAt.set("");
    };
  });
  // 暂停期间只读取冻结的快照，连接列表不再随后端刷新变化。
  const sourceItems = () => (paused() ? frozen() : props.items());
  const filtered = () => {
    const needle = query().trim().toLowerCase();
    return sourceItems().filter((item) => !needle || JSON.stringify(item).toLowerCase().includes(needle));
  };
  const togglePause = () => {
    if (!paused()) {
      frozen.set(props.items().map((item) => ({ ...item })));
      snapshotAt.set(clockText());
      paused.set(true);
      return;
    }
    paused.set(false);
    frozen.set([]);
    snapshotAt.set("");
  };
  const totalDownload = () => filtered().reduce((sum, item) => sum + Number(item.download ?? 0), 0);
  const totalUpload = () => filtered().reduce((sum, item) => sum + Number(item.upload ?? 0), 0);
  const dialogRules = () => {
    const current = ruleDialog();
    return current ? extractConnectionRules(current) : [];
  };
  const filteredRuleProviders = () => {
    const keyword = ruleSetSearch().trim().toLowerCase();
    return ruleProviders().filter((provider) => !keyword || `${String(provider.name ?? "")} ${String(provider.id ?? "")}`.toLowerCase().includes(keyword));
  };
  const openRuleDialog = (item: Record<string, any>) => {
    ruleDialog.set(item);
    ruleSelected.set(0);
    ruleMode.set("existing");
    ruleProviderId.set("");
    ruleSetSearch.set("");
    ruleNewName.set("");
    ruleMessage.set("");
    // 规则集和策略可能刚被改过，打开弹窗时强制刷新一次映射
    void ensureRuleIndex(true);
    void (async () => {
      try {
        const providers = (JSON.parse(await snapshotAsync()).providerItems ?? []) as Array<Record<string, any>>;
        ruleProviders.set(providers.filter((provider) => String(provider.type ?? "") === "local"));
      } catch {
        ruleProviders.set([]);
      }
    })();
  };
  const saveRule = async () => {
    const current = ruleDialog();
    if (!current || ruleSaving()) return;
    const rules = dialogRules();
    const chosen = rules[ruleSelected()];
    if (!chosen) {
      ruleMessage.set("无法从该连接中提取有效信息");
      return;
    }
    ruleSaving.set(true);
    try {
      if (ruleMode() === "new") {
        const name = ruleNewName().trim();
        if (!name) {
          ruleMessage.set("请输入规则集名称");
          return;
        }
        const logic = mergeConnectionRules(null, [chosen]);
        await saveProviderLogic(JSON.stringify({ name, url: "", type: "local", enabled: true, logical_rule: logic }));
        status.set(`已添加到规则集「${name}」`);
        ruleDialog.set(null);
      } else {
        const providerId = ruleProviderId();
        if (!providerId) {
          ruleMessage.set("请选择一个目标规则集");
          return;
        }
        const provider = ruleProviders().find((entry) => String(entry.id ?? "") === providerId);
        if (!provider) {
          ruleMessage.set("目标规则集不存在");
          return;
        }
        const logic = mergeConnectionRules(provider.logical_rule, [chosen]);
        await saveProviderLogic(JSON.stringify({
          ...provider,
          id: provider.id,
          name: provider.name,
          url: provider.url ?? "",
          type: "local",
          enabled: provider.enabled !== false,
          logical_rule: logic,
        }));
        status.set(`已添加到规则集「${String(provider.name ?? "")}」`);
        ruleDialog.set(null);
      }
    } catch (error) {
      ruleMessage.set(String((error as any)?.message ?? error));
    } finally {
      ruleSaving.set(false);
    }
  };
  const dark = isDark();
  const ruleIndex = ruleIndexState();
  const grid = "minmax(0, 1.8fr) minmax(0, 1.1fr) minmax(0, 1fr) minmax(0, 1.1fr) 72px 60px 60px";
  return (
    <View class={PAGE_BG}>
      <PageHeader
        title="连接"
        right={<SearchInput testID="connections-search" value={query()} set={query.set} placeholder="搜索连接" width={220} height={36} />}
      >
        <View class="flex-row flex-wrap items-center gap-2">
          <StatusDot on={!paused() && props.items().length > 0} tone={paused() ? "yellow" : props.items().length > 0 ? "green" : "gray"} />
          <Text class="text-[12px] text-[#636e81] dark:text-[#8d99ab]">{paused() ? "已暂停" : props.items().length > 0 ? "实时连接列表" : "暂无活动连接"}</Text>
          {paused() ? <SnapshotBadge testID="connections-snapshot" time={snapshotAt()} /> : null}
          <View class="h-5 min-w-[22px] flex-row items-center justify-center rounded-full bg-[rgba(63,95,240,0.12)] px-1.5">
            <Text class="text-[10px] font-semibold text-[#3450d4] dark:text-[#aec1ff]">{filtered().length}</Text>
          </View>
          <View class="h-3 w-px bg-[#d9dde5] dark:bg-[rgba(255,255,255,0.12)]" />
          <View class="flex-row items-center gap-1 rounded-full border border-[#e2e5ec] bg-white px-2 py-1 dark:border-[rgba(255,255,255,0.08)] dark:bg-[rgba(255,255,255,0.04)]">
            <Icon name="arrow-down" size={11} color={dark ? "#45cfa6" : "#128a4e"} />
            <Text class="font-mono text-[11px] text-[#374254] dark:text-[#b9c3d2]">{formatBytes(totalDownload())}</Text>
          </View>
          <View class="flex-row items-center gap-1 rounded-full border border-[#e2e5ec] bg-white px-2 py-1 dark:border-[rgba(255,255,255,0.08)] dark:bg-[rgba(255,255,255,0.04)]">
            <Icon name="arrow-up" size={11} color={dark ? "#a7bcff" : "#3f5ff0"} />
            <Text class="font-mono text-[11px] text-[#374254] dark:text-[#b9c3d2]">{formatBytes(totalUpload())}</Text>
          </View>
          <Btn testID="connections-pause" text={paused() ? "继续" : "暂停"} icon={paused() ? "play" : "pause"} variant="secondary" size="sm" onPress={togglePause} />
          <Btn testID="connections-close-all" text="关闭全部" icon="x" variant="secondary" size="sm" onPress={() => { void closeAllConnections().catch(() => {}); }} />
          {status() !== "" ? <Text testID="connections-status" class="text-[12px] text-[#3450d4] dark:text-[#aec1ff]">{status()}</Text> : null}
        </View>
      </PageHeader>

      <View class="flex-1 overflow-hidden px-7 pb-8 pt-2">
        <Card class="flex-1 overflow-hidden">
          <View
            class="items-center border-b border-[#e2e5ec] bg-[#f8f9fb] px-3 dark:border-[rgba(255,255,255,0.06)] dark:bg-[#141922]"
            style={{ display: "grid", gridTemplateColumns: grid, columnGap: 12, minHeight: 36 }}
          >
            <Text class="text-[11px] font-semibold text-[#646f82] dark:text-[#8d99ab]">地址</Text>
            <Text class="text-[11px] font-semibold text-[#646f82] dark:text-[#8d99ab]">进程</Text>
            <Text class="text-[11px] font-semibold text-[#646f82] dark:text-[#8d99ab]">链路</Text>
            <Text class="text-[11px] font-semibold text-[#646f82] dark:text-[#8d99ab]">规则</Text>
            <Text class="text-[11px] font-semibold text-[#646f82] dark:text-[#8d99ab]" style={{ textAlign: "right" }}>流量</Text>
            <Text class="text-[11px] font-semibold text-[#646f82] dark:text-[#8d99ab]" style={{ textAlign: "right" }}>时间</Text>
            <Text class="text-[11px] font-semibold text-[#646f82] dark:text-[#8d99ab]" style={{ textAlign: "center" }}>操作</Text>
          </View>
          {filtered().length === 0 ? (
            <TableEmpty
              icon={query().trim() ? "search-x" : "activity"}
              title={query().trim() ? "没有匹配的连接" : "暂无活动连接"}
              detail={query().trim() ? "试试其他关键词。" : "有活动连接时，连接详情会显示在这里。"}
              actionLabel="清空搜索"
              onAction={query().trim() ? () => query.set("") : undefined}
            />
          ) : (
            <Scroll class="flex-1" style={{ minHeight: 0 }}>
              <View class="gap-1 p-2">
                {filtered().map((item, index) => {
                  const f = connectionFields(item);
                  const ruleText = formatRule(f.rule, ruleIndex) || "—";
                  return (
                    <View
                      testID={`connection-${index}`}
                      class="items-center rounded-[8px] border border-transparent bg-white/55 px-3 hover:border-[rgba(63,95,240,0.18)] hover:bg-[#f5f6f9] dark:bg-[rgba(22,27,36,0.6)] dark:hover:border-[rgba(140,165,255,0.24)] dark:hover:bg-[rgba(63,95,240,0.10)]"
                      style={{ display: "grid", gridTemplateColumns: grid, columnGap: 12, paddingTop: 8, paddingBottom: 8 }}
                    >
                      <View class="gap-0.5 overflow-hidden" style={{ minWidth: 0 }}>
                        <View class="flex-row items-center gap-1.5" style={{ minWidth: 0 }}>
                          <Text class="flex-1 text-[12px] font-semibold text-[#161b24] dark:text-[#e8ecf3]" style={{ minWidth: 0, numberOfLines: 1, textOverflow: "ellipsis" }}>{f.host}{f.port ? `:${f.port}` : ""}</Text>
                          {f.network ? (
                            <View class={`rounded-[4px] border px-1 py-[1px] ${f.network === "tcp" ? "border-[rgba(63,95,240,0.18)] bg-[rgba(63,95,240,0.10)]" : "border-[rgba(217,165,22,0.18)] bg-[rgba(217,165,22,0.12)]"}`} style={{ flexShrink: 0 }}>
                              <Text class={`text-[9px] font-bold uppercase ${f.network === "tcp" ? "text-[#3f5ff0] dark:text-[#aec1ff]" : "text-[#a85a12] dark:text-[#e6c15e]"}`}>{f.network}</Text>
                            </View>
                          ) : null}
                        </View>
                        {f.ip ? <Text class="font-mono text-[10px] text-[#768193] dark:text-[#8d99ab]" style={{ numberOfLines: 1, textOverflow: "ellipsis" }}>{f.ip}</Text> : null}
                      </View>
                      <View class="gap-0.5" style={{ minWidth: 0 }}>
                        <Text class="text-[11px] font-semibold text-[#374254] dark:text-[#b9c3d2]">{f.process || "—"}</Text>
                        <Text class="font-mono text-[10px] text-[#768193] dark:text-[#8d99ab]">{f.type}</Text>
                      </View>
                      <View
                        class="flex-row items-center gap-1 overflow-hidden"
                        style={{ minWidth: 0, flexWrap: "nowrap" }}
                        tooltip={f.chains.length > 0 ? <Text class="text-[11px]">{chainTitle(f.chains)}</Text> : undefined}
                      >
                        {f.chains.length > 0 ? (
                          <View class="max-w-[88px] rounded-[5px] border border-[#e2e5ec] bg-[#f7f8fa] px-1.5 py-[2px] dark:border-[rgba(255,255,255,0.08)] dark:bg-[rgba(255,255,255,0.04)]" style={{ flexShrink: 1 }}>
                            <Text class="text-[10px] text-[#374254] dark:text-[#b9c3d2]" style={{ numberOfLines: 1, textOverflow: "ellipsis" }}>{chainLabel(f.chains[0])}</Text>
                          </View>
                        ) : <Text class="text-[10px] text-[#8d99ab]">—</Text>}
                      </View>
                      <View style={{ minWidth: 0 }} tooltip={<Text class="text-[11px]">{ruleText}</Text>}>
                        <View class="self-start rounded-[6px] border border-[#e2e5ec] bg-[#f7f8fa] px-2 py-1 dark:border-[rgba(255,255,255,0.08)] dark:bg-[rgba(255,255,255,0.04)]" style={{ maxWidth: "100%" }}>
                          <Text class="text-[10px] text-[#636e81] dark:text-[#b9c3d2]" style={{ numberOfLines: 1, textOverflow: "ellipsis" }}>{ruleText}</Text>
                        </View>
                      </View>
                      <View class="items-end gap-0.5">
                        <View class="flex-row items-center gap-0.5">
                          <Icon name="arrow-down" size={10} color={dark ? "#45cfa6" : "#128a4e"} />
                          <Text class="font-mono text-[11px] text-[#128a4e] dark:text-[#45cfa6]">{formatBytes(f.download)}</Text>
                        </View>
                        <View class="flex-row items-center gap-0.5">
                          <Icon name="arrow-up" size={10} color={dark ? "#a7bcff" : "#3f5ff0"} />
                          <Text class="font-mono text-[11px] text-[#3f5ff0] dark:text-[#a7bcff]">{formatBytes(f.upload)}</Text>
                        </View>
                      </View>
                      <Text class="font-mono text-[10.5px] text-[#768193] dark:text-[#8d99ab]" style={{ textAlign: "right" }}>{f.start ? f.start.slice(11, 19) || f.start : "—"}</Text>
                      <View class="flex-row items-center justify-center gap-0.5">
                        <View testID={`connection-rule-${index}`} role="button" accessibilityLabel="加入规则" onPress={() => openRuleDialog(item)} class="size-7 flex-row items-center justify-center rounded-[8px] hover:bg-[rgba(63,95,240,0.10)] dark:hover:bg-[rgba(140,165,255,0.16)]">
                          <Icon name="plus" size={13} color={dark ? "#a7bcff" : "#3450d4"} />
                        </View>
                        <View testID={`connection-close-${index}`} role="button" accessibilityLabel="关闭连接" onPress={() => { void closeConnection(String(item.id ?? "")).catch(() => {}); }} class="size-7 flex-row items-center justify-center rounded-[8px] hover:bg-[rgba(224,65,65,0.10)] dark:hover:bg-[rgba(224,65,65,0.18)]">
                          <Icon name="x" size={13} color={dark ? "#f09d9d" : "#e04141"} />
                        </View>
                      </View>
                    </View>
                  );
                })}
              </View>
            </Scroll>
          )}
        </Card>
      </View>

      {ruleDialog() ? (
        <Modal
          testID="connection-rule-dialog"
          title="添加到规则集"
          width={520}
          onClose={() => ruleDialog.set(null)}
          footer={
            <>
              <Btn testID="connection-rule-cancel" text="取消" variant="ghost" onPress={() => ruleDialog.set(null)} />
              <Btn
                testID="connection-rule-save"
                text="确认"
                variant="primary"
                loading={ruleSaving()}
                disabled={dialogRules().length === 0 || !dialogRules()[ruleSelected()] || (ruleMode() === "new" ? !ruleNewName().trim() : !ruleProviderId())}
                onPress={() => { void saveRule(); }}
              />
            </>
          }
        >
          <View class="gap-4">
            <View class="gap-1.5">
              <Text class="text-[12px] font-medium text-[#374254] dark:text-[#b9c3d2]">选择要添加的规则</Text>
              {dialogRules().length === 0 ? (
                <Text class="py-2 text-[12px] text-[#768193] dark:text-[#8d99ab]">无法从该连接中提取有效信息</Text>
              ) : (
                <View class="gap-1.5">
                  {dialogRules().map((rule, index) => {
                    const selected = ruleSelected() === index;
                    return (
                      <View
                        testID={`connection-rule-option-${index}`}
                        role="radio"
                        accessibilityState={{ selected }}
                        onPress={() => ruleSelected.set(index)}
                        class={`flex-row items-center gap-2 rounded-[8px] border px-3 py-2 ${selected ? "border-[rgba(63,95,240,0.45)] bg-[rgba(63,95,240,0.08)]" : "border-[#e2e5ec] bg-white dark:border-[rgba(255,255,255,0.08)] dark:bg-[rgba(255,255,255,0.03)]"}`}
                      >
                        <View class={`size-4 flex-row items-center justify-center rounded-full border ${selected ? "border-[#3f5ff0] bg-[#3f5ff0]" : "border-[#b9c2d2]"}`}>
                          {selected ? <Icon name="check" size={9} color="#ffffff" /> : null}
                        </View>
                        <Chip text={rule.label} tone={selected ? "accent" : "neutral"} />
                        <Text class="flex-1 font-mono text-[12px] text-[#161b24] dark:text-[#e8ecf3]" style={{ numberOfLines: 1 }}>{rule.value}</Text>
                      </View>
                    );
                  })}
                </View>
              )}
            </View>

            <View class="gap-1.5">
              <Text class="text-[12px] font-medium text-[#374254] dark:text-[#b9c3d2]">目标规则集</Text>
              <View class="flex-row gap-1.5">
                <View
                  testID="connection-rule-mode-existing"
                  role="tab"
                  accessibilityState={{ selected: ruleMode() === "existing" }}
                  onPress={() => { ruleMode.set("existing"); ruleMessage.set(""); }}
                  class={`flex-1 flex-row items-center justify-center rounded-[8px] border px-3 py-1.5 ${ruleMode() === "existing" ? "border-[rgba(63,95,240,0.45)] bg-[rgba(63,95,240,0.10)]" : "border-[#e2e5ec] dark:border-[rgba(255,255,255,0.08)]"}`}
                >
                  <Text class={`text-[12px] font-medium ${ruleMode() === "existing" ? "text-[#3450d4] dark:text-[#aec1ff]" : "text-[#374254] dark:text-[#b9c3d2]"}`}>选择已有</Text>
                </View>
                <View
                  testID="connection-rule-mode-new"
                  role="tab"
                  accessibilityState={{ selected: ruleMode() === "new" }}
                  onPress={() => { ruleMode.set("new"); ruleMessage.set(""); }}
                  class={`flex-1 flex-row items-center justify-center rounded-[8px] border px-3 py-1.5 ${ruleMode() === "new" ? "border-[rgba(63,95,240,0.45)] bg-[rgba(63,95,240,0.10)]" : "border-[#e2e5ec] dark:border-[rgba(255,255,255,0.08)]"}`}
                >
                  <Text class={`text-[12px] font-medium ${ruleMode() === "new" ? "text-[#3450d4] dark:text-[#aec1ff]" : "text-[#374254] dark:text-[#b9c3d2]"}`}>新建规则集</Text>
                </View>
              </View>
              {ruleMode() === "existing" ? (
                ruleProviders().length === 0 ? (
                  <Text class="py-2 text-[12px] text-[#768193] dark:text-[#8d99ab]">暂无本地规则集，请新建一个</Text>
                ) : (
                  <View class="gap-2">
                    <SearchInput testID="connection-rule-set-search" value={ruleSetSearch()} set={ruleSetSearch.set} placeholder="搜索规则集..." width={300} height={32} />
                    <Scroll style={{ maxHeight: 180 }}>
                      <View class="gap-1.5">
                        {filteredRuleProviders().map((provider) => {
                          const id = String(provider.id ?? "");
                          const selected = ruleProviderId() === id;
                          return (
                            <View
                              testID={`connection-rule-set-${id}`}
                              role="option"
                              accessibilityState={{ selected }}
                              onPress={() => ruleProviderId.set(id)}
                              class={`rounded-[8px] border px-3 py-2 ${selected ? "border-[rgba(63,95,240,0.45)] bg-[rgba(63,95,240,0.10)]" : "border-[#e2e5ec] bg-white dark:border-[rgba(255,255,255,0.08)] dark:bg-[rgba(255,255,255,0.03)]"}`}
                            >
                              <Text class={`text-[12px] ${selected ? "font-semibold text-[#3450d4] dark:text-[#aec1ff]" : "text-[#374254] dark:text-[#b9c3d2]"}`}>{String(provider.name ?? id)}</Text>
                            </View>
                          );
                        })}
                      </View>
                    </Scroll>
                  </View>
                )
              ) : (
                <InputBox testID="connection-rule-name" value={ruleNewName()} onChange={ruleNewName.set} placeholder="输入规则集名称，如：我的规则" class="h-10" />
              )}
            </View>
            {ruleMessage() !== "" ? <Text class="text-[12px] text-[#d03434] dark:text-[#f09d9d]">{ruleMessage()}</Text> : null}
          </View>
        </Modal>
      ) : null}
    </View>
  );
}
