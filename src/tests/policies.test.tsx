// The Policies screen, tested from TSX as a user acts on it. The Go side is
// the same store the window uses; TestMain gives these tests a throwaway
// database seeded with the store's sample policies.
import { expect, open, test } from "nsgo/test";
import { resetTestState } from "app/rover";

async function freshPolicies() {
  await resetTestState();
}

test("lists, searches and filters policies", async () => {
  await freshPolicies();
  const app = await open("../ui/App.tsx", { width: 1180, height: 760 });
  await app.press("id:nav-dashboard");
  await app.press("id:nav-policies");
  await app.waitFor("id:policy-sample01");
  expect(app.shows("id:policy-sample01")).toBe(true);
  expect(app.shows("id:policy-sample05")).toBe(true);

  await app.type("id:search", "苹果");
  expect(app.shows("id:policy-sample03")).toBe(true);
  expect(app.shows("id:policy-sample01")).toBe(false);

  await app.press("id:clear-search");
  await app.press("id:filter-disabled");
  expect(app.shows("id:policy-sample05")).toBe(true);
  expect(app.shows("id:policy-sample03")).toBe(false);

  await app.press("id:filter-enabled");
  expect(app.shows("id:policy-sample03")).toBe(true);
  expect(app.shows("id:policy-sample05")).toBe(false);

  await app.press("id:filter-all");
  expect(app.shows("id:policy-sample05")).toBe(true);
});

test("validates and creates a policy", async () => {
  await freshPolicies();
  const app = await open("../ui/App.tsx", { width: 1180, height: 760 });
  await app.press("id:nav-dashboard");
  await app.press("id:nav-policies");
  await app.waitFor("id:open-create");
  await app.press("id:open-create");
  await app.waitFor("id:editor-modal");

  expect(app.enabled("id:editor-save")).toBe(false);
  await app.type("id:editor-name", "测试直连");
  expect(app.enabled("id:editor-save")).toBe(true);

  await app.press("id:editor-outbound-trigger");
  await app.waitFor("id:editor-outbound-direct_out");
  await app.press("id:editor-outbound-direct_out");
  await app.type("id:editor-rules", "geosite:google");
  await app.press("id:editor-open-rule-editor");
  await app.waitFor("id:policy-rule-editor");
  await app.press("id:visual-add-root");
  await app.press("id:visual-field-0");
  await app.press("id:visual-option-0-domainSuffix");
  await app.type("id:visual-value-0", ".example.com");
  await app.press("id:policy-rule-editor-confirm");
  await app.waitFor("id:policy-rule-editor", { state: "gone" });
  expect(app.texts().join("\n")).toContain("domain_suffix");
  expect(app.texts().join("\n")).toContain(".example.com");
  await app.press("id:editor-save");

  await app.waitFor("text:测试直连");
  expect(app.shows("id:editor-modal")).toBe(false);
  await app.waitUntil(() => (app.value("id:count-all") ?? "").includes("6"));
});

test("shows detail, copies raw rules and deletes", async () => {
  await freshPolicies();
  const app = await open("../ui/App.tsx", { width: 1180, height: 760 });
  await app.press("id:nav-dashboard");
  await app.press("id:nav-policies");
  await app.waitFor("id:more-sample02");

  await app.press("id:more-sample02");
  await app.waitFor("id:detail-sample02");
  await app.press("id:detail-sample02");
  await app.waitFor("id:detail-modal");
  expect(app.value("id:detail-raw")).toContain("ip_is_private");
  await app.press("id:detail-copy");
  await app.waitUntil(() => (app.clipboard() ?? "").includes("ip_is_private"));
  await app.press("id:detail-close");
  expect(app.shows("id:detail-modal")).toBe(false);

  await app.press("id:more-sample04");
  await app.waitFor("id:delete-sample04");
  await app.press("id:delete-sample04");
  await app.waitFor("id:delete-modal");
  expect(app.shows("text:确定要删除策略「国外穿墙」吗？")).toBe(true);
  await app.press("id:delete-modal-confirm");
  await app.waitFor("id:policy-sample04", { state: "gone" });
  await app.waitUntil(() => (app.value("id:count-all") ?? "").includes("4"));
});

test("toggles, edits and reorders policies", async () => {
  await freshPolicies();
  const app = await open("../ui/App.tsx", { width: 1180, height: 760 });
  await app.press("id:nav-dashboard");
  await app.press("id:nav-policies");
  await app.waitFor("id:toggle-sample01");

  await app.press("id:toggle-sample01");
  await app.waitUntil(() => (app.value("id:count-enabled") ?? "").includes("3"));

  await app.waitFor("id:edit-sample05");
  await app.press("id:edit-sample05");
  await app.waitFor("id:editor-modal");
  expect(app.value("id:editor-name")).toBe("国内域名直连");
  await app.clear("id:editor-name");
  await app.type("id:editor-name", "国内直连");
  await app.press("id:editor-save");
  await app.waitFor("text:国内直连");
  expect(app.shows("id:policy-sample05")).toBe(true);

  await app.press("id:handle-sample05");
  await app.waitFor("id:up-sample05");
  await app.press("id:up-sample05");
  await app.waitUntil(() => (app.value("id:count-all") ?? "").includes("5"));
});

test("changes the final outbound and imports a template", async () => {
  await freshPolicies();
  const app = await open("../ui/App.tsx", { width: 1180, height: 760 });
  await app.press("id:nav-dashboard");
  await app.press("id:nav-policies");
  await app.waitFor("id:open-final");

  await app.press("id:open-final");
  await app.waitFor("id:final-modal");
  await app.press("id:final-trigger");
  await app.waitFor("id:final-direct_out");
  await app.press("id:final-direct_out");
  await app.press("id:final-save");
  await app.waitFor("id:final-modal", { state: "gone" });
  expect(app.value("id:final-label")).toBe("直连");

  await app.press("id:open-import");
  await app.waitFor("id:import-modal");
  await app.press("id:template-0");
  await app.waitFor("id:import-confirm-modal");
  await app.press("id:import-confirm-ok");
  await app.waitFor("id:import-modal", { state: "gone" });
  expect(app.value("id:toast-text")).toContain("成功导入");
});

test("picks rule sets and opens the advanced rule editor modal", async () => {
  await freshPolicies();
  const app = await open("../ui/App.tsx", { width: 1180, height: 760 });
  await app.press("id:nav-dashboard");
  await app.press("id:nav-policies");
  await app.waitFor("id:open-create");
  await app.press("id:open-create");
  await app.waitFor("id:editor-modal");
  await app.type("id:editor-name", "弹窗规则策略");

  await app.press("id:editor-rules-pick");
  await app.waitFor("id:policy-ruleset-picker");
  await app.press("id:policy-ruleset-picker-tab-custom");
  await app.waitFor("id:policy-ruleset-picker-item-Apple");
  await app.press("id:policy-ruleset-picker-item-Apple");
  await app.press("id:policy-ruleset-picker-confirm");
  await app.waitFor("id:policy-ruleset-picker", { state: "gone" });
  expect(app.value("id:editor-rules")).toContain("Apple");

  await app.press("id:editor-open-rule-editor");
  await app.waitFor("id:policy-rule-editor");
  await app.press("id:visual-add-root");
  await app.press("id:visual-field-0");
  await app.press("id:visual-option-0-domain");
  await app.type("id:visual-value-0", "modal.example");
  await app.press("id:policy-rule-editor-confirm");
  await app.waitFor("id:policy-rule-editor", { state: "gone" });
  expect(app.texts().join("\n")).toContain("modal.example");
  await app.press("id:editor-save");
  await app.waitFor("text:弹窗规则策略");
});
