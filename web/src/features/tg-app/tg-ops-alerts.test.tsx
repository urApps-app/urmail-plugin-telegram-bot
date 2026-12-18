import { render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { I18nProvider } from "@/app/providers";
import { formatH23DateTime } from "@/lib/format-h23";
import * as api from "./tg-app-api";
import { TgOpsView } from "./tg-ops-view";

vi.mock("./public-app-bridge", () => ({ isSandboxedMiniApp: () => true }));

afterEach(() => vi.restoreAllMocks());

const recovered = {
  alert_key: "onboarding:1",
  kind: "onboarding_requires_review",
  state: "resolved",
  first_seen_at: "2026-12-08T10:54:23Z",
  last_seen_at: "2026-12-15T07:20:00Z",
  resolved_at: "2026-12-18T14:35:00Z",
};

function showAlerts(locale: string, alerts: api.TgOpsStatus["alerts"]) {
  vi.spyOn(navigator, "language", "get").mockReturnValue(locale);
  vi.spyOn(api, "getTgOpsStatus").mockResolvedValue({ alerts });
  render(
    <I18nProvider initialLocale={locale}>
      <TgOpsView hasMailboxes={false} onBindMailbox={vi.fn()} />
    </I18nProvider>,
  );
}

it.each([
  [
    "zh-CN",
    "1 条活跃告警",
    "主机资源使用率过高",
    "近 24 小时已恢复",
    "域名接入",
    "已显示 1 / 共 14",
  ],
  [
    "en",
    "Active alerts: 1",
    "High host resource usage",
    "Resolved in the last 24h",
    "Domain onboarding",
    "Showing 1 of 14",
  ],
])(
  "separates active alerts from recoveries using the bundled %s catalog",
  async (locale, active, pressure, heading, onboarding, preview) => {
    showAlerts(locale, {
      firing_count: 1,
      resolved_count: 14,
      items: [
        recovered,
        {
          alert_key: "telemetry_resource_pressure",
          kind: "telemetry_resource_pressure",
          state: "firing",
          first_seen_at: recovered.first_seen_at,
          last_seen_at: new Date().toISOString(),
        },
      ],
    });
    await screen.findByText(active);
    expect(screen.getByText(pressure)).toBeTruthy();
    const section = screen.getByRole("region", { name: heading });
    expect(section.textContent).toContain(onboarding);
    expect(section.textContent).toContain(
      formatH23DateTime(recovered.resolved_at),
    );
    expect(section.textContent).toContain(preview);
    expect(section.textContent).not.toContain(pressure);
    expect(section.textContent).not.toMatch(/需核查|needs review/);
    expect(document.body.textContent).not.toContain(
      formatH23DateTime(recovered.last_seen_at),
    );
    expect(document.body.textContent).not.toMatch(
      /onboarding:1|请复核|Verify status|onboarding_requires_review/,
    );
  },
);

it("shows recoveries on an older host without inventing a total or an active alert", async () => {
  showAlerts("en", {
    firing_count: 0,
    items: [
      { ...recovered, kind: "dns_requires_review" },
      { ...recovered, alert_key: "internal:test", kind: "internal_test" },
    ],
  });
  await screen.findByText("No active alerts");
  expect(screen.getByText("DNS change")).toBeTruthy();
  expect(screen.getByText("Operational alerts")).toBeTruthy();
  expect(document.body.textContent).not.toMatch(
    /internal|Showing|Review alerts in the console/,
  );
});

it("keeps the recovery total when active alerts fill the preview", async () => {
  showAlerts("en", {
    firing_count: 15,
    resolved_count: 4,
    items: Array.from({ length: 10 }, (_, i) => ({
      ...recovered,
      state: "firing",
      alert_key: "onboarding:" + i,
      resolved_at: undefined,
    })),
  });
  await screen.findByText("Active alerts: 15");
  expect(screen.getAllByText("Domain onboarding needs review")).toHaveLength(
    10,
  );
  expect(screen.getByText("Showing 10 of 15")).toBeTruthy();
  expect(screen.getByText("Showing 0 of 4")).toBeTruthy();
});
