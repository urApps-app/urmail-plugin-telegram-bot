import { render, screen } from "@testing-library/react";
import { useTranslation } from "react-i18next";
import { expect, it, vi } from "vitest";
import { I18nProvider } from "./providers";
import { request } from "@/lib/api/client";

vi.mock("@/features/tg-app/public-app-bridge", () => ({
  isSandboxedMiniApp: () => true,
}));
vi.mock("@/lib/api/client", () => ({ request: vi.fn() }));

function InboxLabel() {
  const { t } = useTranslation();
  return <span>{t("tg_app.folder_inbox")}</span>;
}

it("uses bundled English in an opaque frame without storage or fetch", async () => {
  vi.spyOn(window, "localStorage", "get").mockImplementation(() => {
    throw new DOMException("Opaque frame", "SecurityError");
  });
  vi.spyOn(navigator, "language", "get").mockReturnValue("en-GB");
  try {
    render(<I18nProvider><InboxLabel /></I18nProvider>);
    expect(await screen.findByText("Inbox")).toBeTruthy();
    expect(request).not.toHaveBeenCalled();
  } finally {
    vi.restoreAllMocks();
  }
});
