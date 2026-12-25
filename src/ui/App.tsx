import { Canvas, computed, effect, Image, lifecycle, mount, Scroll, setColorScheme, signal, untracked, View } from "nsgo";
import { Clipboard } from "nsgo";
import { TitleBar } from "nsgo/base";
import { Icon } from "nsgo/ui";
import roverIcon from "./sidebar-icon.png";
import { setRuntimePage, nextLiveSnapshot } from "app/rover";
import { logsSearchActive, logsPaused, connectionsPaused } from "./liveState";
import { Btn, Card, InputBox, Modal, PAGE_BG, PanelTitle, SectionHeader, SelectField, Switch, Text, Toast, isDark, mutedIcon, showToast, toastText } from "./ui";
import { WorldMap } from "./WorldMapView";

import { allSettings, pageSnapshot, pageSnapshotAsync, setSetting, saveSettings, setRunning, config, networkCheck, networkInterfaces, buildInfo, openDataDirectory, openProjectWebsite, serviceAction, systemProxy, tunMode, exportConfig, importConfig, setAutoLaunch, getAutoLaunch, registerTrayHandler, runtimeAction } from "app/rover";

export type Page = "dashboard" | "proxies" | "profiles" | "logs" | "connections" | "stats" | "policies" | "dns" | "providers" | "settings";

type ViewData = {
  running: boolean;
  port: string;
  mode: string;
  profiles: number;
  policies: number;
  dnsPolicies: number;
  providers: number;
  profileItems: Array<Record<string, any>>;
  dnsItems: Array<Record<string, any>>;
  dnsServerItems: Array<Record<string, any>>;
  providerItems: Array<Record<string, any>>;
  proxyItems: Array<Record<string, any>>;
  logItems: Array<Record<string, any>>;
  connectionItems: Array<Record<string, any>>;
  currentTraffic?: Record<string, any>;
  totalTraffic?: Record<string, any>;
  todayTraffic?: Record<string, any>;
  trafficHistory?: Array<Record<string, any>>;
  runtimeError?: string;
  pid?: number;
  startedAt?: number;
  configPath?: string;
  appVersion?: string;
  service?: Record<string, any>;
  systemProxy?: boolean;
  tunMode?: boolean;
  settings?: Record<string, string>;
  testMode?: boolean;
};

const LOG_LEVEL_OPTIONS = [
  { value: "debug", label: "debug" },
  { value: "info", label: "info" },
  { value: "warn", label: "warn" },
  { value: "error", label: "error" },
  { value: "fatal", label: "fatal" },
];

const NAV: Array<{ id: Page; label: string; icon: string }> = [
  { id: "dashboard", label: "仪表盘", icon: "activity" },
  { id: "proxies", label: "代理", icon: "globe" },
  { id: "profiles", label: "订阅", icon: "file-text" },
  { id: "logs", label: "日志", icon: "history" },
  { id: "connections", label: "连接", icon: "link" },
  { id: "stats", label: "统计", icon: "chart-column" },
  { id: "policies", label: "策略", icon: "git-branch" },
  { id: "dns", label: "DNS 策略", icon: "arrow-left-right" },
  { id: "providers", label: "规则集", icon: "list" },
  { id: "settings", label: "设置", icon: "settings" },
];

function NavItem(props: { item: { id: Page; label: string; icon: string }; active: boolean; label: string; onPress: () => void }) {
  return (
    <View
      testID={`nav-${props.item.id}`}
      role="button"
      accessibilityLabel={props.label}
      onPress={props.onPress}
      accessibilityState={{ selected: props.active }}
      class={`relative w-full flex-row items-center gap-2 border ${props.active ? "border-transparent bg-[#e3e7f5] dark:bg-[#20283a]" : "border-transparent hover:bg-[#e4e6eb] dark:hover:bg-[#181e28]"}`}
      style={{ height: 44, paddingLeft: 8, paddingRight: 10, borderRadius: 7 }}
    >
      {props.active ? (
        <View class="bg-[#3f5ff0] dark:bg-[#8ea8ff]" style={{ position: "absolute", left: 0, top: 13, width: 2.5, height: 18, borderTopRightRadius: 99, borderBottomRightRadius: 99 }} />
      ) : null}
      <View class={`size-[24px] flex-row items-center justify-center rounded-[6px] ${props.active ? "bg-white dark:bg-[#2a3448]" : ""}`}>
        <Icon name={props.item.icon} size={16} color={props.active ? (isDark() ? "#aec1ff" : "#3450d4") : mutedIcon()} />
      </View>
      <Text class={`text-[15px] ${props.active ? "font-semibold text-[#2b3f9e] dark:text-[#c3d1ff]" : "font-medium text-[#4b5669] dark:text-[#9aa6b8]"}`}>{props.label}</Text>
    </View>
  );
}

function Sidebar(props: { page: () => Page; onSelect: (page: Page) => void; running: () => boolean }) {
  return (
    <View
      class="shrink-0 flex-col border-r border-[#dfe2e8] bg-[#eceef2] dark:border-[#1f2530] dark:bg-[#10141b]"
      style={{
        width: 228, height: "100%", paddingTop: 56, paddingLeft: 10, paddingRight: 10, paddingBottom: 10,
      }}
    >
      <View class="flex-row items-center gap-2.5" style={{ paddingLeft: 8, paddingRight: 8, paddingTop: 0, paddingBottom: 16 }}>
        <View class="size-[36px] flex-row items-center justify-center rounded-[9px] border border-[#dbdfe8] bg-white shadow-[0_1px_2px_rgba(16,24,40,0.05)] dark:border-[#2a3242] dark:bg-[#1a202b]" style={{ padding: 5 }}>
          <Image src={roverIcon} alt="Rover" class="size-[26px]" />
        </View>
        <View class="flex-1 gap-[3px]">
          <Text class="text-[17px] font-bold leading-none tracking-[-0.01em] text-[#161b24] dark:text-[#e8ecf3]">Rover</Text>
          <Text class="text-[11px] font-medium tracking-[0.08em] text-[#7c8799] dark:text-[#687386]">网络控制台</Text>
        </View>
      </View>

      <View class="px-2 pb-1.5">
        <Text class="text-[11px] font-semibold tracking-[0.1em] text-[#8b96a8] dark:text-[#5f6a7d]">工作空间</Text>
      </View>
      <Scroll class="flex-1">
        <View class="gap-[2px]">
          {NAV.map((item) => (
            <NavItem item={item} active={props.page() === item.id} label={item.label} onPress={() => props.onSelect(item.id)} />
          ))}
        </View>
      </Scroll>

      <View class="mx-0.5 mb-2 flex-row items-center gap-2 rounded-[9px] border border-[#dfe2e8] bg-white/70 px-2.5 py-2 dark:border-[#232a36] dark:bg-[#141922]">
        <View class={`size-[26px] flex-row items-center justify-center rounded-[7px] ${props.running() ? "bg-[rgba(31,169,127,0.12)] dark:bg-[rgba(31,169,127,0.16)]" : "bg-[rgba(224,65,65,0.10)] dark:bg-[rgba(224,65,65,0.14)]"}`}>
          <Icon name="shield-check" size={14} color={props.running() ? (isDark() ? "#54d2ae" : "#0f8a69") : (isDark() ? "#f09d9d" : "#d03434")} />
        </View>
        <View class="flex-1 gap-[1px]">
          <Text class="text-[12px] font-semibold text-[#2c3648] dark:text-[#d5dbe6]">核心服务</Text>
          <View class="flex-row items-center gap-1.5">
            <View class={`size-[6px] rounded-full ${props.running() ? "bg-[#1fa97f]" : "bg-[#e04141]"}`} />
            <Text testID="sidebar-core-status" class={`text-[11px] font-medium ${props.running() ? "text-[#0f7f62] dark:text-[#54d2ae]" : "text-[#cf4a54] dark:text-[#f09d9d]"}`}>
              {props.running() ? "运行中" : "已停止"}
            </Text>
          </View>
        </View>
      </View>
    </View>
  );
}

function formatBytes(value: any): string {
  const bytes = Number(value ?? 0);
  if (!Number.isFinite(bytes) || bytes <= 0) return "0B";
  const units = ["B", "K", "M", "G"];
  const index = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1);
  const amount = bytes / Math.pow(1024, index);
  return `${Number(amount.toFixed(2))}${units[index]}`;
}

function TrafficCard(props: { data: ViewData }) {
  // props.data 是响应式 getter：派生值必须放进 computed，不能在建组件时一次性读取，
  // 否则首次进入首页时捕获的是初始空快照，轮询更新不会刷新图表与速率。
  const points = computed(() => props.data.trafficHistory ?? []);
  const current = computed(() => props.data.currentTraffic ?? {});
  const max = computed(() => Math.max(1024, ...points().map((point) => Math.max(Number(point.up ?? 0), Number(point.down ?? 0)))));
  return (
    <Card testID="dashboard-traffic" class="overflow-hidden" style={{ gridColumn: "span 2", minWidth: 0, minHeight: 238 }}>
      <View class="flex-row items-center gap-3 px-4 pt-3.5 pb-3">
        <PanelTitle icon="activity" title="实时流量" />
        <View class="flex-1" />
        <View class="flex-row items-center gap-2">
          <View class="flex-row items-center gap-1.5 rounded-[7px] border border-[#e3e6ed] bg-[#f8f9fb] px-2.5 py-1 dark:border-[#262d3a] dark:bg-[#1a202b]">
            <Icon name="arrow-up" size={11} color={isDark() ? "#a7bcff" : "#3f5ff0"} />
            <Text class="text-[10px] text-[#646f82] dark:text-[#8d99ab]">上传</Text>
            <Text class="font-mono text-[12px] font-semibold text-[#3450d4] dark:text-[#aec1ff]">{formatBytes(current().up)}/s</Text>
          </View>
          <View class="flex-row items-center gap-1.5 rounded-[7px] border border-[#e3e6ed] bg-[#f8f9fb] px-2.5 py-1 dark:border-[#262d3a] dark:bg-[#1a202b]">
            <Icon name="arrow-down" size={11} color={isDark() ? "#54d2ae" : "#0f8a69"} />
            <Text class="text-[10px] text-[#646f82] dark:text-[#8d99ab]">下载</Text>
            <Text class="font-mono text-[12px] font-semibold text-[#0f7f62] dark:text-[#54d2ae]">{formatBytes(current().down)}/s</Text>
          </View>
        </View>
      </View>
      <View class="relative flex-1 overflow-hidden border-t border-[#eef0f4] bg-[#fbfcfd] dark:border-[rgba(255,255,255,0.06)] dark:bg-[#11151b]" style={{ minHeight: 150 }}>
        <Canvas
          class="h-full w-full"
          draw={(cx, size) => {
            const width = size.width;
            const height = size.height;
            const inset = 20;
            const baseline = height - 14;
            // 在 draw 内读取响应式派生值，Canvas 会随信号变化自动重绘。
            const list = points();
            const peak = max();
            cx.clearRect(0, 0, width, height);
            cx.strokeStyle = isDark() ? "rgba(141,153,171,0.14)" : "rgba(100,111,130,0.16)";
            cx.lineWidth = 1;
            cx.setLineDash([3, 6]);
            for (let row = 1; row < 4; row++) {
              cx.beginPath();
              cx.moveTo(inset, (baseline * row) / 4);
              cx.lineTo(width - inset, (baseline * row) / 4);
              cx.stroke();
            }
            cx.setLineDash([]);
            cx.beginPath();
            cx.moveTo(inset, baseline);
            cx.lineTo(width - inset, baseline);
            cx.stroke();

            const drawSeries = (key: "up" | "down", stroke: string, fill: string) => {
              if (list.length === 0) return;
              const xFor = (index: number) => list.length === 1
                ? width - inset
                : inset + (index / (list.length - 1)) * (width - 2 * inset);
              const yFor = (index: number) => baseline - (Number(list[index][key] ?? 0) / peak) * (baseline - 14);
              cx.beginPath();
              cx.moveTo(xFor(0), yFor(0));
              for (let index = 1; index < list.length; index++) {
                const previousX = xFor(index - 1);
                const previousY = yFor(index - 1);
                const nextX = xFor(index);
                const nextY = yFor(index);
                const middleX = (previousX + nextX) / 2;
                cx.bezierCurveTo(middleX, previousY, middleX, nextY, nextX, nextY);
              }
              cx.strokeStyle = stroke;
              cx.lineWidth = 1.9;
              cx.lineJoin = "round";
              cx.lineCap = "round";
              cx.stroke();
              const last = list.length - 1;
              cx.lineTo(xFor(last), baseline);
              cx.lineTo(xFor(0), baseline);
              cx.closePath();
              cx.fillStyle = fill;
              cx.fill();
              cx.beginPath();
              cx.arc(xFor(last), yFor(last), 2.6, 0, Math.PI * 2);
              cx.fillStyle = stroke;
              cx.fill();
            };
            drawSeries("down", "#22a06b", isDark() ? "rgba(34,160,107,0.14)" : "rgba(34,160,107,0.09)");
            drawSeries("up", "#3f5ff0", isDark() ? "rgba(63,95,240,0.18)" : "rgba(63,95,240,0.09)");
          }}
        />
        {points().length === 0 ? (
          <View class="absolute inset-0 flex-row items-center justify-center" style={{ position: "absolute", top: 0, left: 0, right: 0, bottom: 0 }}>
            <View class="flex-col items-center justify-center gap-1">
              <View class="mb-2 size-9 flex-row items-center justify-center rounded-[9px] border border-[#e3e7f4] bg-[#f2f4fb] dark:border-[#2c3550] dark:bg-[#1c2436]">
                <Icon name="activity" size={16} color={isDark() ? "#8fa3d6" : "#586fbb"} />
              </View>
              <Text class="text-[12px] font-medium text-[#4f5a6d] dark:text-[#b9c3d2]">等待流量数据</Text>
              <Text class="text-[10.5px] text-[#7c8799] dark:text-[#7c8799]">启动内核并产生连接后，将在这里显示实时速率</Text>
            </View>
          </View>
        ) : null}
      </View>
    </Card>
  );
}

function SystemProxyCard(props: { enabled: boolean; onToggle: () => void }) {
  return (
    <Card class="flex-1">
      <View class="gap-2.5 p-4">
        <PanelTitle icon="wifi" title="系统代理" right={<View class="ml-auto"><Switch testID="dashboard-system-proxy" checked={props.enabled} onChange={() => props.onToggle()} accessibilityLabel="系统代理" /></View>} />
        <Text class="text-[11.5px] leading-relaxed text-[#646f82] dark:text-[#8d99ab]">开启后系统流量通过本机代理端口转发。</Text>
        <View class="flex-row items-center gap-1.5">
          <View class={`size-[12px] flex-row items-center justify-center rounded-full ${props.enabled ? "bg-[rgba(15,127,98,0.16)]" : "bg-[rgba(124,135,153,0.16)]"}`}>
            <View class={`size-[6px] rounded-full ${props.enabled ? "bg-[#0f7f62] dark:bg-[#54d2ae]" : "bg-[#7c8799]"}`} />
          </View>
          <Text class={`text-[10.5px] font-medium ${props.enabled ? "text-[#0f7f62] dark:text-[#54d2ae]" : "text-[#7c8799] dark:text-[#7c8799]"}`}>{props.enabled ? "已接管系统流量" : "当前未接管系统流量"}</Text>
        </View>
      </View>
    </Card>
  );
}

function TunCard(props: { enabled: boolean; onToggle: () => void }) {
  return (
    <Card class="flex-1">
      <View class="gap-2.5 p-4">
        <PanelTitle icon="network" title="虚拟网卡" right={<View class="ml-auto"><Switch testID="dashboard-tun" checked={props.enabled} onChange={() => props.onToggle()} accessibilityLabel="虚拟网卡" /></View>} />
        <Text class="text-[11.5px] leading-relaxed text-[#646f82] dark:text-[#8d99ab]">{props.enabled ? "TUN 已接管系统流量，需 RoverService 支持。" : "通过虚拟网卡接管全局流量，需要安装 RoverService。"}</Text>
        <View class="flex-row items-center gap-1.5">
          <View class={`size-[12px] flex-row items-center justify-center rounded-full ${props.enabled ? "bg-[rgba(15,127,98,0.16)]" : "bg-[rgba(124,135,153,0.16)]"}`}>
            <View class={`size-[6px] rounded-full ${props.enabled ? "bg-[#0f7f62] dark:bg-[#54d2ae]" : "bg-[#7c8799]"}`} />
          </View>
          <Text class={`text-[10.5px] font-medium ${props.enabled ? "text-[#0f7f62] dark:text-[#54d2ae]" : "text-[#7c8799] dark:text-[#7c8799]"}`}>{props.enabled ? "TUN 模式运行中" : "TUN 模式未启用"}</Text>
        </View>
      </View>
    </Card>
  );
}

function OutboundCard(props: { mode: string; onMode: (mode: string) => void }) {
  const modes: Array<[string, string, string]> = [
    ["rule", "规则模式", "按策略智能分流"],
    ["global", "全局模式", "全部流量走代理"],
    ["direct", "直连模式", "全部流量直连"],
  ];
  return (
    <Card class="p-4" style={{ flex: 1 }}>
      <PanelTitle icon="git-branch" title="出站模式" class="mb-3" />
      <View class="gap-1.5">
        {modes.map(([id, label, detail]) => {
          const active = props.mode === id;
          return (
            <View
              testID={`dashboard-mode-${id}`}
              role="button"
              accessibilityState={{ selected: active }}
              onPress={() => props.onMode(id)}
              class={`flex-row items-center gap-2.5 border px-2.5 py-2 ${active ? "border-[#c3cdf6] bg-[#f1f4fd] dark:border-[#34436e] dark:bg-[#1a2440]" : "border-[#e6e8ee] bg-transparent hover:bg-[#f7f8fa] dark:border-[#262d3a] dark:hover:bg-[#1a202b]"}`}
              style={{ borderRadius: 8 }}
            >
              <View class="flex-1 gap-[1px]">
                <Text class={`text-[12px] font-medium ${active ? "text-[#161b24] dark:text-[#e8ecf3]" : "text-[#2c3648] dark:text-[#d5dbe6]"}`}>{label}</Text>
                <Text class="text-[10px] text-[#768193] dark:text-[#7c8799]">{detail}</Text>
              </View>
              <View class={`size-[16px] flex-row items-center justify-center rounded-full border ${active ? "border-[#3f5ff0] bg-[#3f5ff0] dark:border-[#5a76f7] dark:bg-[#4a68f5]" : "border-[#b9c2d2] dark:border-[#3a4558]"}`}>
                {active ? <Icon name="check" size={9} color="#ffffff" /> : null}
              </View>
            </View>
          );
        })}
      </View>
    </Card>
  );
}

type NetworkInfo = { ip: string; country: string; countryCode: string };

// 国家/地区自定义中文显示文字：接口返回的英文名称不直接展示，按国家码换成中文。
const COUNTRY_NAMES_ZH: Record<string, string> = {
  AD: "安道尔", AE: "阿联酋", AF: "阿富汗", AG: "安提瓜和巴布达", AI: "安圭拉", AL: "阿尔巴尼亚", AM: "亚美尼亚", AO: "安哥拉",
  AQ: "南极洲", AR: "阿根廷", AS: "美属萨摩亚", AT: "奥地利", AU: "澳大利亚", AW: "阿鲁巴", AX: "奥兰群岛", AZ: "阿塞拜疆",
  BA: "波黑", BB: "巴巴多斯", BD: "孟加拉国", BE: "比利时", BF: "布基纳法索", BG: "保加利亚", BH: "巴林", BI: "布隆迪",
  BJ: "贝宁", BL: "圣巴泰勒米", BM: "百慕大", BN: "文莱", BO: "玻利维亚", BQ: "荷兰加勒比区", BR: "巴西", BS: "巴哈马",
  BT: "不丹", BV: "布韦岛", BW: "博茨瓦纳", BY: "白俄罗斯", BZ: "伯利兹", CA: "加拿大", CC: "科科斯群岛", CD: "刚果（金）",
  CF: "中非", CG: "刚果（布）", CH: "瑞士", CI: "科特迪瓦", CK: "库克群岛", CL: "智利", CM: "喀麦隆", CN: "中国",
  CO: "哥伦比亚", CR: "哥斯达黎加", CU: "古巴", CV: "佛得角", CW: "库拉索", CX: "圣诞岛", CY: "塞浦路斯", CZ: "捷克",
  DE: "德国", DJ: "吉布提", DK: "丹麦", DM: "多米尼克", DO: "多米尼加", DZ: "阿尔及利亚", EC: "厄瓜多尔", EE: "爱沙尼亚",
  EG: "埃及", EH: "西撒哈拉", ER: "厄立特里亚", ES: "西班牙", ET: "埃塞俄比亚", FI: "芬兰", FJ: "斐济", FK: "福克兰群岛",
  FM: "密克罗尼西亚", FO: "法罗群岛", FR: "法国", GA: "加蓬", GB: "英国", GD: "格林纳达", GE: "格鲁吉亚", GF: "法属圭亚那",
  GG: "根西岛", GH: "加纳", GI: "直布罗陀", GL: "格陵兰", GM: "冈比亚", GN: "几内亚", GP: "瓜德罗普", GQ: "赤道几内亚",
  GR: "希腊", GS: "南乔治亚和南桑威奇群岛", GT: "危地马拉", GU: "关岛", GW: "几内亚比绍", GY: "圭亚那", HK: "中国香港",
  HM: "赫德岛和麦克唐纳群岛", HN: "洪都拉斯", HR: "克罗地亚", HT: "海地", HU: "匈牙利", ID: "印度尼西亚", IE: "爱尔兰",
  IL: "以色列", IM: "马恩岛", IN: "印度", IO: "英属印度洋领地", IQ: "伊拉克", IR: "伊朗", IS: "冰岛", IT: "意大利",
  JE: "泽西岛", JM: "牙买加", JO: "约旦", JP: "日本", KE: "肯尼亚", KG: "吉尔吉斯斯坦", KH: "柬埔寨", KI: "基里巴斯",
  KM: "科摩罗", KN: "圣基茨和尼维斯", KP: "朝鲜", KR: "韩国", KW: "科威特", KY: "开曼群岛", KZ: "哈萨克斯坦", LA: "老挝",
  LB: "黎巴嫩", LC: "圣卢西亚", LI: "列支敦士登", LK: "斯里兰卡", LR: "利比里亚", LS: "莱索托", LT: "立陶宛", LU: "卢森堡",
  LV: "拉脱维亚", LY: "利比亚", MA: "摩洛哥", MC: "摩纳哥", MD: "摩尔多瓦", ME: "黑山", MF: "法属圣马丁", MG: "马达加斯加",
  MH: "马绍尔群岛", MK: "北马其顿", ML: "马里", MM: "缅甸", MN: "蒙古", MO: "中国澳门", MP: "北马里亚纳群岛", MQ: "马提尼克",
  MR: "毛里塔尼亚", MS: "蒙特塞拉特", MT: "马耳他", MU: "毛里求斯", MV: "马尔代夫", MW: "马拉维", MX: "墨西哥", MY: "马来西亚",
  MZ: "莫桑比克", NA: "纳米比亚", NC: "新喀里多尼亚", NE: "尼日尔", NF: "诺福克岛", NG: "尼日利亚", NI: "尼加拉瓜", NL: "荷兰",
  NO: "挪威", NP: "尼泊尔", NR: "瑙鲁", NU: "纽埃", NZ: "新西兰", OM: "阿曼", PA: "巴拿马", PE: "秘鲁", PF: "法属波利尼西亚",
  PG: "巴布亚新几内亚", PH: "菲律宾", PK: "巴基斯坦", PL: "波兰", PM: "圣皮埃尔和密克隆", PN: "皮特凯恩群岛", PR: "波多黎各",
  PS: "巴勒斯坦", PT: "葡萄牙", PW: "帕劳", PY: "巴拉圭", QA: "卡塔尔", RE: "留尼汪", RO: "罗马尼亚", RS: "塞尔维亚",
  RU: "俄罗斯", RW: "卢旺达", SA: "沙特阿拉伯", SB: "所罗门群岛", SC: "塞舌尔", SD: "苏丹", SE: "瑞典", SG: "新加坡",
  SH: "圣赫勒拿", SI: "斯洛文尼亚", SJ: "斯瓦尔巴和扬马延", SK: "斯洛伐克", SL: "塞拉利昂", SM: "圣马力诺", SN: "塞内加尔",
  SO: "索马里", SR: "苏里南", SS: "南苏丹", ST: "圣多美和普林西比", SV: "萨尔瓦多", SX: "荷属圣马丁", SY: "叙利亚",
  SZ: "斯威士兰", TC: "特克斯和凯科斯群岛", TD: "乍得", TF: "法属南部领地", TG: "多哥", TH: "泰国", TJ: "塔吉克斯坦",
  TK: "托克劳", TL: "东帝汶", TM: "土库曼斯坦", TN: "突尼斯", TO: "汤加", TR: "土耳其", TT: "特立尼达和多巴哥",
  TV: "图瓦卢", TW: "中国台湾", TZ: "坦桑尼亚", UA: "乌克兰", UG: "乌干达", UM: "美国本土外小岛屿", US: "美国", UY: "乌拉圭",
  UZ: "乌兹别克斯坦", VA: "梵蒂冈", VC: "圣文森特和格林纳丁斯", VE: "委内瑞拉", VG: "英属维尔京群岛", VI: "美属维尔京群岛",
  VN: "越南", VU: "瓦努阿图", WF: "瓦利斯和富图纳", WS: "萨摩亚", XK: "科索沃", YE: "也门", YT: "马约特", ZA: "南非",
  ZM: "赞比亚", ZW: "津巴布韦",
};

/** 把 ISO 3166-1 两位国家码转成国旗 emoji（区域指示符），非法码返回空串 */
function countryCodeToFlagEmoji(code: string): string {
  const normalized = String(code ?? "").trim().toUpperCase();
  if (!/^[A-Z]{2}$/.test(normalized)) return "";
  return Array.from(normalized, (ch) => String.fromCodePoint(0x1f1e6 + ch.charCodeAt(0) - 65)).join("");
}

/** 国家显示为“国旗 emoji + 自定义文字”，未知地区使用地球 emoji 兜底 */
function countryDisplayText(info: NetworkInfo): string {
  const code = String(info.countryCode ?? "").trim().toUpperCase();
  const custom = COUNTRY_NAMES_ZH[code];
  if (custom) return `${countryCodeToFlagEmoji(code)} ${custom}`;
  const raw = String(info.country ?? "").trim();
  return `🌐 ${raw && raw !== "—" ? raw : "未知地区"}`;
}

// 网络检测状态放在模块级：切换页面进入首页时自动检测，结果不随页面重渲染丢失。
const networkInfo = signal<NetworkInfo | null>(null);
const networkError = signal("");
const networkDetecting = signal(false);
let networkCheckBusy = false;

async function detectNetwork(throughProxy: boolean): Promise<void> {
  if (networkCheckBusy) return;
  networkCheckBusy = true;
  networkDetecting.set(true);
  networkError.set("");
  try {
    const raw = await networkCheck(throughProxy);
    const info = JSON.parse(String(raw));
    if (!info || !info.ip) throw new Error("出口检测失败");
    networkInfo.set({ ip: String(info.ip ?? ""), country: String(info.country ?? ""), countryCode: String(info.countryCode ?? "") });
  } catch (error) {
    networkInfo.set(null);
    networkError.set(String((error as any)?.message ?? error));
  } finally {
    networkCheckBusy = false;
    networkDetecting.set(false);
  }
}

function NetworkDetectionCard(props: { info: () => NetworkInfo | null; error: () => string; detecting: () => boolean }) {
  const info = () => props.info();
  const statusText = () => (props.detecting() ? "检测中" : info() ? "已检测" : "待检测");
  const statusActive = () => props.detecting() || !!info();
  return (
    <Card class="p-4" style={{ flex: 1 }}>
      <View class="mb-3 flex-row items-center gap-2">
        <PanelTitle
          icon="globe"
          title="网络检测"
          right={
            <View class={`ml-auto flex-row items-center gap-1.5 rounded-[5px] border px-1.5 py-[2px] ${statusActive() ? "border-[rgba(31,169,127,0.26)] bg-[rgba(31,169,127,0.08)]" : "border-[#e2e5ec] bg-[#f4f5f7] dark:border-[#2c3443] dark:bg-[#1c222e]"}`}>
              <View class={`size-[5px] rounded-full ${statusActive() ? "bg-[#1fa97f]" : "bg-[#98a2b3]"}`} />
              <Text class={`text-[9.5px] font-medium ${statusActive() ? "text-[#0d8f6c] dark:text-[#54d2ae]" : "text-[#646f82] dark:text-[#8d99ab]"}`}>{statusText()}</Text>
            </View>
          }
        />
      </View>
      {info() ? (
        <View class="mb-3 flex-row items-center justify-between gap-2">
          <Text testID="dashboard-network-country" class="flex-1 text-[14px] font-semibold text-[#161b24] dark:text-[#e8ecf3]">{countryDisplayText(info()!)}</Text>
          <Text testID="dashboard-network" class="font-mono text-[14px] font-semibold text-[#161b24] dark:text-[#e8ecf3]">{info()!.ip}</Text>
        </View>
      ) : (
        <View class="mb-3 rounded-[8px] border border-[#e2e5ec] bg-[#f8f9fb] px-3 py-2.5 dark:border-[#262d3a] dark:bg-[#1a202b]">
          <Text testID="dashboard-network" class="text-[11.5px] text-[#646f82] dark:text-[#8d99ab]">{props.error() || (props.detecting() ? "正在检测出口地址..." : "尚未检测出口地址")}</Text>
        </View>
      )}
      <WorldMap code={info() ? String(info()!.countryCode ?? "").trim().toUpperCase() : ""} />
    </Card>
  );
}

function TrafficStatsCard(props: { data: ViewData }) {
  const total = computed(() => props.data.todayTraffic ?? {});
  const up = computed(() => Number(total().up ?? 0));
  const down = computed(() => Number(total().down ?? 0));
  const totalBytes = computed(() => up() + down());
  const upRatio = computed(() => Math.min(1, up() / Math.max(totalBytes(), 1)));
  const profiles = computed(() => Number(props.data.profiles ?? 0));
  const policies = computed(() => Number(props.data.policies ?? 0));
  const dark = isDark();
  return (
    <Card class="p-4" style={{ flex: 1 }}>
      <PanelTitle icon="pie-chart" title="流量统计" class="mb-3" />
      <View class="flex-row items-center gap-4">
        <View class="relative size-[72px] shrink-0">
          <Canvas
            class="h-full w-full"
            draw={(cx, size) => {
              const s = Math.min(size.width, size.height);
              const c = s / 2;
              const r = s / 2 - 5;
              const start = -Math.PI / 2;
              const bytes = totalBytes();
              const ratio = upRatio();
              cx.clearRect(0, 0, s, s);
              cx.lineWidth = 5;
              cx.strokeStyle = dark ? "rgba(141,153,171,0.16)" : "rgba(100,111,130,0.12)";
              cx.beginPath();
              cx.arc(c, c, r, 0, Math.PI * 2);
              cx.stroke();
              if (bytes > 0) {
                cx.strokeStyle = "#3f5ff0";
                cx.lineCap = "round";
                cx.beginPath();
                cx.arc(c, c, r, start, start + Math.PI * 2 * ratio);
                cx.stroke();
                cx.strokeStyle = "#22a06b";
                cx.beginPath();
                cx.arc(c, c, r, start + Math.PI * 2 * ratio, start + Math.PI * 2);
                cx.stroke();
              }
            }}
          />
          <View class="absolute inset-0 flex-col items-center justify-center" style={{ position: "absolute", top: 0, left: 0, right: 0, bottom: 0 }}>
            <Text class="text-[8px] font-medium text-[#7c8799] dark:text-[#7c8799]">今日</Text>
            <Text class="font-mono text-[10px] font-bold text-[#1e2634] dark:text-[#dfe4ec]">{formatBytes(totalBytes())}</Text>
          </View>
        </View>
        <View class="flex-1 gap-2.5">
          <View class="flex-row items-center justify-between gap-2">
            <View class="flex-row items-center gap-1.5">
              <View class="h-[6px] w-[6px] rounded-full bg-[#3f5ff0]" />
              <Text class="text-[10.5px] text-[#646f82] dark:text-[#8d99ab]">上传</Text>
            </View>
            <Text class="font-mono text-[11px] font-semibold text-[#3450d4] dark:text-[#aec1ff]">{formatBytes(up())}</Text>
          </View>
          <View class="flex-row items-center justify-between gap-2">
            <View class="flex-row items-center gap-1.5">
              <View class="h-[6px] w-[6px] rounded-full bg-[#22a06b]" />
              <Text class="text-[10.5px] text-[#646f82] dark:text-[#8d99ab]">下载</Text>
            </View>
            <Text class="font-mono text-[11px] font-semibold text-[#0f7f62] dark:text-[#54d2ae]">{formatBytes(down())}</Text>
          </View>
          <Text class="text-[10px] text-[#7c8799] dark:text-[#7c8799]">{profiles()} 个订阅 · {policies()} 条策略</Text>
        </View>
      </View>
      <View class="mt-3.5 flex-row gap-2">
        <View class="flex-1 gap-1 rounded-[8px] border border-[#e6e8ee] bg-[#f8f9fb] px-3 py-2 dark:border-[#262d3a] dark:bg-[#1a202b]">
          <Text class="text-[9.5px] font-medium text-[#7c8799] dark:text-[#7c8799]">今日上传</Text>
          <View class="flex-row items-center gap-1">
            <Icon name="arrow-up" size={11} color={isDark() ? "#a7bcff" : "#3f5ff0"} />
            <Text class="font-mono text-[12px] font-semibold text-[#1e2634] dark:text-[#dfe4ec]">{formatBytes(up())}</Text>
          </View>
        </View>
        <View class="flex-1 gap-1 rounded-[8px] border border-[#e6e8ee] bg-[#f8f9fb] px-3 py-2 dark:border-[#262d3a] dark:bg-[#1a202b]">
          <Text class="text-[9.5px] font-medium text-[#7c8799] dark:text-[#7c8799]">今日下载</Text>
          <View class="flex-row items-center gap-1">
            <Icon name="arrow-down" size={11} color={isDark() ? "#54d2ae" : "#0f8a69"} />
            <Text class="font-mono text-[12px] font-semibold text-[#1e2634] dark:text-[#dfe4ec]">{formatBytes(down())}</Text>
          </View>
        </View>
      </View>
    </Card>
  );
}

function DashboardPage(props: { data: () => ViewData; onRefresh: () => void }) {
  const running = () => props.data().running;
  // 启动/停止内核进行中：按钮显示加载动画并忽略重复点击。
  const coreAction = signal<"" | "start" | "stop">("");
  const mode = () => props.data().mode || "rule";
  const run = async (action: () => unknown, ok: string) => {
    try {
      await action();
      showToast(ok);
      props.onRefresh();
    } catch (error) {
      showToast(String(error));
    }
  };
  const toggle = async () => {
    if (coreAction() !== "") return;
    const next = !running();
    coreAction.set(next ? "start" : "stop");
    try {
      await setRunning(next);
      showToast(next ? "内核已启动" : "内核已停止");
      props.onRefresh();
    } catch (error) {
      showToast(String(error));
    } finally {
      coreAction.set("");
    }
  };
  // TUN 切换进行中：忽略重复点击，避免重复触发安装/提权。
  const tunAction = signal<"" | "enable" | "disable">("");
  const serviceInfo = () => props.data().service ?? {};
  const serviceStatusKnown = () => serviceInfo().installed !== undefined || serviceInfo().binaryInstalled !== undefined;
  const serviceInstalled = () => Boolean(serviceInfo().installed || serviceInfo().binaryInstalled);
  const toggleTun = async (next: boolean) => {
    if (tunAction() !== "") return;
    tunAction.set(next ? "enable" : "disable");
    try {
      // 首页首次开启 TUN 且检测到 RoverService 未安装时，先自动触发安装，
      // 安装成功后再继续开启 TUN；安装失败则直接提示错误。
      if (next && serviceStatusKnown() && !serviceInstalled()) {
        showToast("正在安装 RoverService...");
        await serviceAction("install");
      }
      await tunMode(next);
      showToast(next ? "TUN 已启用" : "TUN 已关闭");
      props.onRefresh();
    } catch (error) {
      showToast(String(error));
    } finally {
      tunAction.set("");
    }
  };
  const setMode = (next: string) => {
    void run(() => setSetting("dashboard-mode", next), next === "rule" ? "已切换到规则模式" : next === "global" ? "已切换到全局模式" : "已切换到直连模式");
  };
  return (
    <View class={PAGE_BG}>
      <View class="shrink-0 flex-row items-center justify-between gap-4 px-7 pt-9 pb-3.5">
        <View class="gap-1">
          <Text class="text-[22px] font-semibold leading-[1.25] tracking-[-0.015em] text-[#161b24] dark:text-[#e8ecf3]">仪表盘</Text>
        </View>
        <View class="flex-row items-center gap-2 pt-1.5">
          <Btn testID="dashboard-toggle" text={coreAction() === "start" ? "启动中" : coreAction() === "stop" ? "停止中" : running() ? "停止内核" : "启动内核"} icon={running() ? "pause" : "play"} loading={coreAction() !== ""} variant={running() ? "danger" : "primary"} accessibilityLabel={running() ? "停止内核" : "启动内核"} class="min-w-[110px]" onPress={toggle} />
        </View>
      </View>
      <Scroll class="flex-1">
        <View class="gap-3.5 px-7 pb-7">
          {props.data().runtimeError ? (
            <View class="flex-row items-center gap-2 rounded-[9px] border border-[rgba(224,65,65,0.24)] bg-[rgba(224,65,65,0.06)] px-3.5 py-2.5 dark:border-[rgba(224,65,65,0.28)] dark:bg-[rgba(224,65,65,0.10)]">
              <Icon name="circle-alert" size={15} color={isDark() ? "#f09d9d" : "#d03434"} />
              <Text class="flex-1 text-[12px] text-[#b03030] dark:text-[#f09d9d]">{props.data().runtimeError}</Text>
            </View>
          ) : null}
          <View style={{ display: "grid", gridTemplateColumns: "repeat(3, minmax(0, 1fr))", columnGap: 14, rowGap: 14 }}>
            <TrafficCard data={props.data()} />
            <View class="min-w-0 gap-3.5">
              <SystemProxyCard enabled={!!props.data().systemProxy} onToggle={() => { void run(async () => { await systemProxy(!props.data().systemProxy); }, props.data().systemProxy ? "系统代理已关闭" : "系统代理已启用"); }} />
              <TunCard enabled={!!props.data().tunMode} onToggle={() => { void toggleTun(!props.data().tunMode); }} />
            </View>
            <OutboundCard mode={mode()} onMode={setMode} />
            <NetworkDetectionCard info={networkInfo} error={networkError} detecting={networkDetecting} />
            <TrafficStatsCard data={props.data()} />
          </View>
        </View>
      </Scroll>
      <Toast text={toastText()} />
    </View>
  );
}

function SettingRow(props: { title: string; desc?: string; children?: any; vertical?: boolean }) {
  return (
    <View class={`border-b border-[#eef0f4] px-5 py-3 dark:border-[rgba(255,255,255,0.055)] ${props.vertical ? "gap-2.5" : "flex-row items-center justify-between gap-4"}`}>
      <View class={props.vertical ? "gap-0.5" : "min-w-0 flex-1 gap-0.5"}>
        <Text class="text-[12.5px] font-medium text-[#161b24] dark:text-[#e8ecf3]">{props.title}</Text>
        {props.desc ? <Text class="text-[11.5px] leading-relaxed text-[#646f82] dark:text-[#8d99ab]">{props.desc}</Text> : null}
      </View>
      {props.children}
    </View>
  );
}

type ChainHop = { enabled: boolean; server: string; server_port: string; username: string; password: string; bind_interface: string };
type ChainProxySettings = { front: ChainHop; back: ChainHop };

function emptyChainHop(port: string): ChainHop {
  return { enabled: false, server: "", server_port: port, username: "", password: "", bind_interface: "" };
}

function parseChainProxy(raw: string): ChainProxySettings {
  const fallback = { front: emptyChainHop("1080"), back: emptyChainHop("1081") };
  if (!raw || !raw.trim()) return fallback;
  try {
    const parsed = JSON.parse(raw);
    if (!parsed || typeof parsed !== "object") return fallback;
    const parseHop = (value: any, port: string): ChainHop => {
      if (!value || typeof value !== "object") return emptyChainHop(port);
      return {
        enabled: value.enabled === true,
        server: typeof value.server === "string" ? value.server : "",
        server_port: value.server_port !== undefined && value.server_port !== null ? String(value.server_port) : port,
        username: typeof value.username === "string" ? value.username : "",
        password: typeof value.password === "string" ? value.password : "",
        bind_interface: typeof value.bind_interface === "string" ? value.bind_interface : "",
      };
    };
    return { front: parseHop(parsed.front, "1080"), back: parseHop(parsed.back, "1081") };
  } catch {
    return fallback;
  }
}

function serializeChainHop(hop: ChainHop, includeInterface: boolean): Record<string, any> {
  const result: Record<string, any> = {
    enabled: hop.enabled === true,
    server: hop.server.trim(),
    server_port: Number(hop.server_port) || (hop.server_port === "1081" ? 1081 : 1080),
    username: hop.username.trim(),
    password: hop.password,
  };
  if (includeInterface) result.bind_interface = hop.bind_interface.trim();
  return result;
}

function validateChainHop(hop: ChainHop, label: string): string {
  if (!hop.enabled) return "";
  if (!hop.server.trim()) return `${label}：请填写服务器地址`;
  const port = Number(hop.server_port);
  if (!/^\d+$/.test(hop.server_port.trim()) || !Number.isFinite(port) || port < 1 || port > 65535) {
    return `${label}：端口需为 1–65535`;
  }
  return "";
}

// Hosts / TUN 排除地址在数据库里是 JSON 字符串数组（Tauri 约定），界面按行编辑：
// 加载时逐行拆出显示，保存时按行再序列化回数组。
function parseLinesSetting(raw: string | undefined): string {
  if (!raw) return "";
  try {
    const arr = JSON.parse(raw);
    return Array.isArray(arr) ? arr.filter((value: unknown) => typeof value === "string").join("\n") : "";
  } catch {
    return "";
  }
}

function serializeLinesSetting(text: string): string {
  return JSON.stringify(text.split(/\r?\n/));
}

function SettingsPage(props: { data: () => ViewData; onSaved: () => void }) {
  const tab = signal("basic");
  const configText = signal("");
  const configBusy = signal(false);
  const importDone = signal(false);
  const message = signal("");
  const exporting = signal(false);
  const importing = signal(false);
  const serviceBusy = signal("");
  const runSafe = (action: () => unknown) => {
    try {
      action();
      message.set("");
    } catch (error) {
      message.set(String(error));
    }
  };
  const runSafeAsync = async (action: () => Promise<unknown>) => {
    try {
      await action();
      message.set("");
    } catch (error) {
      message.set(String(error));
    }
  };
  let settings: Record<string, string> = {};
  try {
    settings = JSON.parse(allSettings());
  } catch {}
  const port = signal(settings["mixed-port"] || "7890");
  const api = signal(settings["api-url"] ?? "http://127.0.0.1:9090");
  const secret = signal(settings["api-secret"] ?? "");
  const allowLan = signal(settings["allow-lan"] === "true");
  const logLevel = signal(settings["log-level"] ?? "warn");
  const autoStart = signal(settings["auto-start-proxy"] === "true");
  const launchAtLogin = signal(false);
  const lightweight = signal(settings["lightweight-mode"] !== "false");
  const ipv6 = signal(settings["ipv6"] === "true");
  const dnsPort = signal(settings["dns-server-port"] || "5353");
  const dnsProxyPort = signal(settings["dns-proxy-port"] || "17890");
  const hostsText = signal(parseLinesSetting(settings["hosts-override"]));
  const tunExcludeText = signal(parseLinesSetting(settings["tun-exclude-address"]));
  const groupRules = signal(settings["global-group-rules"] ?? "");
  const theme = signal(settings["app-theme"] ?? "system");
  const initialChain = parseChainProxy(settings["chain-proxy"] ?? "");
  const chainFrontEnabled = signal(initialChain.front.enabled);
  const chainFrontServer = signal(initialChain.front.server);
  const chainFrontPort = signal(initialChain.front.server_port);
  const chainFrontUsername = signal(initialChain.front.username);
  const chainFrontPassword = signal(initialChain.front.password);
  const chainFrontInterface = signal(initialChain.front.bind_interface);
  const chainBackEnabled = signal(initialChain.back.enabled);
  const chainBackServer = signal(initialChain.back.server);
  const chainBackPort = signal(initialChain.back.server_port);
  const chainBackUsername = signal(initialChain.back.username);
  const chainBackPassword = signal(initialChain.back.password);
  const nicOptions = signal<Array<{ value: string; label: string }>>([{ value: "", label: "系统默认" }]);
  // 网卡枚举与开机自启动查询走异步绑定，避免在渲染期间同步执行系统调用。
  effect(() => {
    let alive = true;
    (async () => {
      try {
        const list = await networkInterfaces();
        if (alive && Array.isArray(list)) {
          nicOptions.set([{ value: "", label: "系统默认" }, ...list.map((item) => ({ value: String(item.name ?? ""), label: String(item.name ?? "") })).filter((item) => item.value !== "")]);
        }
      } catch {}
    })();
    (async () => {
      try {
        const value = await getAutoLaunch();
        if (alive) launchAtLogin.set(Boolean(value));
      } catch {}
    })();
    return () => {
      alive = false;
    };
  });
  const currentChain = (): ChainProxySettings => ({
    front: {
      enabled: chainFrontEnabled(), server: chainFrontServer(), server_port: chainFrontPort(),
      username: chainFrontUsername(), password: chainFrontPassword(), bind_interface: chainFrontInterface(),
    },
    back: {
      enabled: chainBackEnabled(), server: chainBackServer(), server_port: chainBackPort(),
      username: chainBackUsername(), password: chainBackPassword(), bind_interface: initialChain.back.bind_interface,
    },
  });
  const chainProxyValue = () => {
    const chain = currentChain();
    return JSON.stringify({
      front: serializeChainHop(chain.front, true),
      back: serializeChainHop(chain.back, false),
    });
  };
  const userAgent = signal(settings["subscription-user-agent"] ?? "");
  const dnsStatus = signal("未连接");
  const dnsEnabled = signal(settings["dns-server-enabled"] !== "false");
  const refreshDNSStatus = async () => {
    try {
      const info: any = await buildInfo();
      dnsStatus.set(String(info?.dns?.running ? "运行中" : info?.dns?.available ? "服务已连接 · DNS 已停止" : "未连接"));
    } catch {}
  };
  effect(() => {
    void refreshDNSStatus();
  });
  const setDNSEnabled = (enable: boolean) => {
    try {
      saveSettings(JSON.stringify({ "dns-server-enabled": String(enable) }));
      dnsEnabled.set(enable);
      void refreshDNSStatus();
      props.onSaved();
    } catch (error) {
      message.set(String(error));
    }
  };
  const save = () => {
    const value = port().trim();
    if (!/^\d+$/.test(value) || Number(value) < 1 || Number(value) > 65535) {
      message.set("端口必须是 1-65535 之间的数字");
      return;
    }
    const dnsPortValue = dnsPort().trim();
    if (!/^\d+$/.test(dnsPortValue) || Number(dnsPortValue) < 1 || Number(dnsPortValue) > 65535) {
      message.set("DNS 服务端口必须是 1-65535 之间的数字");
      return;
    }
    const dnsProxyValue = dnsProxyPort().trim();
    if (!/^\d+$/.test(dnsProxyValue) || Number(dnsProxyValue) < 1 || Number(dnsProxyValue) > 65535) {
      message.set("DNS 代理端口必须是 1-65535 之间的数字");
      return;
    }
    const chain = currentChain();
    const frontError = validateChainHop(chain.front, "前置代理");
    if (frontError) {
      message.set(frontError);
      return;
    }
    const backError = validateChainHop(chain.back, "后置代理");
    if (backError) {
      message.set(backError);
      return;
    }
    const entries: Array<[string, string]> = [
      ["mixed-port", value],
      ["dns-server-port", dnsPortValue],
      ["dns-proxy-port", dnsProxyValue],
      ["api-url", api().trim()],
      ["api-secret", secret()],
      ["allow-lan", String(allowLan())],
      ["log-level", logLevel()],
      ["auto-start-proxy", String(autoStart())],
      ["lightweight-mode", String(lightweight())],
      ["ipv6", String(ipv6())],
      ["hosts-override", serializeLinesSetting(hostsText())],
      ["tun-exclude-address", serializeLinesSetting(tunExcludeText())],
      ["global-group-rules", groupRules()],
      ["app-theme", theme()],
      ["chain-proxy", chainProxyValue()],
      ["subscription-user-agent", userAgent()],
    ];
    try {
      saveSettings(JSON.stringify(Object.fromEntries(entries)));
      const nextTheme = theme();
      if (nextTheme === "light" || nextTheme === "dark" || nextTheme === "system") setColorScheme(nextTheme);
      message.set("设置已保存");
      props.onSaved();
    } catch (error) {
      message.set(String(error));
    }
  };
  const showConfig = async () => {
    if (configBusy()) return;
    configBusy.set(true);
    try {
      configText.set(await config(""));
    } catch {
      configText.set("配置生成失败");
    } finally {
      configBusy.set(false);
    }
  };
  const toggleAutoStart = async () => {
    const next = !launchAtLogin();
    try {
      await setAutoLaunch(next);
      launchAtLogin.set(next);
    } catch (error) {
      message.set(String(error));
    }
  };
  const exportPack = async () => {
    if (exporting()) return;
    exporting.set(true);
    try {
      const path = await exportConfig("");
      if (path) message.set("配置已导出");
    } catch (error) {
      message.set(String(error));
    } finally {
      exporting.set(false);
    }
  };
  const importPack = async () => {
    if (importing()) return;
    importing.set(true);
    try {
      const path = await importConfig("");
      if (path) {
        message.set("配置已导入");
        importDone.set(true);
        props.onSaved();
      }
    } catch (error) {
      message.set(String(error));
    } finally {
      importing.set(false);
    }
  };
  const tabs: Array<[string, string, string]> = [
    ["basic", "基础", "settings"],
    ["advanced", "高级", "sliders-horizontal"],
    ["about", "关于", "info"],
  ];
  const dark = isDark();
  return (
    <View class={PAGE_BG}>
      <View class="shrink-0 flex-row items-center justify-between gap-4 px-7 pt-9 pb-3.5">
        <View class="gap-1">
          <Text class="text-[22px] font-semibold leading-[1.25] tracking-[-0.015em] text-[#161b24] dark:text-[#e8ecf3]">设置</Text>
          <Text class="text-[12px] text-[#636e81] dark:text-[#8d99ab]">管理服务、网络与应用偏好</Text>
        </View>
        <View class="flex-row flex-wrap items-center justify-end gap-2 pt-1.5">
          <Text testID="settings-message" class="text-[12px] font-medium text-[#3450d4] dark:text-[#aec1ff]">{message()}</Text>
          <Btn testID="settings-open-data" text="打开数据目录" variant="secondary" onPress={() => { void runSafeAsync(openDataDirectory); }} />
          <Btn testID="settings-open-project" text="项目主页" variant="secondary" onPress={() => { void runSafeAsync(openProjectWebsite); }} />
          <Btn testID="settings-view-config" text="查看当前配置" icon="code" variant="secondary" loading={configBusy()} onPress={() => { void showConfig(); }} />
        </View>
      </View>

      <View class="shrink-0 px-7 pb-3.5">
        <View class="flex-row items-center gap-[2px] self-start rounded-[8px] bg-[#e9ebf0] p-[3px] dark:bg-[#141922]" style={{ borderRadius: 8 }}>
          {tabs.map(([id, label, icon]) => {
            const active = tab() === id;
            return (
              <View
                testID={`settings-tab-${id}`}
                role="tab"
                accessibilityLabel={label}
                accessibilityState={{ selected: active }}
                onPress={() => tab.set(id)}
                class={`flex-row items-center gap-2 px-4 ${active ? "border border-[#e1e4ea] bg-white dark:border-[#333d50] dark:bg-[#232b3a]" : "border border-transparent"}`}
                style={{ height: 36, borderRadius: 7 }}
              >
                <Icon name={icon} size={15} color={active ? (dark ? "#aec1ff" : "#3450d4") : mutedIcon()} />
                <Text class={`text-[14px] font-medium ${active ? "text-[#161b24] dark:text-[#e8ecf3]" : "text-[#4f5a6d] dark:text-[#9aa6b8]"}`}>{label}</Text>
              </View>
            );
          })}
        </View>
      </View>

      <Scroll class="flex-1">
        <View class="px-7 pb-8">
          {tab() === "basic" ? (
            <View style={{ display: "grid", gridTemplateColumns: "repeat(2, minmax(0, 1fr))", columnGap: 16, rowGap: 16, alignItems: "start", maxWidth: 1024 }}>
              <Card class="overflow-hidden">
                <SectionHeader title="服务端配置" subtitle="端口、局域网、日志与 API 连接参数。" />
                <SettingRow title="混合端口" desc="sing-box 监听端口">
                  <InputBox testID="settings-port" value={port()} onChange={port.set} class="h-[34px]" style={{ width: 96 }} />
                </SettingRow>
                <SettingRow title="允许局域网连接" desc="允许同局域网设备使用本代理">
                  <Switch testID="settings-allow-lan" checked={allowLan()} onChange={allowLan.set} />
                </SettingRow>
                <SettingRow title="日志级别" desc="内核日志详细程度">
                  <View style={{ width: 124 }}>
                    <SelectField testID="settings-log-level" value={logLevel()} options={LOG_LEVEL_OPTIONS} onChange={logLevel.set} compact menuWidth={124} />
                  </View>
                </SettingRow>
                <SettingRow title="API 地址" desc="Clash API 地址">
                  <InputBox testID="settings-api" value={api()} onChange={api.set} class="h-[34px]" style={{ width: 176 }} />
                </SettingRow>
                <SettingRow title="API 密钥" desc="Clash API 访问密钥">
                  <InputBox testID="settings-secret" value={secret()} onChange={secret.set} class="h-[34px]" style={{ width: 176 }} />
                </SettingRow>
                <SettingRow title="IPv6" desc="允许 IPv6 流量通过代理">
                  <Switch testID="settings-ipv6" checked={ipv6()} onChange={ipv6.set} />
                </SettingRow>
                <View class="flex-row items-center justify-end gap-2 px-5 py-4">
                  <Btn testID="settings-server-save" text="保存设置" variant="primary" onPress={save} />
                </View>
              </Card>

              <Card class="overflow-hidden">
                <SectionHeader title="应用配置" subtitle="订阅、启动与界面偏好。" />
                <SettingRow title="订阅 User-Agent" desc="下载订阅时使用的请求标识">
                  <InputBox testID="settings-subscription-user-agent" value={userAgent()} onChange={userAgent.set} placeholder="可选" class="h-[34px]" style={{ width: 148 }} />
                </SettingRow>
                <SettingRow title="启动时自动打开内核" desc="应用启动后自动运行端口模式内核">
                  <Switch testID="settings-auto-start" checked={autoStart()} onChange={autoStart.set} />
                </SettingRow>
                <SettingRow title="轻量模式" desc="关闭窗口后内核继续在后台运行">
                  <Switch testID="settings-lightweight" checked={lightweight()} onChange={lightweight.set} />
                </SettingRow>
                <SettingRow title="开机自动启动 Rover" desc="登录系统后自动运行 Rover">
                  <Switch testID="settings-launch-at-login" checked={launchAtLogin()} onChange={() => { void toggleAutoStart(); }} />
                </SettingRow>
                <SettingRow title="外观" desc="选择界面主题">
                  <View class="flex-row items-center gap-[2px] rounded-[8px] bg-[#e9ebf0] p-[2px] dark:bg-[#141922]">
                    {[
                      ["light", "浅色", "settings-theme-light"],
                      ["dark", "深色", "settings-theme-dark"],
                      ["system", "跟随", "settings-theme-system"],
                    ].map(([id, label, testID]) => (
                      <View
                        testID={testID}
                        role="button"
                        onPress={() => {
                          theme.set(id);
                          if (id === "light" || id === "dark" || id === "system") setColorScheme(id);
                        }}
                        class={`border px-2.5 py-1 ${theme() === id ? "border-[#e1e4ea] bg-white dark:border-[#333d50] dark:bg-[#232b3a]" : "border-transparent"}`}
                        style={{ borderRadius: 6 }}
                      >
                        <Text class={`text-[11px] font-medium ${theme() === id ? "text-[#161b24] dark:text-[#e8ecf3]" : "text-[#4f5a6d] dark:text-[#9aa6b8]"}`}>{label}</Text>
                      </View>
                    ))}
                  </View>
                </SettingRow>
                <View class="flex-row items-center justify-end gap-2 px-5 py-4">
                  <Btn testID="settings-save" text="保存设置" variant="primary" onPress={save} />
                </View>
              </Card>
            </View>
          ) : null}

          {tab() === "advanced" ? (
            <View style={{ maxWidth: 1024 }}>
              <Card class="overflow-hidden">
                <SectionHeader title="高级配置" subtitle="全局分组、Hosts、TUN 排除地址与链式代理。" />
                <SettingRow title="全局分组规则" desc="所有订阅共用。按 Surge 风格每行写一个分组，# 开头为注释；支持 url-test 的 url、interval、tolerance 参数与 select 类型。" vertical>
                  <InputBox testID="settings-group-rules" value={groupRules()} onChange={groupRules.set} multiline class="min-h-[170px] py-2 font-mono leading-relaxed" />
                </SettingRow>
                <SettingRow title="Hosts 配置" desc="类似 hosts 格式，每行：IP + 空格/制表符 + 域名，支持 IPv4/IPv6（如 ::1）及泛解析（*.example.com）" vertical>
                  <InputBox testID="settings-hosts" value={hostsText()} onChange={hostsText.set} multiline placeholder={"# 支持注释\n127.0.0.1   localhost\n::1         localhost\n127.0.0.1   *.example.com"} class="min-h-[110px] w-full py-2 font-mono leading-relaxed" />
                </SettingRow>
                <SettingRow title="TUN 排除地址" desc="在 TUN 模式下排除的 IP 地址范围，每行一个 CIDR（如 192.168.0.0/16），这些地址的流量将不经过 TUN 虚拟网卡" vertical>
                  <InputBox testID="settings-tun-exclude" value={tunExcludeText()} onChange={tunExcludeText.set} multiline placeholder={"# 支持注释\n192.168.0.0/16\n10.0.0.0/8\n172.16.0.0/12\nfc00::/7"} class="min-h-[110px] w-full py-2 font-mono leading-relaxed" />
                </SettingRow>
                <SettingRow title="链式代理" desc="SOCKS5 链式拨号。链路：本地 → 前置 → 节点 → 后置 → 目标。" vertical>
                  <View class="gap-3">
                    <View class="gap-3 rounded-[9px] border border-[#e2e5ec] bg-[#f8f9fb] p-3 dark:border-[rgba(255,255,255,0.07)] dark:bg-[rgba(255,255,255,0.02)]">
                      <View class="flex-row items-center justify-between gap-3">
                        <View class="flex-1 gap-0.5">
                          <Text class="text-[12.5px] font-medium text-[#161b24] dark:text-[#e8ecf3]">前置代理</Text>
                          <Text class="text-[11px] text-[#646f82] dark:text-[#8d99ab]">第一跳 SOCKS5，可选指定出口网卡</Text>
                        </View>
                        <Switch testID="settings-chain-front-enabled" checked={chainFrontEnabled()} onChange={chainFrontEnabled.set} />
                      </View>
                      {chainFrontEnabled() ? (
                        <View class="gap-2">
                          <View class="flex-row gap-2">
                            <View class="flex-1 gap-1">
                              <Text class="text-[11px] text-[#646f82] dark:text-[#8d99ab]">服务器</Text>
                              <InputBox testID="settings-chain-front-server" value={chainFrontServer()} onChange={chainFrontServer.set} placeholder="127.0.0.1" class="h-[34px]" />
                            </View>
                            <View class="gap-1" style={{ width: 110 }}>
                              <Text class="text-[11px] text-[#646f82] dark:text-[#8d99ab]">端口</Text>
                              <InputBox testID="settings-chain-front-port" value={chainFrontPort()} onChange={chainFrontPort.set} placeholder="1080" class="h-[34px]" />
                            </View>
                          </View>
                          <View class="flex-row gap-2">
                            <View class="flex-1 gap-1">
                              <Text class="text-[11px] text-[#646f82] dark:text-[#8d99ab]">用户名 (可选)</Text>
                              <InputBox testID="settings-chain-front-username" value={chainFrontUsername()} onChange={chainFrontUsername.set} class="h-[34px]" />
                            </View>
                            <View class="flex-1 gap-1">
                              <Text class="text-[11px] text-[#646f82] dark:text-[#8d99ab]">密码 (可选)</Text>
                              <InputBox testID="settings-chain-front-password" value={chainFrontPassword()} onChange={chainFrontPassword.set} masked class="h-[34px]" />
                            </View>
                          </View>
                          <View class="gap-1">
                            <Text class="text-[11px] text-[#646f82] dark:text-[#8d99ab]">出口网卡 (可选)</Text>
                            <SelectField testID="settings-chain-front-interface" value={chainFrontInterface()} options={nicOptions()} onChange={chainFrontInterface.set} />
                          </View>
                        </View>
                      ) : null}
                    </View>

                    <View class="gap-3 rounded-[9px] border border-[#e2e5ec] bg-[#f8f9fb] p-3 dark:border-[rgba(255,255,255,0.07)] dark:bg-[rgba(255,255,255,0.02)]">
                      <View class="flex-row items-center justify-between gap-3">
                        <View class="flex-1 gap-0.5">
                          <Text class="text-[12.5px] font-medium text-[#161b24] dark:text-[#e8ecf3]">后置代理</Text>
                          <Text class="text-[11px] text-[#646f82] dark:text-[#8d99ab]">节点之后的 SOCKS5：流量先经选中节点，再经此后置出口</Text>
                        </View>
                        <Switch testID="settings-chain-back-enabled" checked={chainBackEnabled()} onChange={chainBackEnabled.set} />
                      </View>
                      {chainBackEnabled() ? (
                        <View class="gap-2">
                          <View class="flex-row gap-2">
                            <View class="flex-1 gap-1">
                              <Text class="text-[11px] text-[#646f82] dark:text-[#8d99ab]">服务器</Text>
                              <InputBox testID="settings-chain-back-server" value={chainBackServer()} onChange={chainBackServer.set} placeholder="127.0.0.1" class="h-[34px]" />
                            </View>
                            <View class="gap-1" style={{ width: 110 }}>
                              <Text class="text-[11px] text-[#646f82] dark:text-[#8d99ab]">端口</Text>
                              <InputBox testID="settings-chain-back-port" value={chainBackPort()} onChange={chainBackPort.set} placeholder="1081" class="h-[34px]" />
                            </View>
                          </View>
                          <View class="flex-row gap-2">
                            <View class="flex-1 gap-1">
                              <Text class="text-[11px] text-[#646f82] dark:text-[#8d99ab]">用户名 (可选)</Text>
                              <InputBox testID="settings-chain-back-username" value={chainBackUsername()} onChange={chainBackUsername.set} class="h-[34px]" />
                            </View>
                            <View class="flex-1 gap-1">
                              <Text class="text-[11px] text-[#646f82] dark:text-[#8d99ab]">密码 (可选)</Text>
                              <InputBox testID="settings-chain-back-password" value={chainBackPassword()} onChange={chainBackPassword.set} masked class="h-[34px]" />
                            </View>
                          </View>
                        </View>
                      ) : null}
                    </View>

                  </View>
                </SettingRow>
                <View class="flex-row items-center justify-end gap-2 px-5 py-4">
                  <Btn testID="settings-advanced-save" text="保存设置" variant="primary" onPress={save} />
                </View>
              </Card>
            </View>
          ) : null}

          {tab() === "about" ? (
            <View class="gap-4" style={{ maxWidth: 1024 }}>
              <Card class="overflow-hidden">
                <SectionHeader title="关于 Rover" subtitle="应用信息、配置导入导出与系统集成。" />
                <SettingRow title="应用名称" desc="Rover" />
                <SettingRow title="应用版本" desc={props.data().appVersion || "unknown"} />
                <SettingRow title="配置包" desc="导出 / 导入包含服务端、策略与规则的配置 ZIP。">
                  <View class="flex-row gap-2">
                    <Btn testID="settings-export" text="导出配置" icon="download" variant="secondary" loading={exporting()} onPress={() => { void exportPack(); }} />
                    <Btn testID="settings-import" text="导入配置" icon="upload" variant="secondary" loading={importing()} onPress={() => { void importPack(); }} />
                  </View>
                </SettingRow>
              </Card>

              <Card class="overflow-hidden">
                <SectionHeader title="RoverService 与系统集成" subtitle="服务管理、系统代理、TUN 与 DNS 服务。" />
                <SettingRow title="RoverService 服务" desc="提供 TUN、DNS 服务与特权内核启停能力">
                  <View class="flex-row items-center gap-2">
                    <Text testID="service-status" class="text-[11px] text-[#646f82] dark:text-[#8d99ab]">服务：{props.data().service?.installed || props.data().service?.binaryInstalled ? (props.data().service?.running ? (props.data().service?.singboxRunning ? "运行中 · 内核已启动" : "运行中") : "已安装") : "未安装"}</Text>
                    <Btn testID="service-install" text="安装" icon="download" size="sm" variant="secondary" loading={serviceBusy() === "install"} onPress={() => { void runSafeAsync(async () => { serviceBusy.set("install"); try { await serviceAction("install"); props.onSaved(); } finally { serviceBusy.set(""); } }); }} />
                    <Btn testID="service-uninstall" text="卸载" icon="trash" size="sm" variant="secondary" loading={serviceBusy() === "uninstall"} onPress={() => { void runSafeAsync(async () => { serviceBusy.set("uninstall"); try { await serviceAction("uninstall"); props.onSaved(); } finally { serviceBusy.set(""); } }); }} />
                  </View>
                </SettingRow>
                <SettingRow title="系统代理" desc="通过系统网络设置将流量转发到本机代理端口">
                  <Switch testID="settings-proxy-toggle" checked={!!props.data().systemProxy} onChange={(next) => { void runSafeAsync(async () => { await systemProxy(next); props.onSaved(); }); }} />
                </SettingRow>
                <SettingRow title="TUN 模式" desc="通过虚拟网卡接管全局流量，需要 RoverService 支持">
                  <Switch testID="settings-tun-toggle" checked={!!props.data().tunMode} onChange={(next) => { void runSafeAsync(async () => { await tunMode(next); props.onSaved(); }); }} />
                </SettingRow>
                <SettingRow title="DNS 服务" desc="启动后为系统与策略提供 DNS 解析">
                  <View class="flex-row items-center gap-2">
                    <Text testID="dns-service-status" class="text-[11px] text-[#646f82] dark:text-[#8d99ab]">DNS：{dnsStatus()}</Text>
                    <Switch testID="dns-service-toggle" checked={dnsEnabled()} onChange={(next) => setDNSEnabled(next)} />
                    <Btn testID="dns-service-start" text="启动" size="sm" variant="secondary" onPress={() => { runSafe(() => { setDNSEnabled(true); void refreshDNSStatus(); }); props.onSaved(); }} />
                    <Btn testID="dns-service-stop" text="停止" size="sm" variant="secondary" onPress={() => { runSafe(() => { setDNSEnabled(false); void refreshDNSStatus(); }); props.onSaved(); }} />
                    <Btn testID="dns-status-refresh" text="刷新状态" icon="refresh-cw" size="sm" variant="secondary" onPress={() => { void runSafeAsync(refreshDNSStatus); }} />
                  </View>
                </SettingRow>
                <SettingRow title="DNS 服务端口" desc="DoH 监听端口与代理模式转发端口">
                  <View class="flex-row items-end gap-2">
                    <View class="gap-1">
                      <Text class="text-[10px] text-[#7c8799] dark:text-[#687386]">服务</Text>
                      <InputBox testID="dns-service-port" value={dnsPort()} onChange={dnsPort.set} placeholder="5353" class="h-[34px]" style={{ width: 84 }} />
                    </View>
                    <View class="gap-1">
                      <Text class="text-[10px] text-[#7c8799] dark:text-[#687386]">代理</Text>
                      <InputBox testID="dns-service-proxy-port" value={dnsProxyPort()} onChange={dnsProxyPort.set} placeholder="17890" class="h-[34px]" style={{ width: 84 }} />
                    </View>
                  </View>
                </SettingRow>
                <View class="flex-row items-center justify-end gap-2 px-5 py-4">
                  <Btn testID="settings-service-save" text="保存设置" variant="primary" onPress={save} />
                </View>
              </Card>
            </View>
          ) : null}
        </View>
      </Scroll>

      {configText() !== "" ? (
        <Modal
          testID="settings-config-modal"
          title="当前配置"
          width={760}
          onClose={() => configText.set("")}
          headerRight={
            <Btn
              testID="settings-config-copy"
              icon="copy"
              variant="ghost"
              size="sm"
              accessibilityLabel="复制配置"
              onPress={() => {
                try {
                  void Clipboard.writeText(configText());
                  message.set("配置已复制");
                } catch {}
              }}
            />
          }
          footer={<Btn testID="settings-config-close" text="关闭" variant="secondary" onPress={() => configText.set("")} />}
        >
          <Scroll class="rounded-[8px] border border-[#e2e5ec] bg-[#f8f9fb] p-3 dark:border-[#232a36] dark:bg-[#10141a]" style={{ maxHeight: 460 }}>
            <Text testID="settings-config" class="font-mono text-[11px] leading-relaxed text-[#3d4759] dark:text-[#b9c3d2]">{configText()}</Text>
          </Scroll>
        </Modal>
      ) : null}
      {importDone() ? (
        <Modal
          testID="settings-import-success-modal"
          title="配置已导入"
          width={420}
          onClose={() => importDone.set(false)}
          footer={<Btn testID="settings-import-success-ok" text="确定" variant="primary" onPress={() => importDone.set(false)} />}
        >
          <View class="flex-row items-start gap-2.5">
            <View class="mt-[1px]"><Icon name="circle-check" size={17} color={isDark() ? "#45cfa6" : "#128a4e"} /></View>
            <Text class="flex-1 text-[12.5px] leading-relaxed text-[#3d4759] dark:text-[#b9c3d2]">配置已导入成功。点击确定刷新页面以应用新配置。</Text>
          </View>
        </Modal>
      ) : null}
    </View>
  );
}

function App() {
  const page = signal<Page>("dashboard");
  const policies = signal<typeof import("./pages/Policies") | null>(null);
  const workspace = signal<typeof import("./pages/WorkspacePages") | null>(null);
  const live = signal<typeof import("./pages/LivePages") | null>(null);
  const stats = signal<typeof import("./pages/StatsPages") | null>(null);
  const retry = signal(0);
  const failed = signal(false);
  // An unfocused but visible window is still live. Pause the producer and
  // consumer together; retain filters, frozen snapshots and unsaved forms.
  const hidden = computed(() => lifecycle() === "background");
  const demand = computed(() => {
    if (hidden()) return "hidden";
    const current = page();
    if (current === "logs" && (logsSearchActive() || logsPaused())) return "paused";
    if (current === "connections" && connectionsPaused()) return "paused";
    return current;
  });
  effect(() => {
    const current = page();
    retry();
    failed.set(false);
    let disposed = false;
    const onError = () => { if (!disposed) failed.set(true); };
    // Each module owns a separate signal: a late load cannot remount another page.
    if (current === "policies" && !untracked(() => policies())) {
      void import("./pages/Policies").then(policies.set).catch(onError);
    } else if (["profiles", "dns", "providers"].includes(current) && !untracked(() => workspace())) {
      void import("./pages/WorkspacePages").then(workspace.set).catch(onError);
    } else if (["proxies", "logs", "connections"].includes(current) && !untracked(() => live())) {
      void import("./pages/LivePages").then(live.set).catch(onError);
    } else if (current === "stats" && !untracked(() => stats())) {
      void import("./pages/StatsPages").then(stats.set).catch(onError);
    }
    return () => { disposed = true; };
  });
  effect(() => {
    try {
      const theme = JSON.parse(allSettings())["app-theme"];
      if (theme === "light" || theme === "dark" || theme === "system") setColorScheme(theme);
    } catch {}
  });
  const revision = signal(0);
  // 每次进入页面或手动刷新时换一个数据槽，轮询直接替换槽中数据，不保留首帧大列表。
  const slot = computed(() => {
    revision();
    const current = page();
    let initial: ViewData;
    try {
      initial = JSON.parse(pageSnapshot(current));
    } catch {
      initial = { running: false, port: "7890", mode: "rule", profiles: 0, policies: 0, dnsPolicies: 0, providers: 0, profileItems: [], dnsItems: [], dnsServerItems: [], providerItems: [], proxyItems: [], logItems: [], connectionItems: [] };
    }
    return { value: signal(initial), testMode: initial.testMode };
  });
  const data = () => slot().value();
  const refresh = () => revision.update((n) => n + 1);
  effect(() => {
    if (!hidden()) return;
    const current = page();
    if (current !== "logs" && current !== "connections" && current !== "proxies") return;
    const target = slot();
    if (target.testMode) return;
    // Drop the live rows but keep the page mounted (dialogs, search, pause).
    // A frozen list has its own reference, independent of this replacement.
    target.value.update(prev => ({ ...prev, proxyItems: [], logItems: [], connectionItems: [] }));
  });
  // 只在进入首页时检测出口，不订阅轮询更新。
  let networkPage = "";
  effect(() => {
    const current = page();
    if (current !== "dashboard") {
      networkPage = "";
      return;
    }
    if (hidden() || networkPage === current) return;
    networkPage = current;
    void detectNetwork(untracked(() => data().running));
  });
  effect(() => {
    const current = demand();
    // Effects can run in either order on Windows. Activate before requesting a frame.
    setRuntimePage(current);
    if (current !== "dashboard" && current !== "logs" && current !== "connections" && current !== "settings") return;
    const target = slot();
    if (target.testMode) return;
    // 轮询走异步快照：后端在后台 goroutine 序列化，UI 线程只做轻量的 JSON 解析。
    let stopped = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const tick = async () => {
      if (stopped) return;
      let delay = current === "settings" ? 2000 : 0;
      try {
        const raw = current === "settings" ? await pageSnapshotAsync(current) : await nextLiveSnapshot(current);
        if (!stopped) target.value.set(JSON.parse(raw) as ViewData);
      } catch {
        delay = 1000;
      }
      if (!stopped) timer = setTimeout(tick, delay);
    };
    if (current === "settings") timer = setTimeout(tick, 2000);
    else void tick();
    return () => {
      stopped = true;
      if (timer !== undefined) clearTimeout(timer);
    };
  });
  // 代理页不做自动轮询：每次进入时分两步刷新。先用当前快照把节点显示出来，
  // 再让后端在后台重取一次内核数据（带 history 延迟），拿到后补上速度。
  effect(() => {
    if (demand() !== "proxies") return;
    if (untracked(() => slot().testMode)) return;
    let stopped = false;
    const timer = setTimeout(() => {
      void (async () => {
        try {
          await runtimeAction("refresh");
        } catch {}
        if (!stopped) refresh();
      })();
    }, 0);
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  });
  const content = computed<any>(() => {
    const current = page();
    if (current === "dashboard") return <DashboardPage data={data} onRefresh={refresh} />;
    if (current === "settings") return <SettingsPage data={data} onSaved={refresh} />;
    if (current === "stats") {
      const StatsPage = stats()?.StatsPage;
      if (StatsPage) return <StatsPage />;
      return <View class="flex-1 items-center justify-center">{failed() ? <Btn text="页面加载失败，重试" onPress={() => retry.update(n => n + 1)} /> : <Text>加载中…</Text>}</View>;
    }
    if (current === "policies") {
      const PoliciesPage = policies()?.PoliciesPage;
      if (PoliciesPage) return <PoliciesPage />;
    } else if (current === "proxies" || current === "logs" || current === "connections") {
      const mod = live();
      if (mod) {
        const { ProxiesPage, LogsPage, ConnectionsPage } = mod;
        if (current === "proxies") return <ProxiesPage items={() => data().proxyItems} onRefresh={refresh} />;
        if (current === "logs") return <LogsPage items={() => data().logItems} />;
        return <ConnectionsPage items={() => data().connectionItems} />;
      }
    } else {
      const mod = workspace();
      if (mod) {
        const { ProfilesPage, DnsPage, ProvidersPage } = mod;
        const d = data();
        if (current === "profiles") return <ProfilesPage items={d.profileItems} />;
        if (current === "dns") return <DnsPage items={d.dnsItems} servers={d.dnsServerItems} />;
        return <ProvidersPage items={d.providerItems} />;
      }
    }
    return <View class="flex-1 items-center justify-center">{failed() ? <Btn text="页面加载失败，重试" onPress={() => retry.update(n => n + 1)} /> : <Text>加载中…</Text>}</View>;
  });
  // 托盘由 Go 侧创建（macOS 使用模板图标自适应菜单栏明暗，Windows/Linux 直接使用图标），
  // 菜单里依赖界面状态的操作通过回调转发到这里执行。
  effect(() => {
    const switchMode = (mode: string) => {
      try {
        setSetting("dashboard-mode", mode);
        refresh();
      } catch {}
    };
    void registerTrayHandler((command: string) => {
      if (command === "dashboard") {
        page.set("dashboard");
      } else if (command === "mode:rule" || command === "mode:global" || command === "mode:direct") {
        switchMode(command.slice(5));
      } else if (command === "copy-proxy-env") {
        const url = `http://127.0.0.1:${data().port}`;
        void Clipboard.writeText(`HTTP_PROXY=${url}\nHTTPS_PROXY=${url}\nALL_PROXY=socks5://127.0.0.1:${data().port}`);
      }
    });
  });
  return (
    <View class="flex-1 flex-row bg-[#f3f4f6] dark:bg-[#0d1015]" style={{ position: "relative" }}>
      <Sidebar page={page} onSelect={page.set} running={() => data().running} />
      <View class="flex-1 flex-col" style={{ minWidth: 0, position: "relative" }}>
        <View class="flex-1" style={{ minWidth: 0 }}>
          {content()}
        </View>
        <TitleBar testID="window-titlebar" class="bg-[#f3f4f6] dark:bg-[#0d1015]" style={{ position: "absolute", top: 0, left: 0, right: 0, height: 40 }} />
      </View>
    </View>
  );
}

mount(App);
