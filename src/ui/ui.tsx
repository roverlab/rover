import { colorScheme, effect, Overlay, Scroll, signal, Text as NsgoText, View } from "nsgo";
import { Dialog, Input } from "nsgo/base";
import { Icon, Spinner } from "nsgo/ui";

// Regional indicator pairs need a fallback on Windows. Keep the font out of
// the dashboard bundle and use native default/monospace styles elsewhere.
const flagFamily = signal("");
let loadingFlags = false;
function flagStyle(props: any) {
  const style = props.style;
  if (style?.fontFamily) return style;
  const text = props.children;
  if (typeof text !== "string" || !/\ud83c[\udde6-\uddff]\ud83c[\udde6-\uddff]/.test(text)) return style;
  const family = flagFamily();
  if (family) return { ...style, fontFamily: family };
  if (!loadingFlags) {
    loadingFlags = true;
    void import("./flagFont").then(m => flagFamily.set(m.family)).catch(() => { loadingFlags = false; });
  }
  return style;
}

// 原生桌面风设计令牌：中性灰底、细描边、扁平强调色、克制的圆角与阴影。
export const TOKENS = {
  accent: "#3f5ff0",
  accentText: "#3450d4",
  accentSoft: "#eef1fc",
  accentBorder: "#d6ddfa",
};

export function Text(props: any) {
  return (
    <NsgoText class={props.class} testID={props.testID} style={flagStyle(props)}>
      {props.children}
    </NsgoText>
  );
}

export function isDark(): boolean {
  return colorScheme() === "dark";
}

export function accent(): string {
  return isDark() ? "#a7bcff" : "#3f5ff0";
}

export function mutedIcon(): string {
  return isDark() ? "#8b97ab" : "#6f7a8c";
}

export const PAGE_BG = "flex-1 bg-[#f3f4f6] dark:bg-[#0d1015]";

export function Card(props: { children?: any; class?: string; style?: any; testID?: string }) {
  return (
    <View
      testID={props.testID}
      class={`rounded-[12px] border border-[#e2e5ec] bg-white shadow-[0_1px_2px_rgba(16,24,40,0.04)] dark:border-[#262d3a] dark:bg-[#161b24] dark:shadow-[0_1px_2px_rgba(0,0,0,0.2)] ${props.class ?? ""}`}
      style={props.style}
    >
      {props.children}
    </View>
  );
}

export function PanelTitle(props: { icon: string; title: string; class?: string; right?: any }) {
  return (
    <View class={`flex-row items-center gap-2 ${props.class ?? ""}`}>
      <View class="size-[28px] shrink-0 flex-row items-center justify-center rounded-[7px] border border-[#e3e7f4] bg-[#f2f4fb] dark:border-[#2c3550] dark:bg-[#1c2436]">
        <Icon name={props.icon} size={14} color={accent()} />
      </View>
      <Text class="text-[13px] font-semibold tracking-[0.005em] text-[#161b24] dark:text-[#e8ecf3]">{props.title}</Text>
      {props.right}
    </View>
  );
}

export function SectionHeader(props: { title: string; subtitle?: string; right?: any }) {
  return (
    <View class="flex-row items-start justify-between gap-3 border-b border-[#eef0f4] px-5 pt-4 pb-3 dark:border-[rgba(255,255,255,0.06)]">
      <View class="gap-1">
        <Text class="text-[14px] font-semibold text-[#161b24] dark:text-[#e8ecf3]">{props.title}</Text>
        {props.subtitle ? <Text class="text-[11.5px] leading-relaxed text-[#636e81] dark:text-[#8d99ab]">{props.subtitle}</Text> : null}
      </View>
      {props.right}
    </View>
  );
}

export function ListRow(props: { children?: any; class?: string }) {
  return (
    <View class={`flex-row items-center justify-between gap-4 border-b border-[#eef0f4] px-5 py-3 dark:border-[rgba(255,255,255,0.055)] ${props.class ?? ""}`}>
      {props.children}
    </View>
  );
}

export function Btn(props: {
  text?: string;
  icon?: string;
  testID?: string;
  onPress?: () => void;
  variant?: "primary" | "secondary" | "ghost" | "danger" | "soft";
  size?: "sm" | "md" | "icon";
  disabled?: boolean;
  loading?: boolean;
  class?: string;
  accessibilityLabel?: string;
  children?: any;
}) {
  const sizeClass = props.size === "icon" ? "size-[32px]" : props.size === "sm" ? "h-[28px] px-2.5" : "h-[34px] px-3.5";
  const variant = props.variant ?? "secondary";
  const tone =
    variant === "primary"
      ? "border border-[#3f5ff0] bg-[#3f5ff0] hover:bg-[#3552db] active:bg-[#2f49c7] shadow-[0_1px_2px_rgba(16,24,40,0.08)] dark:border-[#4a68f5] dark:bg-[#4a68f5] dark:hover:bg-[#5a76f7] dark:active:bg-[#3f5cf0]"
      : variant === "danger"
        ? "border border-[#cb373f] bg-[#d6454c] hover:bg-[#c43a41] active:bg-[#b3343b] shadow-[0_1px_2px_rgba(16,24,40,0.08)] dark:border-[#b8454c] dark:bg-[#b8454c] dark:hover:bg-[#c6535a] dark:active:bg-[#a33c43]"
        : variant === "ghost"
          ? "border border-transparent bg-transparent hover:bg-[#eef0f4] active:bg-[#e7e9ee] dark:hover:bg-[rgba(255,255,255,0.06)] dark:active:bg-[rgba(255,255,255,0.1)]"
          : variant === "soft"
            ? "border border-[#d6ddfa] bg-[#eef1fc] hover:bg-[#e4e9fb] dark:border-[#31406b] dark:bg-[#1c2744] dark:hover:bg-[#223055]"
            : "border border-[#d7dbe4] bg-white shadow-[0_1px_2px_rgba(16,24,40,0.04)] hover:border-[#c3cad6] hover:bg-[#f6f7f9] active:bg-[#f0f1f4] dark:border-[#2c3443] dark:bg-[#1a202b] dark:hover:border-[#3a4558] dark:hover:bg-[#202734] dark:active:bg-[#151a24]";
  const textColor =
    variant === "primary" || variant === "danger"
      ? "text-white"
      : variant === "ghost"
        ? "text-[#3d4759] dark:text-[#b9c3d2]"
        : variant === "soft"
          ? "text-[#3450d4] dark:text-[#aec1ff]"
          : "text-[#2c3648] dark:text-[#d5dbe6]";
  const iconTone = variant === "primary" || variant === "danger" ? "#ffffff" : variant === "soft" ? (isDark() ? "#aec1ff" : "#3450d4") : mutedIcon();
  // disabled 和 loading 必须在 JSX 里直接读 props：提到函数体外面会丢掉响应式更新。
  return (
    <View
      testID={props.testID}
      role="button"
      accessibilityLabel={props.accessibilityLabel ?? props.text}
      disabled={(props.disabled ?? false) || props.loading === true}
      onPress={() => {
        if (!props.disabled && !props.loading && props.onPress) props.onPress();
      }}
      class={`flex-row items-center justify-center gap-1.5 rounded-[7px] ${sizeClass} ${tone} ${props.disabled || props.loading ? "opacity-45" : ""} ${props.class ?? ""}`}
    >
      {props.loading ? (
        <Spinner size={props.size === "sm" ? 12 : 13} tint={iconTone} />
      ) : props.icon ? (
        <Icon name={props.icon} size={props.size === "sm" ? 13 : 14} color={iconTone} />
      ) : null}
      {props.text ? <Text class={`${props.size === "sm" ? "text-[11px]" : "text-[12px]"} ${variant === "primary" || variant === "danger" ? "font-semibold" : "font-medium"} ${textColor}`}>{props.text}</Text> : null}
      {props.children}
    </View>
  );
}

export function Switch(props: { checked: boolean; onChange: (next: boolean) => void; testID?: string; size?: "sm" | "md"; accessibilityLabel?: string }) {
  const small = props.size === "sm";
  return (
    <View
      testID={props.testID}
      role="switch"
      accessibilityLabel={props.accessibilityLabel}
      accessibilityState={{ checked: props.checked }}
      onPress={() => props.onChange(!props.checked)}
      class={`flex-row items-center rounded-full border ${small ? "h-[18px] w-[32px] px-[2px]" : "h-[22px] w-[38px] px-[2px]"} ${props.checked ? "border-[#3f5ff0] bg-[#3f5ff0] dark:border-[#4a68f5] dark:bg-[#4a68f5]" : "border-[#d5dae3] bg-[#e6e8ee] dark:border-[#333c4d] dark:bg-[#2a3241]"}`}
    >
      <View
        class={`rounded-full bg-white shadow-[0_1px_2px_rgba(16,24,40,0.24)] ${small ? "size-[12px]" : "size-[16px]"}`}
        style={{ marginLeft: props.checked ? (small ? 14 : 16) : 0 }}
      />
    </View>
  );
}

export function InputBox(props: {
  testID?: string;
  value: string;
  onChange: (value: string) => void;
  placeholder?: string;
  class?: string;
  style?: any;
  multiline?: boolean;
  masked?: boolean;
  disabled?: boolean;
  accessibilityLabel?: string;
  onSubmit?: (text: string) => void;
}) {
  return (
    <Input
      testID={props.testID}
      accessibilityLabel={props.accessibilityLabel}
      value={props.value}
      onChange={({ value }) => props.onChange(value)}
      onSubmit={props.onSubmit ? ({ text }) => props.onSubmit!(text) : undefined}
      placeholder={props.placeholder}
      multiline={props.multiline}
      masked={props.masked}
      disabled={props.disabled}
      class={`rounded-[7px] border border-[#d7dbe4] bg-white px-2.5 text-[12px] text-[#161b24] placeholder:text-[#8b96a8] focus:border-[#7f97f2] dark:border-[#2c3443] dark:bg-[#11151b] dark:text-[#e8ecf3] dark:placeholder:text-[#5f6a7d] dark:focus:border-[#4a68f5] ${props.class ?? ""}`}
      style={props.style}
    />
  );
}

export function SearchInput(props: { testID: string; value: string; set: (value: string) => void; placeholder?: string; width?: number; height?: number; clearTestID?: string; onClear?: () => void }) {
  const height = props.height ?? 34;
  const width = props.width ?? 220;
  return (
    <View class="relative" style={{ width, height }}>
      <View style={{ position: "absolute", left: 9, top: Math.floor((height - 14) / 2), zIndex: 1 }}>
        <Icon name="search" size={14} color={mutedIcon()} />
      </View>
      <Input
        testID={props.testID}
        accessibilityLabel={props.placeholder ?? "搜索"}
        value={props.value}
        onChange={({ value }) => props.set(value)}
        placeholder={props.placeholder}
        class="h-full w-full rounded-[7px] border border-[#d7dbe4] bg-white pl-8 pr-8 text-[12px] text-[#161b24] placeholder:text-[#8b96a8] focus:border-[#7f97f2] dark:border-[#2c3443] dark:bg-[#11151b] dark:text-[#e8ecf3] dark:placeholder:text-[#5f6a7d] dark:focus:border-[#4a68f5]"
      />
      {props.value !== "" ? (
        <View
          testID={props.clearTestID}
          role="button"
          accessibilityLabel="清空搜索"
          onPress={() => {
            props.set("");
            if (props.onClear) props.onClear();
          }}
          style={{ position: "absolute", right: 4, top: Math.floor((height - 22) / 2), zIndex: 1, width: 22, height: 22, alignItems: "center", justifyContent: "center" }}
          class="rounded-[6px] hover:bg-[#f1f2f5] dark:hover:bg-[rgba(255,255,255,0.08)]"
        >
          <Icon name="x" size={12} color={isDark() ? "#8b97ab" : "#7f8a9c"} />
        </View>
      ) : null}
    </View>
  );
}

export function Chip(props: { text: string; tone?: "accent" | "neutral" | "success" | "warning" | "danger" | "violet"; class?: string }) {
  const tone = props.tone ?? "neutral";
  const cls =
    tone === "accent"
      ? "border-[#d6ddfa] bg-[#eef1fc] text-[#3450d4] dark:border-[#33426e] dark:bg-[#1c2744] dark:text-[#aec1ff]"
      : tone === "success"
        ? "border-[rgba(31,169,127,0.26)] bg-[rgba(31,169,127,0.10)] text-[#0d8f6c] dark:text-[#54d2ae]"
        : tone === "warning"
          ? "border-[rgba(217,165,22,0.28)] bg-[rgba(217,165,22,0.10)] text-[#a85a12] dark:text-[#e6c15e]"
          : tone === "danger"
            ? "border-[rgba(224,65,65,0.24)] bg-[rgba(224,65,65,0.08)] text-[#d03434] dark:text-[#f09d9d]"
            : tone === "violet"
              ? "border-[rgba(109,90,205,0.24)] bg-[rgba(109,90,205,0.08)] text-[#5b48b8] dark:text-[#b9abf0]"
              : "border-[#e2e5ec] bg-[#f4f5f7] text-[#4f5a6d] dark:border-[#2c3443] dark:bg-[#1c222e] dark:text-[#b9c3d2]";
  return <View class={`inline-flex items-center gap-1 self-start rounded-[5px] border px-1.5 py-[1px] ${cls} ${props.class ?? ""}`}><Text class="text-[10px] font-medium">{props.text}</Text></View>;
}

// Tracks open dialog layers so toasts render inside the topmost modal layer
// and stay above its backdrop; the page-level Toast stays hidden meanwhile.
const modalStack = signal<string[]>([]);
let modalSeq = 0;

export function DialogLayer(props: { testID: string; backdropStyle: any; children?: any }) {
  const id = `dialog-${++modalSeq}`;
  effect(() => {
    modalStack.update((list) => [...list, id]);
    return () => modalStack.update((list) => list.filter((item) => item !== id));
  });
  const isTop = () => {
    const list = modalStack();
    return list.length > 0 && list[list.length - 1] === id;
  };
  return (
    <Dialog
      testID={props.testID}
      animation="none"
      closeOnBackdropPress={false}
      closeOnEscape={false}
      backdropTestID={`${props.testID}-backdrop`}
      backdropStyle={props.backdropStyle}
      class="flex-1 items-center justify-center p-4"
    >
      {props.children}
      <If when={isTop() && toastText() !== ""}>
        <ToastView text={toastText()} />
      </If>
    </Dialog>
  );
}

export function Modal(props: {
  testID: string;
  title: string;
  subtitle?: string;
  onClose: () => void;
  width?: number;
  footer?: any;
  headerRight?: any;
  children?: any;
  bodyClass?: string;
  zIndex?: number;
}) {
  return (
    <DialogLayer testID={props.testID} backdropStyle={{ backgroundColor: "rgba(12,17,26,0.5)" }}>
      <View
        testID={`${props.testID}-backdrop-hit`}
        onPress={props.onClose}
        style={{ position: "absolute", top: 0, left: 0, right: 0, bottom: 0 }}
      />
      <View
        onPress={() => {}}
        focusable={false}
        class="overflow-hidden rounded-[14px] border border-[#dfe3ea] bg-white shadow-[0_24px_56px_rgba(9,14,24,0.24)] dark:border-[#2a3242] dark:bg-[#181d26] dark:shadow-[0_24px_56px_rgba(0,0,0,0.48)]"
        style={{ width: props.width ?? 560, maxWidth: "96%", maxHeight: "90%" }}
      >
        <View class="flex-row items-center justify-between gap-3 border-b border-[#eceef3] px-5 py-4 dark:border-[rgba(255,255,255,0.07)]">
          <View class="flex-1 gap-1">
            <Text class="text-[15px] font-semibold tracking-[-0.005em] text-[#161b24] dark:text-[#e8ecf3]">{props.title}</Text>
            {props.subtitle ? <Text class="text-[11.5px] leading-relaxed text-[#636e81] dark:text-[#8d99ab]">{props.subtitle}</Text> : null}
          </View>
          {props.headerRight}
          <View
            testID={`${props.testID}-x`}
            role="button"
            accessibilityLabel="关闭"
            onPress={props.onClose}
            class="-mr-1.5 size-[28px] flex-row items-center justify-center rounded-[7px] hover:bg-[#eef0f4] dark:hover:bg-[rgba(255,255,255,0.07)]"
          >
            <Icon name="x" size={15} color={mutedIcon()} />
          </View>
        </View>
        <Scroll style={{ maxHeight: 580 }}>
          <View class={`gap-4 p-5 ${props.bodyClass ?? ""}`}>{props.children}</View>
        </Scroll>
        {props.footer !== undefined ? (
          <View class="flex-row items-center justify-end gap-2 border-t border-[#eceef3] bg-[#fafbfc] px-5 py-3.5 dark:border-[rgba(255,255,255,0.07)] dark:bg-[#141922]">
            {props.footer}
          </View>
        ) : null}
      </View>
    </DialogLayer>
  );
}

export function ConfirmDialog(props: { testID: string; title: string; message: string; confirmText?: string; onCancel: () => void; onConfirm: () => void }) {
  return (
    <DialogLayer testID={props.testID} backdropStyle={{ backgroundColor: "rgba(12,17,26,0.46)" }}>
      <View testID={`${props.testID}-backdrop-hit`} onPress={props.onCancel} style={{ position: "absolute", top: 0, left: 0, right: 0, bottom: 0 }} />
      <View onPress={() => {}} focusable={false} class="overflow-hidden rounded-[14px] border border-[#dfe3ea] bg-white shadow-[0_24px_56px_rgba(9,14,24,0.24)] dark:border-[#2a3242] dark:bg-[#181d26]" style={{ width: 380, maxWidth: "96%" }}>
        <View class="items-center px-6 pt-6 pb-5">
          <View class="mb-3.5 size-10 flex-row items-center justify-center rounded-[10px] bg-[rgba(224,65,65,0.10)] dark:bg-[rgba(224,65,65,0.14)]">
            <Icon name="trash" size={19} color={isDark() ? "#f09d9d" : "#d03434"} />
          </View>
          <Text class="mb-1.5 text-[15px] font-semibold text-[#161b24] dark:text-[#e8ecf3]">{props.title}</Text>
          <Text class="text-center text-[12.5px] leading-relaxed text-[#4a5568] dark:text-[#b9c3d2]">{props.message}</Text>
        </View>
        <View class="flex-row items-center gap-2 border-t border-[#eceef3] bg-[#fafbfc] px-5 py-3.5 dark:border-[rgba(255,255,255,0.07)] dark:bg-[#141922]">
          <Btn testID={`${props.testID}-cancel`} text="取消" variant="ghost" class="flex-1" onPress={props.onCancel} />
          <Btn testID={`${props.testID}-confirm`} text={props.confirmText ?? "确认删除"} variant="danger" class="flex-1" onPress={props.onConfirm} />
        </View>
      </View>
    </DialogLayer>
  );
}

export function EmptyState(props: { icon?: string; title: string; detail: string; action?: () => void; actionLabel?: string; actionID?: string; actionIcon?: string; secondLabel?: string; secondAction?: () => void; secondID?: string; minHeight?: number }) {
  return (
    <View
      class="flex-col items-center justify-center gap-1.5 rounded-[12px] border border-[#e6e8ee] bg-white/60 px-6 py-10 dark:border-[#242b38] dark:bg-[#141922]/50"
      style={{ minHeight: props.minHeight ?? 300 }}
    >
      <View class="mb-2 size-[46px] flex-row items-center justify-center rounded-[12px] border border-[#e3e7f4] bg-[#f3f5fb] dark:border-[#2b3446] dark:bg-[#1b2231]">
        <Icon name={props.icon ?? "inbox"} size={20} color={isDark() ? "#8fa3d6" : "#586fbb"} />
      </View>
      <Text class="text-[14px] font-semibold text-[#161b24] dark:text-[#e8ecf3]">{props.title}</Text>
      <Text class="max-w-[400px] text-center text-[12px] leading-relaxed text-[#636e81] dark:text-[#8d99ab]">{props.detail}</Text>
      {(props.action || props.secondAction) ? (
        <View class="mt-3.5 flex-row items-center gap-2">
          {props.secondAction ? <Btn testID={props.secondID} text={props.secondLabel} icon="plus" variant="secondary" onPress={props.secondAction} /> : null}
          {props.action ? <Btn testID={props.actionID} text={props.actionLabel ?? "添加"} icon={props.actionIcon ?? "download"} variant="primary" onPress={props.action} /> : null}
        </View>
      ) : null}
    </View>
  );
}

function ToastView(props: { text: string }) {
  return (
    <View testID="toast" style={{ position: "fixed", left: 0, right: 0, bottom: 26, alignItems: "center", zIndex: 300, paddingLeft: 24, paddingRight: 24 }}>
      <View class="rounded-[8px] border border-[rgba(255,255,255,0.08)] bg-[#1d2330] px-3.5 py-2 shadow-[0_10px_28px_rgba(9,14,24,0.24)] dark:border-[rgba(0,0,0,0.08)] dark:bg-[#e8ecf3]" style={{ maxWidth: 540 }}>
        <Text testID="toast-text" class="text-center text-[12.5px] leading-relaxed text-white dark:text-[#161b24]">{props.text}</Text>
      </View>
    </View>
  );
}

export function Toast(props: { text: string }) {
  return (
    <If when={modalStack().length === 0 && props.text !== ""}>
      <ToastView text={props.text} />
    </If>
  );
}

export function PageHeader(props: { title: string; subtitle?: string; right?: any; children?: any }) {
  return (
    <View class="shrink-0 flex-row items-start justify-between gap-4 px-7 pt-9 pb-3.5">
      <View class="min-w-0 flex-1 gap-1">
        <Text class="text-[22px] font-semibold leading-[1.25] tracking-[-0.015em] text-[#161b24] dark:text-[#e8ecf3]">{props.title}</Text>
        {props.subtitle ? <Text class="text-[12px] leading-relaxed text-[#636e81] dark:text-[#8d99ab]">{props.subtitle}</Text> : null}
        {props.children}
      </View>
      {props.right ? <View class="flex-row flex-wrap items-center justify-end gap-2 pt-1.5">{props.right}</View> : null}
    </View>
  );
}

export function StatusDot(props: { on: boolean; tone?: "green" | "gray" | "yellow" | "red" }) {
  const tone = props.tone ?? (props.on ? "green" : "gray");
  const color = tone === "green" ? "#1fa97f" : tone === "yellow" ? "#d9a516" : tone === "red" ? "#e04141" : "#98a2b3";
  const ring = tone === "green" ? "rgba(31,169,127,0.16)" : tone === "red" ? "rgba(224,65,65,0.14)" : tone === "yellow" ? "rgba(217,165,22,0.16)" : "rgba(152,162,179,0.16)";
  return (
    <View class="size-[12px] flex-row items-center justify-center rounded-full" style={{ backgroundColor: ring }}>
      <View class="size-[6px] rounded-full" style={{ backgroundColor: color }} />
    </View>
  );
}

export function Divider() {
  return <View class="h-3 w-px bg-[#dfe2e8] dark:bg-[rgba(255,255,255,0.1)]" />;
}

export const toastText = signal("");
let toastTimer: any = null;
export function showToast(text: string) {
  toastText.set(text);
  if (toastTimer) clearTimeout(toastTimer);
  toastTimer = setTimeout(() => toastText.set(""), 2600);
}

export type SelectOption = { value: string; label: string; hint?: string };

export function SelectField(props: {
  testID?: string;
  value: string;
  options: SelectOption[];
  onChange: (value: string) => void;
  placeholder?: string;
  hint?: string;
  compact?: boolean;
  menuWidth?: number;
}) {
  const open = signal(false);
  const current = () => props.options.find((option) => option.value === props.value);
  let anchor: any = null;
  return (
    <View class="gap-1.5">
      <View class="relative" ref={(r) => (anchor = r)}>
        <View
          testID={props.testID}
          role="button"
          accessibilityLabel={current()?.label ?? props.placeholder ?? "请选择"}
          onPress={() => open.set(!open())}
          class={`min-h-[34px] flex-row items-center justify-between gap-2 rounded-[7px] border border-[#d7dbe4] bg-white px-2.5 hover:border-[#c3cad6] dark:border-[#2c3443] dark:bg-[#11151b] dark:hover:border-[#3a4558] ${props.compact ? "py-1.5" : "py-2"}`}
        >
          <Text class={`flex-1 text-[12px] ${current() ? "text-[#161b24] dark:text-[#e8ecf3]" : "text-[#8b96a8] dark:text-[#7c889c]"}`} style={{ numberOfLines: 1 }}>
            {current()?.label ?? props.placeholder ?? "请选择"}
          </Text>
          <Icon name={open() ? "chevron-up" : "chevron-down"} size={13} color={mutedIcon()} />
        </View>
        <If when={open()}>
          <Overlay
            anchor={anchor}
            placement="bottom"
            align="start"
            offset={4}
            margin={8}
            onPressOutside={() => open.set(false)}
            onCancel={() => open.set(false)}
            style={{ width: props.menuWidth ?? 200 }}
            class="overflow-hidden rounded-[9px] border border-[#dfe3ea] bg-white p-1 shadow-[0_10px_28px_rgba(16,24,40,0.14)] dark:border-[#2a3242] dark:bg-[#1c222e]"
          >
            <Scroll class="max-h-[200px]">
              <View>
                {props.options.length === 0 ? (
                  <Text class="px-2 py-2 text-[12px] text-[#8b96a8] dark:text-[#7c889c]">暂无可选项</Text>
                ) : null}
                {props.options.map((option) => (
                  <View
                    testID={props.testID ? `${props.testID}-option-${option.value}` : undefined}
                    role="option"
                    accessibilityLabel={option.label}
                    onPress={() => {
                      props.onChange(option.value);
                      open.set(false);
                    }}
                    class="flex-row items-center justify-between gap-2 rounded-[6px] px-2.5 py-1.5 hover:bg-[#f1f2f5] dark:hover:bg-[rgba(255,255,255,0.06)]"
                  >
                    <View class="flex-1 gap-0.5" style={{ minWidth: 0 }}>
                      <Text class="text-[12px] text-[#161b24] dark:text-[#e8ecf3]">{option.label}</Text>
                      {option.hint ? <Text class="text-[10px] text-[#768193] dark:text-[#8d99ab]">{option.hint}</Text> : null}
                    </View>
                    {props.value === option.value ? <Icon name="check" size={13} color={isDark() ? "#aec1ff" : "#3450d4"} /> : null}
                  </View>
                ))}
              </View>
            </Scroll>
          </Overlay>
        </If>
      </View>
      {props.hint ? <Text class="text-[11px] leading-relaxed text-[#768193] dark:text-[#8d99ab]">{props.hint}</Text> : null}
    </View>
  );
}

export function MultiLineServerField(props: {
  testID: string;
  label: string;
  value: string;
  onChange: (value: string) => void;
  placeholder?: string;
  hint?: string;
  required?: boolean;
}) {
  const draft = signal("");
  const entries = () => String(props.value ?? "").split(",").map((entry) => entry.trim()).filter(Boolean);
  const append = (raw: string) => {
    const value = raw.trim();
    if (!value) return;
    props.onChange([...entries(), value].join(", "));
    draft.set("");
  };
  const remove = (index: number) => props.onChange(entries().filter((_, i) => i !== index).join(", "));
  return (
    <View class="gap-1.5">
      <View class="flex-row items-center gap-1.5">
        <Text class="text-[12px] font-medium text-[#374254] dark:text-[#b9c3d2]">{props.label}</Text>
        {props.required ? <Text class="text-[12px] text-[#d03434] dark:text-[#f09d9d]">*</Text> : null}
        <Text class="text-[10px] text-[#768193] dark:text-[#8d99ab]">({entries().length})</Text>
      </View>
      {entries().length > 0 ? (
        <View class="overflow-hidden rounded-[8px] border border-[#dfe3ea] dark:border-[rgba(255,255,255,0.08)]">
          {entries().map((entry, index) => (
            <View class="flex-row items-center gap-2 border-b border-[#eef0f4] px-2.5 py-1.5 dark:border-[rgba(255,255,255,0.06)]">
              <Text class="w-4 text-[10px] text-[#768193] dark:text-[#8d99ab]">{index + 1}</Text>
              <Text class="flex-1 font-mono text-[11px] text-[#161b24] dark:text-[#e8ecf3]">{entry}</Text>
              <View testID={`${props.testID}-remove-${index}`} role="button" accessibilityLabel="删除地址" onPress={() => remove(index)} class="size-5 flex-row items-center justify-center rounded-[5px] hover:bg-[rgba(224,65,65,0.08)] dark:hover:bg-[rgba(224,65,65,0.16)]">
                <Icon name="x" size={12} color={isDark() ? "#f09d9d" : "#e04141"} />
              </View>
            </View>
          ))}
        </View>
      ) : null}
      <View class="flex-row items-center gap-1.5">
        <InputBox
          testID={`${props.testID}-input`}
          value={draft()}
          onChange={draft.set}
          placeholder={props.placeholder ?? "输入地址，回车添加"}
          class="h-8 flex-1 font-mono text-[11px]"
          onSubmit={(text) => append(text)}
        />
        <Btn testID={`${props.testID}-add`} text="添加" icon="plus" size="sm" variant="secondary" onPress={() => append(draft())} />
      </View>
      {props.hint ? <Text class="text-[11px] leading-relaxed text-[#768193] dark:text-[#8d99ab]">{props.hint}</Text> : null}
    </View>
  );
}

export type RuleSetGroup = { groupKey: string; displayName: string; items: Array<Record<string, any>> };

export function RuleSetPickerModal(props: {
  testID?: string;
  title?: string;
  groups: RuleSetGroup[];
  selected: string[];
  onConfirm: (ids: string[]) => void;
  onClose: () => void;
}) {
  const testID = props.testID ?? "rule-set-picker";
  const query = signal("");
  const activeTab = signal("");
  const localSelected = signal<string[]>([...props.selected]);
  const filteredGroups = () => {
    const keyword = query().trim().toLowerCase();
    if (!keyword) return props.groups;
    return props.groups
      .map((group) => ({
        ...group,
        items: group.items.filter((item) => String(item.name ?? "").toLowerCase().includes(keyword) || String(item.id ?? "").toLowerCase().includes(keyword)),
      }))
      .filter((group) => group.items.length > 0);
  };
  const currentKey = () => {
    const groups = filteredGroups();
    if (groups.length === 0) return "";
    const preferred = activeTab();
    return groups.some((group) => group.groupKey === preferred) ? preferred : groups[0].groupKey;
  };
  const currentItems = () => {
    const group = filteredGroups().find((entry) => entry.groupKey === currentKey());
    return group ? group.items : [];
  };
  const toggle = (id: string) => {
    localSelected.set(localSelected().includes(id) ? localSelected().filter((value) => value !== id) : [...localSelected(), id]);
  };
  const countInGroup = (group: RuleSetGroup) => group.items.filter((item) => localSelected().includes(String(item.id))).length;
  return (
    <Modal
      testID={testID}
      title={props.title ?? "选择规则集"}
      width={768}
      zIndex={260}
      onClose={props.onClose}
      footer={
        <>
          <Text class="mr-auto text-[12px] text-[#636e81] dark:text-[#8d99ab]">已选择 {localSelected().length} 个规则集</Text>
          <Btn testID={`${testID}-cancel`} text="取消" variant="ghost" onPress={props.onClose} />
          <Btn
            testID={`${testID}-confirm`}
            text="确认"
            variant="primary"
            onPress={() => {
              props.onConfirm([...localSelected()]);
              props.onClose();
            }}
          />
        </>
      }
    >
      <View class="gap-3">
        <SearchInput testID={`${testID}-search`} value={query()} set={query.set} placeholder="搜索规则集名称或 ID..." width={280} height={34} />
        {filteredGroups().length > 0 ? (
          <Scroll class="flex-row" style={{ maxHeight: 40 }}>
            <View class="flex-row items-center gap-[2px] rounded-[8px] bg-[#f1f2f5] p-[3px] dark:bg-[rgba(255,255,255,0.05)]" style={{ flexWrap: "nowrap" }}>
              {filteredGroups().map((group) => {
                const active = currentKey() === group.groupKey;
                return (
                  <View
                    testID={`${testID}-tab-${group.groupKey}`}
                    role="tab"
                    accessibilityState={{ selected: active }}
                    onPress={() => activeTab.set(group.groupKey)}
                    class={`h-[28px] flex-row items-center gap-1.5 rounded-[6px] px-2.5 ${active ? "border border-[#e1e4ea] bg-white dark:border-[#333d50] dark:bg-[#232b3a]" : "border border-transparent"}`}
                  >
                    <Text class={`text-[12px] font-medium ${active ? "text-[#161b24] dark:text-[#e8ecf3]" : "text-[#4f5a6d] dark:text-[#b9c3d2]"}`}>{group.displayName}</Text>
                    <Text class="text-[10px] text-[#768193] dark:text-[#8d99ab]">({countInGroup(group)}/{group.items.length})</Text>
                  </View>
                );
              })}
            </View>
          </Scroll>
        ) : null}
        <Scroll style={{ maxHeight: 340 }}>
          {filteredGroups().length === 0 ? (
            <View class="items-center justify-center gap-2 py-10">
              <Icon name="search-x" size={20} color={mutedIcon()} />
              <Text class="text-[12px] text-[#636e81] dark:text-[#8d99ab]">{query().trim() ? "未找到匹配的规则集" : "暂无规则集"}</Text>
            </View>
          ) : (
            <View class="flex-row flex-wrap gap-1.5">
              {currentItems().map((item) => {
                const id = String(item.id ?? "");
                const on = localSelected().includes(id);
                return (
                  <View
                    testID={`${testID}-item-${id}`}
                    role="checkbox"
                    accessibilityLabel={String(item.name ?? id)}
                    accessibilityState={{ checked: on }}
                    onPress={() => toggle(id)}
                    class={`flex-row items-center gap-1.5 rounded-[7px] border px-2.5 py-1.5 ${on ? "border-[#c3cdf6] bg-[#eef1fc] dark:border-[#3a4c80] dark:bg-[#1c2744]" : "border-[#e2e5ec] bg-white hover:bg-[#f6f7f9] dark:border-[#2a3242] dark:bg-[rgba(255,255,255,0.02)] dark:hover:bg-[rgba(255,255,255,0.05)]"}`}
                  >
                    <View class={`size-[14px] flex-row items-center justify-center rounded-[4px] border ${on ? "border-[#3f5ff0] bg-[#3f5ff0] dark:border-[#5a76f7] dark:bg-[#4a68f5]" : "border-[#b9c2d2] dark:border-[#3a4558]"}`}>
                      {on ? <Icon name="check" size={9} color="#ffffff" /> : null}
                    </View>
                    <Text class={`text-[12px] ${on ? "font-medium text-[#161b24] dark:text-[#e8ecf3]" : "text-[#2c3648] dark:text-[#d5dbe6]"}`}>{String(item.name ?? id)}</Text>
                    {item.enabled === false ? <Text class="text-[10px] text-[#8b96a8] dark:text-[#7c889c]">已禁用</Text> : null}
                  </View>
                );
              })}
            </View>
          )}
        </Scroll>
      </View>
    </Modal>
  );
}

export function AlertDialog(props: { testID?: string; title?: string; message: string; onClose: () => void; confirmText?: string }) {
  const testID = props.testID ?? "alert-dialog";
  return (
    <Modal
      testID={testID}
      title={props.title ?? "提示"}
      width={420}
      zIndex={240}
      onClose={props.onClose}
      footer={<Btn testID={`${testID}-ok`} text={props.confirmText ?? "确定"} variant="primary" onPress={props.onClose} />}
    >
      <View class="flex-row items-start gap-2.5">
        <View class="mt-[1px]"><Icon name="circle-alert" size={17} color={isDark() ? "#f09d9d" : "#d03434"} /></View>
        <Text class="flex-1 text-[12.5px] leading-relaxed text-[#3d4759] dark:text-[#b9c3d2]">{props.message}</Text>
      </View>
    </Modal>
  );
}
