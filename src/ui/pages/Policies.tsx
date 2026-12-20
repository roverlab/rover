import { Clipboard, computed, Overlay, PanResponder, Scroll, signal, View } from "nsgo";
import { Input } from "nsgo/base";
import { Icon } from "nsgo/ui";
import {
  applyTemplate,
  movePolicy,
  removePolicies,
  savePolicy,
  setFinalOutbound,
  importPresetProviders,
  snapshot,
  templateList,
  togglePolicy,
} from "app/policies";
import { ruleSetGroups as fetchRuleSetGroups } from "app/rover";
import { Btn as UiBtn, ConfirmDialog as SharedConfirmDialog, Modal as SharedModal, PAGE_BG, PageHeader, RuleSetPickerModal, Text, accent, isDark } from "../ui";

type RuleSetGroupData = { groupKey: string; displayName: string; items: Array<Record<string, any>> };

interface Policy {
  id: string;
  type: string;
  name: string;
  enabled: boolean;
  order: number;
  outbound: string;
  outboundValue: string;
  outboundLabel: string;
  subtitle: string;
  ruleCount: number;
  ruleSets: string[];
  ruleSetText: string;
  logicalText: string;
  logicalEditorText: string;
  rawText: string;
  createdText: string;
  updatedText: string;
  isRaw: boolean;
}

interface Snapshot {
  policies: Policy[];
  finalOutbound: string;
  finalLabel: string;
  groups?: string[];
  sourceNote: string;
  path: string;
  total: number;
  enabled: number;
  disabled: number;
}

interface Template {
  name: string;
  description: string;
  policyCount: number;
}

type Filter = "all" | "enabled" | "disabled";
type Kind = "default" | "raw";

interface Draft {
  id: string;
  isNew: boolean;
  kind: Kind;
  name: string;
  outbound: string;
  rules: string;
  logical: string;
  raw: string;
  error: string;
}

export type VisualRule = { id: string; type: string; value?: string; rules?: VisualRule[] };

const VISUAL_FIELDS = [
  ["domain", "域名"], ["domainSuffix", "域名后缀"], ["domainKeyword", "域名关键词"], ["domainRegex", "域名正则"],
  ["ipCidr", "目标 IP/CIDR"], ["sourceIpCidr", "来源 IP/CIDR"], ["port", "目标端口"], ["portRange", "目标端口范围"],
  ["sourcePort", "来源端口"], ["sourcePortRange", "来源端口范围"], ["processNames", "进程名"], ["processPath", "进程路径"],
  ["processPathRegex", "进程路径正则"], ["packageName", "应用包名"], ["network", "网络"], ["networkType", "网络类型"],
  ["queryType", "DNS 查询类型"], ["wifiSsid", "Wi-Fi SSID"], ["wifiBssid", "Wi-Fi BSSID"],
  ["defaultInterfaceAddress", "默认接口地址"], ["networkInterfaceAddressWifi", "Wi-Fi 接口地址"], ["networkInterfaceAddressCellular", "蜂窝接口地址"], ["networkInterfaceAddressEthernet", "以太网接口地址"], ["networkInterfaceAddressOther", "其他接口地址"],
  ["invert", "反转匹配"], ["networkIsExpensive", "计费网络"], ["networkIsConstrained", "受限网络"],
] as const;

function visualID(): string { return `rule-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`; }
function visualLeaf(type = "domain", value = ""): VisualRule { return { id: visualID(), type, value }; }
export function visualGroup(type = "all", rules: VisualRule[] = [visualLeaf()]): VisualRule { return { id: visualID(), type, rules }; }
function commaValues(value: unknown): string[] { return Array.isArray(value) ? value.map(String) : value === undefined ? [] : [String(value)]; }
export function logicalToVisual(raw: string): VisualRule {
  try {
    const source = JSON.parse(raw) as any;
    const convert = (rule: any): VisualRule => {
      if (rule?.type === "logical" && Array.isArray(rule.rules)) {
        const children = rule.rules.flatMap((child: any) => {
          const item = convert(child);
          return item.type === "all" && child?.type !== "logical" ? item.rules ?? [] : [item];
        });
        return visualGroup(rule.invert ? "not" : rule.mode === "or" ? "any" : "all", children.length ? children : [visualLeaf()]);
      }
      const leaves: VisualRule[] = [];
      for (const [key, value] of Object.entries(rule ?? {})) {
        if (key === "type" || key === "outbound" || key === "action") continue;
        const field = VISUAL_FIELDS.find((entry) => ({ processNames: "process_name", processPath: "process_path", processPathRegex: "process_path_regex", packageName: "package_name", domain: "domain", domainKeyword: "domain_keyword", domainSuffix: "domain_suffix", domainRegex: "domain_regex", port: "port", portRange: "port_range", sourcePort: "source_port", sourcePortRange: "source_port_range", ipCidr: "ip_cidr", sourceIpCidr: "source_ip_cidr", queryType: "query_type", network: "network", networkType: "network_type", defaultInterfaceAddress: "default_interface_address", wifiSsid: "wifi_ssid", wifiBssid: "wifi_bssid", invert: "invert", networkIsExpensive: "network_is_expensive", networkIsConstrained: "network_is_constrained" } as Record<string, string>)[entry[0]] === key);
        if (field) leaves.push(visualLeaf(field[0], commaValues(value).join(", ")));
      }
      return leaves.length === 1 ? leaves[0] : visualGroup("all", leaves.length ? leaves : [visualLeaf()]);
    };
    return source ? convert(source) : visualGroup();
  } catch { return visualGroup(); }
}
export function visualToLogical(node: VisualRule): any {
  const keyMap: Record<string, string> = {
    processNames: "process_name", processPath: "process_path", processPathRegex: "process_path_regex", packageName: "package_name",
    domain: "domain", domainKeyword: "domain_keyword", domainSuffix: "domain_suffix", domainRegex: "domain_regex",
    port: "port", portRange: "port_range", sourcePort: "source_port", sourcePortRange: "source_port_range",
    ipCidr: "ip_cidr", sourceIpCidr: "source_ip_cidr", queryType: "query_type", network: "network", networkType: "network_type",
    defaultInterfaceAddress: "default_interface_address", wifiSsid: "wifi_ssid", wifiBssid: "wifi_bssid", networkInterfaceAddressWifi: "network_interface_address.wifi", networkInterfaceAddressCellular: "network_interface_address.cellular", networkInterfaceAddressEthernet: "network_interface_address.ethernet", networkInterfaceAddressOther: "network_interface_address.other", invert: "invert",
    networkIsExpensive: "network_is_expensive", networkIsConstrained: "network_is_constrained",
  };
  const keyOf = (name: string) => keyMap[name] ?? name;
  const leaf = (item: VisualRule): Record<string, any> => {
    const values = String(item.value ?? "").split(",").map((v) => v.trim()).filter(Boolean);
    if (!values.length) return {};
    const key = keyOf(item.type);
    if (["port", "source_port", "query_type"].includes(key)) return { [key]: values.map((v) => /^\\d+$/.test(v) ? Number(v) : v) };
    if (["invert", "network_is_expensive", "network_is_constrained"].includes(key)) return { [key]: /^true$/i.test(values[0]) };
    if (key.startsWith("network_interface_address.")) {
      const [, interfaceName] = key.split(".");
      return { network_interface_address: { [interfaceName]: values } };
    }
    return { [key]: values };
  };
  const convert = (item: VisualRule): any => {
    if (!item.rules) return leaf(item);
    const children = item.rules.map(convert).filter((v) => Object.keys(v).length || v.type === "logical");
    const merged: Record<string, any>[] = [];
    for (const child of children) {
      const previous = merged[merged.length - 1];
      if (previous?.network_interface_address && child.network_interface_address) previous.network_interface_address = { ...previous.network_interface_address, ...child.network_interface_address };
      else merged.push(child);
    }
    return { type: "logical", mode: item.type === "any" ? "or" : "and", ...(item.type === "not" ? { invert: true } : {}), rules: merged };
  };
  return convert(node);
}
function visualAt(root: VisualRule, path: string): VisualRule | null {
  let current = root;
  if (!path) return current;
  for (const index of path.split(".").map(Number)) { if (!current.rules?.[index]) return null; current = current.rules[index]; }
  return current;
}
function visualReplace(root: VisualRule, path: string, next: VisualRule): VisualRule {
  if (!path) return next;
  const indices = path.split(".").map(Number);
  const walk = (node: VisualRule, depth: number): VisualRule => {
    const rules = [...(node.rules ?? [])];
    const index = indices[depth];
    if (depth === indices.length - 1) rules[index] = next;
    else rules[index] = walk(rules[index], depth + 1);
    return { ...node, rules };
  };
  return walk(root, 0);
}
function visualRemove(root: VisualRule, path: string): VisualRule {
  if (!path) return root;
  const indices = path.split(".").map(Number); const parentPath = indices.slice(0, -1).join("."); const index = indices[indices.length - 1]; const parent = visualAt(root, parentPath);
  if (!parent?.rules) return root;
  const rules = parent.rules.filter((_, i) => i !== index);
  return visualReplace(root, parentPath, { ...parent, rules: rules.length ? rules : [visualLeaf()] });
}
function fieldLabel(type: string): string { return VISUAL_FIELDS.find((entry) => entry[0] === type)?.[1] ?? type; }
function cloneVisualTree(node: VisualRule): VisualRule {
  return { ...node, ...(node.rules ? { rules: node.rules.map(cloneVisualTree) } : {}) };
}

function VisualLeafEditor(props: {
  node: VisualRule;
  path: string;
  onFieldChange: (path: string, type: string) => void;
  onValueChange: (path: string, value: string) => void;
  onRemove: (path: string) => void;
}) {
  const fieldOpen = signal(false);
  const value = signal(String(props.node.value ?? ""));
  const field = () => VISUAL_FIELDS.find((entry) => entry[0] === props.node.type)?.[1] ?? props.node.type;
  let fieldAnchor: any = null;
  return (
    <View class="gap-2 rounded-[8px] border border-[#d9dde5] bg-white p-3 dark:border-[rgba(255,255,255,0.08)] dark:bg-[#161b24]">
      <View class="flex-row items-center gap-2">
        <View class="relative" ref={(r) => (fieldAnchor = r)}>
          <View
            role="button"
            testID={`visual-field-${props.path || "root"}`}
            onPress={() => fieldOpen.set(!fieldOpen())}
            class="min-w-[150px] rounded-[8px] border border-[#d9dde5] px-3 py-2 dark:border-[rgba(255,255,255,0.08)]"
          >
            <Text class="text-[12px] text-[#161b24] dark:text-[#e8ecf3]">{field()}</Text>
          </View>
          <If when={fieldOpen()}>
            <Overlay anchor={fieldAnchor} placement="bottom" align="start" offset={4} margin={8} onPressOutside={() => fieldOpen.set(false)} onCancel={() => fieldOpen.set(false)} class="max-h-[260px] w-[220px] gap-1 overflow-hidden rounded-[8px] border border-[#d9dde5] bg-white p-1.5 shadow-[0_12px_28px_rgba(16,24,40,0.16)] dark:border-[rgba(255,255,255,0.08)] dark:bg-[#1c222e]">
              <Scroll class="max-h-[240px]">
                <View>
                  {VISUAL_FIELDS.map((entry) => (
                    <View
                      role="option"
                      testID={`visual-option-${props.path}-${entry[0]}`}
                      onPress={() => {
                        props.onFieldChange(props.path, entry[0]);
                        fieldOpen.set(false);
                      }}
                      class="rounded-[6px] px-2 py-1.5"
                    >
                      <Text class="text-[12px] text-[#161b24] dark:text-[#e8ecf3]">
                        {entry[1]} <Text class="text-[10px] text-[#636e81] dark:text-[#8d99ab]">{entry[0]}</Text>
                      </Text>
                    </View>
                  ))}
                </View>
              </Scroll>
            </Overlay>
          </If>
        </View>
        <Input
          testID={`visual-value-${props.path || "root"}`}
          value={value()}
          onChange={({ value: next }) => {
            value.set(next);
            props.onValueChange(props.path, next);
          }}
          placeholder="输入值，多个值用逗号分隔"
          class="h-9 flex-1 rounded-[8px] border border-[#d9dde5] px-3 text-[12px] dark:border-[rgba(255,255,255,0.08)] dark:bg-[#10141a] dark:text-white dark:placeholder:text-[#5f6a7d]"
        />
        <View role="button" testID={`visual-remove-${props.path || "root"}`} onPress={() => props.onRemove(props.path)} class="rounded-[8px] px-2 py-2">
          <Icon name="x" size={14} color={isDark() ? "#f09d9d" : "#e04141"} />
        </View>
      </View>
    </View>
  );
}

function VisualRuleNode(props: {
  node: VisualRule;
  path: string;
  onChange: (path: string, node: VisualRule) => void;
  onRemove: (path: string) => void;
  onValueChange: (path: string, value: string) => void;
}) {
  const node = props.node;
  if (!node.rules) {
    return (
      <VisualLeafEditor
        node={node}
        path={props.path}
        onFieldChange={(path, type) => props.onChange(path, { ...node, type })}
        onValueChange={props.onValueChange}
        onRemove={props.onRemove}
      />
    );
  }
  const mode = node.type;
  return (
    <View class="gap-2 rounded-[9px] border border-[#e4e7ee] bg-[#f8f9fb] p-3 dark:border-[#262d3a] dark:bg-[#141922]">
      <View class="flex-row items-center gap-2">
        <Text class="text-[12px] font-semibold text-[#161b24] dark:text-[#e8ecf3]">逻辑组</Text>
        {["all", "any", "not"].map((value) => (
          <View
            role="button"
            testID={`visual-mode-${props.path || "root"}-${value}`}
            onPress={() => props.onChange(props.path, { ...node, type: value })}
            class={`rounded-[6px] px-2 py-1 ${mode === value ? "bg-[#3f5ff0]" : "bg-white dark:bg-[#161b24]"}`}
          >
            <Text class={`text-[11px] ${mode === value ? "text-white" : "text-[#3d4759] dark:text-[#b9c3d2]"}`}>
              {value === "all" ? "全部" : value === "any" ? "任一" : "非"}
            </Text>
          </View>
        ))}
        <View class="flex-1" />
        <View
          role="button"
          testID={`visual-add-${props.path || "root"}`}
          onPress={() => props.onChange(props.path, { ...node, rules: [...(node.rules ?? []), visualLeaf()] })}
          class="rounded-[6px] bg-[#3f5ff0] px-2 py-1"
        >
          <Text class="text-[11px] text-white">添加条件</Text>
        </View>
        {props.path ? (
          <View role="button" testID={`visual-remove-${props.path}`} onPress={() => props.onRemove(props.path)} class="rounded-[6px] px-2 py-1">
            <Text class="text-[11px] text-[#e04141] dark:text-[#f09d9d]">删除组</Text>
          </View>
        ) : null}
      </View>
      <View class="gap-2 pl-4">
        {(node.rules ?? []).map((child, index) => (
          <View class="gap-1">
            <View class="flex-row items-center justify-end gap-1">
              <View
                role="button"
                testID={`visual-up-${props.path}-${index}`}
                onPress={() => {
                  if (index === 0) return;
                  const rules = [...(node.rules ?? [])];
                  [rules[index - 1], rules[index]] = [rules[index], rules[index - 1]];
                  props.onChange(props.path, { ...node, rules });
                }}
                class="px-1"
              >
                <Text class="text-[10px] text-[#636e81] dark:text-[#8d99ab]">上移</Text>
              </View>
              <View
                role="button"
                testID={`visual-down-${props.path}-${index}`}
                onPress={() => {
                  const rules = [...(node.rules ?? [])];
                  if (index >= rules.length - 1) return;
                  [rules[index], rules[index + 1]] = [rules[index + 1], rules[index]];
                  props.onChange(props.path, { ...node, rules });
                }}
                class="px-1"
              >
                <Text class="text-[10px] text-[#636e81] dark:text-[#8d99ab]">下移</Text>
              </View>
            </View>
            <VisualRuleNode
              node={child}
              path={props.path ? `${props.path}.${index}` : String(index)}
              onChange={props.onChange}
              onRemove={props.onRemove}
              onValueChange={props.onValueChange}
            />
          </View>
        ))}
      </View>
    </View>
  );
}

export function visualRuleCount(node: VisualRule): number {
  if (!node.rules) return String(node.value ?? "").trim() ? 1 : 0;
  return node.rules.reduce((sum, child) => sum + visualRuleCount(child), 0);
}

export function VisualRuleEditor(props: { tree: VisualRule; onChange: (tree: VisualRule) => void; showPreview?: boolean }) {
  let current = cloneVisualTree(props.tree);
  const structure = signal(0);
  const previewText = signal(JSON.stringify(visualToLogical(current), null, 2));
  const emit = (structural: boolean) => {
    if (structural) structure.update((n) => n + 1);
    previewText.set(JSON.stringify(visualToLogical(current), null, 2));
    props.onChange(cloneVisualTree(current));
  };
  const update = (path: string, node: VisualRule) => {
    current = visualReplace(current, path, node);
    emit(true);
  };
  const remove = (path: string) => {
    current = visualRemove(current, path);
    emit(true);
  };
  const updateValue = (path: string, value: string) => {
    const target = visualAt(current, path);
    if (!target) return;
    current = visualReplace(current, path, { ...target, value });
    emit(false);
  };
  const renderNode = () => <VisualRuleNode node={current} path="" onChange={update} onRemove={remove} onValueChange={updateValue} />;
  const showPreview = props.showPreview !== false;
  return (
    <View testID="visual-rule-editor" class="gap-3 rounded-[9px] border border-[#d9dde5] bg-[#f7f8fa] p-3 dark:border-[rgba(255,255,255,0.08)] dark:bg-[#10141a]">
      <View class="flex-row items-center justify-between">
        <Text class="text-[12px] font-semibold text-[#161b24] dark:text-[#e8ecf3]">可视化规则树</Text>
        <Text class="text-[11px] text-[#636e81] dark:text-[#8d99ab]">支持嵌套、条件增删和顺序调整</Text>
      </View>
      {structure() >= 0 ? renderNode() : renderNode()}
      {showPreview ? (
        <View class="rounded-[8px] bg-white p-2 dark:bg-[#161b24]">
          <Text class="text-[10px] text-[#636e81] dark:text-[#8d99ab]">JSON 预览</Text>
          <Text class="text-[11px] text-[#3d4759] dark:text-[#b9c3d2]" style={{ fontFamily: "monospace" }}>
            {previewText()}
          </Text>
        </View>
      ) : null}
    </View>
  );
}

export function RuleEditorModal(props: { testID?: string; title?: string; tree: VisualRule; onConfirm: (tree: VisualRule) => void; onClose: () => void }) {
  const testID = props.testID ?? "rule-editor-modal";
  const latest = cloneVisualTree(props.tree);
  let current = latest;
  const previewText = signal(JSON.stringify(visualToLogical(current), null, 2));
  const ruleCount = signal(visualRuleCount(current));
  return (
    <SharedModal
      testID={testID}
      title={props.title ?? "规则编辑器"}
      width={900}
      zIndex={265}
      onClose={props.onClose}
      footer={
        <>
          <Text class="mr-auto text-[11px] text-[#636e81] dark:text-[#8d99ab]">{ruleCount()} 条规则</Text>
          <Btn text="取消" testID={`${testID}-cancel`} variant="ghost" onPress={props.onClose} />
          <Btn
            text="确认"
            testID={`${testID}-confirm`}
            variant="primary"
            onPress={() => {
              props.onConfirm(cloneVisualTree(current));
              props.onClose();
            }}
          />
        </>
      }
    >
      <View class="flex-row gap-4" style={{ alignItems: "flex-start" }}>
        <View class="flex-1" style={{ minWidth: 0 }}>
          <VisualRuleEditor
            tree={latest}
            onChange={(tree) => {
              current = tree;
              previewText.set(JSON.stringify(visualToLogical(tree), null, 2));
              ruleCount.set(visualRuleCount(tree));
            }}
            showPreview={false}
          />
        </View>
        <View class="gap-2 rounded-[8px] border border-[#d9dde5] bg-white p-3 dark:border-[rgba(255,255,255,0.08)] dark:bg-[#10141a]" style={{ width: 250 }}>
          <View class="flex-row items-center justify-between gap-2">
            <Text class="text-[10px] font-semibold text-[#636e81] dark:text-[#8d99ab]">Preview</Text>
            <Btn
              text="复制"
              icon="copy"
              size="sm"
              variant="ghost"
              testID={`${testID}-copy`}
              onPress={() => {
                try {
                  void Clipboard.writeText(previewText());
                } catch {}
              }}
            />
          </View>
          <Scroll style={{ maxHeight: 440 }}>
            <Text class="text-[11px] text-[#374254] dark:text-[#b9c3d2]" style={{ fontFamily: "monospace" }}>
              {previewText()}
            </Text>
          </Scroll>
        </View>
      </View>
    </SharedModal>
  );
}

// 策略 / DNS 策略 / 规则集编辑弹窗共用的高级规则字段，以 DNS 策略编辑的
// 交互为模板：默认只读展示原始 JSON 预览，点击「打开规则编辑器」按钮再加载
// 可视化规则编辑器。规则编辑器弹窗必须放在编辑弹窗之外渲染（同层兄弟节点），
// 因此拆成 field（放进编辑弹窗）与 modal（放到页面根部）两部分返回。
export function createAdvancedRuleField(opts: {
  tree: () => VisualRule;
  onChange: (tree: VisualRule) => void;
  label?: string;
  modalTitle?: string | (() => string);
  openTestID: string;
  boxTestID?: string;
  previewTestID?: string;
  clearTestID?: string;
  modalTestID?: string;
  showClear?: boolean;
}) {
  const open = signal(false);
  const draft = signal<VisualRule>(visualGroup());
  const label = opts.label ?? "规则内容";
  const modalTestID = opts.modalTestID ?? "advanced-rule-editor";
  const count = () => visualRuleCount(opts.tree());
  const preview = () => JSON.stringify(visualToLogical(opts.tree()), null, 2);
  const openEditor = () => {
    draft.set(cloneVisualTree(opts.tree()));
    open.set(true);
  };
  const modalTitle = () => (typeof opts.modalTitle === "function" ? opts.modalTitle() : opts.modalTitle ?? "规则编辑器");
  const field = (
    <View class="gap-1.5">
      <View class="flex-row items-center justify-between gap-2">
        <Text class="text-[12px] font-medium text-[#374254] dark:text-[#b9c3d2]">{label}</Text>
        <View class="flex-row items-center gap-2">
          {opts.showClear !== false && count() > 0 ? (
            <Btn testID={opts.clearTestID} text="清空规则" size="sm" variant="secondary" onPress={() => opts.onChange(visualGroup())} />
          ) : null}
          <Btn testID={opts.openTestID} text="打开规则编辑器" icon="sliders-horizontal" size="sm" variant="secondary" onPress={openEditor} />
        </View>
      </View>
      <View
        testID={opts.boxTestID}
        class="rounded-[8px] border border-[#d9dde5] bg-[#f7f8fa] p-3 dark:border-[rgba(255,255,255,0.08)] dark:bg-[#10141a]"
        style={{ minHeight: 64 }}
      >
        <If
          when={count() > 0}
          else={<Text class="text-[11px] text-[#768193] dark:text-[#8d99ab]">点击打开规则编辑器，支持复杂规则逻辑</Text>}
        >
          <Text testID={opts.previewTestID} class="text-[11px] text-[#374254] dark:text-[#b9c3d2]" style={{ fontFamily: "monospace" }}>
            {preview()}
          </Text>
        </If>
      </View>
    </View>
  );
  const modal = (
    <If when={open()}>
      <RuleEditorModal
        testID={modalTestID}
        title={modalTitle()}
        tree={draft()}
        onConfirm={(tree) => opts.onChange(tree)}
        onClose={() => open.set(false)}
      />
    </If>
  );
  return { field, modal };
}

const GRID_COLUMNS = "28px 36px 56px minmax(140px, 1.6fr) minmax(90px, 0.8fr) 64px";

const FILTERS: { value: Filter; label: string }[] = [
  { value: "all", label: "全部" },
  { value: "enabled", label: "已启用" },
  { value: "disabled", label: "已禁用" },
];

const OUTBOUND_OPTIONS = [
  { value: "direct_out", label: "直连" },
  { value: "selector_out", label: "代理" },
  { value: "block_out", label: "拦截" },
];

const FINAL_OPTIONS = [
  { value: "selector_out", label: "代理", hint: "使用当前选择的代理节点" },
  { value: "direct_out", label: "直连", hint: "流量不经过代理，直接连接目标" },
  { value: "block_out", label: "拦截", hint: "阻止连接，断开流量" },
];

const INPUT_BASE =
  "rounded-[7px] border border-[#d7dbe4] bg-white text-[12.5px] text-[#161b24] dark:border-[#2c3443] dark:bg-[#11151b] dark:text-[#e8ecf3] dark:placeholder:text-[#5f6a7d] dark:focus:border-[#4a68f5]";

function tertiaryIcon(): string {
  return isDark() ? "#8d99ab" : "#7f8a9c";
}

function errorText(err: unknown): string {
  if (err instanceof Error) return err.message;
  return String(err);
}

function outboundText(outbound: string): string {
  for (const option of OUTBOUND_OPTIONS) {
    if (option.value === outbound) return option.label;
  }
  return outbound === "" ? "未设置" : outbound;
}

function outboundChipClass(value: string): string {
  if (value === "direct_out") {
    return "border-[rgba(31,169,127,0.26)] bg-[rgba(31,169,127,0.09)]";
  }
  if (value === "block_out") {
    return "border-[rgba(224,65,65,0.24)] bg-[rgba(224,65,65,0.08)]";
  }
  return "border-[#d6ddfa] bg-[#eef1fc] dark:border-[#33426e] dark:bg-[#1c2744]";
}

function outboundTextClass(value: string): string {
  if (value === "direct_out") {
    return "text-[#0d8f6c] dark:text-[#54d2ae]";
  }
  if (value === "block_out") {
    return "text-[#d03434] dark:text-[#f09d9d]";
  }
  return "text-[#3450d4] dark:text-[#aec1ff]";
}

function ruleSetChipClass(value: string): string {
  if (value.startsWith("geosite:")) {
    return "border-[rgba(31,169,127,0.24)] bg-[rgba(31,169,127,0.08)] text-[#0d8f6c] dark:text-[#54d2ae]";
  }
  if (value.startsWith("geoip:")) {
    return "border-[#d6ddfa] bg-[#eef1fc] text-[#3450d4] dark:border-[#33426e] dark:bg-[#1c2744] dark:text-[#aec1ff]";
  }
  return "border-[rgba(109,90,205,0.24)] bg-[rgba(109,90,205,0.08)] text-[#5b48b8] dark:text-[#b9abf0]";
}

function titleClass(enabled: boolean): string {
  return enabled
    ? "text-[#161b24] dark:text-[#e8ecf3]"
    : "text-[#3d4759] dark:text-[#b9c3d2]";
}

function rowIconBoxClass(raw: boolean): string {
  if (raw) {
    return "border-[#e2e5ec] bg-[#f1f2f5] dark:border-[#2c3443] dark:bg-[#1c222e]";
  }
  return "border-[#e3e7f4] bg-[#f2f4fb] dark:border-[#2c3550] dark:bg-[#1c2436]";
}

function Btn(props: {
  text: string;
  onPress: () => void;
  testID?: string;
  label?: string;
  disabled?: boolean;
  variant?: "primary" | "secondary" | "ghost" | "danger";
  size?: "sm" | "md" | "toolbar" | "import";
  icon?: string;
  className?: string;
}) {
  return (
    <UiBtn
      text={props.text}
      onPress={props.onPress}
      testID={props.testID}
      accessibilityLabel={props.label ?? props.text}
      disabled={props.disabled}
      variant={props.variant ?? "secondary"}
      size={props.size === "sm" ? "sm" : "md"}
      icon={props.icon}
      class={props.className}
    />
  );
}

function Modal(props: {
  title: string;
  testID: string;
  onClose: () => void;
  width?: number;
  footer?: any;
  children?: any;
}) {
  return (
    <SharedModal title={props.title} testID={props.testID} onClose={props.onClose} width={props.width ?? 560} footer={props.footer}>
      {props.children}
    </SharedModal>
  );
}

function ConfirmDialog(props: {
  title: string;
  message: string;
  testID: string;
  onCancel: () => void;
  onConfirm: () => void;
}) {
  return <SharedConfirmDialog title={props.title} message={props.message} testID={props.testID} onCancel={props.onCancel} onConfirm={props.onConfirm} />;
}

function SectionTitle(props: { title: string; color?: string }) {
  return (
    <View class="flex-row items-center gap-2">
      <Text class="text-[12px] font-semibold tracking-[0.01em] text-[#4f5a6d] dark:text-[#9aa6b8]">{props.title}</Text>
    </View>
  );
}

function InfoCard(props: { label: string; children?: any }) {
  return (
    <View class="gap-1 rounded-[8px] border border-[#e6e8ee] bg-[#f8f9fb] p-3 dark:border-[#232a36] dark:bg-[#141922]">
      <Text class="text-[10.5px] text-[#7c8799] dark:text-[#8d99ab]">{props.label}</Text>
      {props.children}
    </View>
  );
}

export function PoliciesPage() {
  const templateSource = (() => {
    try {
      return JSON.parse(templateList()) as Template[];
    } catch {
      return [] as Template[];
    }
  })();

  const revision = signal(0);
  const query = signal("");
  const filter = signal<Filter>("all");
  const editor = signal<Draft | null>(null);
  const visualTree = signal<VisualRule>(visualGroup());
  let currentVisualTree: VisualRule = visualGroup();
  const editorOutboundOpen = signal(false);
  let editorOutboundAnchor: any = null;
  const detailId = signal("");
  const deleteIds = signal<string[]>([]);
  const deleteBatch = signal(false);
  const importOpen = signal(false);
  const pendingTemplate = signal("");
  const rulePickerOpen = signal(false);
  const rulePickerGroups = signal<RuleSetGroupData[]>([]);
  const finalOpen = signal(false);
  const finalPick = signal("selector_out");
  const finalPickOpen = signal(false);
  let finalPickAnchor: any = null;
  const toast = signal("");
  const actionMenuId = signal("");
  const menuAnchor = signal<any>(null);
  const menuAnchors: Record<string, any> = {};
  const toggleActionMenu = (id: string, anchorKey: string) => {
    if (actionMenuId() === id) {
      actionMenuId.set("");
      return;
    }
    menuAnchor.set(menuAnchors[anchorKey]);
    actionMenuId.set(id);
  };
  const draggingId = signal("");
  const dragTargetId = signal("");
  const dragResponder = PanResponder.create({
    onMoveShouldSetPanResponder: () => true,
    onPanResponderGrant: () => draggingId.set(dragTargetId()),
    onPanResponderRelease: () => {
      const source = draggingId();
      const target = dragTargetId();
      if (source && target && source !== target) {
        const ids = visible().map((p) => p.id);
        const targetIndex = ids.indexOf(target);
        if (targetIndex >= 0) void run(() => movePolicy(source, JSON.stringify(ids), targetIndex));
      }
      draggingId.set("");
      dragTargetId.set("");
    },
  });

  let toastTimer: ReturnType<typeof setTimeout> | undefined;
  const notify = (message: string) => {
    toast.set(message);
    if (toastTimer !== undefined) clearTimeout(toastTimer);
    toastTimer = setTimeout(() => toast.set(""), 2600);
  };

  const bump = () => revision.update((n) => n + 1);

  const data = computed<Snapshot>(() => {
    revision();
    return JSON.parse(snapshot()) as Snapshot;
  });

  const visible = computed<Policy[]>(() => {
    const q = query().trim().toLowerCase();
    const f = filter();
    return data().policies.filter((p) => {
      if (f === "enabled" && !p.enabled) return false;
      if (f === "disabled" && p.enabled) return false;
      if (q === "") return true;
      const haystack = [p.name, p.outboundValue, p.outboundLabel, ...(p.ruleSets ?? [])]
        .join(" ")
        .toLowerCase();
      return haystack.includes(q);
    });
  });

  const detailPolicy = computed<Policy | undefined>(() => {
    const id = detailId();
    if (id === "") return undefined;
    return data().policies.find((p) => p.id === id);
  });

  const deleteTitle = computed<string>(() => {
    const ids = deleteIds();
    if (!deleteBatch() && ids.length === 1) return "确认删除";
    return "确认批量删除";
  });

  const deleteMessage = computed<string>(() => {
    const ids = deleteIds();
    if (!deleteBatch() && ids.length === 1) {
      const target = data().policies.find((p) => p.id === ids[0]);
      if (target) return `确定要删除策略「${target.name}」吗？`;
    }
    return `确定要删除选中的 ${ids.length} 条策略吗？`;
  });

  const run = async (fn: () => unknown, success?: string): Promise<boolean> => {
    try {
      await fn();
      if (success) notify(success);
      bump();
      return true;
    } catch (err) {
      notify(errorText(err));
      return false;
    }
  };

  const toggleOne = (id: string) => {
    void run(() => togglePolicy(id));
  };

  const askDelete = (ids: string[], batch = false) => {
    if (ids.length === 0) return;
    deleteIds.set([...ids]);
    deleteBatch.set(batch);
  };

  const closeDelete = () => {
    deleteIds.set([]);
    deleteBatch.set(false);
  };

  const confirmDelete = () => {
    const ids = deleteIds();
    if (ids.length === 0) return;
    void (async () => {
      if (await run(() => removePolicies(JSON.stringify(ids)), "策略已删除")) {
        closeDelete();
      }
    })();
  };

  const move = (id: string, target: number) => {
    const ids = visible().map((p) => p.id);
    const from = ids.indexOf(id);
    if (from < 0 || target < 0 || target >= ids.length || from === target) return;
    void run(() => movePolicy(id, JSON.stringify(ids), target));
  };

  const openCreate = () => {
    editorOutboundOpen.set(false);
    rulePickerOpen.set(false);
    editor.set({
      id: "",
      isNew: true,
      kind: "default",
      name: "",
      outbound: "selector_out",
      rules: "",
      logical: "",
      raw: "{}",
      error: "",
    });
    currentVisualTree = visualGroup();
    visualTree.set(currentVisualTree);
  };

  const openEdit = (p: Policy) => {
    editorOutboundOpen.set(false);
    rulePickerOpen.set(false);
    editor.set({
      id: p.id,
      isNew: false,
      kind: p.isRaw ? "raw" : "default",
      name: p.name,
      outbound: p.outbound === "" ? "direct_out" : p.outbound,
      rules: (p.ruleSets ?? []).join("\n"),
      logical: p.logicalEditorText,
      raw: p.rawText,
      error: "",
    });
    currentVisualTree = logicalToVisual(p.logicalEditorText);
    visualTree.set(currentVisualTree);
  };

  const openRulePicker = () => {
    rulePickerOpen.set(true);
    void (async () => {
      try {
        rulePickerGroups.set(JSON.parse(await fetchRuleSetGroups()) as RuleSetGroupData[]);
      } catch {
        rulePickerGroups.set([]);
      }
    })();
  };

  const patchEditor = (patch: Partial<Draft>) => {
    editor.update((draft) => (draft ? { ...draft, ...patch } : draft));
  };

  const submitEditor = async () => {
    const draft = editor();
    if (!draft) return;
    const logical = draft.kind === "default" ? JSON.stringify(visualToLogical(currentVisualTree)) : draft.logical;
    try {
      await savePolicy(
        JSON.stringify({
          id: draft.id,
          kind: draft.kind,
          name: draft.name,
          outbound: draft.outbound,
          rules: draft.rules,
          logical,
          raw: draft.raw,
        }),
      );
      editor.set(null);
      notify(draft.isNew ? "策略已添加" : "策略已更新");
      bump();
    } catch (err) {
      patchEditor({ error: errorText(err) });
    }
  };

  const copyRaw = async (text: string) => {
    try {
      await Clipboard.writeText(text);
      notify("原始规则已复制到剪贴板");
    } catch (err) {
      notify("复制失败: " + errorText(err));
    }
  };

  const importTemplate = async (name: string) => {
    try {
      const result = JSON.parse(await applyTemplate(name)) as { policies?: number; added?: number; updated?: number };
      importOpen.set(false);
      pendingTemplate.set("");
      const parts = [`成功导入 ${result.policies ?? 0} 条策略`];
      if ((result.added ?? 0) > 0) parts.push(`新增 ${result.added} 个规则集`);
      if ((result.updated ?? 0) > 0) parts.push(`更新 ${result.updated} 个规则集`);
      notify(parts.join("，"));
      bump();
    } catch (err) {
      notify(errorText(err));
    }
  };
  const requestTemplate = (name: string) => {
    if (data().total > 0) {
      pendingTemplate.set(name);
      return;
    }
    void importTemplate(name);
  };

  const openFinal = () => {
    finalPick.set(data().finalOutbound);
    finalPickOpen.set(false);
    finalOpen.set(true);
  };

  const saveFinal = async () => {
    const value = finalPick();
    if (await run(() => setFinalOutbound(value), "未匹配时出站已切换为：" + outboundText(value))) {
      finalOpen.set(false);
    }
  };

  const clearFilters = () => {
    query.set("");
    filter.set("all");
  };

  const countFor = (value: Filter): number => {
    if (value === "enabled") return data().enabled;
    if (value === "disabled") return data().disabled;
    return data().total;
  };

  const searchIconColor = isDark() ? "#8d99ab" : "#7f8a9c";
  const advancedRule = createAdvancedRuleField({
    tree: () => visualTree(),
    onChange: (tree) => {
      currentVisualTree = tree;
      visualTree.set(tree);
    },
    label: "高级规则",
    openTestID: "editor-open-rule-editor",
    boxTestID: "editor-rule-box",
    previewTestID: "editor-logical",
    clearTestID: "editor-clear-rules",
    modalTestID: "policy-rule-editor",
    modalTitle: "规则编辑器",
  });

  return (
    <View class={PAGE_BG}>
      <PageHeader title="策略" />

      <View class="flex-1 px-7 pb-8" style={{ minHeight: 0 }}>
        <View class="flex-1" style={{ minHeight: 0 }}>
          {/* Final outbound bar */}
          <View
            testID="open-final"
            role="button"
            accessibilityLabel="未匹配时的出站"
            onPress={openFinal}
            class="mb-2.5 flex-row items-center gap-3 rounded-[9px] border border-[#e2e5ec] bg-white px-3.5 py-2 hover:border-[#c6d0f0] dark:border-[#262d3a] dark:bg-[#161b24] dark:hover:border-[#34436e]"
          >
            <View class="size-[28px] flex-row items-center justify-center rounded-[7px] border border-[#e3e7f4] bg-[#f2f4fb] dark:border-[#2c3550] dark:bg-[#1c2436]">
              <Icon name="lightbulb" size={14} color={isDark() ? "#aec1ff" : "#3450d4"} />
            </View>
            <View class="flex-1 gap-[1px]">
              <Text class="text-[12.5px] font-medium leading-tight text-[#161b24] dark:text-[#e8ecf3]">
                未匹配时的出站
              </Text>
              <Text class="text-[11px] leading-tight text-[#646f82] dark:text-[#8d99ab]">
                无规则命中时使用的默认出口
              </Text>
            </View>
            <View class="rounded-[5px] border border-[#d6ddfa] bg-[#eef1fc] px-2 py-0.5 dark:border-[#33426e] dark:bg-[#1c2744]">
              <Text testID="final-label" class="text-[11px] font-medium text-[#3450d4] dark:text-[#aec1ff]">
                {data().finalLabel}
              </Text>
            </View>
            <Icon name="chevron-right" size={15} color={tertiaryIcon()} />
          </View>

          {/* Toolbar */}
          <View class="mb-2.5 flex-row items-center justify-between gap-3 rounded-[9px] border border-[#e2e5ec] bg-white px-3 py-2 dark:border-[#262d3a] dark:bg-[#161b24]">
            <View class="flex-1 flex-row items-center gap-2" style={{ minWidth: 0 }}>
              <View class="relative" style={{ width: 240, height: 32 }}>
                <View style={{ position: "absolute", left: 9, top: 9, zIndex: 1 }}>
                  <Icon name="search" size={14} color={searchIconColor} />
                </View>
                <Input
                  testID="search"
                  accessibilityLabel="搜索策略"
                  value={query()}
                  onChange={({ value }) => query.set(value)}
                  placeholder="搜索策略、规则集、域名..."
                  class="h-[32px] w-full rounded-[7px] border border-[#d7dbe4] bg-white pl-8 pr-[30px] text-[12px] text-[#161b24] placeholder:text-[#8b96a8] focus:border-[#7f97f2] dark:border-[#2c3443] dark:bg-[#11151b] dark:text-[#e8ecf3] dark:placeholder:text-[#5f6a7d] dark:focus:border-[#4a68f5]"
                />
                <If when={query() !== ""}>
                  <View
                    testID="clear-search"
                    role="button"
                    accessibilityLabel="清空搜索"
                    onPress={() => query.set("")}
                    style={{ position: "absolute", right: 4, top: 4 }}
                    class="size-6 flex-row items-center justify-center rounded-[6px] hover:bg-[#f1f2f5] dark:hover:bg-[rgba(255,255,255,0.08)]"
                  >
                    <Icon name="x" size={12} color={searchIconColor} />
                  </View>
                </If>
              </View>

              <View
                class="flex-row items-center gap-[2px] rounded-[8px] bg-[#e9ebf0] p-[2px] dark:bg-[#141922]"
                role="tablist"
                accessibilityLabel="启用状态"
              >
                <Each of={FILTERS} key={(f) => f.value}>
                  {(f) => (
                    <View
                      testID={`filter-${f().value}`}
                      role="tab"
                      accessibilityLabel={f().label}
                      onPress={() => filter.set(f().value)}
                      class="h-[26px] flex-row items-center gap-[5px] rounded-[6px] border border-transparent px-2.5"
                      classList={{
                        "border-[#e1e4ea] bg-white dark:border-[#333d50] dark:bg-[#232b3a]":
                          filter() === f().value,
                      }}
                    >
                      <Text
                        class="text-[11.5px] font-medium"
                        classList={{
                          "text-[#161b24] dark:text-[#e8ecf3]": filter() === f().value,
                          "text-[#4f5a6d] dark:text-[#9aa6b8]": filter() !== f().value,
                        }}
                      >
                        {f().label}
                      </Text>
                      <Text
                        testID={`count-${f().value}`}
                        class="font-mono text-[10px] font-semibold"
                        classList={{
                          "text-[#3450d4] dark:text-[#aec1ff]": filter() === f().value,
                          "text-[#7c8799] dark:text-[#7c8799]": filter() !== f().value,
                        }}
                      >
                        {countFor(f().value)}
                      </Text>
                    </View>
                  )}
                </Each>
              </View>
            </View>

            <View class="flex-row items-center gap-2">
              <Btn text="导入" icon="download" size="import" testID="open-import" onPress={() => importOpen.set(true)} />
              <Btn text="添加" icon="plus" size="toolbar" variant="primary" testID="open-create" onPress={openCreate} />
            </View>
          </View>

          {/* Empty page */}
          <If when={data().total === 0}>
            <View class="mt-2.5 min-h-[240px] flex-1 items-center justify-center gap-1.5 rounded-[12px] border border-[#e6e8ee] bg-white/60 px-6 py-9 dark:border-[#242b38] dark:bg-[#141922]/50">
              <View class="mb-2 size-[46px] flex-row items-center justify-center rounded-[12px] border border-[#e3e7f4] bg-[#f3f5fb] dark:border-[#2b3446] dark:bg-[#1b2231]">
                <Icon name="sparkles" size={20} color={isDark() ? "#8fa3d6" : "#586fbb"} />
              </View>
              <Text class="text-[14px] font-semibold text-[#161b24] dark:text-[#e8ecf3]">暂无策略</Text>
              <Text class="max-w-[440px] text-center text-[12px] leading-relaxed text-[#636e81] dark:text-[#8d99ab]">
                策略用于定义流量分流规则。添加策略以配置分流规则，或从预设模板导入快速开始。
              </Text>
              <View class="mt-3.5 flex-row flex-wrap items-center justify-center gap-2">
                <Btn text="从预设导入" icon="download" testID="empty-import" onPress={() => importOpen.set(true)} />
                <Btn text="新建策略" icon="plus" variant="primary" testID="empty-create" label="空状态新建" onPress={openCreate} />
              </View>
            </View>
          </If>

          <If when={data().total > 0}>
            <View class="flex-1" style={{ minHeight: 0 }}>
              {/* Column headers */}
              <View
                class="items-center border-b border-[#e2e5ec] bg-[#f8f9fb] px-3.5 dark:border-[rgba(255,255,255,0.06)] dark:bg-[#141922]"
                style={{ display: "grid", gridTemplateColumns: GRID_COLUMNS, columnGap: 12, minHeight: 34 }}
              >
                <View />
                <View class="flex-row items-center justify-center">
                  <Text class="text-[11px] font-semibold text-[#646f82] dark:text-[#8d99ab]">#</Text>
                </View>
                <View class="flex-row items-center justify-center">
                  <Text class="text-[11px] font-semibold text-[#646f82] dark:text-[#8d99ab]">启用</Text>
                </View>
                <View class="flex-row items-center">
                  <Text class="text-[11px] font-semibold text-[#646f82] dark:text-[#8d99ab]">策略名称</Text>
                </View>
                <View class="flex-row items-center justify-center">
                  <Text class="text-[11px] font-semibold text-[#646f82] dark:text-[#8d99ab]">出站</Text>
                </View>
                <View class="flex-row items-center justify-end">
                  <Text class="text-[11px] font-semibold text-[#646f82] dark:text-[#8d99ab]">操作</Text>
                </View>
              </View>

              {/* No match */}
              <If when={visible().length === 0}>
                <View class="min-h-[180px] flex-1 items-center justify-center gap-2 px-4 py-8">
                  <Icon name="search-x" size={20} color={searchIconColor} />
                  <Text class="text-[12px] text-[#4f5a6d] dark:text-[#8d99ab]">没有匹配的策略</Text>
                  <View
                    testID="clear-filters"
                    role="button"
                    accessibilityLabel="重置筛选"
                    onPress={clearFilters}
                    class="mt-[2px] h-7 flex-row items-center justify-center rounded-[8px] border border-[rgba(63,95,240,0.22)] bg-[rgba(63,95,240,0.10)] px-3"
                  >
                    <Text class="text-[11px] font-semibold text-[#3450d4] dark:text-[#aec1ff]">重置筛选</Text>
                  </View>
                </View>
              </If>

              {/* Rows */}
              <If when={visible().length > 0}>
                <Scroll testID="policy-list" class="flex-1" style={{ minHeight: 0 }}>
                  <View class="gap-2 px-[2px] pt-2 pb-1.5">
                    <Each of={visible()} key={(p) => p.id}>
                      {(p, index) => (
                        <View
                          testID={`policy-${p().id}`}
                          {...(draggingId() === p().id ? dragResponder.panHandlers : {})}
                          onTouchStart={() => dragTargetId.set(p().id)}
                          onTouchEnd={() => { if (draggingId() === "") dragTargetId.set(""); }}
                          onMouseEnter={() => { if (draggingId() !== "") dragTargetId.set(p().id); }}
                          class={`group relative items-center border border-[#e2e5ec] bg-white px-3.5 py-[10px] hover:border-[#c6d0f0] hover:bg-[#f8f9fd] dark:border-[#242b38] dark:bg-[#161b24] dark:hover:border-[#34436e] dark:hover:bg-[#1a212e] ${draggingId() === p().id ? "opacity-70" : ""}`}
                          style={{
                            display: "grid",
                            gridTemplateColumns: GRID_COLUMNS,
                            columnGap: 12,
                            borderRadius: 10,
                          }}
                        >
                          <View class="absolute left-0 top-[16px] h-[20px] w-[2.5px] rounded-r-full bg-[#3f5ff0] opacity-0 group-hover:opacity-100 dark:bg-[#88a2ff]" />

                          {/* Reorder handle */}
                          <View class="relative flex-row items-center justify-center">
                            <View testID={`reorder-menu-${p().id}`} class="relative" ref={(r) => { menuAnchors[`order:${p().id}`] = r; }}>
                              <View testID={`handle-${p().id}`} role="button" accessibilityLabel={`排序 ${p().name}`} onPress={() => toggleActionMenu(`order:${p().id}`, `order:${p().id}`)} class="size-7 flex-row items-center justify-center rounded-[8px] hover:bg-[#f1f2f5] dark:hover:bg-[rgba(63,95,240,0.12)]"><Icon name="grip-vertical" size={14} color={searchIconColor} /></View>
                              <If when={actionMenuId() === `order:${p().id}`}>
                                <Overlay anchor={menuAnchor()} placement="bottom" align="start" offset={4} margin={8} onPressOutside={() => actionMenuId.set("")} onCancel={() => actionMenuId.set("")} class="w-28 gap-1 rounded-[8px] border border-[#d9dde5] bg-white p-1.5 shadow-[0_10px_24px_rgba(16,24,40,0.14)] dark:border-[rgba(255,255,255,0.08)] dark:bg-[#1c222e]">
                                  <View testID={`up-${p().id}`} role="button" disabled={index() === 0} onPress={() => { actionMenuId.set(""); move(p().id, index() - 1); }} class="rounded-[8px] px-3 py-2"><Text class="text-[12px] text-[#161b24] dark:text-[#e8ecf3]">上移</Text></View>
                                  <View testID={`down-${p().id}`} role="button" disabled={index() === visible().length - 1} onPress={() => { actionMenuId.set(""); move(p().id, index() + 1); }} class="rounded-[8px] px-3 py-2"><Text class="text-[12px] text-[#161b24] dark:text-[#e8ecf3]">下移</Text></View>
                                  <View testID={`top-${p().id}`} role="button" onPress={() => { actionMenuId.set(""); move(p().id, 0); }} class="rounded-[8px] px-3 py-2"><Text class="text-[12px] text-[#161b24] dark:text-[#e8ecf3]">置顶</Text></View>
                                  <View testID={`bottom-${p().id}`} role="button" onPress={() => { actionMenuId.set(""); move(p().id, visible().length - 1); }} class="rounded-[8px] px-3 py-2"><Text class="text-[12px] text-[#161b24] dark:text-[#e8ecf3]">置底</Text></View>
                                </Overlay>
                              </If>
                            </View>
                          </View>

                          {/* Index */}
                          <View class="flex-row items-center justify-center">
                            <View class="h-[20px] min-w-[20px] flex-row items-center justify-center rounded-[5px] bg-[#f1f2f5] px-1 dark:bg-[#1c222e]">
                              <Text class="font-mono text-[10.5px] font-medium text-[#646f82] dark:text-[#8d99ab]">
                                {index() + 1}
                              </Text>
                            </View>
                          </View>

                          {/* Enabled switch */}
                          <View class="flex-row items-center justify-center">
                            <View
                              testID={`toggle-${p().id}`}
                              role="switch"
                              accessibilityLabel={`启用 ${p().name}`}
                              accessibilityState={{ checked: p().enabled }}
                              onPress={() => toggleOne(p().id)}
                              class="h-[18px] w-[32px] flex-row items-center rounded-full border px-[2px]"
                              classList={{
                                "justify-end border-[#3f5ff0] bg-[#3f5ff0] dark:border-[#4a68f5] dark:bg-[#4a68f5]":
                                  p().enabled,
                                "justify-start border-[#d5dae3] bg-[#e6e8ee] dark:border-[#333c4d] dark:bg-[#2a3241]": !p().enabled,
                              }}
                            >
                              <View style={{ width: 12, height: 12 }} class="rounded-full bg-white shadow-[0_1px_2px_rgba(16,24,40,0.24)]" />
                            </View>
                          </View>

                          {/* Name cell */}
                          <View class="flex-row items-center gap-[10px]" style={{ minWidth: 0 }}>
                            <View
                              class={`h-[28px] w-[28px] flex-row items-center justify-center rounded-[7px] border ${rowIconBoxClass(p().isRaw)}`}
                            >
                              <Icon
                                name={p().isRaw ? "code" : "sliders-horizontal"}
                                size={14}
                                color={
                                  p().isRaw
                                    ? isDark()
                                      ? "#8d99ab"
                                      : "#4f5a6d"
                                    : isDark()
                                      ? "#a7bcff"
                                      : "#3450d4"
                                }
                              />
                            </View>
                            <View class="flex-1 gap-[2px]" style={{ minWidth: 0 }}>
                              <Text
                                testID={`name-${p().id}`}
                                class={`text-[12.5px] font-medium ${titleClass(p().enabled)}`}
                                style={{ numberOfLines: 1 }}
                              >
                                {p().name}
                              </Text>
                              <Text
                                class="text-[11px] text-[#6b7688] dark:text-[rgba(185,195,210,0.78)]"
                                style={{ numberOfLines: 1 }}
                              >
                                {p().subtitle}
                              </Text>
                            </View>
                          </View>

                          {/* Outbound chip */}
                          <View class="flex-row items-center justify-center" classList={{ "opacity-60": !p().enabled }}>
                            <If when={p().outboundValue !== ""}>
                              <View
                                class={`rounded-[5px] border px-1.5 py-[1px] ${outboundChipClass(p().outboundValue)}`}
                              >
                                <Text class={`text-[10.5px] font-medium ${outboundTextClass(p().outboundValue)}`}>
                                  {p().outboundLabel}
                                </Text>
                              </View>
                            </If>
                          </View>

                          {/* Actions */}
                          <View class="relative flex-row items-center justify-end gap-1">
                            <View
                              testID={`edit-${p().id}`}
                              role="button"
                              accessibilityLabel={`编辑 ${p().name}`}
                              onPress={() => { actionMenuId.set(""); openEdit(p()); }}
                              class="size-7 flex-row items-center justify-center rounded-[8px] hover:bg-[rgba(63,95,240,0.10)] dark:hover:bg-[rgba(140,165,255,0.16)]"
                            >
                              <Icon name="pencil" size={13} color={searchIconColor} />
                            </View>
                            <View
                              testID={`more-menu-${p().id}`}
                              class="relative"
                              ref={(r) => { menuAnchors[p().id] = r; }}
                            >
                              <View
                                testID={`more-${p().id}`}
                                role="button"
                                accessibilityLabel={`更多 ${p().name}`}
                                onPress={() => toggleActionMenu(p().id, p().id)}
                                class="size-7 flex-row items-center justify-center rounded-[8px] hover:bg-[rgba(63,95,240,0.10)] dark:hover:bg-[rgba(140,165,255,0.16)]"
                              >
                                <Icon name="ellipsis-vertical" size={14} color={searchIconColor} />
                              </View>
                              <If when={actionMenuId() === p().id}>
                                <Overlay anchor={menuAnchor()} placement="bottom" align="end" offset={4} margin={8} onPressOutside={() => actionMenuId.set("")} onCancel={() => actionMenuId.set("")} class="w-32 gap-1 rounded-[8px] border border-[#d9dde5] bg-white p-1.5 shadow-[0_10px_24px_rgba(16,24,40,0.14)] dark:border-[rgba(255,255,255,0.08)] dark:bg-[#1c222e]">
                                  <View testID={`detail-${p().id}`} role="button" onPress={() => { actionMenuId.set(""); detailId.set(p().id); }} class="flex-row items-center gap-2 rounded-[8px] px-3 py-2 hover:bg-[#f1f2f5] dark:hover:bg-[rgba(63,95,240,0.12)]"><Icon name="eye" size={14} color={searchIconColor} /><Text class="text-[12px] text-[#161b24] dark:text-[#e8ecf3]">查看详情</Text></View>
                                  <View testID={`delete-${p().id}`} role="button" onPress={() => { actionMenuId.set(""); askDelete([p().id]); }} class="flex-row items-center gap-2 rounded-[8px] px-3 py-2 hover:bg-red-50 dark:hover:bg-red-950"><Icon name="trash" size={14} color={isDark() ? "#f09d9d" : "#e04141"} /><Text class="text-[12px] text-[#e04141] dark:text-[#f09d9d]">删除</Text></View>
                                </Overlay>
                              </If>
                            </View>
                          </View>
                        </View>
                      )}
                    </Each>
                  </View>
                </Scroll>
              </If>
            </View>
          </If>
        </View>
      </View>

      {/* Toast */}
      <View
        style={{
          position: "absolute",
          bottom: 24,
          left: 0,
          right: 0,
          alignItems: "center",
          pointerEvents: "none",
        }}
      >
        <If when={toast() !== ""}>
          <View
            testID="toast"
            class="rounded-lg bg-[#161b24] px-4 py-2 shadow-[0_12px_30px_rgba(16,24,40,0.24)] dark:bg-[#e8ecf3]"
          >
            <Text testID="toast-text" class="text-[13px] text-white dark:text-[#161b24]">
              {toast()}
            </Text>
          </View>
        </If>
      </View>

      {/* Editor modal */}
      <If when={editor()}>
        {(d) => (
          <Modal
            title={d().isNew ? "添加策略" : "编辑策略"}
            testID="editor-modal"
            width={672}
            onClose={() => editor.set(null)}
            footer={
              <View class="flex-row items-center justify-end gap-2">
                <Btn text="取消" testID="editor-cancel" variant="ghost" onPress={() => editor.set(null)} />
                <Btn
                  text="保存"
                  testID="editor-save"
                  variant="primary"
                  disabled={d().name.trim() === ""}
                  onPress={() => { void submitEditor(); }}
                />
              </View>
            }
          >
            {/* Policy type */}
            <View class="gap-[6px]">
              <Text class="pl-1 text-[12px] font-medium text-[#3d4759] dark:text-[#b9c3d2]">策略类型</Text>
              <View class="flex-row gap-2">
                <View
                  testID="kind-default"
                  role="tab"
                  accessibilityLabel="标准"
                  onPress={() => patchEditor({ kind: "default", error: "" })}
                  class="flex-row items-center gap-[6px] rounded-[6px] border px-3 py-1.5"
                  classList={{
                    "border-[rgba(63,95,240,0.28)] bg-[rgba(63,95,240,0.10)] dark:border-[rgba(63,95,240,0.35)] dark:bg-[rgba(63,95,240,0.15)]":
                      d().kind === "default",
                    "border-[#d9dde5] bg-white hover:bg-[#f4f5f8] dark:border-[rgba(255,255,255,0.08)] dark:bg-[#161b24] dark:hover:bg-[rgba(63,95,240,0.12)]":
                      d().kind !== "default",
                  }}
                >
                  <Icon name="settings-2" size={14} color={d().kind === "default" ? accent() : tertiaryIcon()} />
                  <Text
                    class="text-[12px] font-medium"
                    classList={{
                      "text-[#161b24] dark:text-[#e8ecf3]": d().kind === "default",
                      "text-[#3d4759] dark:text-[#b9c3d2]": d().kind !== "default",
                    }}
                  >
                    标准
                  </Text>
                  <Text class="text-[11px] text-[#6b7688] dark:text-[rgba(185,195,210,0.78)]">
                    可视化配置
                  </Text>
                </View>
                <View
                  testID="kind-raw"
                  role="tab"
                  accessibilityLabel="原始"
                  onPress={() => patchEditor({ kind: "raw", error: "" })}
                  class="flex-row items-center gap-[6px] rounded-[6px] border px-3 py-1.5"
                  classList={{
                    "border-[rgba(63,95,240,0.28)] bg-[rgba(63,95,240,0.10)] dark:border-[rgba(63,95,240,0.35)] dark:bg-[rgba(63,95,240,0.15)]":
                      d().kind === "raw",
                    "border-[#d9dde5] bg-white hover:bg-[#f4f5f8] dark:border-[rgba(255,255,255,0.08)] dark:bg-[#161b24] dark:hover:bg-[rgba(63,95,240,0.12)]":
                      d().kind !== "raw",
                  }}
                >
                  <Icon name="code" size={14} color={d().kind === "raw" ? accent() : tertiaryIcon()} />
                  <Text
                    class="text-[12px] font-medium"
                    classList={{
                      "text-[#161b24] dark:text-[#e8ecf3]": d().kind === "raw",
                      "text-[#3d4759] dark:text-[#b9c3d2]": d().kind !== "raw",
                    }}
                  >
                    原始
                  </Text>
                  <Text class="text-[11px] text-[#6b7688] dark:text-[rgba(185,195,210,0.78)]">
                    JSON格式
                  </Text>
                </View>
              </View>
            </View>

            {/* Name */}
            <View class="gap-[6px]">
              <Text class="pl-1 text-[12px] font-medium text-[#3d4759] dark:text-[#b9c3d2]">策略名称</Text>
              <Input
                testID="editor-name"
                accessibilityLabel="策略名称"
                value={d().name}
                onChange={({ value }) => patchEditor({ name: value, error: "" })}
                placeholder="例如：🌍 国外穿墙"
                class={`h-[38px] w-full px-[14px] ${INPUT_BASE}`}
              />
            </View>

            <If when={d().kind === "raw"}>
              <View class="gap-[6px]">
                <Input
                  testID="editor-raw"
                  accessibilityLabel="原始规则 JSON"
                  multiline
                  value={d().raw}
                  onChange={({ value }) => patchEditor({ raw: value, error: "" })}
                  placeholder={'{\n  "domain": ["example.com"],\n  "domain_suffix": [".google.com"],\n  "ip_cidr": ["192.168.1.0/24"]\n}'}
                  class={`w-full px-[14px] py-3 ${INPUT_BASE}`}
                  style={{ minHeight: 220, fontFamily: "monospace" }}
                />
                <Text class="pl-1 text-[11px] text-[#6b7688] dark:text-[rgba(185,195,210,0.78)]">
                  输入 sing-box 路由规则 JSON 格式
                </Text>
              </View>
            </If>

            <If when={d().kind === "default"}>
              {/* Outbound selector */}
              <View class="gap-[6px]">
                <Text class="pl-1 text-[12px] font-medium text-[#3d4759] dark:text-[#b9c3d2]">出站</Text>
                <View class="relative" ref={(r) => { editorOutboundAnchor = r; }}>
                  <View
                    testID="editor-outbound-trigger"
                    role="button"
                    accessibilityLabel="选择出站"
                    onPress={() => editorOutboundOpen.set(!editorOutboundOpen())}
                    class="relative min-h-[36px] flex-row items-center rounded-[8px] border border-[#d9dde5] bg-white px-3 py-2 pr-8 dark:border-[rgba(255,255,255,0.08)] dark:bg-[#161b24]"
                  >
                    <View class="rounded-[6px] border border-[rgba(63,95,240,0.28)] bg-[rgba(63,95,240,0.10)] px-2 py-0.5 dark:border-[rgba(63,95,240,0.35)] dark:bg-[rgba(63,95,240,0.15)]">
                      <Text class="text-[11px] text-[#161b24] dark:text-[#e8ecf3]">{outboundText(d().outbound)}</Text>
                    </View>
                    <View style={{ position: "absolute", right: 10, top: 10 }}>
                      <Icon name={editorOutboundOpen() ? "chevron-up" : "chevron-down"} size={16} color={tertiaryIcon()} />
                    </View>
                  </View>
                  <If when={editorOutboundOpen()}>
                    <Overlay
                      anchor={editorOutboundAnchor}
                      placement="bottom"
                      align="start"
                      offset={4}
                      margin={8}
                      onPressOutside={() => editorOutboundOpen.set(false)}
                      onCancel={() => editorOutboundOpen.set(false)}
                      style={{ width: 360 }}
                      class="overflow-hidden rounded-[9px] border border-[#dfe3ea] bg-white p-1.5 shadow-[0_10px_28px_rgba(16,24,40,0.14)] dark:border-[#2a3242] dark:bg-[#1c222e]"
                    >
                      <Scroll style={{ maxHeight: 240 }}>
                        <View class="gap-1">
                          <Each of={[...OUTBOUND_OPTIONS, ...(data().groups ?? []).map((value) => ({ value, label: value }))]} key={(o) => o.value}>
                            {(o) => (
                              <View
                                testID={`editor-outbound-${o().value}`}
                                role="option"
                                accessibilityLabel={o().label}
                                onPress={() => {
                                  patchEditor({ outbound: o().value });
                                  editorOutboundOpen.set(false);
                                }}
                                class="flex-row items-center gap-2 rounded-[6px] px-3 py-2 hover:bg-[#f1f2f5] dark:hover:bg-[rgba(255,255,255,0.06)]"
                              >
                                <Text class="flex-1 text-[12px] text-[#161b24] dark:text-[#e8ecf3]">{o().label}</Text>
                                <If when={d().outbound === o().value}>
                                  <Icon name="check" size={13} color={accent()} />
                                </If>
                              </View>
                            )}
                          </Each>
                        </View>
                      </Scroll>
                    </Overlay>
                  </If>
                </View>
              </View>

              {/* Rule sets */}
              <View class="gap-[6px]">
                <Text class="pl-1 text-[12px] font-medium text-[#3d4759] dark:text-[#b9c3d2]">规则集</Text>
                <Input
                  testID="editor-rules"
                  accessibilityLabel="规则集"
                  multiline
                  value={d().rules}
                  onChange={({ value }) => patchEditor({ rules: value, error: "" })}
                  placeholder={"geosite:google\ngeoip:cn\nacl:Apple"}
                  class={`w-full px-[14px] py-3 ${INPUT_BASE}`}
                  style={{ minHeight: 96, fontFamily: "monospace" }}
                />
                <View class="flex-row items-center justify-between gap-2">
                  <Text class="pl-1 text-[11px] text-[#6b7688] dark:text-[rgba(185,195,210,0.78)]">
                    每行输入一个规则集，如 geosite:google、geoip:cn、acl:Apple
                  </Text>
                  <Btn text="选择规则集" icon="list" size="sm" variant="secondary" testID="editor-rules-pick" onPress={openRulePicker} />
                </View>
              </View>

              {/* Advanced rules */}
              {advancedRule.field}
            </If>

            <If when={d().error !== ""}>
              <Text testID="editor-error" class="text-[12px] text-[#e04141] dark:text-[#f09d9d]">
                {d().error}
              </Text>
            </If>
          </Modal>
        )}
      </If>

      {/* Rule set picker modal */}
      <If when={rulePickerOpen()}>
        <RuleSetPickerModal
          testID="policy-ruleset-picker"
          title="选择规则集"
          groups={rulePickerGroups()}
          selected={((editor()?.rules ?? "").split(/[\n,]/).map((value) => value.trim()).filter(Boolean))}
          onConfirm={(ids) => {
            patchEditor({ rules: ids.join("\n"), error: "" });
            const preset = ids.filter((id) => id.includes(":"));
            if (preset.length === 0) return;
            void (async () => {
              try {
                const result = JSON.parse(await importPresetProviders(JSON.stringify(preset))) as { added?: number; updated?: number };
                const total = (result.added ?? 0) + (result.updated ?? 0);
                if (total > 0) notify(`已同步 ${total} 个预设规则集`);
              } catch (err) {
                notify(errorText(err));
              }
            })();
          }}
          onClose={() => rulePickerOpen.set(false)}
        />
      </If>

      {advancedRule.modal}

      {/* Detail modal */}
      <If when={detailPolicy()}>
        {(p) => (
          <Modal
            title="策略详情"
            testID="detail-modal"
            width={672}
            onClose={() => detailId.set("")}
            footer={
              <View class="flex-row items-center justify-end gap-2">
                <Btn text="关闭" testID="detail-close" variant="ghost" onPress={() => detailId.set("")} />
                <Btn
                  text="编辑"
                  icon="pencil"
                  testID="detail-edit"
                  label="从详情编辑"
                  variant="primary"
                  onPress={() => {
                    const target = p();
                    detailId.set("");
                    openEdit(target);
                  }}
                />
              </View>
            }
          >
            <View class="gap-3">
              <SectionTitle title="基本信息" color="bg-[#3f5ff0]" />
              <View style={{ display: "grid", gridTemplateColumns: "1fr 1fr", columnGap: 12, rowGap: 12 }}>
                <InfoCard label="策略名称">
                  <Text class="text-[13px] font-medium text-[#161b24] dark:text-[#e8ecf3]">{p().name}</Text>
                </InfoCard>
                <InfoCard label="类型">
                  <Text class="text-[13px] font-medium text-[#161b24] dark:text-[#e8ecf3]">
                    {p().isRaw ? "原始" : "标准"}
                  </Text>
                </InfoCard>
                <InfoCard label="出站">
                  <If
                    when={p().outboundValue !== ""}
                    else={
                      <Text class="text-[13px] font-medium text-[#161b24] dark:text-[#e8ecf3]">未设置</Text>
                    }
                  >
                    <View
                      class={`self-start rounded-[5px] border px-1.5 py-[1px] ${outboundChipClass(p().outboundValue)}`}
                    >
                      <Text class={`text-[10.5px] font-medium ${outboundTextClass(p().outboundValue)}`}>
                        {p().outboundLabel}
                      </Text>
                    </View>
                  </If>
                </InfoCard>
                <InfoCard label="状态">
                  <View
                    class={`self-start rounded-[5px] border px-1.5 py-[1px] ${
                      p().enabled
                        ? "border-[rgba(31,169,127,0.26)] bg-[rgba(31,169,127,0.09)]"
                        : "border-[#e2e5ec] bg-[#f4f5f7] dark:border-[#2c3443] dark:bg-[#1c222e]"
                    }`}
                  >
                    <Text
                      class={`text-[10.5px] font-medium ${
                        p().enabled ? "text-[#0d8f6c] dark:text-[#54d2ae]" : "text-[#4f5a6d] dark:text-[#b9c3d2]"
                      }`}
                    >
                      {p().enabled ? "已启用" : "已禁用"}
                    </Text>
                  </View>
                </InfoCard>
              </View>
            </View>

            <If when={p().isRaw}>
              <View class="gap-3">
                <View class="flex-row items-center justify-between">
                  <SectionTitle title="原始规则" color="bg-purple-500" />
                  <Btn
                    text="复制"
                    icon="copy"
                    size="sm"
                    variant="ghost"
                    testID="detail-copy"
                    onPress={() => copyRaw(p().rawText)}
                  />
                </View>
                <View class="rounded-[8px] border border-[#d9dde5] bg-[#f8f9fb] p-4 dark:border-[rgba(255,255,255,0.08)] dark:bg-[#19202b]">
                  <Text
                    testID="detail-raw"
                    class="text-[12px] text-[#3d4759] dark:text-[#b9c3d2]"
                    style={{ fontFamily: "monospace" }}
                  >
                    {p().rawText}
                  </Text>
                </View>
              </View>
            </If>

            <If when={!p().isRaw && (p().ruleSets ?? []).length > 0}>
              <View class="gap-3">
                <SectionTitle title={`规则集 (${(p().ruleSets ?? []).length})`} color="bg-emerald-500" />
                <View class="flex-row flex-wrap gap-1.5">
                  <Each of={p().ruleSets ?? []} key={(r) => r}>
                    {(r) => (
                      <View class={`rounded-[6px] border border-l-2 px-2 py-1 ${ruleSetChipClass(r())}`}>
                        <Text class="text-[11px]" style={{ fontFamily: "monospace" }}>
                          {r()}
                        </Text>
                      </View>
                    )}
                  </Each>
                </View>
              </View>
            </If>

            <If when={!p().isRaw}>
              <View class="gap-3">
                <SectionTitle title="规则嵌套视图" color="bg-indigo-500" />
                <View class="rounded-[8px] border border-[#d9dde5] bg-[#f8f9fb] p-4 dark:border-[rgba(255,255,255,0.08)] dark:bg-[#19202b]">
                  <Text
                    testID="detail-logical"
                    class="text-[12px] text-[#3d4759] dark:text-[#b9c3d2]"
                    style={{ fontFamily: "monospace" }}
                  >
                    {p().logicalText === "" ? "暂无高级规则" : p().logicalText}
                  </Text>
                </View>
              </View>
            </If>

            <View class="gap-3">
              <SectionTitle title="时间信息" color="bg-gray-400" />
              <View style={{ display: "grid", gridTemplateColumns: "1fr 1fr", columnGap: 12, rowGap: 12 }}>
                <InfoCard label="创建时间">
                  <Text class="text-[12px] text-[#3d4759] dark:text-[#b9c3d2]">{p().createdText}</Text>
                </InfoCard>
                <InfoCard label="更新时间">
                  <Text class="text-[12px] text-[#3d4759] dark:text-[#b9c3d2]">{p().updatedText}</Text>
                </InfoCard>
              </View>
            </View>
          </Modal>
        )}
      </If>

      {/* Delete confirmation */}
      <If when={deleteIds().length > 0}>
        <ConfirmDialog
          title={deleteTitle()}
          message={deleteMessage()}
          testID="delete-modal"
          onCancel={closeDelete}
          onConfirm={confirmDelete}
        />
      </If>

      {/* Import template */}
      <If when={importOpen()}>
        <Modal title="从预设导入策略" testID="import-modal" width={768} onClose={() => importOpen.set(false)}>
          <If when={templateSource.length === 0}>
            <Text class="py-8 text-center text-[13px] text-[#4f5a6d] dark:text-[#8d99ab]">暂无可用的预设模板</Text>
          </If>
          <If when={templateSource.length > 0}>
            <Text class="text-[13px] text-[#4f5a6d] dark:text-[#8d99ab]">选择一个预设模板，将导入全部策略：</Text>
            <View class="gap-3">
              <Each of={templateSource} key={(t) => t.name}>
                {(t, index) => (
                  <View
                    testID={`template-${index()}`}
                    role="button"
                    accessibilityLabel={t().name}
                    onPress={() => requestTemplate(t().name)}
                    class="gap-1 rounded-[9px] border border-[#d9dde5] bg-white p-4 hover:border-[rgba(63,95,240,0.28)] hover:bg-[#f1f2f5] dark:border-[rgba(255,255,255,0.08)] dark:bg-[#161b24] dark:hover:border-[rgba(140,165,255,0.32)] dark:hover:bg-[rgba(63,95,240,0.12)]"
                  >
                    <Text class="text-[14px] font-medium text-[#161b24] dark:text-[#e8ecf3]">{t().name}</Text>
                    <Text class="text-[12px] text-[#4f5a6d] dark:text-[#8d99ab]">{t().description}</Text>
                  </View>
                )}
              </Each>
            </View>
          </If>
        </Modal>
      </If>

      {/* Template import confirmation */}
      <If when={pendingTemplate() !== ""}>
        <Modal
          title="导入模板"
          testID="import-confirm-modal"
          width={420}
          onClose={() => pendingTemplate.set("")}
          footer={
            <View class="flex-row items-center justify-end gap-2">
              <Btn text="取消" testID="import-confirm-cancel" variant="ghost" onPress={() => pendingTemplate.set("")} />
              <Btn text="确定" testID="import-confirm-ok" variant="primary" onPress={() => { void importTemplate(pendingTemplate()); }} />
            </View>
          }
        >
          <Text class="text-[13px] leading-relaxed text-[#3d4759] dark:text-[#b9c3d2]">是否覆盖当前的策略？</Text>
        </Modal>
      </If>

      {/* Final outbound settings */}
      <If when={finalOpen()}>
        <Modal
          title="策略设置"
          testID="final-modal"
          width={448}
          onClose={() => finalOpen.set(false)}
          footer={
            <View class="flex-row items-center justify-end gap-2">
              <Btn text="取消" testID="final-cancel" variant="ghost" onPress={() => finalOpen.set(false)} />
              <Btn text="保存" testID="final-save" label="保存出站" variant="primary" onPress={() => { void saveFinal(); }} />
            </View>
          }
        >
          <View class="gap-1">
            <Text class="text-[14px] font-medium text-[#161b24] dark:text-[#e8ecf3]">未匹配时的出站</Text>
            <Text class="text-[12px] leading-relaxed text-[#4f5a6d] dark:text-[#8d99ab]">无规则命中时使用的默认出口</Text>
          </View>

          <View class="gap-[6px]">
            <View class="relative" ref={(r) => { finalPickAnchor = r; }}>
              <View
                testID="final-trigger"
                role="button"
                accessibilityLabel="选择未匹配出站"
                onPress={() => finalPickOpen.set(!finalPickOpen())}
                class="relative min-h-[36px] flex-row items-center rounded-[8px] border border-[#d9dde5] bg-white px-3 py-2 pr-8 dark:border-[rgba(255,255,255,0.08)] dark:bg-[#161b24]"
              >
                <View class="rounded-[6px] border border-[rgba(63,95,240,0.28)] bg-[rgba(63,95,240,0.10)] px-2 py-0.5 dark:border-[rgba(63,95,240,0.35)] dark:bg-[rgba(63,95,240,0.15)]">
                  <Text class="text-[11px] text-[#161b24] dark:text-[#e8ecf3]">{outboundText(finalPick())}</Text>
                </View>
                <View style={{ position: "absolute", right: 10, top: 10 }}>
                  <Icon name={finalPickOpen() ? "chevron-up" : "chevron-down"} size={16} color={tertiaryIcon()} />
                </View>
              </View>
              <If when={finalPickOpen()}>
                <Overlay
                  anchor={finalPickAnchor}
                  placement="bottom"
                  align="start"
                  offset={4}
                  margin={8}
                  onPressOutside={() => finalPickOpen.set(false)}
                  onCancel={() => finalPickOpen.set(false)}
                  style={{ width: 400 }}
                  class="overflow-hidden rounded-[9px] border border-[#dfe3ea] bg-white p-1.5 shadow-[0_10px_28px_rgba(16,24,40,0.14)] dark:border-[#2a3242] dark:bg-[#1c222e]"
                >
                  <Scroll style={{ maxHeight: 240 }}>
                    <View class="gap-1">
                      <Each of={[...FINAL_OPTIONS, ...(data().groups ?? []).map((value) => ({ value, label: value, hint: "使用此全局代理组" }))]} key={(o) => o.value}>
                        {(o) => (
                          <View
                            testID={`final-${o().value}`}
                            role="option"
                            accessibilityLabel={o().label}
                            onPress={() => {
                              finalPick.set(o().value);
                              finalPickOpen.set(false);
                            }}
                            class="flex-row items-center gap-3 rounded-[6px] px-3 py-2 hover:bg-[#f1f2f5] dark:hover:bg-[rgba(255,255,255,0.06)]"
                          >
                            <View class="flex-1 gap-0.5">
                              <Text class="text-[12px] font-medium text-[#161b24] dark:text-[#e8ecf3]">{o().label}</Text>
                              <Text class="text-[11px] text-[#4f5a6d] dark:text-[#8d99ab]">{o().hint}</Text>
                            </View>
                            <If when={finalPick() === o().value}>
                              <Icon name="check" size={13} color={accent()} />
                            </If>
                          </View>
                        )}
                      </Each>
                    </View>
                  </Scroll>
                </Overlay>
              </If>
            </View>
          </View>

          <View class="flex-row items-start gap-2 px-1 pt-2">
            <Icon name="circle-question-mark" size={14} color={isDark() ? "#64748b" : "#8d99ab"} />
            <Text class="flex-1 text-[11px] leading-relaxed text-[#6b7688] dark:text-[rgba(185,195,210,0.78)]">
              策略规则按顺序匹配，当所有规则都不匹配时，将使用此处设置的默认出站。
            </Text>
          </View>
        </Modal>
      </If>
    </View>
  );
}

