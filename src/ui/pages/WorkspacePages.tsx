import { Clipboard, computed, effect, Overlay, PanResponder, Scroll, signal, View } from "nsgo";
import { Icon, Spinner } from "nsgo/ui";
import { snapshot, pageSnapshot, pageSnapshotAsync, runtimeAction, allSettings, setSetting, replaceCollection, deleteCollection, saveSettings, dnsAction, dnsServerRefs, addNamedSubscription, refreshSubscription, profileContent, saveProfileContent, profileNodes, importLocalProfile, chooseFile, downloadRuleProvider, downloadAllProviders, ruleProviderContent, saveRuleProvider, profileOrder, ruleSetGroups as fetchRuleSetGroups, proxyLatency, updateRuleProvider, deleteRuleProvider, ruleProviderOrder } from "app/rover";
import { AlertDialog, Btn, Card, Chip, ConfirmDialog, Divider, EmptyState, InputBox, Modal, MultiLineServerField, PAGE_BG, PageHeader, RuleSetPickerModal, SearchInput, SelectField, StatusDot, Switch, Text, Toast, isDark, mutedIcon, showToast, toastText } from "../ui";
import { createAdvancedRuleField, logicalToVisual, visualGroup, visualToLogical, visualRuleCount, type VisualRule } from "./Policies";

type RuleSetGroupData = { groupKey: string; displayName: string; items: Array<Record<string, any>> };

function formatBytes(value: any): string {
  const bytes = Number(value ?? 0);
  if (!Number.isFinite(bytes) || bytes <= 0) return "0 B";
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  if (bytes < 1024 * 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
  return `${(bytes / (1024 * 1024 * 1024)).toFixed(1)} GB`;
}

function formatExpire(value: any): string {
  const seconds = Number(value ?? 0);
  if (!seconds) return "长期有效";
  const date = new Date(seconds * 1000);
  if (Number.isNaN(date.getTime())) return "过期时间未知";
  return `到期 ${date.getFullYear()}-${String(date.getMonth() + 1).padStart(2, "0")}-${String(date.getDate()).padStart(2, "0")}`;
}

function formatRelativeTime(value: any): string {
  if (!value) return "从未";
  const date = new Date(String(value));
  if (Number.isNaN(date.getTime())) return String(value);
  const diff = Date.now() - date.getTime();
  if (diff < 60000) return "刚刚";
  if (diff < 3600000) return `${Math.floor(diff / 60000)} 分钟前`;
  if (diff < 86400000) return `${Math.floor(diff / 3600000)} 小时前`;
  if (diff < 86400000 * 30) return `${Math.floor(diff / 86400000)} 天前`;
  return `${date.getFullYear()}-${String(date.getMonth() + 1).padStart(2, "0")}-${String(date.getDate()).padStart(2, "0")}`;
}

function formatInterval(seconds: any): string {
  const value = Number(seconds ?? 0);
  if (!value) return "跟随全局";
  if (value % 3600 === 0) return `每 ${value / 3600} 小时`;
  if (value % 60 === 0) return `每 ${value / 60} 分钟`;
  return `每 ${value} 秒`;
}

function profileHost(url: any): string {
  const raw = String(url ?? "");
  if (!raw) return "";
  try {
    const match = raw.match(/^[a-z]+:\/\/([^\/]+)/i);
    return match ? match[1] : raw;
  } catch {
    return raw;
  }
}

// 节点数量异步读取并按订阅缓存：渲染卡片时直接读信号，不在布局期间解析订阅文件。
const profileCounts = signal<Record<string, number>>({});
const profileCountsInFlight = new Set<string>();
const profileCountRevisions: Record<string, number> = {};
async function loadProfileCount(id: string) {
  if (!id) return;
  const revision = (profileCountRevisions[id] ?? 0) + 1;
  profileCountRevisions[id] = revision;
  try {
    const list = await profileNodes(id);
    if (profileCountRevisions[id] !== revision) return;
    const count = Array.isArray(list) ? list.length : 0;
    profileCounts.update((map) => ({ ...map, [id]: count }));
  } catch {
    if (profileCountRevisions[id] !== revision) return;
    profileCounts.update((map) => ({ ...map, [id]: 0 }));
  }
}
function forgetProfileCount(id: string) {
  delete profileCountRevisions[id];
  if (id in profileCounts()) {
    profileCounts.update((map) => {
      const next = { ...map };
      delete next[id];
      return next;
    });
  }
}
async function ensureProfileCounts(items: Array<Record<string, any>>) {
  for (const item of items) {
    const id = String(item.id ?? "");
    if (!id || id in profileCounts() || profileCountsInFlight.has(id)) continue;
    profileCountsInFlight.add(id);
    try {
      await loadProfileCount(id);
    } finally {
      profileCountsInFlight.delete(id);
    }
  }
}

function profileNodeKey(node: Record<string, any>): string {
  return String(node.tag ?? node.name ?? "");
}

function profileNodeLabel(node: Record<string, any>, profileName: string): string {
  const raw = String(node.name ?? node.tag ?? "");
  const tag = String(node.tag ?? "");
  if (tag && tag.includes(" | ")) return tag;
  const prefix = String(profileName ?? "").trim();
  if (prefix && raw && !raw.startsWith(`${prefix} | `)) return `${prefix} | ${raw}`;
  return raw || tag;
}

// Index once per refresh. Exact names precede aliases; ambiguous aliases keep
// the first matching proxy in runtime order, as in the original linear lookup.
function indexProxies(proxies: Array<Record<string, any>>, profileName: string) {
  const exact = new Map<string, number>();
  const aliases = new Map<string, number>();
  const prefix = profileName.trim();
  const entries = proxies.map((proxy, i) => {
    const key = String(proxy.name ?? "");
    if (!exact.has(key)) exact.set(key, i);
    for (let pos = key.indexOf(" | "); pos >= 0; pos = key.indexOf(" | ", pos + 1)) {
      const alias = key.slice(pos + 3);
      if (!aliases.has(alias)) aliases.set(alias, i);
    }
    for (let pos = key.indexOf(" ["); pos >= 0; pos = key.indexOf(" [", pos + 1)) {
      const alias = key.slice(0, pos);
      if (!aliases.has(alias)) aliases.set(alias, i);
    }
    const history = proxy.history;
    const delay = Array.isArray(history) ? history[history.length - 1]?.delay : undefined;
    return { name: key, delay };
  });
  return (node: Record<string, any>) => {
    const tag = String(node.tag ?? "");
    const name = String(node.name ?? "");
    const prefixed = prefix && name ? `${prefix} | ${name}` : "";
    for (const key of [tag, prefixed, name]) {
      const i = key ? exact.get(key) : undefined;
      if (i !== undefined) return entries[i];
    }
    const first = Math.min(tag ? aliases.get(tag) ?? Infinity : Infinity, name ? aliases.get(name) ?? Infinity : Infinity);
    return entries[first] ?? { name: prefixed || tag || name, delay: undefined };
  };
}

const MAX_CONCURRENT_TESTS = 20;

function profileErrorText(err: unknown): string {
  if (err instanceof Error) return err.message;
  const text = String(err);
  return text.startsWith("Error: ") ? text.slice(7) : text;
}

export function ProfilesPage(props: { items: Array<Record<string, any>> }) {
  const search = signal("");
  const dialog = signal(false);
  const adding = signal(false);
  const refreshingId = signal("");
  const localDialog = signal(false);
  const localPath = signal("");
  const edit = signal<Record<string, any> | null>(null);
  const editName = signal("");
  const editUrl = signal("");
  const editInterval = signal("");
  const content = signal<Record<string, any> | null>(null);
  const contentEdit = signal("");
  const nodesDialog = signal<Record<string, any> | null>(null);
  const nodesList = signal<Array<Record<string, any>>>([]);
  const nodesSearch = signal("");
  const nodesHideTimeout = signal(false);
  const nodesMessage = signal("");
  const nodesTestingAll = signal(false);
  const nodesLatencies = new Map<string, string>();
  const nodesStates = new Map<string, "queued" | "testing">();
  let pendingNodes: [string, string[]][] = [];
  const nodesRevision = signal(0);
  let nodesTimer: ReturnType<typeof setTimeout> | undefined;
  let nodesRun = 0;
  let contentRun = 0;
  const menuOpen = signal("");
  const menuAnchor = signal<any>(null);
  const menuAnchors: Record<string, any> = {};
  const toggleMenu = (id: string) => {
    if (menuOpen() === id) {
      menuOpen.set("");
      return;
    }
    orderOpen.set("");
    menuAnchor.set(menuAnchors[id]);
    menuOpen.set(id);
  };
  const orderOpen = signal("");
  const orderAnchor = signal<any>(null);
  const orderAnchors: Record<string, any> = {};
  const lastOrderAction: { key: string; at: number } = { key: "", at: 0 };
  const runOrderAction = (key: string, action: () => void) => {
    const now = Date.now();
    if (lastOrderAction.key === key && now - lastOrderAction.at < 80) return;
    lastOrderAction.key = key;
    lastOrderAction.at = now;
    action();
  };
  const toggleOrder = (id: string) => {
    if (orderOpen() === id) {
      orderOpen.set("");
      return;
    }
    menuOpen.set("");
    orderAnchor.set(orderAnchors[id]);
    orderOpen.set(id);
  };
  const deleteTarget = signal<Record<string, any> | null>(null);
  const contentLoading = signal(false);
  const contentSaving = signal(false);
  const nodesLoading = signal(false);
  const localImporting = signal(false);
  const items = signal([...props.items]);
  effect(() => {
    void ensureProfileCounts(items());
  });

  const reload = () => {
    const latest = JSON.parse(pageSnapshot("profiles"));
    items.set(latest.profileItems ?? []);
  };
  const persist = (next: Array<Record<string, any>>) => {
    items.set(next);
    replaceCollection("profiles", JSON.stringify(next));
  };
  const add = async (name: string, url: string, interval = "") => {
    if (adding()) return;
    const trimmedName = name.trim();
    if (!trimmedName) {
      showToast("订阅名称不能为空");
      return;
    }
    if (items().some((entry) => String(entry.name ?? "").trim().toLowerCase() === trimmedName.toLowerCase())) {
      showToast("订阅名称不能重复");
      return;
    }
    const intervalValue = interval.trim() !== "" && Number(interval) > 0 ? Number(interval) : 0;
    adding.set(true);
    try {
      if (url.trim()) {
        await addNamedSubscription(url, trimmedName);
        if (intervalValue > 0) {
          const latest = JSON.parse(pageSnapshot("profiles")).profileItems ?? [];
          const next = latest.map((entry: Record<string, any>, index: number) => (index === latest.length - 1 ? { ...entry, updateInterval: intervalValue } : entry));
          replaceCollection("profiles", JSON.stringify(next));
        }
        reload();
      } else {
        const record: Record<string, any> = { id: `profile-${Date.now()}`, name: trimmedName, type: "local", url: "" };
        if (intervalValue > 0) record.updateInterval = intervalValue;
        persist([...items(), record]);
      }
      showToast("订阅已添加");
      dialog.set(false);
    } catch (error) {
      showToast(`添加失败: ${profileErrorText(error)}`);
    } finally {
      adding.set(false);
    }
  };
  const refreshProfile = async (id: string) => {
    if (refreshingId() !== "") return;
    refreshingId.set(id);
    try {
      await refreshSubscription(id);
      reload();
      await loadProfileCount(id);
      showToast("订阅已更新");
    } catch (error) {
      showToast(`更新失败: ${profileErrorText(error)}`);
    } finally {
      refreshingId.set("");
    }
  };
  const moveTo = (id: string, target: number) => {
    orderOpen.set("");
    const next = [...items()];
    const from = next.findIndex((entry) => String(entry.id) === id);
    if (from < 0 || target < 0 || target >= next.length || from === target) return;
    next.splice(target, 0, ...next.splice(from, 1));
    items.set(next);
    try {
      profileOrder(next.map((entry) => String(entry.id)));
    } catch (error) {
      showToast(`调整顺序失败: ${profileErrorText(error)}`);
    }
  };
  const move = (id: string, delta: number) => {
    const from = items().findIndex((entry) => String(entry.id) === id);
    if (from < 0) return;
    moveTo(id, from + delta);
  };
  const openEdit = (item: Record<string, any>) => {
    edit.set(item);
    editName.set(String(item.name ?? ""));
    editUrl.set(String(item.url ?? ""));
    editInterval.set(String(item.updateInterval ?? ""));
  };
  const editConflict = () => {
    const target = edit();
    const trimmed = editName().trim();
    return !!target && trimmed !== "" && items().some((entry) => entry.id !== target.id && String(entry.name ?? "").trim() === trimmed);
  };
  const editMissing = () => {
    const target = edit();
    return !!target && editName().trim() === "";
  };
  const saveEdit = () => {
    const target = edit();
    const trimmed = editName().trim();
    if (!target || !trimmed) return;
    if (editConflict()) {
      showToast("订阅名称不能重复");
      return;
    }
    const next = items().map((entry) => {
      if (entry.id !== target.id) return entry;
      const updated: Record<string, any> = { ...entry, name: trimmed, url: editUrl().trim() };
      if (editInterval().trim() !== "" && Number(editInterval()) > 0) updated.updateInterval = Number(editInterval());
      else delete updated.updateInterval;
      return updated;
    });
    try {
      persist(next);
      edit.set(null);
      showToast("配置已更新");
    } catch (error) {
      showToast(`更新失败: ${profileErrorText(error)}`);
    }
  };
  const closeContent = () => {
    contentRun++;
    content.set(null);
    contentEdit.set("");
    contentLoading.set(false);
    contentSaving.set(false);
  };
  const openContent = async (item: Record<string, any>) => {
    const run = ++contentRun;
    content.set(item);
    contentEdit.set("");
    contentLoading.set(true);
    try {
      const body = await profileContent(String(item.id ?? ""));
      if (run === contentRun) contentEdit.set(body);
    } catch (error) {
      if (run === contentRun) contentEdit.set(profileErrorText(error));
    } finally {
      if (run === contentRun) contentLoading.set(false);
    }
  };
  const saveContent = async () => {
    if (!content() || contentSaving()) return;
    const run = contentRun;
    contentSaving.set(true);
    try {
      const id = String(content()?.id ?? "");
      await saveProfileContent(id, contentEdit());
      await loadProfileCount(id);
      if (run !== contentRun) return;
      closeContent();
      showToast("配置已保存");
    } catch (error) {
      if (run === contentRun) showToast(`保存失败: ${profileErrorText(error)}`);
    } finally {
      if (run === contentRun) contentSaving.set(false);
    }
  };
  const closeNodes = () => {
    nodesRun++;
    if (nodesTimer !== undefined) clearTimeout(nodesTimer);
    nodesTimer = undefined;
    nodesDialog.set(null);
    nodesList.set([]);
    nodesSearch.set("");
    nodesHideTimeout.set(false);
    nodesLoading.set(false);
    nodesTestingAll.set(false);
    nodesLatencies.clear();
    nodesStates.clear();
    pendingNodes = [];
    nodesMessage.set("");
  };
  effect(() => () => {
    closeNodes();
    closeContent();
  });
  const loadProxyIndex = async (run: number, item: Record<string, any>) => {
    if (run !== nodesRun) return;
    await runtimeAction("refresh");
    if (run !== nodesRun) return;
    const raw = await pageSnapshotAsync("proxies");
    if (run !== nodesRun) return;
    return indexProxies(JSON.parse(raw).proxyItems ?? [], String(item.name ?? ""));
  };
  const openNodes = async (item: Record<string, any>) => {
    closeNodes();
    const run = nodesRun;
    nodesDialog.set(item);
    nodesLoading.set(true);
    try {
      const list = await profileNodes(String(item.id ?? ""));
      if (run !== nodesRun) return;
      const normalized = Array.isArray(list) ? list : [];
      nodesList.set(normalized);
      nodesLoading.set(false);
      if (normalized.length === 0) return;
      // Show the local list immediately, even when the kernel is offline.
      const lookup = await loadProxyIndex(run, item).catch(() => undefined);
      if (run !== nodesRun || !lookup) return;
      for (const node of normalized) {
        const { delay } = lookup(node);
        if (typeof delay === "number") nodesLatencies.set(profileNodeKey(node), delay === 0 ? "超时" : `${delay}ms`);
      }
      nodesRevision.update(n => n + 1);
    } catch (error) {
      if (run !== nodesRun) return;
      nodesMessage.set(String((error as any)?.message ?? error));
    } finally {
      if (run === nodesRun) nodesLoading.set(false);
    }
  };
  const nodeIsTimeout = (node: Record<string, any>): boolean => {
    const delay = nodesLatencies.get(profileNodeKey(node));
    return delay === "超时" || (delay === undefined && nodesLatencies.size > 0);
  };
  const filteredNodes = computed(() => {
    const words = nodesSearch().trim().toLowerCase().split(/\s+/).filter(Boolean);
    const profileName = String(nodesDialog()?.name ?? "");
    const hide = nodesHideTimeout();
    if (!hide && !words.length) return nodesList();
    if (hide) nodesRevision();
    return nodesList().filter((node) => {
      if (hide && nodeIsTimeout(node)) return false;
      if (words.length === 0) return true;
      const haystack = `${profileNodeLabel(node, profileName)} ${String(node.name ?? "")} ${String(node.tag ?? "")} ${String(node.type ?? "")}`.toLowerCase();
      return words.every((word) => haystack.includes(word));
    });
  });
  // Coalesce worker completions, instead of cloning two full maps per node.
  const publishNodes = () => {
    if (nodesTimer !== undefined) clearTimeout(nodesTimer);
    nodesTimer = undefined;
    nodesRevision.update(n => n + 1);
  };
  const scheduleNodes = () => {
    if (nodesTimer === undefined) nodesTimer = setTimeout(publishNodes, 50);
  };
  const testAllNodes = async () => {
    if (nodesTestingAll()) return;
    const current = nodesDialog();
    if (!current || !nodesList().length) return;
    const run = ++nodesRun;
    nodesTestingAll.set(true);
    nodesMessage.set("");
    try {
      let lookup = await loadProxyIndex(run, current);
      if (run !== nodesRun || !lookup) return;
      const groups = new Map<string, string[]>();
      for (const node of nodesList()) {
        const runtimeKey = lookup(node).name;
        if (!runtimeKey) continue;
        const key = profileNodeKey(node);
        const keys = groups.get(runtimeKey);
        if (keys) keys.push(key);
        else groups.set(runtimeKey, [key]);
        nodesStates.set(key, "queued");
      }
      if (!groups.size) {
        nodesMessage.set("无法连接代理核心，请确认内核已启动");
        return;
      }
      // 多个订阅节点可能共用同一个运行时节点，按运行时名去重后再测速。
      pendingNodes = Array.from(groups.entries());
      groups.clear();
      lookup = undefined;
      scheduleNodes();
      let cursor = 0;
      const worker = async () => {
        while (run === nodesRun && cursor < pendingNodes.length) {
          const [name, keys] = pendingNodes[cursor++];
          for (const key of keys) nodesStates.set(key, "testing");
          scheduleNodes();
          let value = "超时";
          try {
            value = String(await proxyLatency(name));
          } catch {
            value = "超时";
          }
          if (run !== nodesRun) return;
          const label = /^\d+$/.test(value) ? `${value}ms` : value;
          for (const key of keys) {
            nodesLatencies.set(key, label);
            nodesStates.delete(key);
          }
          scheduleNodes();
        }
      };
      const workers: Array<Promise<void>> = [];
      for (let i = 0; i < Math.min(MAX_CONCURRENT_TESTS, pendingNodes.length); i++) workers.push(worker());
      for (const pending of workers) await pending;
    } catch (error) {
      if (run === nodesRun) nodesMessage.set(profileErrorText(error));
    } finally {
      if (run === nodesRun) {
        pendingNodes = [];
        nodesStates.clear();
        publishNodes();
        nodesTestingAll.set(false);
      }
    }
  };
  const filtered = () => {
    const needle = search().trim().toLowerCase();
    return items().filter((item) => !needle || `${item.name ?? ""} ${item.url ?? ""}`.toLowerCase().includes(needle));
  };
  const dark = isDark();
  return (
    <View class={PAGE_BG}>
      <PageHeader
        title="订阅"
        right={
          <View class="flex-row items-center gap-2">
            <SearchInput testID="profiles-search" value={search()} set={search.set} placeholder="搜索订阅" width={220} height={36} />
            <Btn testID="profiles-add" text="添加订阅" icon="download" variant="primary" onPress={() => dialog.set(true)} />
            <Btn testID="profiles-import-local" text="导入本地配置" icon="plus" variant="secondary" onPress={() => localDialog.set(true)} />
          </View>
        }
      >
        <View class="flex-row items-center gap-2.5">
          <StatusDot on={items().length > 0} tone={items().length > 0 ? "green" : "gray"} />
          <Text class="text-[12px] text-[#646f82] dark:text-[#8d99ab]">全部订阅参与分组</Text>
          <Divider />
          <Text class="text-[11px] text-[#768193] dark:text-[#8d99ab]">订阅数量</Text>
          <View class="h-5 min-w-[22px] flex-row items-center justify-center rounded-full bg-[rgba(63,95,240,0.12)] px-1.5">
            <Text class="text-[10px] font-semibold text-[#3450d4] dark:text-[#aec1ff]">{items().length}</Text>
          </View>
          {filtered().length !== items().length ? <Text class="text-[11px] text-[#768193] dark:text-[#8d99ab]">{filtered().length} / {items().length}</Text> : null}
        </View>
      </PageHeader>

      <Scroll class="flex-1">
        <View class="px-7 pb-8 pt-3">
          {items().length === 0 ? (
            <EmptyState
              icon="inbox"
              title="暂无订阅"
              detail="添加远程订阅或导入本地配置文件后，代理节点会显示在代理页。"
              actionLabel="添加远程订阅"
              actionID="profiles-empty-add"
              action={() => dialog.set(true)}
              secondLabel="导入本地配置"
              secondID="profiles-empty-local"
              secondAction={() => localDialog.set(true)}
            />
          ) : filtered().length === 0 ? (
            <EmptyState icon="search-x" title="没有匹配的订阅" detail="换个关键词试试，或清空搜索后查看全部订阅。" />
          ) : (
            <View style={{ display: "grid", gridTemplateColumns: "repeat(auto-fill, minmax(310px, 1fr))", columnGap: 16, rowGap: 16 }}>
              {filtered().map((item, index) => {
                const itemId = String(item.id ?? "");
                const remote = String(item.type ?? "remote") === "remote";
                const info = item.subscriptionUserinfo as Record<string, any> | undefined;
                const used = Number(info?.upload ?? 0) + Number(info?.download ?? 0);
                const total = Number(info?.total ?? 0);
                const percent = total > 0 ? Math.min(100, (used / total) * 100) : 0;
                const subText = remote ? profileHost(item.url) : String(item.path ?? (item.url || "本地配置"));
                const count = profileCounts()[itemId] ?? 0;
                const refreshing = refreshingId() === itemId;
                return (
                  <Card class="overflow-hidden" style={{ position: "relative" }}>
                    <View class="gap-3" style={{ paddingTop: 14, paddingLeft: 16, paddingRight: 16, paddingBottom: 12 }}>
                      <View class="flex-row items-start justify-between gap-2">
                        <View class="flex-1 flex-row items-center gap-2.5" style={{ minWidth: 0 }}>
                          <View class="relative" ref={(r) => { orderAnchors[itemId] = r; }}>
                            <View testID={`profile-order-${index}`} role="button" accessibilityLabel={`排序 ${String(item.name ?? "")}`} onPress={() => runOrderAction(`open:${itemId}`, () => toggleOrder(itemId))} class="h-[34px] w-[22px] flex-row items-center justify-center rounded-[8px] hover:bg-[rgba(63,95,240,0.10)] dark:hover:bg-[rgba(140,165,255,0.16)]">
                              <View testID={`profile-handle-${index}`} role="button" accessibilityLabel={`排序 ${String(item.name ?? "")}`} onPress={() => runOrderAction(`open:${itemId}`, () => toggleOrder(itemId))} class="h-full w-full flex-row items-center justify-center">
                                <Icon name="grip-vertical" size={14} color={mutedIcon()} />
                              </View>
                            </View>
                            {orderOpen() === itemId ? (
                              <Overlay anchor={orderAnchor()} placement="bottom" align="start" offset={4} margin={8} onPressOutside={() => orderOpen.set("")} onCancel={() => orderOpen.set("")} style={{ width: 112 }} class="overflow-hidden rounded-[8px] border border-[#d9dde5] bg-white py-1 shadow-[0_12px_30px_rgba(16,24,40,0.16)] dark:border-[rgba(255,255,255,0.10)] dark:bg-[#1c222e]">
                                <View testID={`profile-order-${index}-up`} role="button" accessibilityLabel="上移" onPress={() => runOrderAction(`up:${itemId}`, () => move(itemId, -1))} class="flex-row items-center gap-2 px-3 py-2 hover:bg-[#f1f2f5] dark:hover:bg-[rgba(63,95,240,0.12)]">
                                  <View testID={`profile-up-${index}`} role="button" onPress={() => runOrderAction(`up:${itemId}`, () => move(itemId, -1))} class="flex-row items-center gap-2">
                                    <Text class="text-[12px] text-[#374254] dark:text-[#b9c3d2]">上移</Text>
                                  </View>
                                </View>
                                <View testID={`profile-order-${index}-down`} role="button" accessibilityLabel="下移" onPress={() => runOrderAction(`down:${itemId}`, () => move(itemId, 1))} class="flex-row items-center gap-2 px-3 py-2 hover:bg-[#f1f2f5] dark:hover:bg-[rgba(63,95,240,0.12)]">
                                  <View testID={`profile-down-${index}`} role="button" onPress={() => runOrderAction(`down:${itemId}`, () => move(itemId, 1))} class="flex-row items-center gap-2">
                                    <Text class="text-[12px] text-[#374254] dark:text-[#b9c3d2]">下移</Text>
                                  </View>
                                </View>
                                <View testID={`profile-order-${index}-top`} role="button" accessibilityLabel="置顶" onPress={() => runOrderAction(`top:${itemId}`, () => moveTo(itemId, 0))} class="flex-row items-center gap-2 px-3 py-2 hover:bg-[#f1f2f5] dark:hover:bg-[rgba(63,95,240,0.12)]">
                                  <View testID={`profile-top-${index}`} role="button" onPress={() => runOrderAction(`top:${itemId}`, () => moveTo(itemId, 0))} class="flex-row items-center gap-2">
                                    <Text class="text-[12px] text-[#374254] dark:text-[#b9c3d2]">置顶</Text>
                                  </View>
                                </View>
                                <View testID={`profile-order-${index}-bottom`} role="button" accessibilityLabel="置底" onPress={() => runOrderAction(`bottom:${itemId}`, () => moveTo(itemId, items().length - 1))} class="flex-row items-center gap-2 px-3 py-2 hover:bg-[#f1f2f5] dark:hover:bg-[rgba(63,95,240,0.12)]">
                                  <View testID={`profile-bottom-${index}`} role="button" onPress={() => runOrderAction(`bottom:${itemId}`, () => moveTo(itemId, items().length - 1))} class="flex-row items-center gap-2">
                                    <Text class="text-[12px] text-[#374254] dark:text-[#b9c3d2]">置底</Text>
                                  </View>
                                </View>
                              </Overlay>
                            ) : null}
                          </View>
                          <View class={`size-[34px] flex-row items-center justify-center rounded-[8px] ${remote ? "bg-[rgba(63,95,240,0.12)]" : "bg-[rgba(31,169,127,0.12)]"}`}>
                            <Icon name={remote ? "globe" : "file-text"} size={16} color={remote ? (dark ? "#a7bcff" : "#3f5ff0") : "#0d8f6c"} />
                          </View>
                          <View class="flex-1 gap-0.5" style={{ minWidth: 0 }}>
                            <Text class="text-[14px] font-semibold text-[#161b24] dark:text-[#e8ecf3]" style={{ numberOfLines: 1 }}>{String(item.name ?? "未命名订阅")}</Text>
                            {subText !== "" ? <Text class="font-mono text-[10.5px] text-[#768193] dark:text-[#8d99ab]" style={{ numberOfLines: 1 }}>{subText}</Text> : null}
                          </View>
                        </View>
                        <View
                          testID={`profile-more-${index}`}
                          role="button"
                          accessibilityLabel="更多操作"
                          onPress={() => toggleMenu(String(item.id))}
                          ref={(r) => { menuAnchors[String(item.id)] = r; }}
                          class="size-7 flex-row items-center justify-center rounded-[7px] hover:bg-[rgba(63,95,240,0.10)] dark:hover:bg-[rgba(140,165,255,0.16)]"
                        >
                          <Icon name="ellipsis-vertical" size={15} color={mutedIcon()} />
                        </View>
                      </View>

                      {menuOpen() === String(item.id) ? (
                        <Overlay
                          anchor={menuAnchor()}
                          placement="bottom"
                          align="end"
                          offset={4}
                          margin={8}
                          onPressOutside={() => menuOpen.set("")}
                          onCancel={() => menuOpen.set("")}
                          style={{ width: 132 }}
                          class="overflow-hidden rounded-[9px] border border-[#d9dde5] bg-white py-1 shadow-[0_12px_32px_rgba(16,24,40,0.16)] dark:border-[rgba(255,255,255,0.10)] dark:bg-[#1c222e]"
                        >
                          <View testID={`profile-edit-${index}`} role="button" onPress={() => { menuOpen.set(""); openEdit(item); }} class="flex-row items-center gap-2 px-3 py-2 hover:bg-[#f1f2f5] dark:hover:bg-[rgba(63,95,240,0.12)]">
                            <Icon name="pencil" size={13} color={mutedIcon()} />
                            <Text class="text-[12px] text-[#374254] dark:text-[#b9c3d2]">编辑</Text>
                          </View>
                          <View testID={`profile-view-${index}`} role="button" onPress={() => { menuOpen.set(""); void openContent(item); }} class="flex-row items-center gap-2 px-3 py-2 hover:bg-[#f1f2f5] dark:hover:bg-[rgba(63,95,240,0.12)]">
                            <Icon name="eye" size={13} color={mutedIcon()} />
                            <Text class="text-[12px] text-[#374254] dark:text-[#b9c3d2]">查看配置</Text>
                          </View>
                          <View testID={`profile-nodes-${index}`} role="button" onPress={() => { menuOpen.set(""); void openNodes(item); }} class="flex-row items-center gap-2 px-3 py-2 hover:bg-[#f1f2f5] dark:hover:bg-[rgba(63,95,240,0.12)]">
                            <Icon name="activity" size={13} color={mutedIcon()} />
                            <Text class="text-[12px] text-[#374254] dark:text-[#b9c3d2]">查看节点</Text>
                          </View>
                          <View class="my-1 h-px bg-[#eef0f4] dark:bg-[rgba(255,255,255,0.08)]" />
                          <View testID={`delete-${String(item.id ?? index)}`} role="button" onPress={() => { menuOpen.set(""); deleteTarget.set(item); }} class="flex-row items-center gap-2 px-3 py-2 hover:bg-red-50 dark:hover:bg-red-950">
                            <Icon name="trash" size={13} color={isDark() ? "#f09d9d" : "#e04141"} />
                            <Text class="text-[12px] text-[#d03434] dark:text-[#f09d9d]">删除</Text>
                          </View>
                        </Overlay>
                      ) : null}

                      <View class="flex-1 gap-2.5" style={{ minHeight: 64, paddingTop: 2 }}>
                        <View class="flex-row flex-wrap items-center gap-1.5">
                          <View testID={`profile-nodes-${index}-chip`} role="button" onPress={() => { void openNodes(item); }} class="flex-row items-center gap-1 rounded-[8px] border border-[#e2e5ec] bg-[#f7f8fa] px-2 dark:border-[rgba(255,255,255,0.08)] dark:bg-[rgba(255,255,255,0.04)]" style={{ height: 24 }}>
                            <Icon name="activity" size={11} color={mutedIcon()} />
                            <Text class="font-mono text-[10.5px] font-bold text-[#161b24] dark:text-[#e8ecf3]">{count}</Text>
                            <Text class="text-[10.5px] text-[#646f82] dark:text-[#8d99ab]">节点</Text>
                          </View>
                          {remote && item.updateInterval ? (
                            <View class="flex-row items-center gap-1 rounded-[8px] border border-[#e2e5ec] bg-[#f7f8fa] px-2 dark:border-[rgba(255,255,255,0.08)] dark:bg-[rgba(255,255,255,0.04)]" style={{ height: 24 }}>
                              <Icon name="clock" size={11} color={mutedIcon()} />
                              <Text class="text-[10.5px] text-[#646f82] dark:text-[#8d99ab]">{formatInterval(item.updateInterval)}</Text>
                            </View>
                          ) : null}
                        </View>

                        {info ? (
                          <View class="gap-1.5">
                            <View class="flex-row items-center justify-between gap-2">
                              <Text class="text-[10.5px] text-[#646f82] dark:text-[#8d99ab]" style={{ numberOfLines: 1 }}>已用 {formatBytes(used)} / 总量 {formatBytes(total)}</Text>
                              <Text class="font-mono text-[10.5px] font-semibold text-[#374254] dark:text-[#b9c3d2]">{percent.toFixed(total > 0 ? 1 : 0)}%</Text>
                            </View>
                            <View class="h-[6px] w-full overflow-hidden rounded-full bg-[#e8eaef] dark:bg-[rgba(255,255,255,0.08)]">
                              <View class="h-full rounded-full bg-[#3f5ff0]" style={{ width: `${percent}%` }} />
                            </View>
                            <View class="flex-row items-center justify-end gap-1">
                              <Icon name="calendar-clock" size={11} color={mutedIcon()} />
                              <Text class="text-[10px] text-[#768193] dark:text-[#8d99ab]">{formatExpire(info.expire)}</Text>
                            </View>
                          </View>
                        ) : (
                          <View class="flex-row items-center gap-1.5">
                            <Icon name={remote ? "globe" : "file-text"} size={12} color={mutedIcon()} />
                            <Text class="flex-1 font-mono text-[10.5px] text-[#768193] dark:text-[#8d99ab]" style={{ numberOfLines: 1 }}>{String(item.url || item.path || "本地配置文件")}</Text>
                          </View>
                        )}
                      </View>

                      <View class="h-px bg-[#e2e5ec] dark:bg-[rgba(255,255,255,0.08)]" />
                      <View class="flex-row items-center justify-between gap-2">
                        <View class="flex-1 flex-row items-center gap-1.5" style={{ minWidth: 0 }}>
                          <Icon name="history" size={12} color={mutedIcon()} />
                          <Text class="text-[10.5px] text-[#768193] dark:text-[#8d99ab]" style={{ numberOfLines: 1 }}>上次更新：{item.last_update ? formatRelativeTime(item.last_update) : "从未"}</Text>
                        </View>
                        {item.url ? (
                          <View
                            testID={`profile-refresh-${index}`}
                            role="button"
                            accessibilityLabel="更新订阅"
                            onPress={() => refreshProfile(itemId)}
                            class={`size-7 flex-row items-center justify-center rounded-[7px] border border-[#e2e5ec] bg-[#f7f8fa] hover:border-[rgba(63,95,240,0.32)] hover:bg-[#f1f2f5] dark:border-[rgba(255,255,255,0.08)] dark:bg-[rgba(255,255,255,0.04)] dark:hover:border-[rgba(140,165,255,0.4)] dark:hover:bg-[rgba(63,95,240,0.14)] ${refreshing || refreshingId() !== "" ? "opacity-50" : ""}`}
                          >
                            {refreshing ? (
                              <Spinner testID={`profile-refresh-spinner-${index}`} size={13} tint={dark ? "#a7bcff" : "#3450d4"} />
                            ) : (
                              <Icon name="refresh-cw" size={13} color={dark ? "#a7bcff" : "#3450d4"} />
                            )}
                          </View>
                        ) : null}
                      </View>
                    </View>
                  </Card>
                );
              })}
            </View>
          )}
        </View>
      </Scroll>

      {dialog() ? <SubscriptionForm loading={adding()} onClose={() => { if (!adding()) dialog.set(false); }} onSave={add} /> : null}

      {localDialog() ? (
        <Modal
          testID="profiles-local-dialog"
          title="导入本地配置"
          width={540}
          onClose={() => localDialog.set(false)}
          footer={
            <>
              <Btn text="取消" variant="ghost" onPress={() => localDialog.set(false)} />
              <Btn
                testID="profiles-local-save"
                text="导入"
                variant="primary"
                loading={localImporting()}
                onPress={() => {
                  void (async () => {
                    if (localImporting()) return;
                    localImporting.set(true);
                    try {
                      const chosen = localPath().trim() || String((await chooseFile("open")) ?? "");
                      if (chosen) {
                        await importLocalProfile(chosen);
                        localDialog.set(false);
                        reload();
                        showToast("本地配置已导入");
                      }
                    } catch (error) {
                      showToast(`导入失败: ${profileErrorText(error)}`);
                    } finally {
                      localImporting.set(false);
                    }
                  })();
                }}
              />
            </>
          }
        >
          <View class="gap-1.5">
            <Text class="text-[12px] font-medium text-[#374254] dark:text-[#b9c3d2]">配置文件路径</Text>
            <View class="flex-row items-center gap-2">
              <InputBox testID="profiles-local-path" value={localPath()} onChange={localPath.set} placeholder="本地 YAML / JSON 配置文件路径" class="h-10 flex-1" />
              <Btn testID="profiles-local-choose" text="浏览" icon="file-text" variant="secondary" onPress={() => { void (async () => { try { const path = await chooseFile("open"); if (path) localPath.set(String(path)); } catch {} })(); }} />
            </View>
            <Text class="text-[11px] text-[#768193] dark:text-[#8d99ab]">支持 Clash / sing-box YAML 或 JSON 配置文件。</Text>
          </View>
        </Modal>
      ) : null}

      {edit() ? (
        <Modal
          testID="profile-edit-dialog"
          title="编辑订阅"
          width={480}
          onClose={() => edit.set(null)}
          footer={
            <>
              <Btn text="取消" variant="ghost" onPress={() => edit.set(null)} />
              <Btn
                testID="profile-edit-dialog-save"
                text="保存"
                variant="primary"
                disabled={editConflict() || editMissing() || (String(edit()?.type ?? "remote") === "remote" && !editUrl().trim())}
                onPress={saveEdit}
              />
            </>
          }
        >
          <View class="gap-3">
            <View class="gap-1.5">
              <Text class="text-[12px] font-medium text-[#374254] dark:text-[#b9c3d2]">订阅名称</Text>
              <InputBox testID="profile-edit-dialog-input" value={editName()} onChange={editName.set} placeholder="订阅名称" class="h-10" />
              <If when={editConflict()}>
                <Text testID="profile-edit-name-conflict" class="text-[11px] text-[#d03434] dark:text-[#f09d9d]">订阅名称不能重复</Text>
              </If>
              <If when={editMissing()}>
                <Text testID="profile-edit-name-missing" class="text-[11px] text-[#768193] dark:text-[#8d99ab]">订阅名称不能为空</Text>
              </If>
            </View>
            {String(edit()?.type ?? "remote") === "remote" ? (
              <>
                <View class="gap-1.5">
                  <Text class="text-[12px] font-medium text-[#374254] dark:text-[#b9c3d2]">订阅地址</Text>
                  <InputBox testID="profile-edit-dialog-url" value={editUrl()} onChange={editUrl.set} placeholder="https://..." class="h-10" />
                </View>
                <View class="gap-1.5">
                  <Text class="text-[12px] font-medium text-[#374254] dark:text-[#b9c3d2]">更新间隔 (秒)</Text>
                  <InputBox testID="profile-edit-dialog-interval" value={editInterval()} onChange={editInterval.set} placeholder="86400" class="h-10" />
                  <Text class="text-[11px] text-[#768193] dark:text-[#8d99ab]">0 表示仅手动更新；常用: 3600 (1小时), 21600 (6小时), 43200 (12小时), 86400 (24小时)</Text>
                </View>
              </>
            ) : null}
          </View>
        </Modal>
      ) : null}

      {content() ? (
        <Modal
          testID="profile-content-dialog"
          title={`查看配置${content()?.name ? ` - ${String(content()!.name)}` : ""}`}
          width={760}
          onClose={closeContent}
          headerRight={<Btn icon="copy" variant="ghost" size="sm" onPress={() => { try { Clipboard.writeText(contentEdit()); } catch {} }} />}
          footer={
            <>
              <Btn testID="profile-content-close" text="关闭" variant="ghost" onPress={closeContent} />
              <Btn
                testID="profile-content-save"
                text="保存内容"
                variant="primary"
                loading={contentSaving()}
                disabled={contentLoading()}
                onPress={() => { void saveContent(); }}
              />
            </>
          }
        >
          <If when={contentLoading()} else={<InputBox testID="profile-content-body" value={contentEdit()} onChange={contentEdit.set} multiline class="min-h-[300px] py-2 font-mono text-[11px] leading-relaxed" />}>
            <View class="min-h-[300px] flex-row items-center justify-center gap-2">
              <Spinner size={14} tint={mutedIcon()} />
              <Text class="text-[12px] text-[#646f82] dark:text-[#8d99ab]">正在读取配置内容...</Text>
            </View>
          </If>
        </Modal>
      ) : null}

      {nodesDialog() ? (
        <Modal
          testID="profile-nodes-dialog"
          title={`订阅节点${nodesDialog()?.name ? ` - ${String(nodesDialog()!.name)}` : ""}`}
          width={640}
          onClose={closeNodes}
          footer={
            <>
              <View class="flex-1 flex-row items-center gap-2">
                <Text class="text-[12px] text-[#768193] dark:text-[#8d99ab]">共 {nodesList().length} 个节点</Text>
                {nodesList().length > 0 && filteredNodes().length !== nodesList().length ? (
                  <Text class="text-[12px] text-[#768193] dark:text-[#8d99ab]">{filteredNodes().length} / {nodesList().length}</Text>
                ) : null}
              </View>
              <Btn testID="profile-nodes-close" text="关闭" variant="secondary" onPress={closeNodes} />
            </>
          }
        >
          <View class="gap-3">
            <View class="flex-row items-center gap-2">
              <View class="flex-1">
                <SearchInput testID="profile-nodes-search" value={nodesSearch()} set={nodesSearch.set} placeholder="搜索节点名称或类型..." width={260} height={34} />
              </View>
              <Btn
                testID="profile-nodes-hide-timeout"
                text="隐藏超时"
                icon="clock"
                variant={nodesHideTimeout() ? "soft" : "secondary"}
                onPress={() => nodesHideTimeout.set(!nodesHideTimeout())}
              />
              <Btn
                testID="profile-nodes-test-all"
                text={nodesTestingAll() ? "测速中" : "测速"}
                icon="zap"
                variant="soft"
                loading={nodesTestingAll()}
                disabled={nodesList().length === 0}
                onPress={testAllNodes}
              />
            </View>
            {nodesMessage() !== "" ? <Text class="text-[12px] text-[#d03434] dark:text-[#f09d9d]">{nodesMessage()}</Text> : null}
            {nodesLoading() ? (
              <View class="flex-row items-center justify-center gap-2 py-8">
                <Spinner size={14} tint={mutedIcon()} />
                <Text class="text-[12px] text-[#646f82] dark:text-[#8d99ab]">正在读取节点...</Text>
              </View>
            ) : nodesList().length === 0 ? (
              <Text class="py-6 text-center text-[13px] text-[#646f82] dark:text-[#8d99ab]">{nodesMessage() !== "" ? nodesMessage() : "该订阅没有可用节点。"}</Text>
            ) : filteredNodes().length === 0 ? (
              <View class="items-center justify-center gap-2 py-8">
                <Icon name="search-x" size={20} color={mutedIcon()} />
                <Text class="text-[12px] text-[#646f82] dark:text-[#8d99ab]">{nodesSearch().trim() ? "未找到匹配的节点" : "该订阅没有可用节点。"}</Text>
              </View>
            ) : (
              <Scroll style={{ maxHeight: 360 }}>
                <View class="flex-row flex-wrap gap-2">
                  {filteredNodes().map((node) => {
                    nodesRevision();
                    const key = profileNodeKey(node);
                    const delay = nodesLatencies.get(key);
                    const state = nodesStates.get(key);
                    const timeout = delay === "超时";
                    const delayTone = delay === undefined ? "" : timeout ? "text-[#d03434] dark:text-[#f09d9d]" : parseInt(delay, 10) < 200 ? "text-[#128a4e] dark:text-[#45cfa6]" : parseInt(delay, 10) < 500 ? "text-[#a85a12] dark:text-[#e6c15e]" : "text-[#d03434] dark:text-[#f09d9d]";
                    return (
                      <View class="flex-row items-center gap-1.5 rounded-[8px] border border-[#d9dde5] bg-white px-3 py-2 dark:border-[rgba(255,255,255,0.08)] dark:bg-[rgba(255,255,255,0.03)]">
                        <Text class="text-[12px] text-[#161b24] dark:text-[#e8ecf3]">{profileNodeLabel(node, String(nodesDialog()?.name ?? ""))}</Text>
                        {node.type ? <Text class="text-[10px] text-[#768193] dark:text-[#8d99ab]">({String(node.type)})</Text> : null}
                        {state === "testing" ? (
                          <Spinner size={12} tint={isDark() ? "#a7bcff" : "#3450d4"} />
                        ) : state === "queued" ? (
                          <Text class="font-mono text-[10px] font-semibold text-[#3450d4] dark:text-[#aec1ff]">···</Text>
                        ) : delay !== undefined ? (
                          <Text class={`font-mono text-[10px] font-semibold ${delayTone}`}>{delay}</Text>
                        ) : nodeIsTimeout(node) ? (
                          <Text class="font-mono text-[10px] font-semibold text-[#d03434] dark:text-[#f09d9d]">超时</Text>
                        ) : null}
                      </View>
                    );
                  })}
                </View>
              </Scroll>
            )}
          </View>
        </Modal>
      ) : null}

      {deleteTarget() ? (
        <ConfirmDialog
          testID="profile-delete-dialog"
          title={`删除订阅「${String(deleteTarget()?.name ?? "")}」`}
          message="删除后对应的本地配置文件将不再被引用。"
          onCancel={() => deleteTarget.set(null)}
          onConfirm={() => {
            const target = deleteTarget();
            if (target) {
              try {
                deleteCollection("profiles", String(target.id ?? ""));
                forgetProfileCount(String(target.id ?? ""));
                persist(items().filter((entry) => entry.id !== target.id));
                showToast("配置已删除");
              } catch (error) {
                showToast(`删除失败: ${profileErrorText(error)}`);
              }
            }
            deleteTarget.set(null);
          }}
        />
      ) : null}
      <Toast text={toastText()} />
    </View>
  );
}

function SubscriptionForm(props: { loading: boolean; onSave: (name: string, url: string, interval: string) => void; onClose: () => void }) {
  const name = signal("");
  const url = signal("");
  const interval = signal("");
  return (
    <Modal
      testID="profiles-dialog"
      title="添加远程订阅"
      subtitle="下载订阅内容并保存到本地私有数据库。"
      width={500}
      onClose={props.onClose}
      footer={
        <>
          <Btn text="取消" variant="ghost" disabled={props.loading} onPress={props.onClose} />
          <Btn
            testID="profiles-dialog-save"
            text={props.loading ? "下载中..." : "下载并保存"}
            icon="download"
            variant="primary"
            loading={props.loading}
            disabled={!name().trim()}
            onPress={() => { if (!props.loading && name().trim()) props.onSave(name().trim(), url().trim(), interval().trim()); }}
          />
        </>
      }
    >
      <View class="gap-3">
        <View class="gap-1.5">
          <Text class="text-[12px] font-medium text-[#374254] dark:text-[#b9c3d2]">订阅名称</Text>
          <InputBox testID="profiles-dialog-input" value={name()} onChange={name.set} placeholder="订阅名称" class="h-10" />
          <Text class="text-[11px] text-[#768193] dark:text-[#8d99ab]">订阅名称会作为节点前缀，必须唯一。</Text>
        </View>
        <View class="gap-1.5">
          <Text class="text-[12px] font-medium text-[#374254] dark:text-[#b9c3d2]">订阅链接</Text>
          <InputBox testID="profiles-dialog-url" value={url()} onChange={url.set} placeholder="https://example.com/subscription" class="h-10" />
          <Text class="text-[11px] text-[#768193] dark:text-[#8d99ab]">留空则创建本地配置记录。</Text>
        </View>
        <View class="gap-1.5">
          <Text class="text-[12px] font-medium text-[#374254] dark:text-[#b9c3d2]">更新间隔 (秒)</Text>
          <InputBox testID="profiles-dialog-interval" value={interval()} onChange={interval.set} placeholder="86400" class="h-10" />
          <Text class="text-[11px] text-[#768193] dark:text-[#8d99ab]">0 表示仅手动更新；常用: 3600 (1小时), 21600 (6小时), 43200 (12小时), 86400 (24小时)</Text>
        </View>
      </View>
    </Modal>
  );
}

function dnsServerEnabled(server: Record<string, any>): boolean {
  return server.enabled !== false && server.enabled !== "false";
}

function validDNSServer(servers: Array<Record<string, any>>, id: string): boolean {
  return !id || ["dns_direct_out", "dns_selector_out"].includes(id) || servers.some((server) => String(server.id) === id);
}

function serverLabel(servers: Array<Record<string, any>>, id: string): string {
  if (id === "dns_direct_out") return "本地 DNS";
  if (id === "dns_selector_out") return "代理 DNS";
  const found = servers.find((server) => String(server.id) === id);
  return found ? String(found.name || found.id) : id || "未设置";
}

function DnsSettingsDialog(props: { servers: Array<Record<string, any>>; onClose: () => void }) {
  let settings: Record<string, string> = {};
  try {
    settings = JSON.parse(allSettings());
  } catch {}
  const unmatched = signal(settings["dns-unmatched-server"] ?? "");
  const resolve = signal(settings["dns-resolve-server"] ?? "");
  const proxy = signal(settings["dns-proxy-server"] ?? "");
  const message = signal("");
  const options = () => [
    { value: "", label: "未设置", hint: "不指定服务器" },
    { value: "dns_direct_out", label: "本地 DNS", hint: "内置直连本地 DNS" },
    ...props.servers.filter(dnsServerEnabled).map((server) => ({
      value: String(server.id),
      label: String(server.name || server.id),
      hint: `${String(server.type ?? "udp")} · ${String(server.id)}`,
    })),
  ];
  const save = () => {
    try {
      if (!validDNSServer(props.servers, unmatched()) || !validDNSServer(props.servers, resolve()) || !validDNSServer(props.servers, proxy())) {
        throw new Error("DNS 服务 ID 必须来自内置或已配置服务器");
      }
      saveSettings(JSON.stringify({
        "dns-unmatched-server": unmatched(),
        "dns-resolve-server": resolve(),
        "dns-proxy-server": proxy(),
      }));
      props.onClose();
    } catch (error) {
      message.set(String(error));
    }
  };
  return (
    <Modal
      testID="dns-settings-dialog"
      title="DNS 策略设置"
      width={480}
      zIndex={230}
      onClose={props.onClose}
      footer={
        <>
          <Btn testID="dns-settings-cancel" text="取消" variant="ghost" onPress={props.onClose} />
          <Btn testID="dns-settings-save" text="保存" variant="primary" onPress={save} />
        </>
      }
    >
      <View class="gap-4">
        <View class="gap-1.5">
          <Text class="text-[14px] font-medium text-[#161b24] dark:text-[#e8ecf3]">未匹配时的DNS服务器</Text>
          <Text class="text-[12px] leading-relaxed text-[#646f82] dark:text-[#8d99ab]">当所有DNS策略规则均未匹配时，使用的默认DNS服务器</Text>
          <SelectField testID="dns-unmatched" value={unmatched()} options={options()} onChange={unmatched.set} placeholder="请选择 DNS 服务器" />
        </View>
        <View class="gap-1.5">
          <Text class="text-[14px] font-medium text-[#161b24] dark:text-[#e8ecf3]">直连出站</Text>
          <Text class="text-[12px] leading-relaxed text-[#646f82] dark:text-[#8d99ab]">用于直连出站时的域名解析</Text>
          <SelectField testID="dns-resolve" value={resolve()} options={options()} onChange={resolve.set} placeholder="请选择 DNS 服务器" />
        </View>
        <View class="gap-1.5">
          <Text class="text-[14px] font-medium text-[#161b24] dark:text-[#e8ecf3]">代理节点</Text>
          <Text class="text-[12px] leading-relaxed text-[#646f82] dark:text-[#8d99ab]">用于代理节点的域名解析</Text>
          <SelectField testID="dns-proxy" value={proxy()} options={options()} onChange={proxy.set} placeholder="请选择 DNS 服务器" />
        </View>
        {message() !== "" ? <Text class="text-[12px] text-[#d03434] dark:text-[#f09d9d]">{message()}</Text> : null}
      </View>
    </Modal>
  );
}

function DnsPolicyForm(props: { item: Record<string, any>; servers: Array<Record<string, any>>; onClose: () => void; onSave: (item: Record<string, any>) => void }) {
  const name = signal(String(props.item.name ?? ""));
  const kind = signal(props.item.type === "raw" ? "raw" : "default");
  const server = signal(String(props.item.server || "dns_direct_out"));
  const selectedRuleSets = signal<string[]>(Array.isArray(props.item.ruleSet) ? props.item.ruleSet.map(String) : []);
  const visualTree = signal(logicalToVisual(JSON.stringify(props.item.logical_rule ?? null)));
  const raw = signal(JSON.stringify(props.item.raw_data ?? {}, null, 2));
  const error = signal("");
  const pickerOpen = signal(false);
  const groups = signal<RuleSetGroupData[]>([]);
  // 规则集目录在后台异步加载，弹窗渲染时不再同步扫描资源目录。
  effect(() => {
    let alive = true;
    void (async () => {
      try {
        const list = JSON.parse(await fetchRuleSetGroups()) as RuleSetGroupData[];
        if (alive) groups.set(list);
      } catch {}
    })();
    return () => {
      alive = false;
    };
  });
  const openRulePicker = () => {
    if (groups().length > 0) {
      pickerOpen.set(true);
      return;
    }
    void (async () => {
      try {
        groups.set(JSON.parse(await fetchRuleSetGroups()) as RuleSetGroupData[]);
      } catch {}
      pickerOpen.set(true);
    })();
  };
  const serverOptions = () => [
    { value: "dns_direct_out", label: "本地 DNS", hint: "dns_direct_out" },
    ...props.servers.filter(dnsServerEnabled).map((entry) => ({
      value: String(entry.id),
      label: String(entry.name || entry.id),
      hint: `${String(entry.type ?? "udp")} · ${String(entry.id)}`,
    })),
  ];
  const labelForRuleSet = (id: string): string => {
    for (const group of groups()) {
      const found = group.items.find((entry) => String(entry.id) === id);
      if (found) return `${group.displayName} / ${String(found.name ?? id)}`;
    }
    return id;
  };
  const toggleRuleSet = (id: string) => {
    selectedRuleSets.set(selectedRuleSets().includes(id) ? selectedRuleSets().filter((value) => value !== id) : [...selectedRuleSets(), id]);
  };
  const save = () => {
    if (!name().trim()) {
      error.set("请输入策略名称");
      return;
    }
    const item: Record<string, any> = {
      ...props.item,
      name: name().trim(),
      server: server().trim() || "dns_direct_out",
      type: kind(),
    };
    try {
      if (kind() === "raw") {
        if (!raw().trim()) throw new Error("请输入原始规则 JSON");
        const body = JSON.parse(raw());
        if (!body || typeof body !== "object" || Array.isArray(body)) throw new Error("请输入 JSON 对象");
        item.raw_data = body;
        if (typeof body.server === "string" && body.server.trim()) item.server = body.server.trim();
        delete item.ruleSet;
        delete item.logical_rule;
        delete item.domain;
      } else {
        if (selectedRuleSets().length > 0 && visualRuleCount(visualTree()) > 0) {
          throw new Error("规则集与高级规则不能同时使用");
        }
        item.ruleSet = selectedRuleSets();
        delete item.domain;
        delete item.raw_data;
        if (visualRuleCount(visualTree()) > 0) {
          item.logical_rule = visualToLogical(visualTree());
        } else {
          delete item.logical_rule;
        }
      }
      props.onSave(item);
    } catch (e) {
      error.set(String(e));
    }
  };
  const advancedRule = createAdvancedRuleField({
    tree: () => visualTree(),
    onChange: visualTree.set,
    label: "规则内容",
    openTestID: "dns-dialog-open-rules",
    boxTestID: "dns-dialog-rule-box",
    previewTestID: "dns-dialog-rule-preview",
    clearTestID: "dns-dialog-clear-rules",
    modalTestID: "dns-rule-editor",
    modalTitle: "规则编辑器",
  });
  return (
    <>
      <Modal
        testID="dns-dialog"
        title={props.item.id ? "编辑 DNS 策略" : "添加 DNS 策略"}
        width={640}
        onClose={props.onClose}
        footer={
          <>
            <Btn text="取消" variant="ghost" onPress={props.onClose} />
            <Btn testID="dns-dialog-save" text="保存" variant="primary" disabled={!name().trim()} onPress={save} />
          </>
        }
      >
        <View class="gap-4">
          <View class="gap-1.5">
            <Text class="text-[12px] font-medium text-[#3d4759] dark:text-[#b9c3d2]">策略类型</Text>
            <View class="flex-row gap-2">
              <View
                testID="dns-dialog-toggle-standard"
                role="tab"
                accessibilityState={{ selected: kind() === "default" }}
                onPress={() => { kind.set("default"); error.set(""); }}
                class={`flex-row items-center gap-1.5 rounded-[6px] border px-3 py-1.5 ${kind() === "default" ? "border-[rgba(63,95,240,0.35)] bg-[rgba(63,95,240,0.10)]" : "border-[#d9dde5] bg-white dark:border-[rgba(255,255,255,0.08)] dark:bg-[#161b24]"}`}
              >
                <Icon name="settings-2" size={14} color={kind() === "default" ? (isDark() ? "#a7bcff" : "#3450d4") : mutedIcon()} />
                <Text class="text-[12px] font-medium text-[#161b24] dark:text-[#e8ecf3]">标准</Text>
                <Text class="text-[11px] text-[#646f82] dark:text-[#8d99ab]">可视化配置</Text>
              </View>
              <View
                testID="dns-dialog-toggle-raw"
                role="tab"
                accessibilityState={{ selected: kind() === "raw" }}
                onPress={() => { kind.set("raw"); error.set(""); }}
                class={`flex-row items-center gap-1.5 rounded-[6px] border px-3 py-1.5 ${kind() === "raw" ? "border-[rgba(63,95,240,0.35)] bg-[rgba(63,95,240,0.10)]" : "border-[#d9dde5] bg-white dark:border-[rgba(255,255,255,0.08)] dark:bg-[#161b24]"}`}
              >
                <Icon name="code" size={14} color={kind() === "raw" ? (isDark() ? "#a7bcff" : "#3450d4") : mutedIcon()} />
                <Text class="text-[12px] font-medium text-[#161b24] dark:text-[#e8ecf3]">原始</Text>
                <Text class="text-[11px] text-[#646f82] dark:text-[#8d99ab]">JSON格式</Text>
              </View>
            </View>
          </View>

          <View class="gap-1.5">
            <Text class="text-[12px] font-medium text-[#374254] dark:text-[#b9c3d2]">策略名称</Text>
            <InputBox testID="dns-dialog-input" value={name()} onChange={(value) => { name.set(value); error.set(""); }} placeholder="策略名称" class="h-10" />
          </View>

          {kind() === "raw" ? (
            <View class="gap-1.5">
              <View class="flex-row items-center justify-between gap-2">
                <Text class="text-[12px] font-medium text-[#374254] dark:text-[#b9c3d2]">原始规则 JSON</Text>
                <Btn
                  testID="dns-dialog-format"
                  text="格式化"
                  size="sm"
                  variant="secondary"
                  onPress={() => {
                    try {
                      raw.set(JSON.stringify(JSON.parse(raw()), null, 2));
                      error.set("");
                    } catch {
                      error.set("原始 JSON 格式无效");
                    }
                  }}
                />
              </View>
              <InputBox testID="dns-dialog-json" value={raw()} onChange={raw.set} multiline placeholder={'{\n  "server": "dns_direct_out"\n}'} class="min-h-[200px] py-2 font-mono text-[11px] leading-relaxed" />
              <Text class="text-[11px] text-[#768193] dark:text-[#8d99ab]">输入完整的 sing-box DNS 规则 JSON，原始模式会按原样写入配置。</Text>
            </View>
          ) : (
            <>
              <View class="gap-1.5">
                <Text class="text-[12px] font-medium text-[#374254] dark:text-[#b9c3d2]">DNS 服务器</Text>
                <SelectField testID="dns-dialog-server" value={server()} options={serverOptions()} onChange={server.set} placeholder="选择 DNS 服务器" />
              </View>

              <View class="gap-1.5">
                <Text class="text-[12px] font-medium text-[#374254] dark:text-[#b9c3d2]">规则集</Text>
                <View class="gap-1.5 rounded-[8px] border border-[#d9dde5] bg-white px-3 py-2.5 dark:border-[rgba(255,255,255,0.08)] dark:bg-[#161b24]">
                  {selectedRuleSets().length === 0 ? (
                    <Text class="text-[12px] text-[#8d99ab]">点击选择规则集，内置与自定义已合并展示</Text>
                  ) : (
                    <View class="flex-row flex-wrap gap-1.5">
                      {selectedRuleSets().map((id) => (
                        <View class="flex-row items-center gap-1 rounded-[6px] border border-[rgba(63,95,240,0.22)] bg-[rgba(63,95,240,0.10)] px-2 py-0.5">
                          <Text class="text-[11px] text-[#161b24] dark:text-[#e8ecf3]">{labelForRuleSet(id)}</Text>
                          <View testID={`dns-dialog-ruleset-remove-${id}`} role="button" accessibilityLabel="移除规则集" onPress={() => toggleRuleSet(id)} class="size-4 flex-row items-center justify-center">
                            <Icon name="x" size={10} color={mutedIcon()} />
                          </View>
                        </View>
                      ))}
                    </View>
                  )}
                </View>
                <View class="flex-row justify-end">
                  <Btn testID="dns-dialog-rulesets-trigger" text="选择规则集" icon="list" size="sm" variant="secondary" onPress={openRulePicker} />
                </View>
              </View>

              {advancedRule.field}
            </>
          )}
          {error() !== "" ? <Text class="text-[12px] text-[#d03434] dark:text-[#f09d9d]">{error()}</Text> : null}
        </View>
      </Modal>
      {advancedRule.modal}
      {pickerOpen() ? (
        <RuleSetPickerModal
          testID="dns-ruleset-picker"
          title="选择规则集"
          groups={groups()}
          selected={selectedRuleSets()}
          onConfirm={(ids) => selectedRuleSets.set(ids)}
          onClose={() => pickerOpen.set(false)}
        />
      ) : null}
    </>
  );
}

function parsePolicyRules(item: Record<string, any>): number {
  if (item.type === "raw") return 0;
  const logical = item.logical_rule;
  if (logical && typeof logical === "object") {
    const count = (node: any): number => {
      if (!node || typeof node !== "object") return 0;
      if (Array.isArray(node.rules)) return node.rules.reduce((sum: number, child: any) => sum + count(child), 0);
      return 1;
    };
    const n = count(logical);
    if (n > 0) return n;
  }
  return Array.isArray(item.ruleSet) ? item.ruleSet.length : 0;
}

export function DnsPage(props: { items: Array<Record<string, any>>; servers: Array<Record<string, any>> }) {
  const items = signal([...props.items]);
  const servers = signal([...props.servers]);
  const settings = signal(false);
  const search = signal("");
  const filter = signal("all");
  const edit = signal<Record<string, any> | null>(null);
  const detail = signal<Record<string, any> | null>(null);
  const deleteTarget = signal<Record<string, any> | null>(null);
  const serverDialog = signal(false);
  const unmatchedDialog = signal(false);
  const menuOpen = signal("");
  const menuAnchor = signal<any>(null);
  const menuAnchors: Record<string, any> = {};
  const toggleMenu = (id: string) => {
    if (menuOpen() === id) {
      menuOpen.set("");
      return;
    }
    orderOpen.set("");
    menuAnchor.set(menuAnchors[id]);
    menuOpen.set(id);
  };
  const orderOpen = signal("");
  const orderAnchor = signal<any>(null);
  const orderAnchors: Record<string, any> = {};
  const lastOrderAction: { key: string; at: number } = { key: "", at: 0 };
  const runOrderAction = (key: string, action: () => void) => {
    const now = Date.now();
    if (lastOrderAction.key === key && now - lastOrderAction.at < 80) return;
    lastOrderAction.key = key;
    lastOrderAction.at = now;
    action();
  };
  const toggleOrder = (id: string) => {
    if (orderOpen() === id) {
      orderOpen.set("");
      return;
    }
    menuOpen.set("");
    orderAnchor.set(orderAnchors[id]);
    orderOpen.set(id);
  };
  let initialSettings: Record<string, string> = {};
  try {
    initialSettings = JSON.parse(allSettings());
  } catch {}
  const unmatched = signal(initialSettings["dns-unmatched-server"] ?? "");

  const persist = (next: Array<Record<string, any>>) => {
    const ordered = next.map((item, order) => ({ ...item, order }));
    replaceCollection("dnsPolicies", JSON.stringify(ordered));
    items.set(ordered);
  };
  const persistServers = (next: Array<Record<string, any>>) => {
    replaceCollection("dnsServers", JSON.stringify(next));
    servers.set(next);
  };
  const moveTo = (id: string, target: number) => {
    orderOpen.set("");
    const next = [...items()];
    const from = next.findIndex((item) => item.id === id);
    if (from < 0 || target < 0 || target >= next.length || from === target) return;
    next.splice(target, 0, ...next.splice(from, 1));
    try {
      persist(next);
    } catch {}
  };
  const move = (id: string, delta: number) => {
    const from = items().findIndex((item) => item.id === id);
    if (from < 0) return;
    moveTo(id, from + delta);
  };
  const save = (item: Record<string, any>) => {
    if (item.id) {
      try {
        persist(items().map((existing) => (existing.id === item.id ? item : existing)));
      } catch {}
    } else {
      try {
        persist([...items(), { ...item, id: `dns-policy-${Date.now()}`, enabled: true }]);
      } catch {}
    }
    edit.set(null);
  };
  const counts = () => {
    const all = items();
    const enabled = all.filter((item) => item.enabled !== false).length;
    return { all: all.length, enabled, disabled: all.length - enabled };
  };
  const filtered = () => {
    const needle = search().trim().toLowerCase();
    return items().filter((item) => {
      const enabled = item.enabled !== false;
      if (filter() === "enabled" && !enabled) return false;
      if (filter() === "disabled" && enabled) return false;
      return !needle || JSON.stringify(item).toLowerCase().includes(needle);
    });
  };
  const gridColumns = "28px 36px 56px minmax(140px, 1.6fr) minmax(90px, 0.8fr) 64px";
  const dark = isDark();
  const filters: Array<[string, string]> = [
    ["all", "全部"],
    ["enabled", "已启用"],
    ["disabled", "已禁用"],
  ];
  return (
    <View class={PAGE_BG}>
      <PageHeader
        title="DNS 策略"
        right={
          <>
            <Btn testID="dns-servers-add" text="DNS 服务器" icon="server" variant="secondary" onPress={() => serverDialog.set(true)} />
            <Btn testID="dns-settings" text="设置" icon="settings" variant="secondary" onPress={() => settings.set(true)} />
          </>
        }
      />

      <View class="flex-1 overflow-hidden px-7 pb-8 pt-2">
        <View class="flex-1 gap-4" style={{ minHeight: 0 }}>
          <View class="flex-1 flex-col" style={{ minHeight: 0 }}>
            {/* unmatched server bar */}
            <View
              testID="dns-unmatched-bar"
              role="button"
              onPress={() => unmatchedDialog.set(true)}
              class="mb-2.5 flex-row items-center gap-3 rounded-[9px] border border-[#e2e5ec] bg-white px-3.5 py-2 hover:border-[#c6d0f0] dark:border-[#262d3a] dark:bg-[#161b24] dark:hover:border-[#34436e]"
            >
              <View class="size-[28px] flex-row items-center justify-center rounded-[7px] border border-[#e3e7f4] bg-[#f2f4fb] dark:border-[#2c3550] dark:bg-[#1c2436]">
                <Icon name="lightbulb" size={14} color={dark ? "#aec1ff" : "#3450d4"} />
              </View>
              <View class="flex-1 gap-[1px]">
                <Text class="text-[12.5px] font-medium text-[#161b24] dark:text-[#e8ecf3]">未匹配出站</Text>
                <Text class="text-[11px] text-[#646f82] dark:text-[#8d99ab]">未命中任何 DNS 策略时使用的 DNS 服务器。</Text>
              </View>
              <View class="rounded-[5px] border border-[#d6ddfa] bg-[#eef1fc] px-2 py-0.5 dark:border-[#33426e] dark:bg-[#1c2744]">
                <Text class="text-[11px] font-medium text-[#3450d4] dark:text-[#aec1ff]">{serverLabel(servers(), unmatched())}</Text>
              </View>
              <Icon name="chevron-right" size={15} color={mutedIcon()} />
            </View>

            {/* toolbar */}
            <View class="mb-2.5 flex-row items-center justify-between gap-3 rounded-[10px] border border-[#e2e5ec] bg-[#f7f8fa] px-3.5 py-2.5 dark:border-[rgba(255,255,255,0.08)] dark:bg-[#161b24]">
              <View class="flex-1 flex-row items-center gap-2" style={{ minWidth: 0 }}>
                <SearchInput testID="dnsPolicies-search" value={search()} set={search.set} placeholder="搜索策略、服务器..." width={240} height={34} />
                <View class="flex-row items-center gap-[2px] rounded-[8px] border border-[#e2e5ec] bg-[#e9ebf0] p-[3px] dark:border-[rgba(255,255,255,0.08)] dark:bg-[rgba(255,255,255,0.04)]">
                  {filters.map(([value, label]) => {
                    const on = filter() === value;
                    const count = value === "all" ? counts().all : value === "enabled" ? counts().enabled : counts().disabled;
                    return (
                      <View testID={`dns-filter-${value}`} role="tab" onPress={() => filter.set(value)} class={`h-[26px] flex-row items-center gap-[5px] rounded-[8px] px-[9px] ${on ? "bg-white dark:bg-[rgba(63,95,240,0.26)]" : ""}`}>
                        <Text class={`text-[11px] font-semibold ${on ? "text-[#3450d4] dark:text-[#aec1ff]" : "text-[#4f5a6d] dark:text-[#8d99ab]"}`}>{label}</Text>
                        <Text class={`text-[10px] font-bold ${on ? "text-[#3450d4] dark:text-[#aec1ff]" : "text-[#768193] dark:text-[#8d99ab]"}`}>{count}</Text>
                      </View>
                    );
                  })}
                </View>
              </View>
              <Btn testID="dns-add" text="添加" icon="plus" variant="primary" onPress={() => edit.set({})} />
            </View>

            {/* list header */}
            <View
              class="items-center border-b border-[#e2e5ec] bg-[#f8f9fb] px-[14px] dark:border-[rgba(255,255,255,0.06)] dark:bg-[#141922]"
              style={{ display: "grid", gridTemplateColumns: gridColumns, columnGap: 12, minHeight: 36 }}
            >
              <View />
              <View class="items-center justify-center"><Text class="text-[11px] font-semibold text-[#646f82] dark:text-[#8d99ab]">#</Text></View>
              <View class="items-center justify-center"><Text class="text-[11px] font-semibold text-[#646f82] dark:text-[#8d99ab]">启用</Text></View>
              <View class="items-center"><Text class="text-[11px] font-semibold text-[#646f82] dark:text-[#8d99ab]">策略名称</Text></View>
              <View class="items-center justify-center"><Text class="text-[11px] font-semibold text-[#646f82] dark:text-[#8d99ab]">DNS 服务器</Text></View>
              <View class="items-center justify-end"><Text class="text-[11px] font-semibold text-[#646f82] dark:text-[#8d99ab]">操作</Text></View>
            </View>

            {items().length === 0 ? (
              <EmptyState
                icon="arrow-left-right"
                title="暂无 DNS 策略"
                detail="添加 DNS 策略以按域名或规则集分流 DNS 请求。"
                actionLabel="添加策略"
                actionID="dns-empty-add"
                action={() => edit.set({})}
                minHeight={260}
              />
            ) : filtered().length === 0 ? (
              <View class="items-center justify-center gap-2 py-10">
                <Icon name="search-x" size={20} color={mutedIcon()} />
                <Text class="text-[12px] text-[#646f82] dark:text-[#8d99ab]">没有匹配的 DNS 策略</Text>
                <Btn text="重置筛选" variant="soft" size="sm" onPress={() => { search.set(""); filter.set("all"); }} />
              </View>
            ) : (
              <Scroll class="flex-1" style={{ minHeight: 0 }}>
                <View class="gap-2 py-2">
                  {filtered().map((item, index) => {
                    const itemId = String(item.id ?? "");
                    const enabled = item.enabled !== false;
                    const isRaw = item.type === "raw";
                    const serverId = String(item.server || "dns_direct_out");
                    const serverName = serverLabel(servers(), serverId);
                    const rules = parsePolicyRules(item);
                    const serverTone = serverId === "dns_selector_out" ? "accent" : serverId === "dns_direct_out" ? "success" : "violet";
                    return (
                      <View
                        testID={`dns-policy-${String(item.id ?? index)}`}
                        class={`items-center border border-[#e2e5ec] bg-white hover:border-[rgba(63,95,240,0.32)] hover:bg-[#f5f6f9] dark:border-[rgba(255,255,255,0.07)] dark:bg-[rgba(22,27,36,0.6)] dark:hover:border-[rgba(140,165,255,0.4)] dark:hover:bg-[rgba(63,95,240,0.10)] ${enabled ? "" : "opacity-75"}`}
                        style={{ display: "grid", gridTemplateColumns: gridColumns, columnGap: 12, paddingTop: 10, paddingBottom: 10, paddingLeft: 14, paddingRight: 14, borderRadius: 12 }}
                      >
                        <View class="flex-row items-center justify-center">
                          <View class="relative" ref={(r) => { orderAnchors[itemId] = r; }}>
                            <View testID={`dns-order-${index}`} role="button" accessibilityLabel={`排序 ${String(item.name ?? "")}`} onPress={() => runOrderAction(`open:${itemId}`, () => toggleOrder(itemId))} class="size-7 flex-row items-center justify-center rounded-[8px] hover:bg-[rgba(63,95,240,0.10)] dark:hover:bg-[rgba(140,165,255,0.16)]">
                              <View testID={`dns-up-${index}`} role="button" accessibilityLabel={`排序 ${String(item.name ?? "")}`} onPress={() => runOrderAction(`open:${itemId}`, () => toggleOrder(itemId))} class="h-full w-full flex-row items-center justify-center">
                                <Icon name="grip-vertical" size={14} color={mutedIcon()} />
                              </View>
                            </View>
                            {orderOpen() === itemId ? (
                              <Overlay anchor={orderAnchor()} placement="bottom" align="start" offset={4} margin={8} onPressOutside={() => orderOpen.set("")} onCancel={() => orderOpen.set("")} style={{ width: 112 }} class="overflow-hidden rounded-[8px] border border-[#d9dde5] bg-white py-1 shadow-[0_12px_30px_rgba(16,24,40,0.16)] dark:border-[rgba(255,255,255,0.10)] dark:bg-[#1c222e]">
                                <View testID={`dns-order-${index}-up`} role="button" accessibilityLabel="上移" onPress={() => runOrderAction(`up:${itemId}`, () => move(itemId, -1))} class="flex-row items-center gap-2 px-3 py-2 hover:bg-[#f1f2f5] dark:hover:bg-[rgba(63,95,240,0.12)]">
                                  <Text class="text-[12px] text-[#374254] dark:text-[#b9c3d2]">上移</Text>
                                </View>
                                <View testID={`dns-order-${index}-down`} role="button" accessibilityLabel="下移" onPress={() => runOrderAction(`down:${itemId}`, () => move(itemId, 1))} class="flex-row items-center gap-2 px-3 py-2 hover:bg-[#f1f2f5] dark:hover:bg-[rgba(63,95,240,0.12)]">
                                  <Text class="text-[12px] text-[#374254] dark:text-[#b9c3d2]">下移</Text>
                                </View>
                                <View testID={`dns-order-${index}-top`} role="button" accessibilityLabel="置顶" onPress={() => runOrderAction(`top:${itemId}`, () => moveTo(itemId, 0))} class="flex-row items-center gap-2 px-3 py-2 hover:bg-[#f1f2f5] dark:hover:bg-[rgba(63,95,240,0.12)]">
                                  <Text class="text-[12px] text-[#374254] dark:text-[#b9c3d2]">置顶</Text>
                                </View>
                                <View testID={`dns-order-${index}-bottom`} role="button" accessibilityLabel="置底" onPress={() => runOrderAction(`bottom:${itemId}`, () => moveTo(itemId, items().length - 1))} class="flex-row items-center gap-2 px-3 py-2 hover:bg-[#f1f2f5] dark:hover:bg-[rgba(63,95,240,0.12)]">
                                  <Text class="text-[12px] text-[#374254] dark:text-[#b9c3d2]">置底</Text>
                                </View>
                              </Overlay>
                            ) : null}
                          </View>
                        </View>
                        <View class="flex-row items-center justify-center">
                          <View class="h-[22px] min-w-[22px] flex-row items-center justify-center rounded-[6px] bg-[rgba(141,153,171,0.12)] px-1">
                            <Text class="text-[11px] font-semibold text-[#646f82] dark:text-[#8d99ab]">{index + 1}</Text>
                          </View>
                        </View>
                        <View class="flex-row items-center justify-center">
                          <Switch testID={`toggle-dnsPolicies-${index}`} size="sm" checked={enabled} onChange={(next) => { try { persist(items().map((row) => (row.id === item.id ? { ...row, enabled: next } : row))); } catch {} }} />
                        </View>
                        <View class="flex-row items-center gap-2.5" style={{ minWidth: 0 }}>
                          <View class={`size-[30px] flex-row items-center justify-center rounded-[7px] border ${isRaw ? "border-[rgba(141,153,171,0.20)] bg-[rgba(141,153,171,0.10)]" : "border-[rgba(63,95,240,0.18)] bg-[rgba(63,95,240,0.10)]"}`}>
                            <Icon name={isRaw ? "code" : "globe"} size={14} color={isRaw ? "#64748b" : dark ? "#a7bcff" : "#3450d4"} />
                          </View>
                          <View class="flex-1 gap-0.5" style={{ minWidth: 0 }}>
                            <Text class="text-[13px] font-semibold text-[#161b24] dark:text-[#e8ecf3]" style={{ numberOfLines: 1 }}>{String(item.name ?? "未命名")}</Text>
                            <Text class="text-[11px] text-[#768193] dark:text-[#8d99ab]" style={{ numberOfLines: 1 }}>{isRaw ? "原始 JSON" : `共 ${rules} 条规则`}</Text>
                          </View>
                        </View>
                        <View class="flex-row items-center justify-center">
                          <Chip text={serverName} tone={serverTone as any} />
                        </View>
                        <View class="flex-row items-center justify-end gap-1" style={{ position: "relative" }}>
                          <View testID={`dns-edit-${index}`} role="button" accessibilityLabel="编辑" onPress={() => edit.set(item)} class="size-7 flex-row items-center justify-center rounded-[8px] hover:bg-[rgba(63,95,240,0.10)] dark:hover:bg-[rgba(140,165,255,0.16)]">
                            <Icon name="pencil" size={13} color={mutedIcon()} />
                          </View>
                          <View testID={`dns-more-${index}`} role="button" accessibilityLabel="更多" onPress={() => toggleMenu(String(item.id))} ref={(r) => { menuAnchors[String(item.id)] = r; }} class="size-7 flex-row items-center justify-center rounded-[8px] hover:bg-[rgba(63,95,240,0.10)] dark:hover:bg-[rgba(140,165,255,0.16)]">
                            <Icon name="ellipsis-vertical" size={14} color={mutedIcon()} />
                          </View>
                          {menuOpen() === String(item.id) ? (
                            <Overlay testID={`dns-menu-${index}`} anchor={menuAnchor()} placement="bottom" align="end" offset={4} margin={8} onPressOutside={() => menuOpen.set("")} onCancel={() => menuOpen.set("")} style={{ width: 120 }} class="overflow-hidden rounded-[8px] border border-[#d9dde5] bg-white py-1 shadow-[0_12px_30px_rgba(16,24,40,0.16)] dark:border-[rgba(255,255,255,0.10)] dark:bg-[#1c222e]">
                              <View testID={`dns-detail-${index}`} role="button" onPress={() => { menuOpen.set(""); detail.set(item); }} class="flex-row items-center gap-2 px-3 py-2 hover:bg-[#f1f2f5] dark:hover:bg-[rgba(63,95,240,0.12)]">
                                <Icon name="eye" size={13} color={mutedIcon()} />
                                <Text class="text-[12px] text-[#374254] dark:text-[#b9c3d2]">查看详情</Text>
                              </View>
                              <View testID={`dns-delete-${index}`} role="button" onPress={() => { menuOpen.set(""); deleteTarget.set(item); }} class="flex-row items-center gap-2 px-3 py-2 hover:bg-red-50 dark:hover:bg-red-950">
                                <Icon name="trash" size={13} color={isDark() ? "#f09d9d" : "#e04141"} />
                                <Text class="text-[12px] text-[#d03434] dark:text-[#f09d9d]">删除</Text>
                              </View>
                            </Overlay>
                          ) : null}
                        </View>
                      </View>
                    );
                  })}
                </View>
              </Scroll>
            )}
          </View>
        </View>
      </View>

      {settings() ? <DnsSettingsDialog servers={servers()} onClose={() => settings.set(false)} /> : null}

      {edit() ? <DnsPolicyForm item={edit()!} servers={servers()} onClose={() => edit.set(null)} onSave={save} /> : null}

      {detail() ? (
        <Modal
          testID="dns-detail-dialog"
          title="DNS 策略详情"
          width={640}
          onClose={() => detail.set(null)}
          footer={
            <>
              <Btn testID="dns-detail-close" text="关闭" variant="ghost" onPress={() => detail.set(null)} />
              <Btn
                testID="dns-detail-edit"
                text="编辑"
                icon="pencil"
                variant="primary"
                onPress={() => {
                  const target = detail();
                  detail.set(null);
                  if (target) edit.set(target);
                }}
              />
            </>
          }
        >
          <View class="gap-4">
            <View class="gap-2">
              <View class="flex-row items-center gap-2">
                <View class="h-4 w-1 rounded-full bg-[#3f5ff0]" />
                <Text class="text-[13px] font-semibold text-[#161b24] dark:text-[#e8ecf3]">基本信息</Text>
              </View>
              <View style={{ display: "grid", gridTemplateColumns: "1fr 1fr", columnGap: 10, rowGap: 10 }}>
                <View class="gap-0.5 rounded-[8px] bg-[#f7f8fa] p-3 dark:bg-[rgba(255,255,255,0.04)]">
                  <Text class="text-[11px] text-[#768193] dark:text-[#8d99ab]">策略名称</Text>
                  <Text class="text-[13px] font-medium text-[#161b24] dark:text-[#e8ecf3]">{String(detail()?.name ?? "")}</Text>
                </View>
                <View class="gap-0.5 rounded-[8px] bg-[#f7f8fa] p-3 dark:bg-[rgba(255,255,255,0.04)]">
                  <Text class="text-[11px] text-[#768193] dark:text-[#8d99ab]">类型</Text>
                  <Text class="text-[13px] font-medium text-[#161b24] dark:text-[#e8ecf3]">{detail()?.type === "raw" ? "原始 JSON" : "标准规则"}</Text>
                </View>
                <View class="gap-0.5 rounded-[8px] bg-[#f7f8fa] p-3 dark:bg-[rgba(255,255,255,0.04)]">
                  <Text class="text-[11px] text-[#768193] dark:text-[#8d99ab]">DNS 服务器</Text>
                  <Text class="text-[13px] font-medium text-[#161b24] dark:text-[#e8ecf3]">{serverLabel(servers(), String(detail()?.server || "dns_direct_out"))}</Text>
                </View>
                <View class="gap-0.5 rounded-[8px] bg-[#f7f8fa] p-3 dark:bg-[rgba(255,255,255,0.04)]">
                  <Text class="text-[11px] text-[#768193] dark:text-[#8d99ab]">状态</Text>
                  <View class="flex-row">
                    <Chip text={detail()?.enabled !== false ? "已启用" : "已禁用"} tone={detail()?.enabled !== false ? "success" : "neutral"} />
                  </View>
                </View>
              </View>
            </View>

            {detail()?.type === "raw" ? (
              <View class="gap-2">
                <View class="flex-row items-center justify-between">
                  <View class="flex-row items-center gap-2">
                    <View class="h-4 w-1 rounded-full bg-purple-500" />
                    <Text class="text-[13px] font-semibold text-[#161b24] dark:text-[#e8ecf3]">原始规则</Text>
                  </View>
                  <Btn
                    testID="dns-detail-copy"
                    text="复制"
                    icon="copy"
                    size="sm"
                    variant="ghost"
                    onPress={() => {
                      try {
                        Clipboard.writeText(JSON.stringify(detail()?.raw_data ?? {}, null, 2));
                      } catch {}
                    }}
                  />
                </View>
                <View class="rounded-[8px] border border-[#d9dde5] bg-[#f7f8fa] p-3 dark:border-[rgba(255,255,255,0.08)] dark:bg-[#10141a]">
                  <Text class="font-mono text-[11px] text-[#374254] dark:text-[#b9c3d2]">{JSON.stringify(detail()?.raw_data || {}, null, 2)}</Text>
                </View>
              </View>
            ) : (
              <>
                {Array.isArray(detail()?.ruleSet) && detail()!.ruleSet.length > 0 ? (
                  <View class="gap-2">
                    <View class="flex-row items-center gap-2">
                      <View class="h-4 w-1 rounded-full bg-emerald-500" />
                      <Text class="text-[13px] font-semibold text-[#161b24] dark:text-[#e8ecf3]">规则集 ({detail()!.ruleSet.length})</Text>
                    </View>
                    <View class="flex-row flex-wrap gap-1.5">
                      {detail()!.ruleSet.map((rs: any) => <Chip text={String(rs)} tone="accent" />)}
                    </View>
                  </View>
                ) : null}
                {detail()?.logical_rule ? (
                  <View class="gap-2">
                    <View class="flex-row items-center gap-2">
                      <View class="h-4 w-1 rounded-full bg-indigo-500" />
                      <Text class="text-[13px] font-semibold text-[#161b24] dark:text-[#e8ecf3]">规则嵌套视图</Text>
                    </View>
                    <View class="rounded-[8px] border border-[#d9dde5] bg-[#f7f8fa] p-3 dark:border-[rgba(255,255,255,0.08)] dark:bg-[#10141a]">
                      <Text testID="dns-detail-logical" class="font-mono text-[11px] text-[#374254] dark:text-[#b9c3d2]">{JSON.stringify(detail()?.logical_rule, null, 2)}</Text>
                    </View>
                  </View>
                ) : null}
              </>
            )}

            <View class="gap-2">
              <View class="flex-row items-center gap-2">
                <View class="h-4 w-1 rounded-full bg-[#8d99ab]" />
                <Text class="text-[13px] font-semibold text-[#161b24] dark:text-[#e8ecf3]">时间信息</Text>
              </View>
              <View style={{ display: "grid", gridTemplateColumns: "1fr 1fr", columnGap: 10, rowGap: 10 }}>
                <View class="gap-0.5 rounded-[8px] bg-[#f7f8fa] p-3 dark:bg-[rgba(255,255,255,0.04)]">
                  <Text class="text-[11px] text-[#768193] dark:text-[#8d99ab]">创建时间</Text>
                  <Text class="text-[12px] text-[#374254] dark:text-[#b9c3d2]">{String(detail()?.createdAt ?? "—")}</Text>
                </View>
                <View class="gap-0.5 rounded-[8px] bg-[#f7f8fa] p-3 dark:bg-[rgba(255,255,255,0.04)]">
                  <Text class="text-[11px] text-[#768193] dark:text-[#8d99ab]">更新时间</Text>
                  <Text class="text-[12px] text-[#374254] dark:text-[#b9c3d2]">{String(detail()?.updatedAt ?? "—")}</Text>
                </View>
              </View>
            </View>
          </View>
        </Modal>
      ) : null}

      {deleteTarget() ? (
        <ConfirmDialog
          testID="dns-delete-dialog"
          title={`删除 DNS 策略「${String(deleteTarget()?.name ?? "")}」`}
          message="删除后该策略将从配置中移除。"
          onCancel={() => deleteTarget.set(null)}
          onConfirm={() => {
            const target = deleteTarget();
            if (target) {
              try {
                deleteCollection("dnsPolicies", String(target.id ?? ""));
                persist(items().filter((row) => row.id !== target.id));
              } catch {}
            }
            deleteTarget.set(null);
          }}
        />
      ) : null}

      {serverDialog() ? (
        <DnsServersDialog
          servers={servers()}
          onClose={() => serverDialog.set(false)}
          onPersist={(next) => {
            persistServers(next);
          }}
        />
      ) : null}

      {unmatchedDialog() ? (
        <Modal testID="dns-unmatched-dialog" title="未匹配出站 DNS" subtitle="未命中任何 DNS 策略时使用该服务器。" width={440} onClose={() => unmatchedDialog.set(false)}>
          <View class="gap-2">
            {["dns_direct_out", ...servers().filter(dnsServerEnabled).map((s) => String(s.id))].map((id) => {
              const selected = unmatched() === id;
              return (
                <View
                  testID={`dns-unmatched-option-${id}`}
                  role="button"
                  accessibilityState={{ selected }}
                  onPress={() => {
                    try {
                      setSetting("dns-unmatched-server", id);
                      unmatched.set(id);
                      unmatchedDialog.set(false);
                    } catch {}
                  }}
                  class={`flex-row items-center justify-between rounded-[8px] border px-3 py-2.5 ${selected ? "border-[rgba(63,95,240,0.45)] bg-[rgba(63,95,240,0.08)]" : "border-[#e2e5ec] dark:border-[rgba(255,255,255,0.08)]"}`}
                >
                  <View class="flex-row items-center gap-2.5" style={{ minWidth: 0 }}>
                    <View class={`size-8 flex-row items-center justify-center rounded-full ${selected ? "bg-white dark:bg-[#161b24]" : "bg-[#f1f5fb] dark:bg-[rgba(255,255,255,0.06)]"}`}>
                      <Icon name="server" size={14} color={selected ? (isDark() ? "#a7bcff" : "#3450d4") : mutedIcon()} />
                    </View>
                    <View class="gap-0.5" style={{ minWidth: 0 }}>
                      <Text class="text-[13px] font-medium text-[#161b24] dark:text-[#e8ecf3]">{serverLabel(servers(), id)}</Text>
                      <Text class="font-mono text-[10px] text-[#768193] dark:text-[#8d99ab]">{id}</Text>
                    </View>
                  </View>
                  {selected ? <Icon name="check" size={14} color={isDark() ? "#a7bcff" : "#3450d4"} /> : null}
                </View>
              );
            })}
            <View class="flex-row items-start gap-2 pt-1">
              <Icon name="circle-question-mark" size={13} color={mutedIcon()} />
              <Text class="flex-1 text-[11px] leading-relaxed text-[#768193] dark:text-[#8d99ab]">选择一个DNS服务器作为未匹配规则的默认处理方式</Text>
            </View>
          </View>
        </Modal>
      ) : null}
    </View>
  );
}

const DNS_TYPES: Array<[string, string]> = [
  ["local", "Local（本地网关）"],
  ["udp", "UDP"],
  ["tls", "TLS (DoT)"],
  ["https", "HTTPS (DoH)"],
  ["rover", "Rover（并发解析）"],
  ["raw", "Raw（原始JSON）"],
  ["tcp", "TCP"],
  ["quic", "QUIC (DoQ)"],
  ["h3", "HTTP/3"],
];

const DNS_DEFAULT_PORTS: Record<string, number> = { udp: 53, tcp: 53, tls: 853, https: 443, quic: 853, h3: 443, rover: 53 };

function dnsTypeLabel(type: string): string {
  return DNS_TYPES.find((entry) => entry[0] === type)?.[1] ?? (type || "udp");
}

function dnsDefaultPort(type: string): number {
  return DNS_DEFAULT_PORTS[type] ?? 53;
}

function dnsDefaultPath(type: string): string {
  return type === "https" || type === "h3" ? "/dns-query" : "";
}

function isDnsServerDomain(addr: string): boolean {
  const value = String(addr ?? "").trim();
  if (!value) return false;
  if (/^(\d{1,3}\.){3}\d{1,3}$/.test(value)) return false;
  if (/^\[([0-9a-fA-F:]+)\]$/.test(value)) return false;
  if (/^[0-9a-fA-F:]+$/.test(value)) return false;
  return true;
}

function isValidDnsIpAddr(addr: string): boolean {
  const trimmed = String(addr ?? "").trim();
  if (!trimmed) return false;
  let host = trimmed.replace(/^[a-zA-Z][a-zA-Z0-9+.-]*:\/\//, "");
  const lastColon = host.lastIndexOf(":");
  if (lastColon > 0) {
    const afterColon = host.slice(lastColon + 1);
    if (/^\d+$/.test(afterColon)) {
      const port = parseInt(afterColon, 10);
      if (port < 1 || port > 65535) return false;
      host = host.slice(0, lastColon);
    }
  }
  if (/^(\d{1,3}\.){3}\d{1,3}$/.test(host)) {
    const parts = host.split(".");
    if (parts.every((part) => {
      const n = parseInt(part, 10);
      return n >= 0 && n <= 255 && String(n) === part;
    })) return true;
  }
  const ipv6Host = host.startsWith("[") && host.endsWith("]") ? host.slice(1, -1) : host;
  if (/^([0-9a-fA-F]{1,4}:){7}[0-9a-fA-F]{1,4}$/.test(ipv6Host)) return true;
  if (/^([0-9a-fA-F]{1,4}:){1,7}:$/.test(ipv6Host)) return true;
  if (/^([0-9a-fA-F]{1,4}:){1,6}:[0-9a-fA-F]{1,4}$/.test(ipv6Host)) return true;
  if (/^([0-9a-fA-F]{1,4}:){1,5}(:[0-9a-fA-F]{1,4}){1,2}$/.test(ipv6Host)) return true;
  if (/^([0-9a-fA-F]{1,4}:){1,4}(:[0-9a-fA-F]{1,4}){1,3}$/.test(ipv6Host)) return true;
  if (/^([0-9a-fA-F]{1,4}:){1,3}(:[0-9a-fA-F]{1,4}){1,4}$/.test(ipv6Host)) return true;
  if (/^([0-9a-fA-F]{1,4}:){1,2}(:[0-9a-fA-F]{1,4}){1,5}$/.test(ipv6Host)) return true;
  if (/^[0-9a-fA-F]{1,4}:(:[0-9a-fA-F]{1,4}){1,6}$/.test(ipv6Host)) return true;
  if (/^::([0-9a-fA-F]{1,4}:){0,6}[0-9a-fA-F]{1,4}$/.test(ipv6Host)) return true;
  if (/^::$/.test(ipv6Host)) return true;
  if (/^([0-9a-fA-F]{1,4}:){1,4}:(\d{1,3}\.){3}\d{1,3}$/.test(ipv6Host)) {
    const parts = ipv6Host.split(":");
    const ipv4Parts = parts[parts.length - 1].split(".");
    if (ipv4Parts.every((part) => {
      const n = parseInt(part, 10);
      return n >= 0 && n <= 255 && String(n) === part;
    })) return true;
  }
  return false;
}

function dnsRefSourceLabel(source: string): string {
  if (source === "dns") return "DNS 策略";
  if (source === "route") return "路由策略";
  if (source === "dns_server") return "DNS 服务器域名解析";
  if (source === "setting") return "DNS 策略设置";
  return source;
}

function dnsRefMessage(id: string, refs: Array<Record<string, any>>, action: string): string {
  const lines = refs.map((ref) => `#${String(ref.index ?? "")} ${String(ref.name ?? "")}（${dnsRefSourceLabel(String(ref.source ?? ""))}）`).join("\n");
  return `「${id}」正在被以下规则引用，${action}：\n\n${lines}\n\n请先移除上述规则中的引用。`;
}

function DnsServerForm(props: {
  item: Record<string, any> | null;
  servers: Array<Record<string, any>>;
  onSave: (item: Record<string, any>) => void;
  onError: (message: string) => void;
  onClose: () => void;
}) {
  const item = props.item;
  const editingId = String(item?.id ?? "");
  const initialType = String(item?.type ?? "udp");
  const name = signal(String(item?.name ?? ""));
  const type = signal(initialType);
  const server = signal(String(item?.server ?? item?.address ?? ""));
  const port = signal(item?.server_port !== undefined && item?.server_port !== null ? String(item.server_port) : String(dnsDefaultPort(initialType)));
  const path = signal(String(item?.path ?? dnsDefaultPath(initialType)));
  const detour = signal(String(item?.detour ?? ""));
  const domainResolver = signal(String(item?.domain_resolver ?? ""));
  const preferGo = signal(item?.prefer_go === true);
  const upstreams = signal(String(item?.upstreams ?? ""));
  const useProxy = signal(item?.use_proxy === true);
  const bootstrap = signal(String(item?.bootstrap_addrs ?? ""));
  const fallback = signal(String(item?.fallback_addrs ?? ""));
  const raw = signal(item?.raw_data ? JSON.stringify(item.raw_data, null, 2) : "");
  const error = signal("");
  const fail = (message: string) => {
    error.set(message);
    props.onError(message);
  };
  const needsServer = () => !["local", "rover", "raw"].includes(type());
  const needsPath = () => type() === "https" || type() === "h3";
  const needsRover = () => type() === "rover";
  const isDomainAddr = () => isDnsServerDomain(server());
  const typeOptions = () => DNS_TYPES.map(([value, label]) => ({ value, label }));
  const domainResolverOptions = () => props.servers
    .filter((entry) => String(entry.id ?? "") !== editingId && dnsServerEnabled(entry))
    .map((entry) => ({ value: String(entry.id), label: `${String(entry.name || entry.id)} (${String(entry.type ?? "udp")})` }));
  const detourOptions = () => {
    let groups: string[] = [];
    try {
      groups = (JSON.parse(snapshot()).groups ?? []).map(String);
    } catch {}
    return [
      { value: "", label: "不指定（直连）" },
      { value: "selector_out", label: "代理", hint: "selector_out" },
      { value: "direct_out", label: "直连", hint: "direct_out" },
      { value: "block_out", label: "拒绝", hint: "block_out" },
      ...groups.filter((group) => group && !["selector_out", "direct_out", "block_out"].includes(group)).map((group) => ({ value: group, label: group, hint: "代理组" })),
    ];
  };
  const changeType = (next: string) => {
    if (next === type()) return;
    const previousDefault = dnsDefaultPort(type());
    const previousPath = dnsDefaultPath(type());
    type.set(next);
    if (port().trim() === "" || Number(port()) === previousDefault) port.set(String(dnsDefaultPort(next)));
    if (path().trim() === "" || path() === previousPath) path.set(dnsDefaultPath(next));
    error.set("");
  };
  const save = () => {
    const trimmedName = name().trim();
    if (!trimmedName) {
      fail("显示名称不能为空");
      return;
    }
    if (props.servers.some((entry) => String(entry.id ?? "") !== editingId && String(entry.name ?? "").trim().toLowerCase() === trimmedName.toLowerCase())) {
      fail(`显示名称 "${trimmedName}" 已存在`);
      return;
    }
    const nextType = type().trim().toLowerCase();
    if (!DNS_TYPES.some(([value]) => value === nextType)) {
      fail("不支持的 DNS 服务器类型");
      return;
    }
    if (needsServer() && !server().trim()) {
      fail("服务器地址不能为空");
      return;
    }
    if (needsServer() && isDomainAddr() && !domainResolver().trim()) {
      fail("服务器地址为域名时，必须指定域名解析器");
      return;
    }
    const portText = port().trim();
    if (portText && (!/^\d+$/.test(portText) || Number(portText) < 1 || Number(portText) > 65535)) {
      fail("端口必须在 1–65535 之间");
      return;
    }
    if (nextType === "raw") {
      if (!raw().trim()) {
        fail("原始 JSON 不能为空");
        return;
      }
      try {
        const parsed = JSON.parse(raw());
        if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) throw new Error();
      } catch {
        fail("原始 JSON 格式无效");
        return;
      }
    }
    if (nextType === "rover") {
      if (useProxy() && !bootstrap().trim()) {
        fail("rover 类型使用代理时，Bootstrap DNS 为必填项");
        return;
      }
      if (bootstrap().trim()) {
        for (const addr of bootstrap().split(",").map((value) => value.trim()).filter(Boolean)) {
          if (!isValidDnsIpAddr(addr)) {
            fail(`Bootstrap DNS 地址格式无效：${addr}`);
            return;
          }
        }
      }
    }
    const next: Record<string, any> = {
      ...(item ?? {}),
      id: item?.id ?? `dns-server-${Date.now()}`,
      name: trimmedName,
      type: nextType,
      enabled: item?.enabled !== false,
    };
    if (nextType === "raw") {
      next.raw_data = JSON.parse(raw());
      delete next.server;
      delete next.server_port;
      delete next.path;
      delete next.detour;
      delete next.domain_resolver;
      delete next.upstreams;
      delete next.use_proxy;
      delete next.bootstrap_addrs;
      delete next.fallback_addrs;
      delete next.prefer_go;
    } else {
      delete next.raw_data;
      if (needsServer()) {
        next.server = server().trim();
        if (portText && Number(portText) !== dnsDefaultPort(nextType)) next.server_port = Number(portText);
        else delete next.server_port;
      } else {
        delete next.server;
        delete next.server_port;
      }
      if (needsPath()) {
        if (path().trim()) next.path = path().trim();
        else delete next.path;
      } else {
        delete next.path;
      }
      if (domainResolver().trim()) next.domain_resolver = domainResolver().trim();
      else delete next.domain_resolver;
      if (detour().trim()) next.detour = detour().trim();
      else delete next.detour;
      if (nextType === "local") next.prefer_go = preferGo();
      else delete next.prefer_go;
      if (nextType === "rover") {
        next.upstreams = upstreams().trim();
        next.use_proxy = useProxy();
        next.bootstrap_addrs = bootstrap().trim();
        next.fallback_addrs = fallback().trim();
      } else {
        delete next.upstreams;
        delete next.use_proxy;
        delete next.bootstrap_addrs;
        delete next.fallback_addrs;
      }
    }
    props.onSave(next);
  };
  return (
    <Modal
      testID="dns-server-form-dialog"
      title={item ? "编辑 DNS 服务器" : "添加 DNS 服务器"}
      width={540}
      zIndex={225}
      onClose={props.onClose}
      footer={
        <>
          <Btn testID="dns-server-cancel" text="取消" variant="ghost" onPress={props.onClose} />
          <Btn testID="dns-server-save" text="保存" variant="primary" onPress={save} />
        </>
      }
    >
      <View class="gap-4">
        <View class="gap-1.5">
          <Text class="text-[12px] font-medium text-[#374254] dark:text-[#b9c3d2]">类型</Text>
          <SelectField testID="dns-server-type" value={type()} options={typeOptions()} onChange={changeType} />
        </View>

        <View class="gap-1.5">
          <Text class="text-[12px] font-medium text-[#374254] dark:text-[#b9c3d2]">显示名称</Text>
          <InputBox testID="dns-server-name" value={name()} onChange={(value) => { name.set(value); error.set(""); }} placeholder="例如: Google DNS, 阿里云 DNS" class="h-10" />
          <Text class="text-[11px] text-[#768193] dark:text-[#8d99ab]">用于界面显示，便于识别</Text>
        </View>

        <If when={needsServer()}>
          <View class="gap-4">
            <View class="gap-1.5">
              <Text class="text-[12px] font-medium text-[#374254] dark:text-[#b9c3d2]">服务器地址</Text>
              <InputBox testID="dns-server-address" value={server()} onChange={(value) => { server.set(value); error.set(""); }} placeholder="8.8.8.8 或 dns.example.com" class="h-10" />
            </View>
            <View class="gap-1.5">
              <Text class="text-[12px] font-medium text-[#374254] dark:text-[#b9c3d2]">端口</Text>
              <InputBox testID="dns-server-port" value={port()} onChange={port.set} placeholder={String(dnsDefaultPort(type()))} class="h-10" />
            </View>
            <If when={needsPath()}>
              <View class="gap-1.5">
                <Text class="text-[12px] font-medium text-[#374254] dark:text-[#b9c3d2]">路径</Text>
                <InputBox testID="dns-server-path" value={path()} onChange={path.set} placeholder="/dns-query" class="h-10" />
              </View>
            </If>
            <If when={isDomainAddr()}>
              <View class="gap-1.5">
                <Text class="text-[12px] font-medium text-[#374254] dark:text-[#b9c3d2]">域名解析 <Text class="text-[#d03434] dark:text-[#f09d9d]">*</Text></Text>
                <SelectField testID="dns-server-domain-resolver" value={domainResolver()} options={domainResolverOptions()} onChange={domainResolver.set} placeholder="请选择 DNS 服务器" />
                <Text class="text-[11px] leading-relaxed text-[#768193] dark:text-[#8d99ab]">服务器地址为域名时必须指定，用于解析服务器的域名</Text>
              </View>
            </If>
            <View class="gap-1.5">
              <Text class="text-[12px] font-medium text-[#374254] dark:text-[#b9c3d2]">出站</Text>
              <SelectField testID="dns-server-detour" value={detour()} options={detourOptions()} onChange={detour.set} placeholder="不指定（直连）" />
              <Text class="text-[11px] leading-relaxed text-[#768193] dark:text-[#8d99ab]">可选，指定连接此 DNS 服务器的出站</Text>
            </View>
          </View>
        </If>

        <If when={type() === "local"}>
          <View class="gap-1.5">
            <Text class="text-[12px] font-medium text-[#374254] dark:text-[#b9c3d2]">解析方式</Text>
            <SelectField
              testID="dns-server-prefer-go"
              value={preferGo() ? "true" : "false"}
              options={[
                { value: "false", label: "系统原生解析" },
                { value: "true", label: "Go 解析（prefer_go）" },
              ]}
              onChange={(value) => preferGo.set(value === "true")}
            />
            <Text class="text-[11px] leading-relaxed text-[#768193] dark:text-[#8d99ab]">Go 解析可避免部分系统 DNS 问题，但可能稍慢</Text>
          </View>
        </If>

        <If when={needsRover()}>
          <View class="gap-4">
            <View class="flex-row items-center justify-between gap-3">
              <View class="flex-1 gap-0.5">
                <Text class="text-[12px] font-medium text-[#374254] dark:text-[#b9c3d2]">使用代理</Text>
                <Text class="text-[11px] text-[#768193] dark:text-[#8d99ab]">通过代理端口转发 DoH 请求</Text>
              </View>
              <Switch testID="dns-server-use-proxy" checked={useProxy()} onChange={useProxy.set} />
            </View>
            <MultiLineServerField
              testID="dns-server-upstreams"
              label="上游 DNS 服务器"
              value={upstreams()}
              onChange={upstreams.set}
              placeholder="https://dns.google/dns-query"
              hint="支持 DoH/DoT/TCP/UDP 和纯 IP，并发取最快"
            />
            <MultiLineServerField
              testID="dns-server-fallback"
              label="Fallback DNS 服务器"
              value={fallback()}
              onChange={fallback.set}
              placeholder="8.8.8.8:53"
              hint="上游全部失败时的备用 DNS"
            />
            <MultiLineServerField
              testID="dns-server-bootstrap"
              label="Bootstrap DNS 服务器"
              value={bootstrap()}
              onChange={bootstrap.set}
              placeholder="8.8.8.8:53"
              hint="解析上游 DoH/DoT 的域名，仅支持 IP"
              required={useProxy()}
            />
          </View>
        </If>

        <If when={type() === "raw"}>
          <View class="gap-1.5">
            <View class="flex-row items-center justify-between gap-2">
              <Text class="text-[12px] font-medium text-[#374254] dark:text-[#b9c3d2]">原始 JSON 配置</Text>
              <Btn
                testID="dns-server-format"
                text="格式化"
                size="sm"
                variant="secondary"
                onPress={() => {
                  try {
                    raw.set(JSON.stringify(JSON.parse(raw()), null, 2));
                    error.set("");
                  } catch {
                    fail("原始 JSON 格式无效");
                  }
                }}
              />
            </View>
            <InputBox
              testID="dns-server-raw"
              value={raw()}
              onChange={raw.set}
              multiline
              placeholder={'{\n  "type": "udp",\n  "server": "8.8.8.8",\n  "server_port": 53\n}'}
              class="min-h-[180px] py-2 font-mono text-[11px] leading-relaxed"
            />
            <Text class="text-[11px] leading-relaxed text-[#768193] dark:text-[#8d99ab]">输入完整的 JSON 配置，其中 tag 字段会被名称覆盖</Text>
          </View>
        </If>

        {error() !== "" ? <Text class="text-[12px] text-[#d03434] dark:text-[#f09d9d]">{error()}</Text> : null}
      </View>
    </Modal>
  );
}

function DnsServersDialog(props: { servers: Array<Record<string, any>>; onClose: () => void; onPersist: (next: Array<Record<string, any>>) => void }) {
  const query = signal("");
  const statusFilter = signal("all");
  const formOpen = signal(false);
  const editing = signal<Record<string, any> | null>(null);
  const errorDialog = signal("");
  const saved = signal("");
  let savedTimer: any = null;
  const markSaved = () => {
    saved.set("已保存");
    if (savedTimer) clearTimeout(savedTimer);
    savedTimer = setTimeout(() => saved.set(""), 2500);
  };
  const counts = () => {
    const all = props.servers;
    const enabled = all.filter((server) => server.enabled !== false).length;
    return { all: all.length, enabled, disabled: all.length - enabled };
  };
  const filtered = () => {
    const words = query().trim().toLowerCase().split(/\s+/).filter(Boolean);
    return props.servers.filter((server) => {
      const enabled = server.enabled !== false;
      if (statusFilter() === "enabled" && !enabled) return false;
      if (statusFilter() === "disabled" && enabled) return false;
      if (words.length === 0) return true;
      const haystack = [server.name, server.id, server.type, server.server, server.address, server.detour].map((value) => String(value ?? "")).join(" ").toLowerCase();
      return words.every((word) => haystack.includes(word));
    });
  };
  const persist = (next: Array<Record<string, any>>) => {
    try {
      props.onPersist(next);
      markSaved();
    } catch (err) {
      errorDialog.set(String(err));
    }
  };
  const openAdd = () => {
    editing.set(null);
    formOpen.set(true);
  };
  const openEdit = (server: Record<string, any>) => {
    editing.set(server);
    formOpen.set(true);
  };
  const saveServer = (server: Record<string, any>) => {
    const current = editing();
    const existing = props.servers;
    const next = current && existing.some((entry) => entry.id === current.id)
      ? existing.map((entry) => (entry.id === current.id ? server : entry))
      : [...existing, server];
    persist(next);
    formOpen.set(false);
    editing.set(null);
  };
  const tryDelete = async (server: Record<string, any>) => {
    const id = String(server.id ?? "");
    try {
      const refs = await dnsServerRefs(id);
      if (Array.isArray(refs) && refs.length > 0) {
        errorDialog.set(dnsRefMessage(id, refs, "无法删除"));
        return;
      }
    } catch {}
    persist(props.servers.filter((entry) => entry.id !== server.id));
  };
  const tryToggle = async (server: Record<string, any>, next: boolean) => {
    const id = String(server.id ?? "");
    if (!next) {
      try {
        const refs = await dnsServerRefs(id);
        if (Array.isArray(refs) && refs.length > 0) {
          errorDialog.set(dnsRefMessage(id, refs, "无法禁用"));
          return;
        }
      } catch {}
    }
    persist(props.servers.map((entry) => (entry.id === server.id ? { ...entry, enabled: next } : entry)));
  };
  const moveServer = (index: number, delta: number) => {
    const next = [...props.servers];
    const target = index + delta;
    if (target < 0 || target >= next.length) return;
    const [moved] = next.splice(index, 1);
    next.splice(target, 0, moved);
    persist(next);
  };
  const gridColumns = "48px 34px 46px minmax(110px, 1.3fr) 64px minmax(100px, 1fr) 72px 64px";
  const filters: Array<[string, string]> = [
    ["all", "全部"],
    ["enabled", "已启用"],
    ["disabled", "已禁用"],
  ];
  const detourTone = (value: string): "accent" | "success" | "danger" | "neutral" => {
    if (value === "selector_out") return "accent";
    if (value === "direct_out") return "success";
    if (value === "block_out") return "danger";
    return "neutral";
  };
  const detourLabel = (value: string): string => {
    if (!value) return "直连";
    if (value === "selector_out") return "代理";
    if (value === "direct_out") return "直连";
    if (value === "block_out") return "拒绝";
    return value;
  };
  return (
    <>
      <Modal
        testID="dns-servers-dialog"
        title="DNS 服务器"
        width={880}
        onClose={props.onClose}
      >
        <View class="gap-3">
          <View class="flex-row items-center justify-between gap-3 rounded-[10px] border border-[#e2e5ec] bg-[#f7f8fa] px-3.5 py-2.5 dark:border-[rgba(255,255,255,0.08)] dark:bg-[#161b24]">
            <View class="flex-1 flex-row items-center gap-2" style={{ minWidth: 0 }}>
              <SearchInput testID="dns-servers-search" value={query()} set={query.set} placeholder="搜索名称、地址..." width={220} height={34} />
              <View class="flex-row items-center gap-[2px] rounded-[8px] border border-[#e2e5ec] bg-[#e9ebf0] p-[3px] dark:border-[rgba(255,255,255,0.08)] dark:bg-[rgba(255,255,255,0.04)]">
                {filters.map(([value, label]) => {
                  const on = statusFilter() === value;
                  const count = value === "all" ? counts().all : value === "enabled" ? counts().enabled : counts().disabled;
                  return (
                    <View testID={`dns-servers-filter-${value}`} role="tab" onPress={() => statusFilter.set(value)} class={`h-[26px] flex-row items-center gap-[5px] rounded-[8px] px-[9px] ${on ? "bg-white dark:bg-[rgba(63,95,240,0.26)]" : ""}`}>
                      <Text class={`text-[11px] font-semibold ${on ? "text-[#3450d4] dark:text-[#aec1ff]" : "text-[#4f5a6d] dark:text-[#8d99ab]"}`}>{label}</Text>
                      <Text class={`text-[10px] font-bold ${on ? "text-[#3450d4] dark:text-[#aec1ff]" : "text-[#768193] dark:text-[#8d99ab]"}`}>{count}</Text>
                    </View>
                  );
                })}
              </View>
            </View>
            <View class="flex-row items-center gap-2">
              {saved() !== "" ? (
                <View testID="dns-servers-saved" class="flex-row items-center gap-1">
                  <Icon name="check" size={13} color={isDark() ? "#45cfa6" : "#128a4e"} />
                  <Text class="text-[11px] text-[#128a4e] dark:text-[#45cfa6]">{saved()}</Text>
                </View>
              ) : null}
              <Btn testID="dns-server-add" text="添加服务器" icon="plus" variant="primary" onPress={openAdd} />
            </View>
          </View>

          <View
            class="items-center border-b border-[#e2e5ec] bg-[#f8f9fb] px-[12px] dark:border-[rgba(255,255,255,0.06)] dark:bg-[#141922]"
            style={{ display: "grid", gridTemplateColumns: gridColumns, columnGap: 8, minHeight: 32 }}
          >
            <View />
            <View class="items-center justify-center"><Text class="text-[11px] font-semibold text-[#646f82] dark:text-[#8d99ab]">#</Text></View>
            <View class="items-center justify-center"><Text class="text-[11px] font-semibold text-[#646f82] dark:text-[#8d99ab]">启用</Text></View>
            <View class="items-center"><Text class="text-[11px] font-semibold text-[#646f82] dark:text-[#8d99ab]">显示名称</Text></View>
            <View class="items-center justify-center"><Text class="text-[11px] font-semibold text-[#646f82] dark:text-[#8d99ab]">类型</Text></View>
            <View class="items-center"><Text class="text-[11px] font-semibold text-[#646f82] dark:text-[#8d99ab]">地址</Text></View>
            <View class="items-center justify-center"><Text class="text-[11px] font-semibold text-[#646f82] dark:text-[#8d99ab]">出站</Text></View>
            <View class="items-center justify-end"><Text class="text-[11px] font-semibold text-[#646f82] dark:text-[#8d99ab]">操作</Text></View>
          </View>

          {props.servers.length === 0 ? (
            <View class="items-center justify-center gap-2 rounded-[9px] border border-[#e6e8ee] bg-[#f8f9fb]/70 py-10 dark:border-[#242b38] dark:bg-[#141922]/50">
              <View class="size-[38px] flex-row items-center justify-center rounded-[10px] border border-[#e3e7f4] bg-white dark:border-[#2b3446] dark:bg-[#1b2231]">
                <Icon name="server" size={18} color={mutedIcon()} />
              </View>
              <Text class="text-[12px] text-[#646f82] dark:text-[#8d99ab]">暂无 DNS 服务器，点击「添加服务器」开始配置</Text>
            </View>
          ) : filtered().length === 0 ? (
            <View class="items-center justify-center gap-2 py-10">
              <Icon name="search-x" size={20} color={mutedIcon()} />
              <Text class="text-[12px] text-[#646f82] dark:text-[#8d99ab]">未找到匹配的 DNS 服务器</Text>
              <Btn text="重置筛选" variant="soft" size="sm" onPress={() => { query.set(""); statusFilter.set("all"); }} />
            </View>
          ) : (
            <Scroll style={{ maxHeight: 360 }}>
              <View class="gap-2">
                {filtered().map((server) => {
                  const index = props.servers.findIndex((entry) => entry.id === server.id);
                  const enabled = server.enabled !== false;
                  const kind = String(server.type ?? "udp");
                  const address = server.raw_data
                    ? "原始 JSON"
                    : kind === "rover"
                      ? String(server.upstreams || "并发解析")
                      : server.server
                        ? `${String(server.server)}${server.server_port && Number(server.server_port) !== dnsDefaultPort(kind) ? `:${String(server.server_port)}` : ""}`
                        : "";
                  return (
                    <View
                      testID={`dns-server-row-${index}`}
                      class={`items-center border border-[#e2e5ec] bg-white px-[12px] hover:bg-[#f8f9fd] dark:border-[#242b38] dark:bg-[#161b24] dark:hover:bg-[#1a212e] ${enabled ? "" : "opacity-75"}`}
                      style={{ display: "grid", gridTemplateColumns: gridColumns, columnGap: 8, paddingTop: 8, paddingBottom: 8, borderRadius: 10 }}
                    >
                      <View testID={`dns-server-order-${index}`} class="flex-row items-center justify-center">
                        <View testID={`dns-server-order-${index}-up`} role="button" accessibilityLabel="上移" onPress={() => moveServer(index, -1)} class="size-5 flex-row items-center justify-center rounded-[6px]">
                          <Icon name="chevron-up" size={11} color={mutedIcon()} />
                        </View>
                        <View testID={`dns-server-order-${index}-down`} role="button" accessibilityLabel="下移" onPress={() => moveServer(index, 1)} class="size-5 flex-row items-center justify-center rounded-[6px]">
                          <Icon name="chevron-down" size={11} color={mutedIcon()} />
                        </View>
                      </View>
                      <View class="flex-row items-center justify-center">
                        <View class="h-[22px] min-w-[22px] flex-row items-center justify-center rounded-[6px] bg-[rgba(141,153,171,0.12)] px-1">
                          <Text class="text-[11px] font-semibold text-[#646f82] dark:text-[#8d99ab]">{index + 1}</Text>
                        </View>
                      </View>
                      <View class="flex-row items-center justify-center">
                        <Switch testID={`dns-server-toggle-${index}`} size="sm" checked={enabled} onChange={(next) => { void tryToggle(server, next); }} />
                      </View>
                      <View class="gap-0.5" style={{ minWidth: 0 }}>
                        <Text class={`text-[12px] font-semibold ${enabled ? "text-[#161b24] dark:text-[#e8ecf3]" : "text-[#646f82] line-through dark:text-[#8d99ab]"}`} style={{ numberOfLines: 1 }}>{String(server.name ?? server.id ?? "未命名")}</Text>
                        <Text class="font-mono text-[10px] text-[#768193] dark:text-[#8d99ab]" style={{ numberOfLines: 1 }}>{String(server.id ?? "")}</Text>
                      </View>
                      <View class="flex-row items-center justify-center">
                        <Chip text={kind} tone="neutral" />
                      </View>
                      <View style={{ minWidth: 0 }}>
                        <Text class="font-mono text-[10.5px] text-[#636e81] dark:text-[#b9c3d2]" style={{ numberOfLines: 1 }}>{address || "—"}</Text>
                      </View>
                      <View class="flex-row items-center justify-center">
                        <Chip text={detourLabel(String(server.detour ?? ""))} tone={detourTone(String(server.detour ?? ""))} />
                      </View>
                      <View class="flex-row items-center justify-end gap-0.5">
                        <View testID={`dns-server-edit-${index}`} role="button" accessibilityLabel="编辑" onPress={() => openEdit(server)} class="size-7 flex-row items-center justify-center rounded-[6px]">
                          <Icon name="pencil" size={13} color={mutedIcon()} />
                        </View>
                        <View testID={`delete-${String(server.id ?? index)}`} role="button" accessibilityLabel="删除" onPress={() => { void tryDelete(server); }} class="size-7 flex-row items-center justify-center rounded-[6px]">
                          <Icon name="trash" size={13} color={isDark() ? "#f09d9d" : "#e04141"} />
                        </View>
                      </View>
                    </View>
                  );
                })}
              </View>
            </Scroll>
          )}
        </View>
      </Modal>
      {formOpen() ? (
        <DnsServerForm
          item={editing()}
          servers={props.servers}
          onSave={saveServer}
          onError={(message) => errorDialog.set(message)}
          onClose={() => {
            formOpen.set(false);
            editing.set(null);
          }}
        />
      ) : null}
      {errorDialog() !== "" ? (
        <AlertDialog testID="dns-server-error-dialog" title="配置错误" message={errorDialog()} onClose={() => errorDialog.set("")} />
      ) : null}
    </>
  );
}

function providerTypeTone(type: string): "accent" | "violet" | "neutral" {
  if (type === "singbox") return "violet";
  if (type === "local") return "neutral";
  return "accent";
}

function providerErrorText(err: unknown): string {
  if (err instanceof Error) return err.message;
  return String(err);
}

export function ProvidersPage(props: { items: Array<Record<string, any>> }) {
  const items = signal([...props.items]);
  const search = signal("");
  const filter = signal("all");
  const dialog = signal(false);
  const editing = signal<Record<string, any> | null>(null);
  const saving = signal(false);
  const name = signal("");
  const url = signal("");
  const type = signal("clash");
  const viewDialog = signal<Record<string, any> | null>(null);
  const viewText = signal("");
  const viewError = signal("");
  const viewLoading = signal(false);
  const providerTree = signal<VisualRule>(visualGroup());
  const deleteTarget = signal<Record<string, any> | null>(null);
  const refreshingId = signal("");
  const refreshingAll = signal(false);
  const menuOpen = signal("");
  const menuAnchor = signal<any>(null);
  const menuAnchors: Record<string, any> = {};
  const orderMenuOpen = signal("");
  const orderAnchor = signal<any>(null);
  const orderAnchors: Record<string, any> = {};
  const draggingId = signal("");
  const dragTargetId = signal("");
  const settingsOpen = signal(false);
  const interval = signal("86400");

  const reload = () => {
    try {
      items.set(JSON.parse(pageSnapshot("providers")).providerItems ?? []);
    } catch {}
  };
  const syncInterval = () => {
    try {
      const raw = JSON.parse(allSettings())["rule-provider-update-interval"];
      interval.set(raw !== undefined && raw !== null && raw !== "" ? String(raw) : "86400");
    } catch {
      interval.set("86400");
    }
  };
  const openSettings = () => {
    syncInterval();
    settingsOpen.set(true);
  };
  const providerRefreshing = () => refreshingAll() || refreshingId() !== "";
  const refreshOne = async (item: Record<string, any>) => {
    if (providerRefreshing()) return;
    const id = String(item.id ?? "");
    refreshingId.set(id);
    try {
      await downloadRuleProvider(id);
      showToast(`${String(item.name ?? "")} 刷新成功`);
    } catch (err) {
      showToast(`刷新失败: ${providerErrorText(err)}`);
    } finally {
      refreshingId.set("");
      reload();
    }
  };
  const refreshAll = async () => {
    if (providerRefreshing()) return;
    refreshingAll.set(true);
    try {
      const parsed = JSON.parse((await downloadAllProviders()) || "[]");
      const results = Array.isArray(parsed) ? parsed : [];
      const meaningful = results.filter((row: any) => row && (row.success || row.error !== "No URL"));
      const success = meaningful.filter((row: any) => row && row.success).length;
      const fail = meaningful.length - success;
      if (fail > 0) {
        showToast(`更新完成: 成功 ${success} 条，失败 ${fail} 条`);
      } else {
        showToast(`已更新 ${success} 条规则集`);
      }
    } catch (err) {
      showToast(`刷新失败: ${providerErrorText(err)}`);
    } finally {
      refreshingAll.set(false);
      reload();
    }
  };
  const openAdd = () => {
    editing.set(null);
    name.set("");
    url.set("");
    type.set("clash");
    providerTree.set(visualGroup());
    dialog.set(true);
  };
  const openEditItem = (item: Record<string, any>) => {
    editing.set(item);
    name.set(String(item.name ?? ""));
    url.set(String(item.url ?? ""));
    type.set(String(item.type ?? "clash"));
    const logical = item.logical_rule ?? null;
    providerTree.set(logical ? logicalToVisual(JSON.stringify(logical)) : visualGroup());
    dialog.set(true);
  };
  const saveProvider = async () => {
    if (saving()) return;
    if (!name().trim()) return;
    if (type() !== "local" && !url().trim()) return;
    const current = editing();
    if (type() === "local") {
      const hasRules = visualRuleCount(providerTree()) > 0 || Boolean(current?.logical_rule?.rules?.length);
      if (!hasRules) {
        showToast("本地规则集必须包含至少一条规则");
        return;
      }
    }
    const payload: Record<string, any> = {
      name: name().trim(),
      url: type() === "local" ? "" : url().trim(),
      type: type(),
      enabled: current?.enabled !== false,
    };
    if (current?.id) payload.id = String(current.id);
    if (type() === "local" && visualRuleCount(providerTree()) > 0) {
      payload.logical_rule = visualToLogical(providerTree());
    }
    saving.set(true);
    try {
      await saveRuleProvider(JSON.stringify(payload));
      dialog.set(false);
      showToast(current ? "规则集已保存" : "规则集已添加");
      reload();
    } catch (err) {
      showToast(`操作失败: ${providerErrorText(err)}`);
    } finally {
      saving.set(false);
    }
  };
  const openView = async (item: Record<string, any>) => {
    viewText.set("");
    viewError.set("");
    viewDialog.set(item);
    viewLoading.set(true);
    try {
      const raw = await ruleProviderContent(String(item.id ?? ""));
      let payload: any = null;
      try {
        payload = JSON.parse(raw);
      } catch {
        payload = null;
      }
      if (payload && typeof payload === "object" && !Array.isArray(payload)) {
        if (payload.error) {
          viewError.set(String(payload.error));
        } else {
          viewText.set(payload.content == null ? "" : String(payload.content));
        }
      } else {
        viewText.set(raw ?? "");
      }
    } catch (err) {
      viewError.set(providerErrorText(err));
    } finally {
      viewLoading.set(false);
    }
  };
  const copyViewContent = async () => {
    if (!viewText()) return;
    try {
      await Clipboard.writeText(viewText());
      showToast("内容已复制到剪贴板");
    } catch (err) {
      showToast(`复制失败: ${providerErrorText(err)}`);
    }
  };
  const saveInterval = () => {
    const value = interval().trim();
    if (!/^\d+$/.test(value)) {
      showToast("请输入秒数");
      return;
    }
    try {
      setSetting("rule-provider-update-interval", value);
      settingsOpen.set(false);
      showToast("更新间隔已保存");
    } catch (err) {
      showToast(`操作失败: ${providerErrorText(err)}`);
    }
  };
  const toggleEnabled = (item: Record<string, any>, next: boolean) => {
    try {
      updateRuleProvider(String(item.id ?? ""), JSON.stringify({ enabled: next }));
      showToast(next ? "已启用 1 条" : "已禁用 1 条");
    } catch (err) {
      showToast(`操作失败: ${providerErrorText(err)}`);
    }
    reload();
  };
  const deleteProvider = (target: Record<string, any>) => {
    try {
      deleteRuleProvider(String(target.id ?? ""));
      showToast("规则集已删除");
    } catch (err) {
      showToast(`删除失败: ${providerErrorText(err)}`);
    }
    deleteTarget.set(null);
    reload();
  };
  const counts = () => {
    const all = items();
    const enabled = all.filter((item) => item.enabled !== false).length;
    return { all: all.length, enabled, disabled: all.length - enabled };
  };
  const filtered = () => {
    const needle = search().trim().toLowerCase();
    return items().filter((item) => {
      const enabled = item.enabled !== false;
      if (filter() === "enabled" && !enabled) return false;
      if (filter() === "disabled" && enabled) return false;
      return !needle || `${item.name ?? ""} ${item.url ?? ""}`.toLowerCase().includes(needle);
    });
  };
  const moveProvider = (itemId: string, targetVisibleIndex: number) => {
    const visible = filtered();
    const from = visible.findIndex((row) => String(row.id) === itemId);
    if (from < 0 || targetVisibleIndex < 0 || targetVisibleIndex >= visible.length || from === targetVisibleIndex) return;
    const reorderedVisible = [...visible];
    const [moved] = reorderedVisible.splice(from, 1);
    reorderedVisible.splice(targetVisibleIndex, 0, moved);
    const visibleIds = new Set(visible.map((row) => String(row.id)));
    let cursor = 0;
    const ordered = items().map((row) => (visibleIds.has(String(row.id)) ? reorderedVisible[cursor++] : row));
    try {
      ruleProviderOrder(JSON.stringify(ordered.map((row) => String(row.id))));
    } catch (err) {
      showToast(`操作失败: ${providerErrorText(err)}`);
    }
    reload();
  };
  const dragResponder = PanResponder.create({
    onMoveShouldSetPanResponder: () => true,
    onPanResponderGrant: () => draggingId.set(dragTargetId()),
    onPanResponderRelease: () => {
      const source = draggingId();
      const target = dragTargetId();
      if (source && target && source !== target) {
        const targetIndex = filtered().findIndex((row) => String(row.id) === target);
        if (targetIndex >= 0) moveProvider(source, targetIndex);
      }
      draggingId.set("");
      dragTargetId.set("");
    },
  });
  const toggleMenu = (id: string) => {
    if (menuOpen() === id) {
      menuOpen.set("");
      return;
    }
    menuAnchor.set(menuAnchors[id]);
    menuOpen.set(id);
  };
  const toggleOrderMenu = (id: string) => {
    if (orderMenuOpen() === id) {
      orderMenuOpen.set("");
      return;
    }
    orderAnchor.set(orderAnchors[id]);
    orderMenuOpen.set(id);
  };
  const gridColumns = "28px 36px 56px minmax(140px, 1.6fr) 64px minmax(100px, 0.8fr) 64px";
  const filters: Array<[string, string]> = [
    ["all", "全部"],
    ["enabled", "已启用"],
    ["disabled", "已禁用"],
  ];
  const advancedRule = createAdvancedRuleField({
    tree: () => providerTree(),
    onChange: providerTree.set,
    label: "规则内容",
    openTestID: "providers-logic-open",
    boxTestID: "providers-logic-box",
    previewTestID: "providers-logic-preview",
    modalTestID: "providers-rule-editor",
    modalTitle: () => (editing() ? `编辑规则集: ${String(editing()!.name ?? "")}` : "添加本地规则集"),
    showClear: false,
  });
  return (
    <View class={PAGE_BG}>
      <PageHeader
        title="规则集"
        right={
          <>
            <Btn testID="providers-download-all" text={refreshingAll() ? "刷新中..." : "全部刷新"} icon="refresh-cw" variant="secondary" loading={refreshingAll()} disabled={refreshingId() !== ""} onPress={refreshAll} />
            <Btn testID="providers-settings" text="设置" icon="settings" variant="secondary" onPress={openSettings} />
          </>
        }
      />

      <View class="flex-1 overflow-hidden px-7 pb-8 pt-2">
        <View class="flex-1 flex-col" style={{ minHeight: 0 }}>
          <View class="mb-2.5 flex-row items-center justify-between gap-3 rounded-[10px] border border-[#e2e5ec] bg-[#f7f8fa] px-3.5 py-2.5 dark:border-[rgba(255,255,255,0.08)] dark:bg-[#161b24]">
            <View class="flex-1 flex-row items-center gap-2" style={{ minWidth: 0 }}>
              <SearchInput testID="ruleProviders-search" value={search()} set={search.set} placeholder="搜索名称、URL..." width={240} height={34} />
              <View class="flex-row items-center gap-[2px] rounded-[8px] border border-[#e2e5ec] bg-[#e9ebf0] p-[3px] dark:border-[rgba(255,255,255,0.08)] dark:bg-[rgba(255,255,255,0.04)]">
                {filters.map(([value, label]) => {
                  const on = filter() === value;
                  const count = value === "all" ? counts().all : value === "enabled" ? counts().enabled : counts().disabled;
                  return (
                    <View testID={`providers-filter-${value}`} role="tab" onPress={() => filter.set(value)} class={`h-[26px] flex-row items-center gap-[5px] rounded-[8px] px-[9px] ${on ? "bg-white dark:bg-[rgba(63,95,240,0.26)]" : ""}`}>
                      <Text class={`text-[11px] font-semibold ${on ? "text-[#3450d4] dark:text-[#aec1ff]" : "text-[#4f5a6d] dark:text-[#8d99ab]"}`}>{label}</Text>
                      <Text class={`text-[10px] font-bold ${on ? "text-[#3450d4] dark:text-[#aec1ff]" : "text-[#768193] dark:text-[#8d99ab]"}`}>{count}</Text>
                    </View>
                  );
                })}
              </View>
            </View>
            <Btn testID="providers-add" text="添加" icon="plus" variant="primary" onPress={openAdd} />
          </View>

          <View
            class="items-center border-b border-[#e2e5ec] bg-[#f8f9fb] px-[14px] dark:border-[rgba(255,255,255,0.06)] dark:bg-[#141922]"
            style={{ display: "grid", gridTemplateColumns: gridColumns, columnGap: 12, minHeight: 36 }}
          >
            <View />
            <View class="items-center justify-center"><Text class="text-[11px] font-semibold text-[#646f82] dark:text-[#8d99ab]">#</Text></View>
            <View class="items-center justify-center"><Text class="text-[11px] font-semibold text-[#646f82] dark:text-[#8d99ab]">启用</Text></View>
            <View class="items-center"><Text class="text-[11px] font-semibold text-[#646f82] dark:text-[#8d99ab]">规则集名称</Text></View>
            <View class="items-center justify-center"><Text class="text-[11px] font-semibold text-[#646f82] dark:text-[#8d99ab]">类型</Text></View>
            <View class="items-center justify-center"><Text class="text-[11px] font-semibold text-[#646f82] dark:text-[#8d99ab]">最后更新</Text></View>
            <View class="items-center justify-end"><Text class="text-[11px] font-semibold text-[#646f82] dark:text-[#8d99ab]">操作</Text></View>
          </View>

          {items().length === 0 ? (
            <EmptyState
              icon="list"
              title="暂无规则集"
              detail="规则集用于批量管理分流规则，支持 Clash 和 Singbox 格式。添加后可在策略中引用。"
              actionLabel="添加规则集"
              actionID="providers-empty-add"
              actionIcon="plus"
              action={openAdd}
              minHeight={260}
            />
          ) : filtered().length === 0 ? (
            <View class="items-center justify-center gap-2 py-10">
              <Icon name="search-x" size={20} color={mutedIcon()} />
              <Text class="text-[12px] text-[#646f82] dark:text-[#8d99ab]">没有匹配的规则集</Text>
              <Btn text="重置筛选" variant="soft" size="sm" onPress={() => { search.set(""); filter.set("all"); }} />
            </View>
          ) : (
            <Scroll class="flex-1" style={{ minHeight: 0 }}>
              <View class="gap-2 py-2">
                {filtered().map((item, index) => {
                  const itemId = String(item.id ?? "");
                  const enabled = item.enabled !== false;
                  const providerType = String(item.type ?? "clash");
                  const local = providerType === "local";
                  const refreshing = refreshingId() === itemId || (refreshingAll() && !local);
                  return (
                    <View
                      testID={`provider-${String(item.id ?? index)}`}
                      {...(draggingId() === itemId ? dragResponder.panHandlers : {})}
                      onTouchStart={() => dragTargetId.set(itemId)}
                      onTouchEnd={() => { if (draggingId() === "") dragTargetId.set(""); }}
                      onMouseEnter={() => { if (draggingId() !== "") dragTargetId.set(itemId); }}
                      class={`items-center border border-[#e2e5ec] bg-white hover:border-[rgba(63,95,240,0.32)] hover:bg-[#f5f6f9] dark:border-[rgba(255,255,255,0.07)] dark:bg-[rgba(22,27,36,0.6)] dark:hover:border-[rgba(140,165,255,0.4)] dark:hover:bg-[rgba(63,95,240,0.10)] ${enabled ? "" : "opacity-75"} ${draggingId() === itemId ? "opacity-70" : ""}`}
                      style={{ display: "grid", gridTemplateColumns: gridColumns, columnGap: 12, paddingTop: 10, paddingBottom: 10, paddingLeft: 14, paddingRight: 14, borderRadius: 12 }}
                    >
                      <View class="flex-row items-center justify-center">
                        <View class="relative" ref={(r) => { orderAnchors[itemId] = r; }}>
                          <View testID={`provider-order-${index}`} role="button" accessibilityLabel={`排序 ${String(item.name ?? "")}`} onPress={() => toggleOrderMenu(itemId)} class="size-7 flex-row items-center justify-center rounded-[8px] hover:bg-[rgba(63,95,240,0.10)] dark:hover:bg-[rgba(140,165,255,0.16)]">
                            <Icon name="grip-vertical" size={13} color={mutedIcon()} />
                          </View>
                          <If when={orderMenuOpen() === itemId}>
                            <Overlay anchor={orderAnchor()} placement="bottom" align="start" offset={4} margin={8} onPressOutside={() => orderMenuOpen.set("")} onCancel={() => orderMenuOpen.set("")} style={{ width: 112 }} class="overflow-hidden rounded-[8px] border border-[#d9dde5] bg-white py-1 shadow-[0_12px_30px_rgba(16,24,40,0.16)] dark:border-[rgba(255,255,255,0.10)] dark:bg-[#1c222e]">
                              <View testID={`provider-order-${index}-up`} role="button" accessibilityLabel="上移" onPress={() => { orderMenuOpen.set(""); moveProvider(itemId, index - 1); }} class="flex-row items-center gap-2 px-3 py-2 hover:bg-[#f1f2f5] dark:hover:bg-[rgba(63,95,240,0.12)]">
                                <Text class="text-[12px] text-[#374254] dark:text-[#b9c3d2]">上移</Text>
                              </View>
                              <View testID={`provider-order-${index}-down`} role="button" accessibilityLabel="下移" onPress={() => { orderMenuOpen.set(""); moveProvider(itemId, index + 1); }} class="flex-row items-center gap-2 px-3 py-2 hover:bg-[#f1f2f5] dark:hover:bg-[rgba(63,95,240,0.12)]">
                                <Text class="text-[12px] text-[#374254] dark:text-[#b9c3d2]">下移</Text>
                              </View>
                              <View testID={`provider-order-${index}-top`} role="button" accessibilityLabel="置顶" onPress={() => { orderMenuOpen.set(""); moveProvider(itemId, 0); }} class="flex-row items-center gap-2 px-3 py-2 hover:bg-[#f1f2f5] dark:hover:bg-[rgba(63,95,240,0.12)]">
                                <Text class="text-[12px] text-[#374254] dark:text-[#b9c3d2]">置顶</Text>
                              </View>
                              <View testID={`provider-order-${index}-bottom`} role="button" accessibilityLabel="置底" onPress={() => { orderMenuOpen.set(""); moveProvider(itemId, filtered().length - 1); }} class="flex-row items-center gap-2 px-3 py-2 hover:bg-[#f1f2f5] dark:hover:bg-[rgba(63,95,240,0.12)]">
                                <Text class="text-[12px] text-[#374254] dark:text-[#b9c3d2]">置底</Text>
                              </View>
                            </Overlay>
                          </If>
                        </View>
                      </View>
                      <View class="flex-row items-center justify-center">
                        <View class="h-[22px] min-w-[22px] flex-row items-center justify-center rounded-[6px] bg-[rgba(141,153,171,0.12)] px-1">
                          <Text class="text-[11px] font-semibold text-[#646f82] dark:text-[#8d99ab]">{index + 1}</Text>
                        </View>
                      </View>
                      <View class="flex-row items-center justify-center">
                        <Switch
                          testID={`toggle-providers-${index}`}
                          size="sm"
                          checked={enabled}
                          onChange={(next) => toggleEnabled(item, next)}
                        />
                      </View>
                      <View class="gap-0.5" style={{ minWidth: 0 }}>
                        <Text class="text-[13px] font-semibold text-[#161b24] dark:text-[#e8ecf3]" style={{ numberOfLines: 1 }}>{String(item.name ?? "未命名")}</Text>
                        <Text class="font-mono text-[11px] text-[#768193] dark:text-[#8d99ab]" style={{ numberOfLines: 1 }}>{local ? "本地" : (String(item.url ?? "") || "—")}</Text>
                      </View>
                      <View class="flex-row items-center justify-center">
                        <Chip text={providerType} tone={providerTypeTone(providerType)} />
                      </View>
                      <View class="flex-row items-center justify-center">
                        <Text class="text-[11px] text-[#768193] dark:text-[#8d99ab]">{item.last_update ? formatRelativeTime(item.last_update) : "—"}</Text>
                      </View>
                      <View class="flex-row items-center justify-end gap-0.5" style={{ position: "relative" }}>
                        {!local ? (
                          <View testID={`provider-refresh-${index}`} role="button" accessibilityLabel="刷新" onPress={() => refreshOne(item)} class={`size-7 flex-row items-center justify-center rounded-[8px] hover:bg-[rgba(63,95,240,0.10)] dark:hover:bg-[rgba(140,165,255,0.16)] ${refreshing || providerRefreshing() ? "opacity-50" : ""}`}>
                            {refreshing ? <Spinner testID={`provider-refresh-spinner-${index}`} size={12} tint={mutedIcon()} /> : <Icon name="refresh-cw" size={13} color={mutedIcon()} />}
                          </View>
                        ) : null}
                        <View testID={`provider-more-${index}`} role="button" accessibilityLabel="更多" onPress={() => toggleMenu(itemId)} ref={(r) => { menuAnchors[itemId] = r; }} class="size-7 flex-row items-center justify-center rounded-[8px] hover:bg-[rgba(63,95,240,0.10)] dark:hover:bg-[rgba(140,165,255,0.16)]">
                          <Icon name="ellipsis-vertical" size={14} color={mutedIcon()} />
                        </View>
                        {menuOpen() === itemId ? (
                          <Overlay anchor={menuAnchor()} placement="bottom" align="end" offset={4} margin={8} onPressOutside={() => menuOpen.set("")} onCancel={() => menuOpen.set("")} style={{ width: 144 }} class="overflow-hidden rounded-[8px] border border-[#d9dde5] bg-white py-1 shadow-[0_12px_30px_rgba(16,24,40,0.16)] dark:border-[rgba(255,255,255,0.10)] dark:bg-[#1c222e]">
                            <View testID={`provider-edit-${index}`} role="button" onPress={() => { menuOpen.set(""); openEditItem(item); }} class="flex-row items-center gap-2 px-3 py-2 hover:bg-[#f1f2f5] dark:hover:bg-[rgba(63,95,240,0.12)]">
                              <Icon name="pencil" size={13} color={mutedIcon()} />
                              <Text class="text-[12px] text-[#374254] dark:text-[#b9c3d2]">编辑</Text>
                            </View>
                            <View testID={`provider-view-${index}`} role="button" onPress={() => { menuOpen.set(""); openView(item); }} class="flex-row items-center gap-2 px-3 py-2 hover:bg-[#f1f2f5] dark:hover:bg-[rgba(63,95,240,0.12)]">
                              <Icon name="eye" size={13} color={mutedIcon()} />
                              <Text class="text-[12px] text-[#374254] dark:text-[#b9c3d2]">查看</Text>
                            </View>
                            <View class="my-1 h-px bg-[#eef0f4] dark:bg-[rgba(255,255,255,0.08)]" />
                            <View testID={`delete-${String(item.id ?? index)}`} role="button" onPress={() => { menuOpen.set(""); deleteTarget.set(item); }} class="flex-row items-center gap-2 px-3 py-2 hover:bg-red-50 dark:hover:bg-red-950">
                              <Icon name="trash" size={13} color={isDark() ? "#f09d9d" : "#e04141"} />
                              <Text class="text-[12px] text-[#d03434] dark:text-[#f09d9d]">删除</Text>
                            </View>
                          </Overlay>
                        ) : null}
                      </View>
                    </View>
                  );
                })}
              </View>
            </Scroll>
          )}
        </View>
      </View>

      {settingsOpen() ? (
        <Modal
          testID="providers-settings-dialog"
          title="规则集设置"
          width={440}
          onClose={() => settingsOpen.set(false)}
          footer={
            <>
              <Btn text="取消" variant="ghost" onPress={() => settingsOpen.set(false)} />
              <Btn testID="rule-provider-update-interval-save" text="保存" variant="primary" onPress={saveInterval} />
            </>
          }
        >
          <View class="gap-1.5">
            <Text class="text-[13px] font-medium text-[#161b24] dark:text-[#e8ecf3]">更新间隔</Text>
            <Text class="text-[11px] leading-relaxed text-[#646f82] dark:text-[#8d99ab]">所有规则集的自动更新间隔（秒），0 表示不自动更新</Text>
            <InputBox testID="rule-provider-update-interval" value={interval()} onChange={interval.set} placeholder="86400" class="h-10" />
          </View>
        </Modal>
      ) : null}

      {dialog() ? (
        <Modal
          testID="providers-dialog"
          title={editing() ? "编辑规则集" : "添加规则集"}
          width={560}
          onClose={() => { if (!saving()) dialog.set(false); }}
          footer={
            <>
              <Btn text="取消" variant="ghost" disabled={saving()} onPress={() => dialog.set(false)} />
              <Btn
                testID="providers-dialog-save"
                text={saving() ? "保存中..." : "保存"}
                loading={saving()}
                variant="primary"
                disabled={!name().trim() || (type() !== "local" && !url().trim()) || (type() === "local" && !editing() && visualRuleCount(providerTree()) === 0) || saving()}
                onPress={saveProvider}
              />
            </>
          }
        >
          <View class="gap-3">
            <View class="gap-1.5">
              <Text class="text-[12px] font-medium text-[#374254] dark:text-[#b9c3d2]">类型</Text>
              <View class="flex-row flex-wrap gap-1.5">
                {[
                  ["clash", "Clash"],
                  ["singbox", "Singbox"],
                  ["local", "本地"],
                ].map(([id, label]) => (
                  <View testID={`providers-type-${id}`} role="button" onPress={() => type.set(id)} class={`border px-3 py-1.5 ${type() === id ? "border-[rgba(63,95,240,0.45)] bg-[rgba(63,95,240,0.10)]" : "border-[#d9dde5] dark:border-[rgba(255,255,255,0.08)]"}`} style={{ borderRadius: 8 }}>
                    <Text class={`text-[12px] ${type() === id ? "font-semibold text-[#3450d4] dark:text-[#aec1ff]" : "text-[#374254] dark:text-[#b9c3d2]"}`}>{label}</Text>
                  </View>
                ))}
              </View>
            </View>
            <View class="gap-1.5">
              <Text class="text-[12px] font-medium text-[#374254] dark:text-[#b9c3d2]">名称</Text>
              <InputBox testID="providers-dialog-input" value={name()} onChange={name.set} placeholder="例如：BilibiliHMT" class="h-10" />
            </View>
            {type() !== "local" ? (
              <View class="gap-1.5">
                <Text class="text-[12px] font-medium text-[#374254] dark:text-[#b9c3d2]">URL (仅支持 HTTP(S))</Text>
                <InputBox testID="providers-dialog-url" value={url()} onChange={url.set} placeholder="https://raw.githubusercontent.com/.../BilibiliHMT.list" class="h-10" />
              </View>
            ) : (
              advancedRule.field
            )}
          </View>
        </Modal>
      ) : null}

      {advancedRule.modal}

      {viewDialog() ? (
        <Modal
          testID="provider-view-dialog"
          title={viewDialog()?.name ? `查看规则集 · ${String(viewDialog()!.name)}` : "查看规则集"}
          width={760}
          onClose={() => viewDialog.set(null)}
          headerRight={<Btn testID="provider-view-copy" text="复制" icon="copy" variant="ghost" size="sm" disabled={!viewText() || viewLoading()} onPress={() => { void copyViewContent(); }} />}
        >
          <Scroll class="rounded-[8px] border border-[#e2e5ec] bg-[#f8f9fb] p-4 dark:border-[#232a36] dark:bg-[#10141a]" style={{ maxHeight: 420 }}>
            {viewLoading() ? (
              <View class="min-h-[320px] flex-row items-center justify-center gap-2">
                <Spinner size={14} tint={mutedIcon()} />
                <Text class="text-[12px] text-[#646f82] dark:text-[#8d99ab]">正在读取规则集内容...</Text>
              </View>
            ) : viewError() !== "" ? (
              <View class="rounded-[8px] border border-[rgba(224,65,65,0.3)] bg-[rgba(224,65,65,0.08)] p-4">
                <Text class="text-[12px] leading-relaxed text-[#d03434] dark:text-[#f09d9d]">{viewError()}</Text>
              </View>
            ) : (
              <Text testID="provider-view-content" class="min-h-[320px] text-[12px] leading-relaxed text-[#374254] dark:text-[#b9c3d2]" style={{ fontFamily: "monospace" }}>
                {viewText()}
              </Text>
            )}
          </Scroll>
        </Modal>
      ) : null}

      {deleteTarget() ? (
        <ConfirmDialog
          testID="provider-delete-dialog"
          title="删除规则集"
          message="确定要删除这个规则集吗？"
          confirmText="删除"
          onCancel={() => deleteTarget.set(null)}
          onConfirm={() => {
            const target = deleteTarget();
            if (target) deleteProvider(target);
          }}
        />
      ) : null}
      <Toast text={toastText()} />
    </View>
  );
}
