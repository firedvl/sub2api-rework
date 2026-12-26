import { beforeEach, describe, expect, it, vi } from "vitest";
import { createI18n } from "vue-i18n";
import { flushPromises, mount, type VueWrapper } from "@vue/test-utils";

import en from "@/i18n/locales/en";
import SettingsView from "../SettingsView.vue";

type AnyRecord = Record<string, unknown>;

const { settingsAPI, showError, showSuccess } = vi.hoisted(() => ({
  settingsAPI: {
    getSettings: vi.fn(),
    updateSettings: vi.fn(),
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

async function mountSettings(stored: AnyRecord = {}) {
  settingsAPI.getSettings.mockResolvedValue({ ...stored });
  settingsAPI.updateSettings.mockImplementation(async (payload: AnyRecord) => ({
    ...stored,
    ...payload,
  }));
  const wrapper = mount(SettingsView, {
    attachTo: document.body,
    global: {
      plugins: [i18n],
      stubs: {
        AppLayout: { template: "<main><slot /></main>" },
        BackupSettings: true,
        EmailTemplateEditor: true,
        UpdateSettingsCard: true,
        TotpStepUpDialog: true,
        RouterLink: true,
      },
    },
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

function openTabName(wrapper: VueWrapper) {
  return wrapper.get('[role="tab"][aria-selected="true"]').attributes("id");
}

beforeEach(() => {
  vi.clearAllMocks();
  document.body.innerHTML = "";
});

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
