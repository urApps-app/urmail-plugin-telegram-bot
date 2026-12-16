import { describe, expect, it } from "vitest";
import { tgEffectiveBindingPolicy, tgPolicyAllows } from "./tg-app-api";

describe("tgPolicyAllows", () => {
  it("enforces admin content_policy levels", () => {
    expect(tgPolicyAllows("notify_only", "action")).toBe(true);
    expect(tgPolicyAllows("notify_only", "summarize")).toBe(false);
    expect(tgPolicyAllows("notify_only", "read")).toBe(false);
    expect(tgPolicyAllows("notify_only", "send")).toBe(false);

    expect(tgPolicyAllows("summary", "action")).toBe(true);
    expect(tgPolicyAllows("summary", "summarize")).toBe(true);
    expect(tgPolicyAllows("summary", "read")).toBe(false);
    expect(tgPolicyAllows("summary", "send")).toBe(false);

    expect(tgPolicyAllows("full_body", "action")).toBe(true);
    expect(tgPolicyAllows("full_body", "summarize")).toBe(true);
    expect(tgPolicyAllows("full_body", "read")).toBe(true);
    expect(tgPolicyAllows("full_body", "send")).toBe(false);

    expect(tgPolicyAllows("allow_send", "action")).toBe(true);
    expect(tgPolicyAllows("allow_send", "summarize")).toBe(true);
    expect(tgPolicyAllows("allow_send", "read")).toBe(true);
    expect(tgPolicyAllows("allow_send", "send")).toBe(true);
  });
});

describe("tgEffectiveBindingPolicy", () => {
  it("takes the stricter of binding and tenant policies", () => {
    expect(tgEffectiveBindingPolicy(undefined, "full_body")).toBe("full_body");
    expect(tgEffectiveBindingPolicy("", "notify_only")).toBe("notify_only");
    expect(tgEffectiveBindingPolicy("allow_send", "full_body")).toBe("full_body");
    expect(tgEffectiveBindingPolicy("notify_only", "allow_send")).toBe("notify_only");
    expect(tgEffectiveBindingPolicy("summary", "summary")).toBe("summary");
    expect(tgEffectiveBindingPolicy("allow_send", "summary")).toBe("summary");
    expect(tgEffectiveBindingPolicy("bogus", "summary")).toBe("notify_only");
    expect(tgEffectiveBindingPolicy("allow_send", "bogus")).toBe("notify_only");
    expect(tgEffectiveBindingPolicy(undefined, undefined)).toBeUndefined();
  });
});
