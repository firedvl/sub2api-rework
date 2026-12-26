import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createI18n } from "vue-i18n";
import { createMemoryHistory, createRouter } from "vue-router";
import {
  DOMWrapper,
  enableAutoUnmount,
  flushPromises,
  mount,
  type VueWrapper,
} from "@vue/test-utils";

import en from "@/i18n/locales/en";
import SettingsView from "../SettingsView.vue";

type AnyRecord = Record<string, unknown>;

const { settingsAPI, affiliates, showError, showSuccess, getGroups, listAccounts } = vi.hoisted(() => ({
  getGroups: vi.fn(async () => []),
  listAccounts: vi.fn(async () => ({ total: 0 })),
  affiliates: {
    listUsers: vi.fn(async () => ({ items: [], total: 0 })),
    lookupUsers: vi.fn(async () => [{ id: 7, email: "ann@example.com", username: "ann" }]),
    updateUserSettings: vi.fn(async () => ({})),
  },
  settingsAPI: {
    getSettings: vi.fn(),
    updateSettings: vi.fn(),
    getOverloadCooldownSettings: vi.fn(async () => ({ enabled: true, cooldown_minutes: 10 })),
    updateOverloadCooldownSettings: vi.fn(async (payload: unknown) => payload),
  } as Record<string, ReturnType<typeof vi.fn>>,
  showError: vi.fn(),
  showSuccess: vi.fn(),
}));

vi.mock("@/api", () => {
  // Endpoints that a test does not care about answer with an empty object.
  const answering = (own: Record<string, unknown> = {}) =>
    new Proxy(own, { get: (target, name: string) => target[name] ?? (async () => ({})) });
  return {
    adminAPI: {
      settings: answering(settingsAPI),
      accounts: answering({ list: listAccounts }),
      payment: answering(),
      groups: answering({ getAll: getGroups }),
      proxies: answering({ list: async () => ({ items: [] }) }),
    },
  };
});

vi.mock("@/api/admin/affiliates", () => ({ affiliatesAPI: affiliates, default: affiliates }));

vi.mock("@/stores", () => ({
  useAppStore: () => ({ showError, showSuccess, fetchPublicSettings: async () => undefined }),
}));

vi.mock("@/stores/adminSettings", () => ({
  useAdminSettingsStore: () => ({ fetch: async () => undefined }),
}));

vi.mock("@/composables/useClipboard", () => ({
  useClipboard: () => ({ copyToClipboard: async () => undefined }),
}));

const i18n = createI18n({ legacy: false, locale: "en", messages: { en } });

const stubs = {
  AppLayout: { template: "<main><slot /></main>" },
  BackupSettings: true,
  EmailTemplateEditor: true,
  UpdateSettingsCard: true,
  TotpStepUpDialog: true,
  RouterLink: true,
};

function store(settings: AnyRecord) {
  settingsAPI.getSettings.mockResolvedValue({ ...settings });
  settingsAPI.updateSettings.mockImplementation(async (payload: AnyRecord) => ({
    ...settings,
    ...payload,
  }));
}

async function mountSettings(stored: AnyRecord = {}) {
  store(stored);
  const wrapper = mount(SettingsView, {
    attachTo: document.body,
    global: { plugins: [i18n], stubs },
  });
  await flushPromises();
  return wrapper;
}

async function openTab(wrapper: VueWrapper, tab: string) {
  await wrapper.get(`#settings-tab-${tab}`).trigger("click");
}

async function save(wrapper: VueWrapper) {
  await wrapper.get("form").trigger("submit");
  await flushPromises();
}

function lastPayload() {
  return settingsAPI.updateSettings.mock.calls.at(-1)?.[0] as AnyRecord;
}

// The first input beside or below a label.
function field(wrapper: VueWrapper | DOMWrapper<Element>, label: string) {
  const text = wrapper.findAll("label").find((node) => node.text().startsWith(label));
  let around: Element | null = text?.element ?? null;
  while (around && !around.querySelector("input")) around = around.parentElement;
  return new DOMWrapper(around!.querySelector("input")!);
}

function cardOf(node: DOMWrapper<Element>) {
  return new DOMWrapper(node.element.closest(".card")!);
}

function openTabName(wrapper: VueWrapper) {
  return wrapper.get('[role="tab"][aria-selected="true"]').attributes("id");
}

enableAutoUnmount(afterEach);
beforeEach(() => vi.clearAllMocks());

describe("SettingsView: a web address that cannot work", () => {
  const docUrl = 'input[placeholder="https://docs.example.com"]';
  const frontendUrl = 'input[placeholder="https://example.com"]';
  const passwordResetOn = { email_verify_enabled: true, password_reset_enabled: true };

  it.each([
    ["API Base URL", 'input[placeholder="https://api.example.com"]', "general", "api_base_url", "api.example.com"],
    ["Documentation URL", docUrl, "general", "doc_url", "docs.example.com"],
    ["Documentation URL with a port", docUrl, "general", "doc_url", "docs.example.com:8080/start"],
    ["Frontend URL", frontendUrl, "security", "frontend_url", "gateway.example.com"],
    ["Frontend URL with a port", frontendUrl, "security", "frontend_url", "localhost:8080"],
  ])("is kept and explained at the field: %s", async (_name, selector, tab, key, typed) => {
    const wrapper = await mountSettings({ ...passwordResetOn, [key]: "https://old.example.com" });
    const field = wrapper.get<HTMLInputElement>(selector);
    const report = vi.spyOn(field.element, "reportValidity");
    await field.setValue(typed);
    await openTab(wrapper, "users");

    await save(wrapper);

    expect(settingsAPI.updateSettings).not.toHaveBeenCalled();
    expect(field.element.value).toBe(typed);
    expect(openTabName(wrapper)).toBe(`settings-tab-${tab}`);
    expect(report).toHaveBeenCalledOnce();
    expect(field.element.validationMessage).toBe(
      "Enter the full address, starting with https:// or http://",
    );
    expect(showSuccess).not.toHaveBeenCalled();

    // The correction goes through without another click elsewhere.
    await field.setValue(`https://${typed}`);
    expect(field.element.validationMessage).toBe("");
    await save(wrapper);
    expect(lastPayload()[key]).toBe(`https://${typed}`);
    expect(showSuccess).toHaveBeenCalledOnce();
  });

  it("does not block the page when its field is gone; the saved address stays", async () => {
    const wrapper = await mountSettings({
      ...passwordResetOn,
      frontend_url: "https://old.example.com",
    });
    await wrapper.get(frontendUrl).setValue("gateway.example.com");
    const passwordReset = wrapper
      .findAll("#settings-panel-security-controls .items-center")
      .find((row) => row.text().startsWith("Password Reset"));
    await passwordReset!.get('[role="switch"]').trigger("click");
    expect(wrapper.find(frontendUrl).exists()).toBe(false);

    await save(wrapper);

    expect(lastPayload()).toMatchObject({
      password_reset_enabled: false,
      frontend_url: "https://old.example.com",
    });
  });

  it("is nothing that an empty field or a Markdown page of the menu is stopped for", async () => {
    const wrapper = await mountSettings({
      ...passwordResetOn,
      doc_url: "https://docs.example.com",
      custom_menu_items: [
        { id: "help", label: "Help", icon_svg: "", url: "md:help", visibility: "user", sort_order: 0 },
      ],
    });
    await wrapper.get(docUrl).setValue("");
    await save(wrapper);
    expect(lastPayload()).toMatchObject({
      doc_url: "",
      custom_menu_items: [{ url: "md:help" }],
    });
  });
});

describe("SettingsView: a number that cannot be saved", () => {
  const everythingOn = { email_verify_enabled: true, oidc_connect_enabled: true };

  it.each([
    ["Default Balance", "default_balance", 0],
    ["Default Concurrency", "default_concurrency", 1],
    ["Default User RPM Limit", "default_user_rpm_limit", 0],
    ["SMTP Port", "smtp_port", 587],
    ["Clock Skew", "oidc_connect_clock_skew_seconds", 120],
    ["Audit Log Retention", "audit_log_retention_days", 180],
  ])("an emptied %s is saved as its default", async (label, key, fallback) => {
    const wrapper = await mountSettings({ ...everythingOn, [key]: 7 });
    await field(wrapper, label).setValue("");
    await save(wrapper);
    expect(lastPayload()[key]).toBe(fallback);
  });

  it.each([
    ["Default User RPM Limit", "-5", "users"],
    ["Default User RPM Limit", "1.5", "users"],
    ["Default Concurrency", "0", "users"],
    ["Default Platform Quotas", "-1", "users"],
    ["Audit Log Retention", "-1", "security"],
    ["SMTP Port", "70000", "email"],
    ["Platform Account Auto-Pause Thresholds", "0", "gateway"],
    ["Default check interval", "5", "features"],
  ])("%s does not take %s", async (label, typed, tab) => {
    const wrapper = await mountSettings(everythingOn);
    const input = field(wrapper, label);
    const report = vi.spyOn(input.element, "reportValidity");
    await input.setValue(typed);
    await save(wrapper);
    expect(settingsAPI.updateSettings).not.toHaveBeenCalled();
    expect(openTabName(wrapper)).toBe(`settings-tab-${tab}`);
    expect(report).toHaveBeenCalledOnce();
    expect(input.element.value).toBe(typed);
  });

  it.each([
    ["all new users", "default_subscriptions", {}],
    [
      "users of one sign-in source",
      "auth_source_default_oidc_subscriptions",
      { auth_source_default_oidc_grant_on_signup: true },
    ],
  ])("keeps a default subscription for %s when its days were emptied", async (_who, key, other) => {
    const wrapper = await mountSettings({ ...other, [key]: [{ group_id: 3, validity_days: 30 }] });
    const days = field(wrapper, "Validity (days)");
    await days.setValue("");
    await save(wrapper);
    expect(settingsAPI.updateSettings).not.toHaveBeenCalled();
    expect(days.element.isConnected).toBe(true);
    await days.setValue("60");
    await save(wrapper);
    expect(lastPayload()[key]).toEqual([{ group_id: 3, validity_days: 60 }]);
  });

  it("amounts may have more decimals than the arrows of the field", async () => {
    const wrapper = await mountSettings();
    await field(wrapper, "Default Balance").setValue("0.125");
    await save(wrapper);
    expect(lastPayload().default_balance).toBe(0.125);
  });

  it("a card with its own save button sends no wrong number either", async () => {
    const wrapper = await mountSettings();
    const minutes = field(wrapper, "Cooldown Duration (minutes)");
    await minutes.setValue("");
    await cardOf(minutes).get("button.btn-primary").trigger("click");
    await flushPromises();
    expect(settingsAPI.updateOverloadCooldownSettings).not.toHaveBeenCalled();

    // A mistake elsewhere on the page is not the card's business.
    await minutes.setValue("15");
    await field(wrapper, "Default User RPM Limit").setValue("-5");
    await cardOf(minutes).get("button.btn-primary").trigger("click");
    await flushPromises();
    expect(settingsAPI.updateOverloadCooldownSettings).toHaveBeenCalledWith({
      enabled: true,
      cooldown_minutes: 15,
    });
  });
});

describe("SettingsView: default Grok text model", () => {
  const model = '[data-testid="grok-default-text-model"]';

  it("does not suggest a model that the next restart or xAI replaces", async () => {
    const wrapper = await mountSettings({ grok_default_text_model: "grok-4.6" });
    const input = wrapper.get<HTMLInputElement>(model);
    const suggestions = wrapper
      .findAll(`#${input.attributes("list")} option`)
      .map((option) => option.attributes("value"));
    expect([input.element.placeholder, ...suggestions]).toEqual(["grok-4.6", "grok-4.6", "grok-4.3"]);
  });

  it("leaves the choice to the server when the field is empty", async () => {
    const wrapper = await mountSettings({ grok_default_text_model: "grok-4.6" });
    await wrapper.get(model).setValue(" ");
    await save(wrapper);
    expect(lastPayload().grok_default_text_model).toBe("");
  });
});

describe("SettingsView: unsaved changes", () => {
  async function openSettings(otherStubs: AnyRecord = {}) {
    store({ site_name: "Sub2API" });
    const page = (name: string) => ({ template: `<p>${name}</p>` });
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [
        { path: "/admin/settings", component: SettingsView },
        { path: "/admin/accounts", component: page("accounts") },
        { path: "/login", component: page("login") },
      ],
    });
    await router.push("/admin/settings");
    const wrapper = mount(
      { template: "<router-view />" },
      {
        attachTo: document.body,
        global: { plugins: [i18n, router], stubs: { ...stubs, ...otherStubs } as typeof stubs },
      },
    );
    await flushPromises();
    return { router, wrapper };
  }

  const edit = (wrapper: VueWrapper, name: string) =>
    wrapper.get('[data-testid="settings-site-name"]').setValue(name);
  const dialog = () => document.querySelector<HTMLElement>('[role="dialog"][aria-modal="true"]');
  const answer = async (label: string) => {
    Array.from(dialog()!.querySelectorAll("button")).find((b) => b.textContent?.trim() === label)!.click();
    await flushPromises();
  };

  it("asks before another page throws them away", async () => {
    const { router, wrapper } = await openSettings();
    await edit(wrapper, "My gateway");

    void router.push("/admin/accounts");
    await flushPromises();
    expect(router.currentRoute.value.path).toBe("/admin/settings");
    expect(dialog()?.textContent).toContain("Unsaved changes");

    await answer("Stay");
    expect(router.currentRoute.value.path).toBe("/admin/settings");
    expect(wrapper.get<HTMLInputElement>('[data-testid="settings-site-name"]').element.value).toBe(
      "My gateway",
    );

    void router.push("/admin/accounts");
    await flushPromises();
    await answer("Leave");
    expect(router.currentRoute.value.path).toBe("/admin/accounts");
  });

  it("asks for an edited email template too, also when another one is opened", async () => {
    const template = (event: string) => ({ event, locale: "en", subject: `Subject of ${event}`, html: "<p>x</p>" });
    settingsAPI.getEmailTemplates = vi.fn(async () => ({
      events: ["auth.verify_code", "balance.low"],
      locales: ["en", "zh"],
    }));
    settingsAPI.getEmailTemplate = vi.fn(async (event: string) => template(event));
    settingsAPI.updateEmailTemplate = vi.fn(async (event: string, _locale: string, body: AnyRecord) => ({
      ...template(event),
      ...body,
    }));
    settingsAPI.previewEmailTemplate = vi.fn(async (body: AnyRecord) => body);
    const { router, wrapper } = await openSettings({ EmailTemplateEditor: false });
    const subject = () => wrapper.get<HTMLInputElement>("#email-template-subject");
    const event = () => wrapper.get<HTMLSelectElement>("#email-template-event");

    // Nothing was edited yet.
    await event().setValue("balance.low");
    await flushPromises();
    expect(subject().element.value).toBe("Subject of balance.low");

    await subject().setValue("My subject");
    await event().setValue("auth.verify_code");
    await flushPromises();
    expect(dialog()?.textContent).toContain("Unsaved changes");
    await answer("Stay");
    expect(event().element.value).toBe("balance.low");
    expect(subject().element.value).toBe("My subject");

    void router.push("/admin/accounts");
    await flushPromises();
    await answer("Stay");
    expect(router.currentRoute.value.path).toBe("/admin/settings");

    await event().setValue("auth.verify_code");
    await flushPromises();
    await answer("Leave");
    expect(subject().element.value).toBe("Subject of auth.verify_code");
    await subject().setValue("Saved subject");
    await wrapper.findAll("button").find((button) => button.text() === "Save Template")!.trigger("click");
    await flushPromises();
    await router.push("/admin/accounts");
    expect(router.currentRoute.value.path).toBe("/admin/accounts");
  });

  it("does not ask without changes, after a save, or when signing out", async () => {
    const { router, wrapper } = await openSettings();
    await router.push("/admin/accounts");
    expect(router.currentRoute.value.path).toBe("/admin/accounts");

    await router.push("/admin/settings");
    await flushPromises();
    await edit(wrapper, "My gateway");
    await wrapper.get("form").trigger("submit");
    await flushPromises();
    await router.push("/admin/accounts");
    expect(router.currentRoute.value.path).toBe("/admin/accounts");

    await router.push("/admin/settings");
    await flushPromises();
    await edit(wrapper, "My gateway");
    await router.push("/login");
    expect(router.currentRoute.value.path).toBe("/login");
  });

  it("lets the browser ask before a reload or a closed tab", async () => {
    const { router, wrapper } = await openSettings();
    const unload = () => {
      const event = new Event("beforeunload", { cancelable: true });
      window.dispatchEvent(event);
      return event.defaultPrevented;
    };
    expect(unload()).toBe(false);
    await edit(wrapper, "My gateway");
    expect(unload()).toBe(true);
    await router.push("/login");
    expect(unload()).toBe(false);
  });
});

describe("SettingsView: cards with their own save button", () => {
  const unsaved = (wrapper: VueWrapper) =>
    wrapper.get("form").classes().includes("settings-form-dirty");
  const minutesOf = (wrapper: VueWrapper) => field(wrapper, "Cooldown Duration (minutes)");
  const saveCard = settingsAPI.updateOverloadCooldownSettings;

  it("count as unsaved changes until they are saved, by either button", async () => {
    const wrapper = await mountSettings();
    expect(unsaved(wrapper)).toBe(false);

    await openTab(wrapper, "gateway");
    await minutesOf(wrapper).setValue("15");
    expect(unsaved(wrapper)).toBe(true);
    expect(wrapper.find('#settings-tab-gateway [data-testid="settings-tab-dirty"]').exists()).toBe(true);

    await save(wrapper);
    expect(saveCard).toHaveBeenCalledOnce();
    expect(saveCard).toHaveBeenLastCalledWith({ enabled: true, cooldown_minutes: 15 });
    expect(settingsAPI.updateSettings).not.toHaveBeenCalled();
    expect(unsaved(wrapper)).toBe(false);

    await minutesOf(wrapper).setValue("20");
    await cardOf(minutesOf(wrapper)).get("button.btn-primary").trigger("click");
    await flushPromises();
    expect(saveCard).toHaveBeenLastCalledWith({ enabled: true, cooldown_minutes: 20 });
    expect(unsaved(wrapper)).toBe(false);
  });

  it("are saved together with the rest of the page", async () => {
    const wrapper = await mountSettings();
    await minutesOf(wrapper).setValue("15");
    await wrapper.get('[data-testid="settings-site-name"]').setValue("My gateway");
    await save(wrapper);
    expect(lastPayload().site_name).toBe("My gateway");
    expect(saveCard).toHaveBeenCalledOnce();
    expect(unsaved(wrapper)).toBe(false);
  });

  it("are not saved when the rest of the page is refused, and stay marked when they fail", async () => {
    const wrapper = await mountSettings();
    await minutesOf(wrapper).setValue("15");
    await field(wrapper, "Default User RPM Limit").setValue("-5");
    await save(wrapper);
    expect(settingsAPI.updateSettings).not.toHaveBeenCalled();
    expect(saveCard).not.toHaveBeenCalled();

    await field(wrapper, "Default User RPM Limit").setValue("5");
    saveCard.mockRejectedValueOnce({ message: "no" });
    await save(wrapper);
    expect(settingsAPI.updateSettings).toHaveBeenCalledOnce();
    expect(showError).toHaveBeenLastCalledWith("no");
    expect(unsaved(wrapper)).toBe(true);
  });

  it("stop the whole save while one of their numbers is wrong", async () => {
    const wrapper = await mountSettings();
    await wrapper.get('[data-testid="settings-site-name"]').setValue("My gateway");
    await minutesOf(wrapper).setValue("500");
    await save(wrapper);
    expect(settingsAPI.updateSettings).not.toHaveBeenCalled();
    expect(openTabName(wrapper)).toBe("settings-tab-gateway");
  });

  it("go back to the saved values with Discard", async () => {
    const wrapper = await mountSettings();
    await minutesOf(wrapper).setValue("15");
    await wrapper.get('[data-testid="settings-discard-button"]').trigger("click");
    await flushPromises();
    expect(minutesOf(wrapper).element.value).toBe("10");
    expect(unsaved(wrapper)).toBe(false);
  });
});

describe("SettingsView: mail server", () => {
  it("can be set up and tested without email verification", async () => {
    const wrapper = await mountSettings({
      email_verify_enabled: false,
      smtp_host: "smtp.example.com",
    });
    await openTab(wrapper, "email");
    const panel = wrapper.get("#settings-panel-email");
    expect(field(panel, "SMTP Host").element.value).toBe("smtp.example.com");
    expect(panel.text()).toContain("Send Test Email");
  });
});

describe("SettingsView: Ops monitoring", () => {
  const toggle = '[data-testid="ops-monitoring-toggle"]';

  it("can be switched off and on again", async () => {
    const wrapper = await mountSettings({ ops_monitoring_enabled: true });
    expect(wrapper.get(toggle).attributes("aria-checked")).toBe("true");
    for (const enabled of [false, true]) {
      await wrapper.get(toggle).trigger("click");
      await save(wrapper);
      expect(lastPayload().ops_monitoring_enabled).toBe(enabled);
      expect(wrapper.get(toggle).attributes("aria-checked")).toBe(String(enabled));
    }
  });

  // With ops.enabled off in config.yaml the server reports "off" and keeps the stored "on".
  it("is not touched by other changes", async () => {
    const wrapper = await mountSettings({ ops_monitoring_enabled: false });
    settingsAPI.updateSettings.mockResolvedValue({ ops_monitoring_enabled: true });
    await wrapper.get('[data-testid="settings-site-name"]').setValue("My gateway");
    await save(wrapper);
    expect(lastPayload().ops_monitoring_enabled).toBeUndefined();
    expect(wrapper.get(toggle).attributes("aria-checked")).toBe("false");
  });
});

describe("SettingsView: names of the controls", () => {
  const text = (node: Element | null | undefined) =>
    (node?.textContent ?? "").replace(/\s+/g, " ").trim();

  // A placeholder is no name: it is gone as soon as the field has a value.
  function nameOf(control: HTMLElement, labels: Map<string, string>): string {
    const byId = (control.getAttribute("aria-labelledby") ?? "").split(/\s+/).filter(Boolean);
    return (
      byId.map((id) => text(document.getElementById(id))).join(" ").trim() ||
      control.getAttribute("aria-label")?.trim() ||
      labels.get(control.id) ||
      text(control.closest("label")) ||
      (/^(BUTTON|A)$/.test(control.tagName) ? text(control) : "") ||
      control.title
    );
  }

  async function everythingOn() {
    const rule = { action: "block", scope: "all", model_whitelist: ["claude-*"], fallback_action: "block" };
    settingsAPI.getBetaPolicySettings = vi.fn(async () => ({
      rules: [{ ...rule, beta_token: "context-1m-2025-08-07" }],
    }));
    settingsAPI.getRectifierSettings = vi.fn(async () => ({
      enabled: true,
      apikey_signature_enabled: true,
      apikey_signature_patterns: ["thinking_error"],
    }));
    settingsAPI.getWebSearchEmulationConfig = vi.fn(async () => ({
      enabled: true,
      providers: [{ type: "brave", api_key: "", quota_limit: 1000 }],
    }));
    // What the page sends tells the names of all its switches.
    const plain = await mountSettings();
    await save(plain);
    const switches = Object.entries(lastPayload())
      .filter(([, value]) => typeof value === "boolean")
      .map(([key]) => [key, true]);
    plain.unmount();
    const wrapper = await mountSettings({
      ...Object.fromEntries(switches),
      registration_email_suffix_whitelist: ["@example.com"],
      default_subscriptions: [{ group_id: 3, validity_days: 30 }],
      custom_endpoints: [{ name: "n", endpoint: "https://a.example.com", description: "" }],
      custom_menu_items: [
        { id: "a", label: "A", icon_svg: "", url: "md:a", visibility: "user", sort_order: 0 },
        { id: "b", label: "B", icon_svg: "", url: "md:b", visibility: "user", sort_order: 1 },
      ],
      account_quota_notify_emails: [{ email: "a@example.com", disabled: false, verified: true }],
      codex_cli_only_blacklist: '[{"originator":"x","ua_contains":["x/"]}]',
      codex_cli_only_whitelist: '[{"originator":"y","ua_contains":["y/"]}]',
      openai_fast_policy_settings: { rules: [{ ...rule, service_tier: "all" }] },
      dingtalk_connect_corp_restriction_policy: "internal_only",
      totp_encryption_key_configured: true,
      passkey_configured: true,
      passkey_rp_origins: [],
    });
    for (const button of wrapper.findAll('[aria-label="Show block details"]')) await button.trigger("click");
    return wrapper;
  }

  it("every switch, field and button has one, and the text beside it works", async () => {
    const wrapper = await everythingOn();
    const labels = new Map(
      wrapper.findAll<HTMLLabelElement>("label[for]").map(({ element }) => [element.htmlFor, text(element)]),
    );
    const controls = wrapper.findAll<HTMLElement>(
      ".settings-content :is(button, input, select, textarea, a[href])",
    );
    expect(controls.length).toBeGreaterThan(600);
    const nameless = controls
      .filter(({ element }) => ["", "Select option"].includes(nameOf(element, labels)))
      .map((control) => {
        const card = control.element.closest(".card, .settings-panel");
        return `${text(card?.querySelector("h2, h3"))}: ${control.html().slice(0, 90)}`;
      });
    expect(nameless).toEqual([]);

    const labelOf = (text: string, nth = 0) =>
      wrapper.findAll<HTMLLabelElement>("label").filter((label) => label.text().startsWith(text))[nth]
        .element.control;
    const inputs = (selector: string) => wrapper.get(selector).element;
    expect(labelOf("Site Name")).toBe(inputs('[data-testid="settings-site-name"]'));
    expect(labelOf("Enable Ops Monitoring")).toBe(inputs('[data-testid="ops-monitoring-toggle"]'));
    expect(labelOf("Passkey Sign-in")).toBe(inputs('[data-testid="passkey-toggle"]'));
    expect(labelOf("Requests per account")).toBe(inputs('[data-testid="panel-rate-limit-user-rpm"]'));
    // The title of a list is not the text of its first switch.
    expect(labelOf("Claude OAuth System Blocks", 1)).toBeNull();
    expect(labelOf("Notification Emails")).toBeNull();

    const toggle = wrapper.get('[data-testid="ops-monitoring-toggle"]');
    const before = toggle.attributes("aria-checked");
    wrapper.findAll("label").find((label) => label.text() === "Enable Ops Monitoring")!.element.click();
    await flushPromises();
    expect(toggle.attributes("aria-checked")).not.toBe(before);
  });

  it("every card has a heading of the same level", async () => {
    const wrapper = await mountSettings();
    const others = wrapper
      .findAll(".settings-content .card")
      .map((card) => card.find("h1, h2, h3, h4"))
      .filter((heading) => heading.exists() && heading.element.tagName !== "H2");
    expect(others.map((heading) => heading.text())).toEqual([]);
  });
});

describe("SettingsView: web search providers", () => {
  it("open with the keyboard", async () => {
    settingsAPI.getWebSearchEmulationConfig = vi.fn(async () => ({
      enabled: true,
      providers: [{ type: "brave", api_key: "", api_key_configured: true, quota_limit: 1000 }],
    }));
    const wrapper = await mountSettings();
    const opener = wrapper.get('#settings-panel-gateway-policy button[aria-expanded="false"][aria-label="Details"]');
    expect(wrapper.text()).not.toContain("Quota Limit");
    await opener.trigger("click");
    expect(opener.attributes("aria-expanded")).toBe("true");
    expect(wrapper.text()).toContain("Quota Limit");
  });
});

describe("SettingsView: Claude system blocks", () => {
  it("start closed, and a new one is open", async () => {
    const wrapper = await mountSettings();
    const closed = () => wrapper.findAll('[aria-label="Show block details"]');
    const texts = () => wrapper.findAll<HTMLTextAreaElement>("textarea").map(({ element }) => element.value);
    const identity = "You are Claude Code, Anthropic's official CLI for Claude.";
    expect(closed()).toHaveLength(3);
    expect(texts()).not.toContain(identity);

    await closed()[1].trigger("click");
    expect(texts()).toContain(identity);

    await wrapper.findAll("button").find((button) => button.text() === "Add block")!.trigger("click");
    expect(closed()).toHaveLength(2);
    expect(wrapper.findAll('[aria-label="Hide block details"]')).toHaveLength(2);
  });
});

describe("SettingsView: tab lookups", () => {
  it("loads only the visible tab's lookups once without dirtying it", async () => {
    const wrapper = await mountSettings({ openai_auto_warmup_enabled: true, affiliate_enabled: true });
    const reads = () => [getGroups, listAccounts, affiliates.listUsers].map((fn) => fn.mock.calls.length);
    expect(reads()).toEqual([0, 0, 0]);
    await wrapper.get('[data-testid="settings-site-name"]').setValue("My gateway");
    await openTab(wrapper, "users");
    expect(reads()).toEqual([1, 0, 0]);
    await openTab(wrapper, "gateway");
    expect(reads()).toEqual([1, 1, 0]);
    await openTab(wrapper, "features");
    await openTab(wrapper, "users");
    await openTab(wrapper, "gateway");
    await openTab(wrapper, "features");
    await flushPromises();
    expect(reads()).toEqual([1, 1, 1]);
    expect(wrapper.findAll('[data-testid="settings-tab-dirty"]')).toHaveLength(1);
    await wrapper.get('[data-testid="settings-discard-button"]').trigger("click");
    expect(wrapper.get("form").classes()).not.toContain("settings-form-dirty");
  });

  it("loads the warm-up count when enabled from a direct Gateway link", async () => {
    const previous = window.location.href;
    window.history.replaceState({}, "", "/admin/settings?tab=gateway");
    try {
      const wrapper = await mountSettings({ openai_auto_warmup_enabled: false });
      expect(listAccounts).not.toHaveBeenCalled();
      await wrapper.get('[data-testid="openai-auto-warmup-toggle"]').trigger("click");
      await flushPromises();
      expect(listAccounts).toHaveBeenCalledTimes(1);
      expect(wrapper.find('[data-testid="openai-auto-warmup-zero-accounts"]').exists()).toBe(true);
    } finally {
      window.history.replaceState({}, "", previous);
    }
  });
});

describe("SettingsView: affiliate list", () => {
  it("keeps one request across rapid tab switches and retries a failed load on return", async () => {
    let fail!: () => void;
    affiliates.listUsers.mockReturnValueOnce(new Promise((_, reject) => {
      fail = () => reject(new Error("busy"));
    }));
    const wrapper = await mountSettings({ affiliate_enabled: true });
    await openTab(wrapper, "features");
    await openTab(wrapper, "general");
    await openTab(wrapper, "features");
    expect(affiliates.listUsers).toHaveBeenCalledTimes(1);
    fail();
    await flushPromises();
    expect(showError).toHaveBeenCalledTimes(1);
    await openTab(wrapper, "general");
    await openTab(wrapper, "features");
    await flushPromises();
    expect(affiliates.listUsers).toHaveBeenCalledTimes(2);
  });

  it("ignores the old list after entering a new search", async () => {
    let fail!: () => void;
    affiliates.listUsers.mockReturnValueOnce(new Promise((_, reject) => {
      fail = () => reject(new Error("stale"));
    }));
    const wrapper = await mountSettings({ affiliate_enabled: true });
    await openTab(wrapper, "features");
    vi.useFakeTimers();
    try {
      await wrapper.get('input[placeholder="Search by email or username"]').setValue("lee");
      fail();
      await vi.advanceTimersByTimeAsync(300);
      expect(showError).not.toHaveBeenCalled();
      expect(affiliates.listUsers).toHaveBeenLastCalledWith(expect.objectContaining({ search: "lee", page: 1 }));
    } finally {
      vi.useRealTimers();
    }
  });
});

describe("SettingsView: dialogs", () => {
  const dialog = () =>
    new DOMWrapper(document.querySelector<HTMLElement>('[role="dialog"][aria-modal="true"]')!);
  const press = async (wrapper: VueWrapper, text: string) => {
    await wrapper.findAll("button").find((button) => button.text() === text)!.trigger("click");
    await flushPromises();
  };
  // A browser submits the form around a field when Enter is pressed in it.
  const pressEnterIn = async (input: DOMWrapper<Element>) => {
    (input.element as HTMLInputElement).form!.requestSubmit();
    await flushPromises();
  };

  it("test a web search with Enter without saving the page", async () => {
    settingsAPI.getWebSearchEmulationConfig = vi.fn(async () => ({
      enabled: true,
      providers: [{ type: "brave", api_key: "", api_key_configured: true, quota_limit: 1000 }],
    }));
    settingsAPI.testWebSearchEmulation = vi.fn(async () => ({
      provider: "brave",
      results: [{ url: "https://example.com", title: "Found it", snippet: "" }],
    }));
    const wrapper = await mountSettings();
    await wrapper.get('button[aria-label="Details"]').trigger("click");
    await press(wrapper, "Test");
    await dialog().get("input").setValue("weather");
    await pressEnterIn(dialog().get("input"));
    expect(settingsAPI.testWebSearchEmulation).toHaveBeenCalledWith("weather");
    expect(dialog().text()).toContain("Found it");
    expect(settingsAPI.updateSettings).not.toHaveBeenCalled();
  });

  it("cancels pending affiliate searches when the view closes", async () => {
    const wrapper = await mountSettings({ affiliate_enabled: true });
    await openTab(wrapper, "features");
    await flushPromises();
    affiliates.listUsers.mockClear();
    vi.useFakeTimers();
    try {
      await wrapper.get('input[placeholder="Search by email or username"]').setValue("lee");
      await press(wrapper, "+ Add Custom User");
      await dialog().get("input").setValue("ann");
      wrapper.unmount();
      await vi.advanceTimersByTimeAsync(350);
      expect([affiliates.listUsers.mock.calls.length, affiliates.lookupUsers.mock.calls.length]).toEqual([0, 0]);
    } finally {
      vi.useRealTimers();
    }
  });

  it("ignores old user lookups and cancels a cleared query", async () => {
    const wrapper = await mountSettings({ affiliate_enabled: true });
    await openTab(wrapper, "features");
    await press(wrapper, "+ Add Custom User");
    const input = dialog().get("input");
    let finish!: () => void;
    affiliates.lookupUsers.mockReturnValueOnce(new Promise((resolve) => {
      finish = () => resolve([{ id: 9, username: "old", email: "old@example.com" }]);
    }));
    vi.useFakeTimers();
    try {
      await input.setValue("old");
      await vi.advanceTimersByTimeAsync(300);
      await input.setValue("ann");
      await vi.advanceTimersByTimeAsync(300);
      finish();
      await flushPromises();
      expect(dialog().text()).toContain("ann@example.com");
      await input.setValue("other");
      await input.setValue("");
      await vi.advanceTimersByTimeAsync(300);
      expect(affiliates.lookupUsers).toHaveBeenCalledTimes(2);
      expect(dialog().text()).not.toContain("ann@example.com");
    } finally {
      vi.useRealTimers();
    }
  });

  it("set the rebate of a user with Enter without saving the page", async () => {
    const wrapper = await mountSettings({ affiliate_enabled: true });
    await press(wrapper, "+ Add Custom User");
    const [user] = dialog().findAll("input");
    await user.setValue("ann");
    await vi.waitFor(() => expect(dialog().text()).toContain("ann@example.com"));
    await dialog().findAll("button").find((button) => button.text().includes("ann@example.com"))!.trigger("click");
    await dialog().get('input[type="number"]').setValue("30");
    await pressEnterIn(dialog().get('input[type="number"]'));
    expect(affiliates.updateUserSettings).toHaveBeenCalledWith(7, { aff_rebate_rate_percent: 30 });
    expect(settingsAPI.updateSettings).not.toHaveBeenCalled();
  });

  it("close with Escape", async () => {
    const wrapper = await mountSettings({ affiliate_enabled: true });
    await press(wrapper, "+ Add Custom User");
    expect(dialog().exists()).toBe(true);
    document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" }));
    await vi.waitFor(() => expect(document.querySelector('[role="dialog"][aria-modal="true"]')).toBeNull());
  });
});

describe("SettingsView: secrets", () => {
  it("leave the page once they are saved", async () => {
    const wrapper = await mountSettings({ tencent_captcha_enabled: true, tencent_captcha_app_id: "1" });
    const inputs = wrapper.findAll<HTMLInputElement>('input[placeholder="Leave empty to keep current value"]');
    for (const input of inputs) await input.setValue("secret");
    await save(wrapper);
    expect(lastPayload()).toMatchObject({
      tencent_captcha_app_secret_key: "secret",
      tencent_captcha_cloud_secret_id: "secret",
      tencent_captcha_cloud_secret_key: "secret",
    });
    expect(inputs.map((input) => input.element.value)).toEqual(["", "", ""]);
  });
});

describe("SettingsView: a card that could not be loaded", () => {
  const cardWith = (wrapper: VueWrapper, title: string) =>
    wrapper.findAll(".card").find((card) => card.find("h2").exists() && card.get("h2").text() === title)!;

  it.each([
    ["529 Overload Cooldown", "getOverloadCooldownSettings"],
    ["429 Default Cooldown", "getRateLimit429CooldownSettings"],
    ["Stream Timeout Handling", "getStreamTimeoutSettings"],
    ["Request Rectifier", "getRectifierSettings"],
    ["Beta Policy", "getBetaPolicySettings"],
    ["Panel API Rate Limiting", "getPanelRateLimitSettings"],
    ["Admin API Key", "getAdminApiKey"],
  ])("%s says so instead of offering defaults", async (title, endpoint) => {
    settingsAPI[endpoint] = vi.fn().mockRejectedValueOnce({ message: "busy" }).mockResolvedValue({});
    const wrapper = await mountSettings();
    const card = cardWith(wrapper, title);
    expect(card.text()).toContain("Failed to load settings");
    expect(card.findAll("button").map((button) => button.text())).not.toContain("Save");
    expect(card.text()).not.toContain("Create Key");

    await card.findAll("button").find((button) => button.text() === "Retry")!.trigger("click");
    await flushPromises();
    expect(card.text()).not.toContain("Failed to load settings");
    expect(card.findAll("button").length).toBeGreaterThan(1);
    expect(wrapper.get("form").classes()).not.toContain("settings-form-dirty");
  });

  it("does not delete the web search providers with the next save", async () => {
    const providers = [{ type: "brave", api_key: "", api_key_configured: true, quota_limit: 1000 }];
    settingsAPI.updateWebSearchEmulationConfig = vi.fn(async () => ({}));
    settingsAPI.getWebSearchEmulationConfig = vi
      .fn()
      .mockRejectedValueOnce({ status: 503, message: "busy" })
      .mockResolvedValue({ enabled: true, providers });
    const wrapper = await mountSettings();
    const card = cardWith(wrapper, "Web Search Emulation");
    expect(card.text()).toContain("Failed to load settings");

    await wrapper.get('[data-testid="settings-site-name"]').setValue("My gateway");
    await save(wrapper);
    expect(lastPayload().site_name).toBe("My gateway");
    expect(settingsAPI.updateWebSearchEmulationConfig).not.toHaveBeenCalled();

    // Loading it later is no unsaved change, and other edits stay.
    await wrapper.get('[data-testid="settings-site-name"]').setValue("Another name");
    await card.findAll("button").find((button) => button.text() === "Retry")!.trigger("click");
    await flushPromises();
    expect(card.text()).toContain("Configured");
    await save(wrapper);
    expect(lastPayload().site_name).toBe("Another name");
    expect(settingsAPI.updateWebSearchEmulationConfig).toHaveBeenCalledWith({ enabled: true, providers });
    expect(wrapper.get("form").classes()).not.toContain("settings-form-dirty");
  });

  it.each([404, 503])("keeps web search read-only while retrying a %s", async (status) => {
    let finish!: (value: AnyRecord) => void;
    const pending = new Promise<AnyRecord>((resolve) => { finish = resolve; });
    settingsAPI.getWebSearchEmulationConfig = vi.fn().mockRejectedValueOnce({ status }).mockReturnValue(pending);
    settingsAPI.updateWebSearchEmulationConfig = vi.fn(async () => ({}));
    const wrapper = await mountSettings();
    const card = cardWith(wrapper, "Web Search Emulation");
    const retry = card.findAll("button").find((button) => button.text() === "Retry");
    expect(retry).toBeDefined();
    await retry!.trigger("click");
    await wrapper.get('[data-testid="settings-site-name"]').setValue("New name");
    await save(wrapper);
    expect(lastPayload().site_name).toBe("New name");
    expect(settingsAPI.updateWebSearchEmulationConfig).not.toHaveBeenCalled();
    expect(card.find('[role="switch"]').exists()).toBe(false);
    expect(card.find('[role="status"]').exists()).toBe(true);

    const providers = [{ type: "brave", api_key_configured: true, quota_limit: 1000 }];
    finish({ enabled: true, providers });
    await flushPromises();
    expect(card.text()).toContain("Configured");
    expect(wrapper.get("form").classes()).not.toContain("settings-form-dirty");
    await wrapper.get('[data-testid="settings-site-name"]').setValue("Next name");
    await save(wrapper);
    expect(settingsAPI.updateWebSearchEmulationConfig).toHaveBeenCalledWith({ enabled: true, providers });
  });

  it("can be the whole page", async () => {
    store({ site_name: "Stored name" });
    settingsAPI.getSettings.mockRejectedValueOnce({ message: "busy" });
    const wrapper = mount(SettingsView, { attachTo: document.body, global: { plugins: [i18n], stubs } });
    await flushPromises();
    expect(wrapper.find("form").exists()).toBe(false);
    await wrapper.findAll("button").find((button) => button.text() === "Retry")!.trigger("click");
    await flushPromises();
    expect(wrapper.get<HTMLInputElement>('[data-testid="settings-site-name"]').element.value).toBe("Stored name");
  });
});

describe("SettingsView: email templates", () => {
  const code = { subject: "Your code", html: "<p>code</p>" };

  beforeEach(() => {
    settingsAPI.getEmailTemplates = vi.fn(async () => ({
      events: ["auth.verify_code", "balance.low"],
      locales: ["en"],
    }));
    settingsAPI.getEmailTemplate = vi.fn(async () => code);
    settingsAPI.previewEmailTemplate = vi.fn(async (body: AnyRecord) => body);
    settingsAPI.updateEmailTemplate = vi.fn(async (_event: string, _locale: string, body: AnyRecord) => body);
    store({});
  });

  async function openEditor() {
    const wrapper = mount(SettingsView, {
      attachTo: document.body,
      global: { plugins: [i18n], stubs: { ...stubs, EmailTemplateEditor: false } },
    });
    await flushPromises();
    return wrapper;
  }

  const saveTemplate = async (wrapper: VueWrapper) => {
    await wrapper.findAll("button").find((button) => button.text() === "Save Template")!.trigger("click");
    await flushPromises();
  };

  it("go back to the open one when another cannot be loaded", async () => {
    settingsAPI.getEmailTemplate = vi.fn().mockResolvedValueOnce(code).mockRejectedValueOnce({ message: "busy" });
    const wrapper = await openEditor();
    await wrapper.get("#email-template-event").setValue("balance.low");
    await flushPromises();
    expect(showError).toHaveBeenLastCalledWith("busy");

    await saveTemplate(wrapper);
    expect(settingsAPI.updateEmailTemplate).toHaveBeenCalledWith("auth.verify_code", "en", code);
  });

  it("cannot be switched while one is being saved", async () => {
    let answer = (_template: AnyRecord) => {};
    settingsAPI.updateEmailTemplate = vi.fn(() => new Promise((resolve) => (answer = resolve)));
    const wrapper = await openEditor();
    const locked = () =>
      ["event", "locale", "subject", "html"].map(
        (name) => wrapper.get<HTMLInputElement>(`#email-template-${name}`).element.disabled,
      );
    expect(locked()).toEqual([false, false, false, false]);
    await saveTemplate(wrapper);
    expect(locked()).toEqual([true, true, true, true]);
    answer(code);
    await flushPromises();
    expect(locked()).toEqual([false, false, false, false]);
  });

  it.each(["getEmailTemplates", "getEmailTemplate"])("can be loaded again after %s failed", async (request) => {
    const works = settingsAPI[request];
    settingsAPI[request] = vi.fn().mockRejectedValueOnce({ message: "busy" }).mockImplementation(works);
    const wrapper = await openEditor();
    expect(wrapper.find("#email-template-subject").exists()).toBe(false);
    expect(wrapper.text()).toContain("Failed to load settings");

    await wrapper.findAll("button").find((button) => button.text() === "Retry")!.trigger("click");
    await flushPromises();
    expect(wrapper.get<HTMLInputElement>("#email-template-subject").element.value).toBe("Your code");
  });
});
