import { expect, open, test } from "nsgo/test";
import { networkCheckCount, noteConfigEvent, replaceCollection, resetTestState, runtimeAction, saveSettings, setTestConnections, setTestDownloadDelay, setTestKernelLog, setTestProxies, setTestStats, snapshot } from "app/rover";

test("does not show a config loader animation for generate events", async () => {
  await resetTestState();
  const app = await open("../ui/App.tsx", { width: 1180, height: 760 });
  await app.waitFor("id:dashboard-toggle");
  noteConfigEvent("generate-start");
  await app.wait(150);
  expect(app.shows("id:config-loader-overlay")).toBe(false);
  expect(app.shows("id:config-loader-bar")).toBe(false);
  noteConfigEvent("generate-end");
});

test("persists DNS server and rule provider order", async () => {
  resetTestState();
  const records = [{ id: "first", name: "First" }, { id: "second", name: "Second" }];
  replaceCollection("dnsServers", JSON.stringify(records));
  replaceCollection("ruleProviders", JSON.stringify(records));
  const app = await open("../ui/App.tsx", { width: 1180, height: 760 });
  await app.press("id:nav-dns");
  await app.press("id:dns-servers-add");
  await app.waitFor("id:dns-servers-dialog");
  await app.press("id:dns-server-order-0-down");
  expect(JSON.parse(snapshot()).dnsServerItems[0].id).toBe("second");
  await app.press("id:dns-servers-dialog-x");
  await app.press("id:nav-providers");
  await app.press("id:provider-order-0");
  await app.waitFor("id:provider-order-0-down");
  await app.press("id:provider-order-0-down");
  expect(JSON.parse(snapshot()).providerItems[0].id).toBe("second");
  resetTestState();
});

test("shows up/down menus on profile and DNS policy reorder handles", async () => {
  await resetTestState();
  const profiles = [{ id: "p1", name: "订阅一", type: "local", url: "" }, { id: "p2", name: "订阅二", type: "local", url: "" }];
  replaceCollection("profiles", JSON.stringify(profiles));
  const policies = [{ id: "d1", name: "策略一", enabled: true }, { id: "d2", name: "策略二", enabled: true }];
  replaceCollection("dnsPolicies", JSON.stringify(policies));
  const app = await open("../ui/App.tsx", { width: 1180, height: 760 });

  await app.press("id:nav-profiles");
  await app.waitFor("id:profile-order-0");
  await app.press("id:profile-order-0");
  await app.waitFor("id:profile-order-0-up");
  await app.waitFor("id:profile-order-0-down");
  expect(app.shows("text:置顶")).toBe(true);
  expect(app.shows("text:置底")).toBe(true);
  await app.press("id:profile-order-0-down");
  await app.waitUntil(() => JSON.parse(snapshot()).profileItems[0].id === "p2");
  await app.press("id:profile-handle-1");
  await app.waitFor("id:profile-order-1-up");
  await app.press("id:profile-up-1");
  await app.waitUntil(() => JSON.parse(snapshot()).profileItems[0].id === "p1");

  await app.press("id:nav-dns");
  await app.waitFor("id:dns-order-0");
  await app.press("id:dns-order-0");
  await app.waitFor("id:dns-order-0-down");
  await app.waitFor("id:dns-order-0-top");
  expect(app.shows("id:dns-order-0-bottom")).toBe(true);
  await app.press("id:dns-order-0-down");
  await app.waitUntil(() => JSON.parse(snapshot()).dnsItems[0].id === "d2");
  await app.press("id:dns-up-1");
  await app.waitFor("id:dns-order-1-up");
  await app.press("id:dns-order-1-up");
  await app.waitUntil(() => JSON.parse(snapshot()).dnsItems[0].id === "d1");
  await resetTestState();
});

test("navigates the complete native shell", async () => {
  const app = await open("../ui/App.tsx", { width: 1180, height: 760 });
  expect(app.shows("text:仪表盘")).toBe(true);
  await app.waitFor("id:dashboard-traffic");
  await app.press("id:nav-settings");
  await app.waitFor("id:settings-launch-at-login");
  await app.press("id:settings-launch-at-login");
  await app.press("id:nav-profiles");
  await app.waitFor("text:订阅");
  await app.press("id:profiles-add");
  await app.waitFor("id:profiles-dialog");
  await app.type("id:profiles-dialog-input", "测试订阅");
  await app.press("id:profiles-dialog-save");
  await app.waitFor("text:测试订阅");

  await app.press("id:nav-dns");
  await app.waitFor("text:DNS 策略");
  expect(app.shows("id:dns-settings-dialog")).toBe(false);
  await app.press("id:dns-settings");
  await app.waitFor("id:dns-settings-save");
  await app.press("id:dns-settings-dialog-x");
  await app.press("id:dns-add");
  await app.waitFor("id:dns-dialog");
  await app.type("id:dns-dialog-input", "测试 DNS");
  await app.press("id:dns-dialog-save");
  await app.waitFor("text:测试 DNS");
  await app.press("id:dns-servers-add");
  await app.waitFor("id:dns-servers-dialog");
  await app.press("id:dns-server-add");
  await app.waitFor("id:dns-server-form-dialog");
  await app.type("id:dns-server-name", "公共 DNS");
  await app.type("id:dns-server-address", "223.5.5.5");
  await app.press("id:dns-server-save");
  await app.waitFor("text:公共 DNS");
  await app.press("id:dns-servers-dialog-x");
  await app.waitFor("id:dns-servers-dialog", { state: "gone" });
  await app.press("id:dns-edit-0");
  expect(app.shows("id:dns-dialog-domain")).toBe(false);
  await app.press("id:dns-dialog-save");
  const savedDnsPolicy = JSON.parse(snapshot()).dnsItems.find((item: any) => item.name === "测试 DNS");
  expect(savedDnsPolicy.domain === undefined).toBe(true);

  await app.press("id:nav-providers");
  await app.waitFor("text:规则集");
  await app.waitFor("id:providers-download-all");
  await app.press("id:providers-add");
  await app.waitFor("id:providers-dialog");
  await app.press("id:providers-type-local");
  await app.waitFor("id:providers-logic-open");
  await app.press("id:providers-logic-open");
  await app.waitFor("id:providers-rule-editor");
  await app.press("id:providers-rule-editor-cancel");
  await app.waitFor("id:providers-rule-editor", { state: "gone" });
  await app.type("id:providers-dialog-input", "测试规则集");
  expect(app.enabled("id:providers-dialog-save")).toBe(false);
  await app.press("id:providers-logic-open");
  await app.waitFor("id:providers-rule-editor");
  await app.press("id:visual-add-root");
  await app.press("id:visual-field-0");
  await app.waitFor("id:visual-option-0-domainSuffix");
  await app.press("id:visual-option-0-domainSuffix");
  await app.type("id:visual-value-0", "example.com");
  await app.press("id:providers-rule-editor-confirm");
  await app.waitFor("id:providers-rule-editor", { state: "gone" });
  expect(app.texts().join("\n")).toContain("example.com");
  expect(app.enabled("id:providers-dialog-save")).toBe(true);
  await app.press("id:providers-dialog-save");
  await app.waitFor("id:providers-dialog", { state: "gone" });
  await app.waitFor("text:测试规则集");
  const addedIndex = JSON.parse(snapshot()).providerItems.findIndex((item: any) => item.name === "测试规则集");
  expect(addedIndex >= 0).toBe(true);
  await app.press(`id:provider-more-${addedIndex}`);
  await app.waitFor(`id:provider-view-${addedIndex}`);
  await app.press(`id:provider-view-${addedIndex}`);
  await app.waitFor("id:provider-view-dialog");
  await app.waitFor("id:provider-view-content");
  expect(app.texts().join("\n")).toContain("example.com");
  await app.press("id:provider-view-dialog-x");
  await app.waitFor("id:provider-view-dialog", { state: "gone" });
});

test("covers every native page and key UI surface", async () => {
  const app = await open("../ui/App.tsx", { width: 1180, height: 760 });
  const pages: Array<[string, string]> = [
    ["dashboard", "仪表盘"], ["proxies", "代理"], ["profiles", "订阅"], ["logs", "日志"],
    ["connections", "连接"], ["stats", "统计"], ["policies", "策略"], ["dns", "DNS 策略"], ["providers", "规则集"], ["settings", "设置"],
  ];
  for (const [id, title] of pages) {
    await app.press(`id:nav-${id}`);
    await app.waitFor(`text:${title}`);
  }
  await app.press("id:nav-proxies");
  await app.waitFor("id:proxies-test-all");
  await app.press("id:nav-logs");
  await app.waitFor("id:logs-search");
  await app.press("id:nav-connections");
  await app.waitFor("id:connections-search");
  await app.press("id:nav-settings");
  await app.waitFor("id:settings-port");
  expect(app.shows("id:settings-language-zh")).toBe(false);
  expect(app.shows("id:settings-language-en")).toBe(false);
  await app.press("id:settings-tab-about");
  await app.waitFor("id:service-install");
  expect(app.shows("id:settings-export")).toBe(true);
  expect(app.shows("id:settings-import")).toBe(true);
  expect(app.shows("id:network-direct-check")).toBe(false);
  expect(app.shows("id:network-proxy-check")).toBe(false);
  await app.waitFor("id:settings-tun-toggle");
  await app.press("id:service-install");
  await app.press("id:settings-tun-toggle");
  await app.press("id:settings-proxy-toggle");
  await app.press("id:dns-service-start");
  await app.press("id:dns-status-refresh");
  await app.waitFor("text:DNS：运行中");
  await app.press("id:dns-service-stop");
});

test("switches dashboard outbound mode and detects the exit", async () => {
  await resetTestState();
  const app = await open("../ui/App.tsx", { width: 1180, height: 760 });
  await app.waitFor("id:dashboard-mode-rule");
  expect(app.shows("id:sidebar-theme-light")).toBe(false);
  expect(app.shows("id:sidebar-theme-dark")).toBe(false);
  // 进入首页自动触发一次网络检测，IP 与自定义国家文字各显示一次
  await app.waitFor("id:dashboard-network");
  await app.waitUntil(() => (app.texts().join("\n")).includes("203.0.113.8"));
  expect(app.texts().join("\n").includes("Direct")).toBe(true);
  expect(app.shows("id:dashboard-network-country")).toBe(true);
  // 自动检测只在进入首页时触发一次，后续刷新/模式切换不再重复请求
  await app.waitUntil(() => Number(networkCheckCount()) === 1);
  await app.press("id:dashboard-mode-global");
  await app.waitFor("text:已切换到全局模式");
  await app.wait(250);
  expect(Number(networkCheckCount())).toBe(1);
  // 离开再回到首页时重新自动检测一次
  await app.press("id:nav-proxies");
  await app.waitFor("id:proxies-test-all");
  await app.press("id:nav-dashboard");
  await app.waitFor("id:dashboard-network");
  await app.waitUntil(() => Number(networkCheckCount()) === 2);
  await app.press("id:dashboard-toggle");
  await app.waitFor("text:运行中");
  await app.press("id:dashboard-toggle");
  await app.waitFor("text:已停止");
  expect(app.texts().join("\n").includes("出口检测完成")).toBe(false);
  await app.press("id:dashboard-system-proxy");
  expect(JSON.parse(snapshot()).systemProxy).toBe(true);
  await app.press("id:nav-settings");
  await app.waitFor("id:settings-tab-about");
  await app.press("id:settings-tab-about");
  await app.waitFor("id:service-install");
  await app.press("id:service-install");
  expect(JSON.parse(snapshot()).service.installed).toBe(true);
  await app.press("id:nav-dashboard");
  await app.waitFor("id:dashboard-tun");
  await app.press("id:dashboard-tun");
  await app.waitFor("text:TUN 已启用");
});

test("only toggles the port-mode core", async () => {
  await resetTestState();
  const app = await open("../ui/App.tsx", { width: 1180, height: 760 });
  expect(app.texts().join("\n")).toContain("已停止");
  await app.press("id:dashboard-toggle");
  await app.waitFor("text:运行中");
  await app.press("id:dashboard-toggle");
  await app.waitFor("text:已停止");
  await app.press("id:nav-settings");
  await app.waitFor("id:settings-port");
  await app.waitUntil(() => (app.value("id:settings-port") ?? "").length > 0);
  expect(app.value("id:settings-port")).toBe("7890");
  await app.clear("id:settings-port");
  await app.type("id:settings-port", "8080");
  await app.press("id:settings-server-save");
  await app.waitUntil(() => (app.value("id:settings-message") ?? "").includes("设置已保存"));
  await app.press("id:settings-view-config");
  await app.waitFor("id:settings-config");
  expect(app.value("id:settings-config")).toContain("mixed");
  await app.press("id:settings-config-close");
  await app.waitFor("id:settings-config-modal", { state: "gone" });
});

test("installs RoverService on first dashboard TUN toggle", async () => {
  await resetTestState();
  const app = await open("../ui/App.tsx", { width: 1180, height: 760 });
  await app.waitFor("id:dashboard-tun");
  expect(JSON.parse(snapshot()).service.installed).toBe(false);
  await app.press("id:dashboard-tun");
  await app.waitFor("text:TUN 已启用");
  const state = JSON.parse(snapshot());
  expect(state.service.installed).toBe(true);
  expect(state.tunMode).toBe(true);
  await resetTestState();
});

test("validates and saves a DNS server through the add modal and edits service settings", async () => {
  await resetTestState();
  const app = await open("../ui/App.tsx", { width: 1180, height: 760 });
  await app.press("id:nav-dns");
  await app.press("id:dns-servers-add");
  await app.waitFor("id:dns-servers-dialog");
  await app.press("id:dns-server-add");
  await app.waitFor("id:dns-server-form-dialog");

  await app.press("id:dns-server-save");
  await app.waitFor("id:dns-server-error-dialog");
  await app.press("id:dns-server-error-dialog-ok");
  await app.waitFor("id:dns-server-error-dialog", { state: "gone" });

  await app.type("id:dns-server-name", "公共 DNS");
  expect(app.value("id:dns-server-name")).toBe("公共 DNS");
  await app.type("id:dns-server-address", "223.5.5.5");
  expect(app.value("id:dns-server-address")).toBe("223.5.5.5");
  await app.press("id:dns-server-type");
  await app.waitFor("id:dns-server-type-option-https");
  await app.press("id:dns-server-type-option-https");
  await app.waitFor("id:dns-server-path");
  await app.press("id:dns-server-save");
  await app.waitFor("text:公共 DNS");

  await app.press("id:dns-server-edit-0");
  await app.waitFor("id:dns-server-form-dialog");
  expect(app.value("id:dns-server-name")).toBe("公共 DNS");
  expect(app.value("id:dns-server-path")).toBe("/dns-query");
  await app.press("id:dns-server-cancel");
  await app.waitFor("id:dns-server-form-dialog", { state: "gone" });

  expect(app.shows("id:dns-service-settings-open")).toBe(false);
  await app.press("id:dns-servers-dialog-x");
  await app.waitFor("id:dns-servers-dialog", { state: "gone" });
  // DNS 服务端口统一在设置页「关于 → RoverService 与系统集成」修改
  await app.press("id:nav-settings");
  await app.press("id:settings-tab-about");
  await app.waitFor("id:dns-service-port");
  expect(app.value("id:dns-service-port")).toBe("5353");
  await app.clear("id:dns-service-port");
  await app.type("id:dns-service-port", "5354");
  await app.clear("id:dns-service-proxy-port");
  await app.type("id:dns-service-proxy-port", "17891");
  expect(app.shows("id:dns-service-ports-save")).toBe(false);
  await app.press("id:settings-service-save");
  await app.waitUntil(() => (app.value("id:settings-message") ?? "").includes("设置已保存"));
  expect(JSON.parse(snapshot()).settings["dns-server-port"]).toBe("5354");
  expect(JSON.parse(snapshot()).settings["dns-proxy-port"]).toBe("17891");
  await resetTestState();
});

test("selects DNS policy rule sets and edits rules in modals", async () => {
  await resetTestState();
  const app = await open("../ui/App.tsx", { width: 1180, height: 760 });
  await app.press("id:nav-dns");
  await app.press("id:dns-add");
  await app.waitFor("id:dns-dialog");
  await app.type("id:dns-dialog-input", "带规则 DNS");
  await app.press("id:dns-dialog-rulesets-trigger");
  await app.waitFor("id:dns-ruleset-picker");
  await app.press("id:dns-ruleset-picker-tab-custom");
  await app.waitFor("id:dns-ruleset-picker-item-Apple");
  await app.press("id:dns-ruleset-picker-item-Apple");
  await app.press("id:dns-ruleset-picker-confirm");
  await app.waitFor("id:dns-ruleset-picker", { state: "gone" });
  await app.press("id:dns-dialog-save");
  await app.waitFor("text:带规则 DNS");
  const saved = JSON.parse(snapshot()).dnsItems.find((item: any) => item.name === "带规则 DNS");
  expect(saved.ruleSet).toContain("Apple");

  await app.press("id:dns-add");
  await app.waitFor("id:dns-dialog");
  await app.type("id:dns-dialog-input", "弹窗规则 DNS");
  await app.press("id:dns-dialog-open-rules");
  await app.waitFor("id:dns-rule-editor");
  await app.press("id:visual-add-root");
  await app.press("id:visual-field-0");
  await app.waitFor("id:visual-option-0-domainSuffix");
  await app.press("id:visual-option-0-domainSuffix");
  await app.type("id:visual-value-0", ".example.com");
  expect(app.value("id:visual-value-0")).toBe(".example.com");
  await app.press("id:dns-rule-editor-confirm");
  await app.waitFor("id:dns-rule-editor", { state: "gone" });
  expect(app.texts().join("\n")).toContain(".example.com");
  await app.press("id:dns-dialog-save");
  await app.waitFor("text:弹窗规则 DNS");
  const advanced = JSON.parse(snapshot()).dnsItems.find((item: any) => item.name === "弹窗规则 DNS");
  expect(advanced.logical_rule).toBeTruthy();
  await resetTestState();
});

test("saves the visual chain proxy form in Settings advanced", async () => {
  await resetTestState();
  const app = await open("../ui/App.tsx", { width: 1180, height: 760 });
  await app.press("id:nav-settings");
  await app.waitFor("id:settings-tab-advanced");
  await app.press("id:settings-tab-advanced");
  await app.waitFor("id:settings-chain-front-enabled");
  await app.press("id:settings-chain-front-enabled");
  await app.waitFor("id:settings-chain-front-server");
  await app.type("id:settings-chain-front-server", "127.0.0.1");
  await app.clear("id:settings-chain-front-port");
  await app.type("id:settings-chain-front-port", "1088");
  await app.press("id:settings-advanced-save");
  await app.waitUntil(() => (app.value("id:settings-message") ?? "").includes("设置已保存"));
  await app.waitUntil(() => (JSON.parse(snapshot()).settings["chain-proxy"] ?? "").includes("127.0.0.1"));
  const chain = JSON.parse(JSON.parse(snapshot()).settings["chain-proxy"]);
  expect(chain.front.enabled).toBe(true);
  expect(chain.front.server).toBe("127.0.0.1");
  expect(chain.front.server_port).toBe(1088);
  await resetTestState();
});

test("validates profile name edits inside the modal", async () => {
  await resetTestState();
  replaceCollection("profiles", JSON.stringify([
    { id: "p1", name: "订阅一", type: "local", url: "" },
    { id: "p2", name: "订阅二", type: "local", url: "" },
  ]));
  const app = await open("../ui/App.tsx", { width: 1180, height: 760 });
  await app.press("id:nav-profiles");
  await app.waitFor("id:profile-more-0");
  await app.press("id:profile-more-0");
  await app.waitFor("id:profile-edit-0");
  await app.press("id:profile-edit-0");
  await app.waitFor("id:profile-edit-dialog");
  await app.clear("id:profile-edit-dialog-input");
  await app.type("id:profile-edit-dialog-input", "订阅三");
  expect(app.value("id:profile-edit-dialog-input")).toBe("订阅三");
  await app.press("id:profile-edit-dialog-save");
  await app.waitFor("text:订阅三");

  await app.press("id:profile-more-1");
  await app.waitFor("id:profile-edit-1");
  await app.press("id:profile-edit-1");
  await app.waitFor("id:profile-edit-dialog");
  await app.clear("id:profile-edit-dialog-input");
  await app.type("id:profile-edit-dialog-input", "订阅三");
  await app.waitFor("id:profile-edit-name-conflict");
  expect(app.enabled("id:profile-edit-dialog-save")).toBe(false);
  await app.press("id:profile-edit-dialog-x");
  await resetTestState();
});

test("aligns rule providers with Tauri behaviors", async () => {
  await resetTestState();
  replaceCollection("ruleProviders", JSON.stringify([
    { id: "Apple", name: "Apple", url: "", type: "local", enabled: true },
    { id: "view-rule", name: "查看规则", url: "", type: "local", enabled: true, logical_rule: { rules: [{ domain: ["view.example"] }] } },
  ]));
  const app = await open("../ui/App.tsx", { width: 1180, height: 760 });
  await app.press("id:nav-providers");
  await app.waitFor("id:provider-more-0");

  // 查看规则集内容：展示解析后的只读内容，而不是 JSON 包装
  await app.press("id:provider-more-1");
  await app.waitFor("id:provider-view-1");
  await app.press("id:provider-view-1");
  await app.waitFor("id:provider-view-dialog");
  await app.waitFor("id:provider-view-content");
  const viewed = app.texts().join("\n");
  expect(viewed).toContain("view.example");
  expect(viewed.includes("\"content\"")).toBe(false);
  await app.press("id:provider-view-copy");
  await app.waitUntil(() => (app.value("id:toast-text") ?? "").includes("内容已复制"));
  await app.waitUntil(() => (app.clipboard() ?? "").includes("view.example"));
  await app.press("id:provider-view-dialog-x");
  await app.waitFor("id:provider-view-dialog", { state: "gone" });

  // 更新间隔设置
  await app.press("id:providers-settings");
  await app.waitFor("id:providers-settings-dialog");
  expect(app.value("id:rule-provider-update-interval")).toBe("86400");
  await app.clear("id:rule-provider-update-interval");
  await app.type("id:rule-provider-update-interval", "7200");
  await app.press("id:rule-provider-update-interval-save");
  await app.waitFor("id:providers-settings-dialog", { state: "gone" });
  expect(JSON.parse(snapshot()).settings["rule-provider-update-interval"]).toBe("7200");
  await app.press("id:providers-settings");
  await app.waitFor("id:providers-settings-dialog");
  expect(app.value("id:rule-provider-update-interval")).toBe("7200");
  await app.press("id:providers-settings-dialog-x");

  // 新增远程规则集默认 Clash，下载失败不保存
  await app.press("id:providers-add");
  await app.waitFor("id:providers-dialog");
  await app.waitFor("id:providers-dialog-url");
  await app.type("id:providers-dialog-input", "失败规则集");
  await app.type("id:providers-dialog-url", "http://127.0.0.1:1/missing.yaml");
  expect(app.enabled("id:providers-dialog-save")).toBe(true);
  await app.press("id:providers-dialog-save");
  await app.waitUntil(() => (app.value("id:toast-text") ?? "").includes("操作失败"));
  expect(JSON.parse(snapshot()).providerItems.some((item: any) => item.name === "失败规则集")).toBe(false);
  expect(app.shows("id:providers-dialog")).toBe(true);
  await app.press("id:providers-dialog-x");

  // 被引用的规则集不能删除
  await app.press("id:provider-more-0");
  await app.waitFor("id:delete-Apple");
  await app.press("id:delete-Apple");
  await app.waitFor("id:provider-delete-dialog");
  expect(app.shows("text:确定要删除这个规则集吗？")).toBe(true);
  await app.press("id:provider-delete-dialog-confirm");
  await app.waitUntil(() => (app.value("id:toast-text") ?? "").includes("删除失败"));
  expect(JSON.parse(snapshot()).providerItems.some((item: any) => item.id === "Apple")).toBe(true);

  // 未被引用的规则集可以删除
  const viewIndex = JSON.parse(snapshot()).providerItems.findIndex((item: any) => item.id === "view-rule");
  await app.press(`id:provider-more-${viewIndex}`);
  await app.waitFor("id:delete-view-rule");
  await app.press("id:delete-view-rule");
  await app.waitFor("id:provider-delete-dialog");
  await app.press("id:provider-delete-dialog-confirm");
  await app.waitUntil(() => (app.value("id:toast-text") ?? "").includes("规则集已删除"));
  expect(JSON.parse(snapshot()).providerItems.some((item: any) => item.id === "view-rule")).toBe(false);

  // 行内开关走单条更新接口
  await app.press("id:toggle-providers-0");
  await app.waitUntil(() => JSON.parse(snapshot()).providerItems[0].enabled === false);
  await resetTestState();
});

test("keeps provider edit dialog when opening rule content", async () => {
  await resetTestState();
  replaceCollection("ruleProviders", JSON.stringify([
    { id: "local-edit", name: "本地编辑", url: "", type: "local", enabled: true, logical_rule: { rules: [{ domain: ["edit.example"] }] } },
  ]));
  const app = await open("../ui/App.tsx", { width: 1180, height: 760 });
  await app.press("id:nav-providers");
  await app.waitFor("id:provider-more-0");
  await app.press("id:provider-more-0");
  await app.wait(32);
  await app.waitFor("id:provider-edit-0");
  await app.press("id:provider-edit-0");
  await app.waitFor("id:providers-dialog");
  await app.waitFor("id:providers-logic-box");

  // 点击规则内容区域打开规则编辑器，编辑弹窗不能被关闭
  await app.press("id:providers-logic-open");
  await app.waitFor("id:providers-rule-editor");
  expect(app.shows("id:providers-dialog")).toBe(true);
  await app.press("id:providers-rule-editor-cancel");
  await app.waitFor("id:providers-rule-editor", { state: "gone" });
  expect(app.shows("id:providers-dialog")).toBe(true);
  await app.press("id:providers-dialog-x");
  await app.waitFor("id:providers-dialog", { state: "gone" });
  await resetTestState();
});

test("enables a new rule set created from connections", async () => {
  await resetTestState();
  replaceCollection("ruleProviders", JSON.stringify([]));
  setTestConnections(JSON.stringify([
    { id: "conn-1", host: "conn.example", metadata: { destinationIP: "203.0.113.9", destinationPort: "443" }, chains: ["direct_out"], download: 10, upload: 20, start: "2026-12-19T10:00:00Z" },
  ]));
  const app = await open("../ui/App.tsx", { width: 1180, height: 760 });
  await app.press("id:nav-connections");
  await app.waitFor("id:connection-rule-0");
  await app.press("id:connection-rule-0");
  await app.waitFor("id:connection-rule-dialog");
  await app.press("id:connection-rule-mode-new");
  await app.waitFor("id:connection-rule-name");
  await app.type("id:connection-rule-name", "连接新建规则");
  await app.press("id:connection-rule-save");
  await app.waitFor("id:connection-rule-dialog", { state: "gone" });
  const created = JSON.parse(snapshot()).providerItems.find((item: any) => item.name === "连接新建规则");
  expect(Boolean(created)).toBe(true);
  expect(created.enabled).toBe(true);
  await resetTestState();
});

test("shows subscription download errors as a toast above the add dialog", async () => {
  await resetTestState();
  const app = await open("../ui/App.tsx", { width: 1180, height: 760 });
  await app.press("id:nav-profiles");
  await app.waitFor("id:profiles-add");
  await app.press("id:profiles-add");
  await app.waitFor("id:profiles-dialog");
  await app.type("id:profiles-dialog-input", "失败订阅");
  await app.type("id:profiles-dialog-url", "http://127.0.0.1:1/missing.yaml");
  await app.press("id:profiles-dialog-save");
  await app.waitUntil(() => (app.value("id:toast-text") ?? "").includes("添加失败"));
  expect(app.shows("id:profiles-dialog")).toBe(true);
  expect(JSON.parse(snapshot()).profileItems.some((item: any) => item.name === "失败订阅")).toBe(false);
  await app.press("id:profiles-dialog-x");
  await app.waitFor("id:profiles-dialog", { state: "gone" });
  await resetTestState();
});

test("parses hosts and TUN exclude lines and writes JSON arrays", async () => {
  await resetTestState();
  saveSettings(JSON.stringify({
    "hosts-override": JSON.stringify(["127.0.0.1 localhost", "# 注释", "::1 localhost"]),
    "tun-exclude-address": JSON.stringify(["10.0.0.0/8", "", "192.168.1.0/24"]),
  }));
  const app = await open("../ui/App.tsx", { width: 1180, height: 760 });
  await app.press("id:nav-settings");
  await app.waitFor("id:settings-tab-advanced");
  await app.press("id:settings-tab-advanced");
  await app.waitFor("id:settings-hosts");
  expect(app.value("id:settings-hosts")).toBe("127.0.0.1 localhost\n# 注释\n::1 localhost");
  expect(app.value("id:settings-tun-exclude")).toBe("10.0.0.0/8\n\n192.168.1.0/24");

  await app.clear("id:settings-hosts");
  await app.paste("id:settings-hosts", { text: "192.0.2.10 example.test\n# note\n2001:db8::1 v6.test" });
  await app.clear("id:settings-tun-exclude");
  await app.paste("id:settings-tun-exclude", { text: "10.0.0.0/8\n172.16.0.0/12" });

  // 高级页只有一个统一保存按钮，Hosts 与 TUN 排除地址都随它序列化成 JSON 数组写入，不能写入多行原文
  expect(app.shows("id:settings-hosts-save")).toBe(false);
  expect(app.shows("id:settings-tun-exclude-save")).toBe(false);
  expect(app.shows("id:settings-chain-proxy-save")).toBe(false);
  await app.press("id:settings-advanced-save");
  await app.waitUntil(() => (app.value("id:settings-message") ?? "").includes("设置已保存"));
  expect(JSON.parse(snapshot()).settings["hosts-override"]).toBe(JSON.stringify(["192.0.2.10 example.test", "# note", "2001:db8::1 v6.test"]));
  expect(JSON.parse(snapshot()).settings["tun-exclude-address"]).toBe(JSON.stringify(["10.0.0.0/8", "172.16.0.0/12"]));
  await resetTestState();
});

test("animates subscription and rule provider refreshes without blocking the UI", async () => {
  await resetTestState();
  setTestDownloadDelay("500");
  replaceCollection("profiles", JSON.stringify([
    { id: "slow-profile", name: "慢订阅", type: "remote", url: "http://127.0.0.1:1/sub.yaml", last_update: "2020-01-01T00:00:00Z" },
  ]));
  replaceCollection("ruleProviders", JSON.stringify([
    { id: "slow-provider", name: "慢规则", type: "clash", url: "http://127.0.0.1:1/rules.yaml", enabled: true, last_update: "2020-01-01T00:00:00Z" },
  ]));
  const app = await open("../ui/App.tsx", { width: 1180, height: 760 });

  await app.press("id:nav-profiles");
  await app.waitFor("id:profile-refresh-0");
  await app.press("id:profile-refresh-0");
  await app.waitFor("id:profile-refresh-spinner-0");
  // 刷新进行中页面仍可交互
  await app.type("id:profiles-search", "慢");
  expect(app.value("id:profiles-search")).toBe("慢");
  await app.waitUntil(() => (app.value("id:toast-text") ?? "").includes("更新失败"));
  await app.waitFor("id:profile-refresh-spinner-0", { state: "gone" });

  await app.press("id:nav-providers");
  await app.waitFor("id:provider-refresh-0");
  await app.press("id:provider-refresh-0");
  await app.waitFor("id:provider-refresh-spinner-0");
  await app.type("id:ruleProviders-search", "慢");
  expect(app.value("id:ruleProviders-search")).toBe("慢");
  await app.waitUntil(() => (app.value("id:toast-text") ?? "").includes("刷新失败"));
  await app.waitFor("id:provider-refresh-spinner-0", { state: "gone" });

  await app.press("id:providers-download-all");
  await app.waitFor("id:provider-refresh-spinner-0");
  expect(app.shows("text:刷新中...")).toBe(true);
  expect(app.enabled("id:providers-download-all")).toBe(false);
  await app.waitUntil(() => (app.value("id:toast-text") ?? "").includes("更新完成"));
  await app.waitFor("id:provider-refresh-spinner-0", { state: "gone" });
  await app.waitUntil(() => app.enabled("id:providers-download-all") === true);
  expect(app.shows("text:全部刷新")).toBe(true);

  setTestDownloadDelay("0");
  await resetTestState();
});

test("switches proxy groups from the group menu", async () => {
  await resetTestState();
  const groups = Array.from({ length: 14 }, (_, i) => ({
    name: `测试分组 ${String(i + 1).padStart(2, "0")}`,
    type: "Selector",
    now: "",
    all: [`节点 ${i + 1}-A`, `节点 ${i + 1}-B`],
  }));
  const nodes = groups.flatMap((group) => group.all.map((name) => ({ name, type: "Shadowsocks", history: [] })));
  setTestProxies(JSON.stringify([
    { name: "selector_out", type: "Selector", now: groups[0].name, all: groups.map((group) => group.name) },
    ...groups,
    ...nodes,
  ]));
  const app = await open("../ui/App.tsx", { width: 1180, height: 760 });
  await app.press("id:nav-proxies");
  await app.waitFor("id:proxies-toolbar");
  await app.waitFor("text:测试分组 01");
  expect(app.shows("text:节点 1-A")).toBe(true);
  // “更多”按钮展开全部代理分组列表（纵向排列），点击即可切换
  await app.press("id:proxies-groups-more");
  await app.waitFor("id:proxies-groups-menu");
  expect(app.shows("id:proxies-groups-option-13")).toBe(true);
  await app.press("id:proxies-groups-option-13");
  await app.waitFor("text:节点 14-A");
  await app.waitFor("id:proxies-groups-menu", { state: "gone" });
  await app.press("id:proxies-groups-more");
  await app.waitFor("id:proxies-groups-option-12");
  await app.press("id:proxies-groups-option-12");
  await app.waitFor("text:节点 13-A");
  await app.waitFor("id:proxies-groups-menu", { state: "gone" });
});

test("pauses connections with a frozen snapshot and searches the snapshot", async () => {
  await resetTestState();
  setTestConnections(JSON.stringify([
    { id: "conn-1", host: "alpha.example", metadata: { destinationIP: "203.0.113.1", destinationPort: "443" }, chains: ["direct_out"], download: 10, upload: 20, start: "2026-12-19T10:00:00Z" },
    { id: "conn-2", host: "beta.example", metadata: { destinationIP: "203.0.113.2", destinationPort: "80" }, chains: ["direct_out"], download: 30, upload: 40, start: "2026-12-19T10:00:01Z" },
  ]));
  const app = await open("../ui/App.tsx", { width: 1180, height: 760 });
  await app.press("id:nav-connections");
  await app.waitFor("id:connections-pause");
  await app.waitFor("text:alpha.example");
  await app.press("id:connections-pause");
  await app.waitFor("id:connections-snapshot");
  const pausedTexts = app.texts().join("\n");
  expect(pausedTexts).toContain("已暂停");
  expect(pausedTexts).toContain("快照");
  expect(app.shows("text:快照")).toBe(true);
  await app.type("id:connections-search", "beta");
  await app.waitFor("text:beta.example");
  const searched = app.texts().join("\n");
  expect(searched.includes("alpha.example")).toBe(false);
  expect(searched).toContain("beta.example");
  await app.press("id:connections-pause");
  await app.waitFor("id:connections-snapshot", { state: "gone" });
  await resetTestState();
  setTestConnections("[]");
});

test("pauses logs with a snapshot and searches only the frozen snapshot", async () => {
  await resetTestState();
  setTestKernelLog([
    "+0800 2026-12-19 10:00:01 INFO[0000] needle snapshot-old",
    "+0800 2026-12-19 10:00:02 WARN[0000] unrelated line",
    "+0800 2026-12-19 10:00:03 ERROR[0000] other message",
  ].join("\n"));
  runtimeAction("refresh");
  const app = await open("../ui/App.tsx", { width: 1180, height: 760 });
  await app.press("id:nav-logs");
  await app.waitFor("id:logs-pause");
  await app.waitFor("text:needle snapshot-old");
  await app.press("id:logs-pause");
  await app.waitFor("id:logs-snapshot");
  expect(app.shows("text:快照")).toBe(true);
  expect(app.enabled("id:logs-pause")).toBe(true);
  await app.type("id:logs-search", "needle");
  await app.waitFor("text:needle snapshot-old");
  const snapshotTexts = app.texts().join("\n");
  expect(snapshotTexts).toContain("needle snapshot-old");
  expect(snapshotTexts.includes("unrelated line")).toBe(false);
  expect(app.shows("id:logs-searching-spinner")).toBe(false);
  expect(app.enabled("id:logs-pause")).toBe(true);
  await resetTestState();
});

test("renders traffic statistics with curve and rankings", async () => {
  await resetTestState();
  const app = await open("../ui/App.tsx", { width: 1180, height: 760 });
  // 无数据时显示空状态
  await app.press("id:nav-stats");
  await app.waitFor("id:stats-empty");
  // 注入固定数据后显示曲线与应用、域名排名（沙箱里用 wait 推进 2 秒轮询）
  setTestStats(JSON.stringify({
    range: "1h",
    series: [
      { time: Date.now() - 120000, up: 12000, down: 900000 },
      { time: Date.now() - 60000, up: 8000, down: 500000 },
      { time: Date.now(), up: 4000, down: 200000 },
    ],
    apps: [
      { name: "chrome.exe", up: 12000, down: 500000, total: 512000 },
      { name: "spotify.exe", up: 1000, down: 80000, total: 81000 },
    ],
    domains: [
      { name: "cdn.example.com", up: 9000, down: 400000, total: 409000 },
      { name: "api.example.net", up: 2000, down: 100000, total: 102000 },
    ],
    groups: [
      { name: "🚀 节点选择", up: 11000, down: 500000, total: 511000 },
      { name: "♻️ 自动选择", up: 2000, down: 100000, total: 102000 },
    ],
    nodes: [
      { name: "🇭🇰 HK-01", up: 9000, down: 400000, total: 409000 },
      { name: "🇯🇵 JP-02", up: 2000, down: 100000, total: 102000 },
    ],
    totals: { up: 24000, down: 1600000 },
    since: 0,
    buckets: 3,
  }));
  await app.wait(2200);
  await app.waitFor("id:stats-curve");
  // 鼠标停在曲线上弹出提示框，显示该时间点的上传、下载
  await app.hover("id:stats-curve-plot");
  await app.wait(200);
  await app.waitFor("id:stats-curve-tooltip");
  expect(app.shows("id:stats-curve-tooltip")).toBe(true);
  await app.waitFor("id:stats-app-ranking");
  await app.waitFor("text:chrome.exe");
  await app.waitFor("text:spotify.exe");
  await app.waitFor("id:stats-domain-ranking");
  await app.waitFor("text:cdn.example.com");
  await app.waitFor("text:api.example.net");
  // 节点分组与具体节点的排名
  await app.waitFor("id:stats-group-ranking");
  await app.waitFor("text:🚀 节点选择");
  await app.waitFor("text:♻️ 自动选择");
  await app.waitFor("id:stats-node-ranking");
  await app.waitFor("text:🇭🇰 HK-01");
  await app.waitFor("text:🇯🇵 JP-02");
  expect(app.shows("id:stats-empty")).toBe(false);
  // 切换时间范围重新拉取（固定数据与范围无关），页面保持渲染
  await app.press("id:stats-range-10m");
  await app.wait(300);
  expect(app.shows("text:chrome.exe")).toBe(true);
  expect(app.shows("id:stats-curve")).toBe(true);
  await resetTestState();
});

test("filters statistics by a picked date range", async () => {
  await resetTestState();
  const app = await open("../ui/App.tsx", { width: 1180, height: 760 });
  await app.press("id:nav-stats");
  await app.waitFor("id:stats-empty");
  // 打开日历浮层
  await app.press("id:stats-date-button");
  await app.waitFor("id:stats-calendar");
  // 「今天」以应用自己的时钟为准：测试沙箱的时钟跟真实时间不一样。
  const today = String(app.value("id:stats-calendar-today") ?? "");
  const parts = today.split("-").map((part) => Number(part));
  expect(parts.length).toBe(3);
  const dayKey = (offset: number) => {
    const date = new Date(parts[0], parts[1] - 1, parts[2] + offset);
    return `${date.getFullYear()}-${String(date.getMonth() + 1).padStart(2, "0")}-${String(date.getDate()).padStart(2, "0")}`;
  };
  const short = (key: string) => {
    const [year, month, day] = key.split("-").map((part) => Number(part));
    return `${month}/${day}`;
  };
  // 起始、结束分开选：先翻到上一个月，月份标题跟着变；选起始、再切到结束选一天，点「确认」才收起。
  const thisMonth = `${parts[0]} 年 ${parts[1]} 月`;
  expect(String(app.value("id:stats-calendar-month") ?? "")).toBe(thisMonth);
  await app.press("id:stats-calendar-prev");
  const prevMonth = new Date(parts[0], parts[1] - 2, 1);
  expect(String(app.value("id:stats-calendar-month") ?? "")).toBe(`${prevMonth.getFullYear()} 年 ${prevMonth.getMonth() + 1} 月`);
  await app.press(`id:stats-day-${dayKey(-2)}`);
  // 选完不会自动跳到结束端：再点一天仍然改起始，等会儿确认时起始应是 -3
  await app.press(`id:stats-day-${dayKey(-3)}`);
  // 要改结束得先点「结束」框
  await app.press("id:stats-range-end");
  await app.press(`id:stats-day-${dayKey(-1)}`);
  // 选完不会自动应用，浮层还在，点确认后才收起。
  await app.wait(150);
  expect(app.shows("id:stats-calendar")).toBe(true);
  await app.press("id:stats-calendar-confirm");
  await app.wait(300);
  await app.waitFor("id:stats-calendar", { state: "gone" });
  // 按钮上显示选中的区间
  const label = `${short(dayKey(-3))} - ${short(dayKey(-1))}`;
  expect(app.texts().join("\n")).toContain(label);
  // 再切回快捷范围，日期区间让位
  await app.press("id:stats-range-1h");
  await app.wait(300);
  expect(app.texts().join("\n").includes(label)).toBe(false);
  await resetTestState();
});

test("only enabled DNS servers are selectable for unmatched outbound and DNS policies", async () => {
  await resetTestState();
  replaceCollection("dnsServers", JSON.stringify([
    { id: "dns-on", name: "启用 DNS", type: "udp", server: "1.1.1.1", enabled: true },
    { id: "dns-off", name: "禁用 DNS", type: "udp", server: "8.8.8.8", enabled: false },
  ]));
  const app = await open("../ui/App.tsx", { width: 1180, height: 760 });
  await app.press("id:nav-dns");
  await app.waitFor("id:dns-unmatched-bar");
  await app.press("id:dns-unmatched-bar");
  await app.waitFor("id:dns-unmatched-dialog");
  expect(app.shows("id:dns-unmatched-option-dns-on")).toBe(true);
  expect(app.shows("id:dns-unmatched-option-dns-off")).toBe(false);
  await app.press("id:dns-unmatched-dialog-x");
  await app.waitFor("id:dns-unmatched-dialog", { state: "gone" });
  await app.press("id:dns-add");
  await app.waitFor("id:dns-dialog");
  await app.press("id:dns-dialog-server");
  await app.waitFor("id:dns-dialog-server-option-dns-on");
  expect(app.shows("id:dns-dialog-server-option-dns-off")).toBe(false);
  await resetTestState();
});
