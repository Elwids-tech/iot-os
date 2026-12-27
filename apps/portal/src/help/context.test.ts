import { readFileSync, readdirSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { helpContextForPath, pageAddress } from "./context";

describe("Help context", () => {
  it("resolves task context without including private resource identifiers", () => {
    expect(
      helpContextForPath(
        "/organizations/private-org/devices/private-device/commands",
      ),
    ).toBe("devices.commands");
    expect(
      helpContextForPath(
        "/organizations/private-org/devices/private-device/measurements",
      ),
    ).toBe("devices.measurements");
    expect(
      helpContextForPath(
        "/organizations/private-org/device-profiles/private-profile/review",
      ),
    ).toBe("device-profiles.review");
    expect(
      helpContextForPath(
        "/organizations/private-org/device-profiles/private-profile/firmware",
      ),
    ).toBe("device-profiles.firmware");
    expect(
      helpContextForPath(
        "/organizations/private-org/alerts/notifications/private-workflow",
      ),
    ).toBe("alerts.notifications.workflow");
    expect(helpContextForPath("/organizations/private-org/alerts")).toBe("alerts");
    expect(
      helpContextForPath("/organizations/private-org/alerts/private-alert"),
    ).toBe("alerts.detail");
    expect(helpContextForPath("/organizations/private-org/alerts/events")).toBe(
      "alerts.events",
    );
    expect(
      helpContextForPath("/organizations/private-org/alerts/preferences"),
    ).toBe("alerts.preferences");
    expect(helpContextForPath("/organizations/private-org/geofences/new")).toBe(
      "geofences.editor",
    );
    expect(helpContextForPath("/organizations/private-org/hierarchy")).toBe("hierarchy");
    expect(helpContextForPath("/organizations/private-org/hierarchy/types")).toBe("hierarchy.types");
    expect(helpContextForPath("/organizations/private-org/hierarchy/e-1/points")).toBe("hierarchy.entity");
    expect(helpContextForPath("/organizations/private-org/members")).toBe("members");
    expect(helpContextForPath("/organizations/private-org/roles")).toBe("roles");
    expect(helpContextForPath("/organizations/private-org/roles/42")).toBe("roles.editor");
    expect(helpContextForPath("/organizations/private-org/settings/members")).toBe("members");
    expect(helpContextForPath("/organizations/private-org/settings/roles")).toBe("roles");
    expect(helpContextForPath("/organizations/private-org/settings/roles/42")).toBe("roles.editor");
    expect(helpContextForPath("/organizations/private-org/settings/notifications")).toBe("alerts.notifications");
    expect(
      helpContextForPath("/organizations/private-org/settings/notifications/private-workflow"),
    ).toBe("alerts.notifications.workflow");
    expect(helpContextForPath("/organizations/private-org/settings/my-notifications")).toBe("settings.my-notifications");
    expect(helpContextForPath("/billing")).toBe("billing.branding");
    expect(helpContextForPath("/account/security")).toBe("account.security");
    expect(helpContextForPath("/account/security/setup")).toBe("account.security");
    expect(helpContextForPath("/organizations/private-org/settings/security")).toBe("account.security");
    expect(helpContextForPath("/organizations/private-org/settings/email")).toBe("settings.my-notifications");
    expect(helpContextForPath("/organizations/private-org/settings/usage")).toBe("billing.usage");
    expect(helpContextForPath("/organizations/private-org/settings/sign-in-apps")).toBe("settings.sign-in-apps");
  });
  it("uses section overviews for unsupported tabs and getting started outside a workspace", () => {
    expect(
      helpContextForPath(
        "/organizations/private-org/devices/private-device/unknown",
      ),
    ).toBe("devices.overview");
    expect(
      helpContextForPath("/organizations/private-org/unknown/private-id"),
    ).toBe("getting-started");
    expect(helpContextForPath("/organizations")).toBe("getting-started");
  });
});

const guides = new URL("../../../api-go/resources/help/", import.meta.url);

describe("Where a tour's pages are", () => {
  it("opens every page the guides' tours name, or the list to choose from", () => {
    const pages = readdirSync(guides)
      .filter((file) => file.endsWith(".md"))
      .flatMap((file) => JSON.parse(readFileSync(new URL(file, guides), "utf8").split(/^---$/m)[1]).tours ?? [])
      .flatMap((tour: { steps: { page: string }[] }) => tour.steps.map((step) => step.page));
    expect(pages.length).toBeGreaterThan(0);
    for (const page of new Set<string>(pages)) {
      expect(helpContextForPath(pageAddress("org", page, "item")!.path), page).toBe(page);
      const { path, choose } = pageAddress("org", page)!;
      expect(choose !== undefined || helpContextForPath(path) === page, page).toBe(true);
    }
  });
  it("knows no address for a step of an editor", () => {
    expect(pageAddress("org", "device-profiles.parameters.basics", "item")).toBeNull();
    expect(pageAddress("org", "dashboards.panel")).toBeNull();
  });
});
