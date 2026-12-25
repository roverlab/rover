import { Canvas, computed, effect, Overlay, Scroll, signal, View } from "nsgo";
import { Icon } from "nsgo/ui";
import { statsSnapshot } from "app/rover";
import { Btn, Card, EmptyState, PAGE_BG, PageHeader, PanelTitle, Text, isDark, mutedIcon } from "../ui";

function formatBytes(value: any): string {
  const bytes = Number(value ?? 0);
  if (!Number.isFinite(bytes) || bytes <= 0) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB"];
  const index = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1);
  const amount = bytes / Math.pow(1024, index);
  return `${Number(amount.toFixed(amount >= 100 ? 0 : 1))} ${units[index]}`;
}

// 横轴刻度：一天之内只显示时分，跨天时带上月日。
function formatAxisTime(time: any, multiDay: boolean): string {
  const date = new Date(Number(time ?? 0));
  if (Number.isNaN(date.getTime())) return "--:--";
  const clock = `${String(date.getHours()).padStart(2, "0")}:${String(date.getMinutes()).padStart(2, "0")}`;
  if (!multiDay) return clock;
  // 按天给点的曲线，时间戳都是当天零点，只标月日就够了。
  if (date.getHours() === 0 && date.getMinutes() === 0) return `${date.getMonth() + 1}/${date.getDate()}`;
  return `${date.getMonth() + 1}/${date.getDate()} ${clock}`;
}

function pad2(value: number): string {
  return value < 10 ? `0${value}` : `${value}`;
}

function dateKey(date: Date): string {
  return `${date.getFullYear()}-${pad2(date.getMonth() + 1)}-${pad2(date.getDate())}`;
}

// parseDayKey 解析 YYYY-MM-DD，不合法返回 null。
function parseDayKey(key: string): Date | null {
  const parts = String(key ?? "").split("-");
  if (parts.length !== 3) return null;
  const year = Number(parts[0]);
  const month = Number(parts[1]);
  const day = Number(parts[2]);
  if (!Number.isFinite(year) || !Number.isFinite(month) || !Number.isFinite(day)) return null;
  const date = new Date(year, month - 1, day);
  // 2026-02-30 这种会被 Date 挪到 3 月，要挡住。
  if (date.getFullYear() !== year || date.getMonth() !== month - 1 || date.getDate() !== day) return null;
  return date;
}

// dayRangeOf 从范围键里取出日期区间：days:2026-12-20:2026-12-22。
function dayRangeOf(range: string): { from: string; to: string } | null {
  const parts = String(range ?? "").split(":");
  if (parts.length !== 3 || parts[0] !== "days") return null;
  if (!parseDayKey(parts[1]) || !parseDayKey(parts[2])) return null;
  return { from: parts[1], to: parts[2] };
}

// formatDayLabel 把日期区间写成 12/20 - 12/25 这样的短标签。
function formatDayLabel(range: string): string {
  const days = dayRangeOf(range);
  if (!days) return "按日期";
  const from = parseDayKey(days.from);
  const to = parseDayKey(days.to);
  if (!from || !to) return "按日期";
  if (days.from === days.to) return `${from.getMonth() + 1}/${from.getDate()}`;
  return `${from.getMonth() + 1}/${from.getDate()} - ${to.getMonth() + 1}/${to.getDate()}`;
}

const RANGE_OPTIONS: Array<{ value: string; label: string }> = [
  { value: "10m", label: "近 10 分钟" },
  { value: "1h", label: "近 1 小时" },
  { value: "6h", label: "近 6 小时" },
  { value: "24h", label: "近 24 小时" },
  { value: "all", label: "全部" },
];

// MAX_CURVE_POINTS 是曲线在前端能画的点数上限。后端已经按分钟桶合并过一
// 次，这里再兜一层：区间再大、点数再怪，Canvas 的绘制量也锁死在这个数
// 以内，页面不会因为数据量变卡。
const MAX_CURVE_POINTS = 240;

// downsampleSeries 把曲线按段合并，段内的上传下载求和。
function downsampleSeries(points: Array<{ time: number; up: number; down: number }>, limit: number) {
  if (points.length <= limit) return points;
  const step = Math.ceil(points.length / limit);
  const out: Array<{ time: number; up: number; down: number }> = [];
  for (let index = 0; index < points.length; index += step) {
    const end = Math.min(index + step, points.length);
    let up = 0;
    let down = 0;
    for (let inner = index; inner < end; inner++) {
      up += Number(points[inner].up ?? 0);
      down += Number(points[inner].down ?? 0);
    }
    out.push({ time: Number(points[index].time ?? 0), up, down });
  }
  return out;
}

type StatsData = {
  range: string;
  series: Array<{ time: number; up: number; down: number }>;
  apps: Array<{ name: string; up: number; down: number; total: number }>;
  domains: Array<{ name: string; up: number; down: number; total: number }>;
  groups: Array<{ name: string; up: number; down: number; total: number }>;
  nodes: Array<{ name: string; up: number; down: number; total: number }>;
  totals: { up: number; down: number };
  since: number;
  buckets: number;
};

// 日期区间面板：起始、结束分开选，两边互不影响。点上面两个日期框切换在
// 改哪一端，日历上点一天就改那一端；选好之后点「确认」才应用并收起，点外
// 面或「取消」则放弃这次改动。翻月份不跟着跳，可以随便翻到要选的月份。
export function CalendarPanel(props: {
  value: () => { from: string; to: string } | null;
  maxKey: () => string;
  onPick: (from: string, to: string) => void;
  onClose: () => void;
}) {
  const today = new Date();
  const fallback = props.maxKey();
  const initial = props.value();
  const from = signal(initial?.from ?? fallback);
  const to = signal(initial?.to ?? fallback);
  // target 是日历当前在改的那一端。
  const target = signal<"from" | "to">("from");
  const anchor = parseDayKey(initial?.from ?? fallback) ?? today;
  const cursor = signal(new Date(anchor.getFullYear(), anchor.getMonth(), 1));
  const cells = computed(() => {
    const month = cursor();
    const first = new Date(month.getFullYear(), month.getMonth(), 1);
    // 周一排第一列。
    const offset = (first.getDay() + 6) % 7;
    const total = new Date(month.getFullYear(), month.getMonth() + 1, 0).getDate();
    const list: Array<{ key: string; day: number }> = [];
    for (let index = 0; index < offset; index++) list.push({ key: "", day: 0 });
    for (let day = 1; day <= total; day++) {
      list.push({ key: dateKey(new Date(month.getFullYear(), month.getMonth(), day)), day });
    }
    return list;
  });
  // 起止两端的先后由这里统一：选的时候两端各自独立，展示区间时取早的
  // 一端到晚的一端，哪边先选都不会空。
  const lowKey = computed(() => (from() <= to() ? from() : to()));
  const highKey = computed(() => (from() <= to() ? to() : from()));
  // 这三样从信号推导出来的值都要用 computed：写在组件体里只会在首次渲染
  // 求值一次，翻月份、选日期之后界面不会跟着变。
  const monthLabel = computed(() => {
    const month = cursor();
    return `${month.getFullYear()} 年 ${month.getMonth() + 1} 月`;
  });
  const atHighMonth = computed(() => {
    const month = cursor();
    const max = parseDayKey(props.maxKey());
    if (!max) return true;
    return month.getFullYear() > max.getFullYear() || (month.getFullYear() === max.getFullYear() && month.getMonth() >= max.getMonth());
  });
  const fields = computed(() => [
    { side: "from" as const, label: "起始", key: from(), id: "stats-range-start" },
    { side: "to" as const, label: "结束", key: to(), id: "stats-range-end" },
  ]);
  const shiftMonth = (delta: number) => {
    const month = cursor();
    const next = new Date(month.getFullYear(), month.getMonth() + delta, 1);
    const max = parseDayKey(props.maxKey());
    if (!max) return;
    const high = new Date(max.getFullYear(), max.getMonth(), 1);
    // 过去的日期都能选，只挡住未来的月份。
    if (next > high) return;
    cursor.set(next);
  };
  const pick = (key: string) => {
    // 只改当前选中的那一端，另一端保持不动。
    if (target() === "from") from.set(key);
    else to.set(key);
  };
  const weekdays = ["一", "二", "三", "四", "五", "六", "日"];
  return (
    <View testID="stats-calendar" class="w-[268px] gap-2 rounded-[10px] border border-[#d9dde5] bg-white p-3 shadow-[0_12px_28px_rgba(16,24,40,0.16)] dark:border-[rgba(255,255,255,0.08)] dark:bg-[#1c222e]">
      <View class="flex-row items-center gap-1.5">
        {fields().map((item) => {
          const active = target() === item.side;
          return (
            <View
              testID={item.id}
              role="button"
              accessibilityLabel={`${item.label}日期`}
              accessibilityState={{ selected: active }}
              onPress={() => target.set(item.side)}
              class={`flex-1 flex-row items-center justify-between rounded-[7px] border px-2 ${active ? "border-[#3f5ff0] bg-[#eef1fe] dark:border-[#4a68f5] dark:bg-[rgba(74,104,245,0.16)]" : "border-[#d9dde5] bg-white dark:border-[#2c3443] dark:bg-[#161b23]"}`}
              style={{ height: 32, borderRadius: 7 }}
            >
              <Text class={`text-[10px] ${active ? "text-[#2b46c8] dark:text-[#aec1ff]" : "text-[#8b96a8] dark:text-[#6b7688]"}`}>{item.label}</Text>
              <Text class={`text-[11.5px] font-medium ${active ? "text-[#2b46c8] dark:text-[#aec1ff]" : "text-[#161b24] dark:text-[#e8ecf3]"}`}>{item.key}</Text>
            </View>
          );
        })}
      </View>
      <View class="flex-row items-center justify-between">
        <View
          testID="stats-calendar-prev"
          role="button"
          accessibilityLabel="上一个月"
          onPress={() => shiftMonth(-1)}
          class="size-6 items-center justify-center rounded-[6px] hover:bg-[#f1f2f5] dark:hover:bg-[rgba(255,255,255,0.08)]"
        >
          <Icon name="chevron-left" size={14} color={mutedIcon()} />
        </View>
        <Text testID="stats-calendar-month" class="text-[12.5px] font-semibold text-[#161b24] dark:text-[#e8ecf3]">{monthLabel()}</Text>
        <View
          testID="stats-calendar-next"
          role="button"
          accessibilityLabel="下一个月"
          onPress={() => shiftMonth(1)}
          class={`size-6 items-center justify-center rounded-[6px] ${atHighMonth() ? "opacity-30" : "hover:bg-[#f1f2f5] dark:hover:bg-[rgba(255,255,255,0.08)]"}`}
        >
          <Icon name="chevron-right" size={14} color={mutedIcon()} />
        </View>
      </View>
      <View class="flex-row">
        {weekdays.map((label) => (
          <View style={{ width: 34, height: 20, alignItems: "center", justifyContent: "center" }}>
            <Text class="text-[10px] text-[#8b96a8] dark:text-[#6b7688]">{label}</Text>
          </View>
        ))}
      </View>
      <View class="flex-row flex-wrap">
        {cells().map((cell) => {
          if (cell.key === "") {
            return <View style={{ width: 34, height: 30 }} />;
          }
          const disabled = cell.key > props.maxKey();
          // 只标出当前正在选的那一端：改起始时只看起始，改结束时只看结束。
          const picked = cell.key === (target() === "from" ? from() : to());
          const text = picked
            ? "text-white"
            : disabled
              ? "text-[#c6ccd8] dark:text-[#4d566a]"
              : "text-[#161b24] dark:text-[#e8ecf3]";
          return (
            <View
              testID={`stats-day-${cell.key}`}
              role="button"
              accessibilityLabel={cell.key}
              accessibilityState={{ selected: picked }}
              onPress={() => { if (!disabled) pick(cell.key); }}
              class={`items-center justify-center rounded-[6px] ${picked ? "bg-[#3f5ff0]" : ""}`}
              style={{ width: 34, height: 30 }}
            >
              <Text class={`text-[11.5px] ${text}`}>{cell.day}</Text>
            </View>
          );
        })}
      </View>
      <View class="flex-row items-center justify-between">
        <Text class="text-[10px] text-[#8b96a8] dark:text-[#6b7688]">今天</Text>
        <Text testID="stats-calendar-today" class="text-[10px] text-[#8b96a8] dark:text-[#6b7688]">{props.maxKey()}</Text>
      </View>
      <View class="flex-row items-center justify-end gap-2">
        <Btn testID="stats-calendar-cancel" text="取消" variant="ghost" size="sm" onPress={props.onClose} />
        <Btn testID="stats-calendar-confirm" text="确认" variant="primary" size="sm" onPress={() => props.onPick(lowKey(), highKey())} />
      </View>
    </View>
  );
}

// 日期按钮 + 日历浮层。选了日期之后，范围键变成 days:起:止。
function DateRangePicker(props: { value: () => string; onPick: (from: string, to: string) => void; maxKey: () => string }) {
  const open = signal(false);
  const anchor = signal<any>(null);
  let anchorNode: any = null;
  const active = computed(() => dayRangeOf(props.value()) !== null);
  return (
    <View class="relative" ref={(r) => { anchorNode = r; }}>
      <View
        testID="stats-date-button"
        role="button"
        accessibilityLabel="按日期查看"
        onPress={() => { anchor.set(anchorNode); open.set(!open()); }}
        class={`flex-row items-center gap-1.5 rounded-[8px] border px-3 ${active() ? "border-[#3f5ff0] bg-[#eef1fe] dark:border-[#4a68f5] dark:bg-[rgba(74,104,245,0.16)]" : "border-[#d7dbe4] bg-white dark:border-[#2c3443] dark:bg-[#11151b]"}`}
        style={{ height: 38, borderRadius: 8 }}
      >
        <Icon name="calendar-clock" size={14} color={active() ? (isDark() ? "#aec1ff" : "#3450d4") : mutedIcon()} />
        <Text class={`text-[12.5px] font-medium ${active() ? "text-[#2b46c8] dark:text-[#aec1ff]" : "text-[#4f5a6d] dark:text-[#9aa6b8]"}`}>{formatDayLabel(props.value())}</Text>
      </View>
      <If when={open()}>
        <Overlay anchor={anchor()} placement="bottom" align="end" offset={6} margin={8} onPressOutside={() => open.set(false)} onCancel={() => open.set(false)}>
          <CalendarPanel
            value={() => dayRangeOf(props.value())}
            maxKey={props.maxKey}
            onPick={(from, to) => { props.onPick(from, to); open.set(false); }}
            onClose={() => open.set(false)}
          />
        </Overlay>
      </If>
    </View>
  );
}

function RangePicker(props: { value: () => string; onChange: (value: string) => void }) {
  return (
    <View class="flex-row items-center gap-[2px] self-start rounded-[8px] bg-[#e9ebf0] p-[3px] dark:bg-[#141922]">
      {RANGE_OPTIONS.map((option) => {
        const active = props.value() === option.value;
        return (
          <View
            testID={`stats-range-${option.value}`}
            role="button"
            accessibilityLabel={option.label}
            accessibilityState={{ selected: active }}
            onPress={() => props.onChange(option.value)}
            class={`flex-row items-center px-3 ${active ? "border border-[#e1e4ea] bg-white dark:border-[#333d50] dark:bg-[#232b3a]" : "border border-transparent"}`}
            style={{ height: 32, borderRadius: 7 }}
          >
            <Text class={`text-[12.5px] font-medium ${active ? "text-[#161b24] dark:text-[#e8ecf3]" : "text-[#4f5a6d] dark:text-[#9aa6b8]"}`}>{option.label}</Text>
          </View>
        );
      })}
    </View>
  );
}

function LegendChip(props: { direction: "up" | "down"; label: string; value: string }) {
  const accent = props.direction === "up" ? (isDark() ? "#a7bcff" : "#3f5ff0") : isDark() ? "#54d2ae" : "#0f8a69";
  return (
    <View class="flex-row items-center gap-1.5 rounded-[7px] border border-[#e3e6ed] bg-[#f8f9fb] px-2.5 py-1 dark:border-[#262d3a] dark:bg-[#1a202b]">
      <Icon name={props.direction === "up" ? "arrow-up" : "arrow-down"} size={11} color={accent} />
      <Text class="text-[10px] text-[#646f82] dark:text-[#8d99ab]">{props.label}</Text>
      <Text class="font-mono text-[12px] font-semibold" style={{ color: accent }}>{props.value}</Text>
    </View>
  );
}

// 流量曲线：与仪表盘实时流量同一套画法（平滑曲线 + 渐变面积），数据源换成
// 统计分钟桶的时间序列。
function TrafficCurveCard(props: { series: () => Array<{ time: number; up: number; down: number }>; totals: () => { up: number; down: number } }) {
  // 后端已经按分钟桶合并过，这里再兜一层，保证 Canvas 的绘制量锁死。
  const points = computed(() => downsampleSeries(props.series() ?? [], MAX_CURVE_POINTS));
  // 曲线左右各留的空白，画线和鼠标定位都用这个值。
  const inset = 22;
  // hover 是鼠标停在曲线上的点的下标，-1 表示没停在图上。chartWidth 由
  // draw 时记下，鼠标事件里拿它把横坐标换算成最近的点。
  const hover = signal(-1);
  const hoverLeft = signal(0);
  let chartWidth = 0;
  const active = computed(() => {
    const list = points();
    const index = hover();
    if (index < 0 || index >= list.length) return null;
    const point = list[index];
    return {
      index,
      time: Number(point.time ?? 0),
      up: Math.max(0, Number(point.up ?? 0)),
      down: Math.max(0, Number(point.down ?? 0)),
    };
  });
  const track = (event: any) => {
    const list = points();
    if (list.length === 0 || chartWidth <= 0) return;
    const x = Number(event?.position?.x ?? 0);
    const usable = Math.max(1, chartWidth - inset * 2);
    const ratio = Math.min(1, Math.max(0, (x - inset) / usable));
    hover.set(list.length === 1 ? 0 : Math.round(ratio * (list.length - 1)));
    // 提示框对齐到那个点的横坐标（不是鼠标位置），宽 132px，靠边时收进
    // 来，不顶出卡片。
    const index = hover();
    const snapped = list.length === 1 ? chartWidth - inset : inset + (index / (list.length - 1)) * usable;
    hoverLeft.set(Math.min(Math.max(8, snapped - 66), Math.max(8, chartWidth - 140)));
  };
  const max = computed(() => Math.max(1024, ...points().map((point) => Math.max(Number(point.up ?? 0), Number(point.down ?? 0)))));
  // 跨天的区间，横轴要带上月日，不然分不清是哪一天。
  const multiDay = computed(() => {
    const list = points();
    if (list.length < 2) return false;
    const first = new Date(Number(list[0].time ?? 0));
    const last = new Date(Number(list[list.length - 1].time ?? 0));
    if (Number.isNaN(first.getTime()) || Number.isNaN(last.getTime())) return false;
    return first.getFullYear() !== last.getFullYear() || first.getMonth() !== last.getMonth() || first.getDate() !== last.getDate();
  });
  const labels = computed(() => {
    const list = points();
    if (list.length === 0) return [];
    const mid = list[Math.floor((list.length - 1) / 2)];
    return [list[0].time, mid ? mid.time : list[0].time, list[list.length - 1].time];
  });
  return (
    <Card testID="stats-curve" class="overflow-hidden">
      <View class="flex-row items-center gap-3 px-4 pt-4 pb-3.5">
        <PanelTitle icon="chart-line" title="流量曲线" />
        <View class="flex-1" />
        <View class="flex-row items-center gap-2">
          <LegendChip direction="up" label="上传" value={formatBytes(props.totals()?.up ?? 0)} />
          <LegendChip direction="down" label="下载" value={formatBytes(props.totals()?.down ?? 0)} />
        </View>
      </View>
      <View
        testID="stats-curve-plot"
        class="relative flex-1 overflow-hidden border-t border-[#eef0f4] bg-[#fbfcfd] dark:border-[rgba(255,255,255,0.06)] dark:bg-[#11151b]"
        style={{ minHeight: 190 }}
        onMouseMove={track}
        onMouseLeave={() => hover.set(-1)}
      >
        <Canvas
          class="h-full w-full"
          draw={(cx, size) => {
            const width = size.width;
            const height = size.height;
            chartWidth = width;
            const baseline = height - 16;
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
            if (list.length === 0) return;
            const xFor = (index: number) => list.length === 1
              ? width - inset
              : inset + (index / (list.length - 1)) * (width - 2 * inset);
            const yFor = (index: number) => baseline - (Math.max(0, Number(list[index].up ?? 0)) / peak) * (baseline - 16);
            const drawSeries = (key: "up" | "down", stroke: string, fill: string) => {
              const yOf = (index: number) => key === "up" ? yFor(index) : baseline - (Math.max(0, Number(list[index].down ?? 0)) / peak) * (baseline - 16);
              cx.beginPath();
              cx.moveTo(xFor(0), yOf(0));
              for (let index = 1; index < list.length; index++) {
                const previousX = xFor(index - 1);
                const previousY = yOf(index - 1);
                const nextX = xFor(index);
                const nextY = yOf(index);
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
            };
            drawSeries("down", "#22a06b", isDark() ? "rgba(34,160,107,0.14)" : "rgba(34,160,107,0.09)");
            drawSeries("up", "#3f5ff0", isDark() ? "rgba(63,95,240,0.18)" : "rgba(63,95,240,0.09)");
            const end = list.length - 1;
            cx.beginPath();
            cx.arc(xFor(end), yFor(end), 2.6, 0, Math.PI * 2);
            cx.fillStyle = "#3f5ff0";
            cx.fill();
            // 鼠标停在图上时补一条竖虚线，并在上下行两条曲线上标出当前点。
            const current = active();
            if (current) {
              const x = xFor(current.index);
              cx.beginPath();
              cx.moveTo(x, 12);
              cx.lineTo(x, baseline);
              cx.strokeStyle = isDark() ? "rgba(180,192,214,0.45)" : "rgba(100,111,130,0.35)";
              cx.lineWidth = 1;
              cx.setLineDash([3, 3]);
              cx.stroke();
              cx.setLineDash([]);
              for (const dot of [
                { value: current.down, color: "#22a06b" },
                { value: current.up, color: "#3f5ff0" },
              ]) {
                const y = baseline - (dot.value / peak) * (baseline - 16);
                cx.beginPath();
                cx.arc(x, y, 3.2, 0, Math.PI * 2);
                cx.fillStyle = dot.color;
                cx.fill();
                cx.lineWidth = 1.6;
                cx.strokeStyle = isDark() ? "#11151b" : "#fbfcfd";
                cx.stroke();
              }
            }
          }}
        />
        {active() ? (
          <View
            testID="stats-curve-tooltip"
            class="absolute gap-1.5 rounded-[8px] border border-[#e2e6ee] bg-white px-2.5 py-2 shadow-[0_8px_20px_rgba(16,24,40,0.12)] dark:border-[#2c3443] dark:bg-[#1c222e]"
            style={{ top: 10, left: hoverLeft(), width: 132, pointerEvents: "none", position: "absolute" }}
          >
            <Text class="font-mono text-[10px] text-[#7c8799] dark:text-[#7c8799]">{formatAxisTime(active()?.time, multiDay())}</Text>
            <View class="flex-row items-center justify-between">
              <View class="flex-row items-center gap-1">
                <View style={{ width: 6, height: 6, borderRadius: 3, backgroundColor: "#3f5ff0" }} />
                <Text class="text-[10.5px] text-[#646f82] dark:text-[#8d99ab]">上传</Text>
              </View>
              <Text class="font-mono text-[11px] font-semibold text-[#161b24] dark:text-[#e8ecf3]">{formatBytes(active()?.up ?? 0)}</Text>
            </View>
            <View class="flex-row items-center justify-between">
              <View class="flex-row items-center gap-1">
                <View style={{ width: 6, height: 6, borderRadius: 3, backgroundColor: "#22a06b" }} />
                <Text class="text-[10.5px] text-[#646f82] dark:text-[#8d99ab]">下载</Text>
              </View>
              <Text class="font-mono text-[11px] font-semibold text-[#161b24] dark:text-[#e8ecf3]">{formatBytes(active()?.down ?? 0)}</Text>
            </View>
          </View>
        ) : null}
        {points().length === 0 ? (
          <View class="absolute inset-0 flex-row items-center justify-center" style={{ position: "absolute", top: 0, left: 0, right: 0, bottom: 0 }}>
            <Text class="text-[12px] font-medium text-[#4f5a6d] dark:text-[#b9c3d2]">暂无流量数据</Text>
          </View>
        ) : null}
      </View>
      {labels().length === 3 ? (
        <View class="flex-row items-center justify-between px-5 py-1.5">
          <Text class="font-mono text-[10px] text-[#7c8799] dark:text-[#7c8799]">{formatAxisTime(labels()[0], multiDay())}</Text>
          <Text class="font-mono text-[10px] text-[#7c8799] dark:text-[#7c8799]">{formatAxisTime(labels()[1], multiDay())}</Text>
          <Text class="font-mono text-[10px] text-[#7c8799] dark:text-[#7c8799]">{formatAxisTime(labels()[2], multiDay())}</Text>
        </View>
      ) : null}
    </Card>
  );
}

function RankRow(props: { testID: string; index: number; name: string; up: number; down: number; total: number; max: number; barTone: string }) {
  const ratio = props.max > 0 ? Math.max(0.02, Math.min(1, props.total / props.max)) : 0;
  return (
    <View testID={props.testID} class="flex-row items-center gap-2.5 border-b border-[#eef0f4] px-4 py-2.5 last:border-b-0 dark:border-[rgba(255,255,255,0.05)]">
      <View class="w-[20px] shrink-0 flex-row items-center justify-center">
        <Text class={`font-mono text-[11px] font-semibold ${props.index < 3 ? "text-[#3450d4] dark:text-[#aec1ff]" : "text-[#98a2b3] dark:text-[#6b7688]"}`}>{props.index + 1}</Text>
      </View>
      <View class="min-w-0 flex-1 gap-1">
        <Text class="text-[12px] font-medium text-[#161b24] dark:text-[#e8ecf3]" style={{ numberOfLines: 1, textOverflow: "ellipsis" }}>{props.name}</Text>
        <View class="h-[4px] w-full overflow-hidden rounded-full bg-[#eef0f4] dark:bg-[rgba(255,255,255,0.07)]">
          <View class="h-full rounded-full" style={{ width: `${Math.round(ratio * 100)}%`, backgroundColor: props.barTone }} />
        </View>
      </View>
      <View class="shrink-0 items-end gap-0.5" style={{ width: 108 }}>
        <Text class="font-mono text-[11.5px] font-semibold text-[#1e2634] dark:text-[#dfe4ec]">{formatBytes(props.total)}</Text>
        <View class="flex-row items-center gap-1.5">
          <Text class="font-mono text-[9.5px] text-[#3450d4] dark:text-[#aec1ff]">↑{formatBytes(props.up)}</Text>
          <Text class="font-mono text-[9.5px] text-[#0f7f62] dark:text-[#54d2ae]">↓{formatBytes(props.down)}</Text>
        </View>
      </View>
    </View>
  );
}

function RankingCard(props: { testID: string; icon: string; title: string; items: () => Array<{ name: string; up: number; down: number; total: number }>; empty: string; barTone: string; maxRows: number }) {
  const total = computed(() => (props.items() ?? []).length);
  const rows = computed(() => (props.items() ?? []).slice(0, props.maxRows));
  const max = computed(() => Math.max(0, ...rows().map((row) => Number(row.total ?? 0))));
  return (
    <Card testID={props.testID} class="overflow-hidden">
      <View class="flex-row items-center gap-3 px-4 pt-4 pb-3">
        <PanelTitle icon={props.icon} title={props.title} />
        <View class="flex-1" />
        {total() > 0 ? <Text class="text-[10.5px] text-[#7c8799] dark:text-[#7c8799]">共 {total()} 项</Text> : null}
      </View>
      {rows().length === 0 ? (
        <View class="border-t border-[#eef0f4] dark:border-[rgba(255,255,255,0.06)]">
          <View class="flex-col items-center gap-1 py-10">
            <Icon name={props.icon} size={16} color={mutedIcon()} />
            <Text class="text-[11.5px] text-[#636e81] dark:text-[#8d99ab]">{props.empty}</Text>
          </View>
        </View>
      ) : (
        <View class="border-t border-[#eef0f4] dark:border-[rgba(255,255,255,0.06)]">
          {rows().map((row, index) => (
            <RankRow
              testID={`${props.testID}-row-${index}`}
              index={index}
              name={row.name}
              up={Number(row.up ?? 0)}
              down={Number(row.down ?? 0)}
              total={Number(row.total ?? 0)}
              max={max()}
              barTone={props.barTone}
            />
          ))}
        </View>
      )}
    </Card>
  );
}

// 顶部概览卡：一个指标一张小卡，图标用对应方向色，备注写占比或区间。
function StatTile(props: { testID: string; icon: string; label: string; value: string; note: string; color: string; soft: string }) {
  return (
    <Card testID={props.testID} class="flex-row items-center gap-3 px-4 py-3">
      <View class="size-[34px] shrink-0 flex-row items-center justify-center rounded-[9px]" style={{ backgroundColor: props.soft }}>
        <Icon name={props.icon} size={16} color={props.color} />
      </View>
      <View class="min-w-0 flex-1 gap-0.5">
        <Text class="text-[11px] font-medium text-[#636e81] dark:text-[#8d99ab]">{props.label}</Text>
        <Text class="font-mono text-[17px] font-semibold tracking-[-0.01em] text-[#161b24] dark:text-[#e8ecf3]">{props.value}</Text>
      </View>
      <Text class="shrink-0 text-[10.5px] text-[#8b96a8] dark:text-[#7c8799]">{props.note}</Text>
    </Card>
  );
}

export function StatsPage() {
  const range = signal("1h");
  const data = signal<StatsData | null>(null);
  const loading = signal(true);
  // 统计页自轮询：每 2 秒拉一次所选时间范围的聚合快照，切换范围立即刷新。
  // 数据来自本地统计库（采集侧写入），页面只读不写。
  effect(() => {
    const current = range();
    let stopped = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const tick = async () => {
      if (stopped) return;
      try {
        const raw = await statsSnapshot(current);
        if (!stopped) {
          data.set(JSON.parse(raw) as StatsData);
          loading.set(false);
        }
      } catch {
        if (!stopped) loading.set(false);
      }
      if (!stopped) timer = setTimeout(tick, 2000);
    };
    void tick();
    return () => {
      stopped = true;
      if (timer !== undefined) clearTimeout(timer);
    };
  });
  const series = computed(() => data()?.series ?? []);
  const totals = computed(() => data()?.totals ?? { up: 0, down: 0 });
  const upTotal = computed(() => Number(totals()?.up ?? 0));
  const downTotal = computed(() => Number(totals()?.down ?? 0));
  const allTotal = computed(() => upTotal() + downTotal());
  const upShare = computed(() => (allTotal() > 0 ? Math.round((upTotal() / allTotal()) * 100) : 0));
  const rangeLabel = computed(() => {
    const current = String(data()?.range ?? "");
    if (current.startsWith("days:")) return formatDayLabel(current);
    return RANGE_OPTIONS.find((option) => option.value === current)?.label ?? "所选区间";
  });
  const apps = computed(() => data()?.apps ?? []);
  const domains = computed(() => data()?.domains ?? []);
  const groups = computed(() => data()?.groups ?? []);
  const nodes = computed(() => data()?.nodes ?? []);
  const hasData = computed(() => series().length > 0 || apps().length > 0 || domains().length > 0 || groups().length > 0 || nodes().length > 0);
  // 过去任意一天都能选，不管那天有没有历史数据；只挡住未来。
  const maxKey = computed(() => dateKey(new Date()));
  return (
    <View class={PAGE_BG}>
      <PageHeader
        title="统计"
        right={
          <View class="flex-row items-center gap-2">
            <DateRangePicker
              value={range}
              onPick={(from, to) => range.set(`days:${from}:${to}`)}
              maxKey={maxKey}
            />
            <RangePicker value={range} onChange={range.set} />
          </View>
        }
      />
      <Scroll class="flex-1">
        <View class="gap-3.5 px-7 pb-7">
          {!hasData() && !loading() ? (
            <View testID="stats-empty">
              <EmptyState
                icon="chart-column"
                title="暂无统计数据"
                detail="启动内核并产生流量后，这里会按分钟记录流量曲线，以及应用、域名、节点分组与节点排名。数据保存在本地统计库，关掉应用后继续累积：最近 7 天保留分钟明细，更早的数据按天汇总后长期保留。"
                minHeight={380}
              />
            </View>
          ) : (
            <>
              <View testID="stats-overview" style={{ display: "grid", gridTemplateColumns: "repeat(3, minmax(0, 1fr))", columnGap: 14 }}>
                <StatTile
                  testID="stats-total-up"
                  icon="arrow-up"
                  label="上传流量"
                  value={formatBytes(upTotal())}
                  note={`占 ${upShare()}%`}
                  color={isDark() ? "#a7bcff" : "#3f5ff0"}
                  soft={isDark() ? "rgba(74,104,245,0.18)" : "#eef1fe"}
                />
                <StatTile
                  testID="stats-total-down"
                  icon="arrow-down"
                  label="下载流量"
                  value={formatBytes(downTotal())}
                  note={`占 ${allTotal() > 0 ? 100 - upShare() : 0}%`}
                  color={isDark() ? "#54d2ae" : "#0f8a69"}
                  soft={isDark() ? "rgba(84,210,174,0.16)" : "#e8f6f1"}
                />
                <StatTile
                  testID="stats-total-all"
                  icon="activity"
                  label="总流量"
                  value={formatBytes(allTotal())}
                  note={rangeLabel()}
                  color={isDark() ? "#c79bf0" : "#7c4ddb"}
                  soft={isDark() ? "rgba(199,155,240,0.16)" : "#f3ecfe"}
                />
              </View>
              <TrafficCurveCard series={series} totals={totals} />
              <View testID="stats-rankings" style={{ display: "grid", gridTemplateColumns: "repeat(2, minmax(0, 1fr))", columnGap: 14, rowGap: 14 }}>
                <RankingCard
                  testID="stats-app-ranking"
                  icon="layout-grid"
                  title="应用流量排名"
                  items={apps}
                  empty="暂无应用流量记录"
                  barTone={isDark() ? "#5a76f7" : "#3f5ff0"}
                  maxRows={8}
                />
                <RankingCard
                  testID="stats-domain-ranking"
                  icon="globe"
                  title="域名流量排名"
                  items={domains}
                  empty="暂无域名流量记录"
                  barTone={isDark() ? "#54d2ae" : "#22a06b"}
                  maxRows={8}
                />
                <RankingCard
                  testID="stats-group-ranking"
                  icon="layers"
                  title="节点分组排名"
                  items={groups}
                  empty="暂无节点分组记录"
                  barTone={isDark() ? "#c79bf0" : "#8b5cf6"}
                  maxRows={8}
                />
                <RankingCard
                  testID="stats-node-ranking"
                  icon="server"
                  title="节点流量排名"
                  items={nodes}
                  empty="暂无节点流量记录"
                  barTone={isDark() ? "#f0b972" : "#d98218"}
                  maxRows={8}
                />
              </View>
            </>
          )}
        </View>
      </Scroll>
    </View>
  );
}
