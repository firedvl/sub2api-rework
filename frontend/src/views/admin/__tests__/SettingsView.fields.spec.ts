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

const { settingsAPI, showError, showSuccess } = vi.hoisted(() => ({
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
      accounts: answering(),
      payment: answering(),
      groups: answering({ getAll: async () => [] }),
      proxies: answering({ list: async () => ({ items: [] }) }),
    },
  };
});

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
  async function openSettings() {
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
      { attachTo: document.body, global: { plugins: [i18n, router], stubs } },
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
