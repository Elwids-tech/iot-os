import { test, expect, type Page } from "@playwright/test";
import AxeBuilder from "@axe-core/playwright";
import { mockAssistant, mockRun, openAssistant } from "./assistant-mock";
import { readFileSync, readdirSync } from "node:fs";
import { fileURLToPath } from "node:url";

const org = "08b842d4-dbe9-44b7-a82f-8409bf31401a";
const other = "5d0c1f9e-7a44-4f7e-9d6b-0c1f2a3b4c5d";
const root = fileURLToPath(
  new URL("../../api-go/resources/help/", import.meta.url),
);
const contexts = JSON.parse(readFileSync(root + "contexts.json", "utf8"));
const articles = readdirSync(root)
  .filter((name) => name.endsWith(".md"))
  .map((name) => {
    const text = readFileSync(root + name, "utf8");
    const [, metadata, body] = /---\n([\s\S]*?)\n---\n([\s\S]*)/.exec(text)!;
    const chunks = body
      .split(/^## /m)
      .slice(1)
      .map((section) => {
        const [title, ...lines] = section.split("\n");
        return {
          id: title.toLowerCase().replaceAll(" ", "-"),
          title,
          html: `<p>${lines
            .join("\n")
            .replaceAll("&", "&amp;")
            .replaceAll("<", "&lt;")
            .replaceAll(">", "&gt;")
            .replace(
              /\[([^\]]+)\]\((\/help\/[^)]+)\)/g,
              '<a href="$2">$1</a>',
            )}</p>`,
        };
      });
    return { ...JSON.parse(metadata), chunks };
  });

async function setup(page: Page, enabled = true) {
  const errors: string[] = [];
  page.on("pageerror", (error) => errors.push(error.message));
  const organization = {
    uuid: org,
    name: "Acme",
    slug: "acme",
    capabilities: {
      devices: {
        view: true,
        manage: true,
        command: true,
        activate: true,
        connections: true,
      },
      device_profiles: {
        view: true,
        view_any: true,
        create: true,
        update: true,
        validate: true,
        publish: true,
      },
    },
  };
  await page.route("**/api/**", async (route) => {
    const url = new URL(route.request().url()),
      path = url.pathname,
      method = route.request().method();
    const data = (value: unknown, status = 200) =>
      route.fulfill({
        status,
        contentType: "application/json",
        body: JSON.stringify({ data: value }),
      });
    if (path === "/api/v1/me")
      return data({
        id: 1,
        name: "Operator",
        email: "operator@example.test",
        email_verified_at: "2026-01-01",
        capabilities: { platform_administration: false },
        organizations: [
          organization,
          {
            ...organization,
            uuid: other,
            name: "Northstar",
            slug: "northstar",
          },
        ],
      });
    if (path.endsWith("/context")) return data(organization);
    if (path.endsWith("/help/page")) {
      const key = url.searchParams.get("context")!;
      return data({
        key,
        ...contexts[key],
        articles: articles.filter((article) => article.contexts.includes(key)),
      });
    }
    if (path.endsWith("/help/articles")) {
      const query = url.searchParams.get("query")?.toLowerCase() ?? "";
      return data(
        articles.filter((article) =>
          JSON.stringify(article).toLowerCase().includes(query),
        ),
      );
    }
    if (path.includes("/help/articles/"))
      return data(
        articles.find((article) => path.endsWith("/" + article.slug)),
      );
    if (path.endsWith("/dag/node-types")) return data([]);
    if (path.endsWith("/settings") && path.includes("automation"))
      return data({ enabled: true, stopped: false });
    return route.fulfill({
      contentType: "application/json",
      body: JSON.stringify({
        data: [],
        meta: { total: 0, current_page: 1, last_page: 1 },
      }),
    });
  });
  const { requests } = await mockAssistant(page, {
    enabled,
    guides: false,
    onMessage: (_, body) => {
      const key = body.page_context.page;
      const { overview, title } = contexts[key];
      return mockRun(crypto.randomUUID(), body.text, "Review the documented steps, then confirm explicitly.", {
        subject_kind: "general",
        created_at: new Date().toISOString(),
        help_context: { key, title },
        help_answer: {
          answer: "Review the documented steps, then confirm explicitly.",
          supported: true,
          citations: [
            {
              citation_id: `${overview}#steps`,
              slug: overview,
              heading: "steps",
              title: articles.find((article) => article.slug === overview).title,
              heading_title: "Steps",
              revision: 1,
            },
          ],
        },
      });
    },
  });
  return { errors, requests };
}

const openHelp = async (page: Page) =>
  page
    .locator('[data-slot="page-header"]')
    .first()
    .getByRole("button", { name: "Help", exact: true })
    .click();

test("contextual guidance, citations and panel switching preserve unsaved workflow and question drafts", async ({
  page,
}) => {
  const { errors, requests } = await setup(page);
  await page.goto(`/organizations/${org}/automation/new`);
  await page.getByLabel("Name", { exact: true }).fill("Unsaved bench workflow");
  await openHelp(page);
  const help = page.getByRole("complementary", { name: "Assistant", exact: true });
  await expect(
    help.getByRole("heading", { name: "Build and activate automations" }),
  ).toBeVisible();
  await page.getByRole("tab", { name: "Simulation", exact: true }).click();
  await expect(
    help.getByRole("heading", { name: "Simulate a saved workflow" }),
  ).toBeVisible();
  // The one conversation is beside the editor, which offers its draft.
  await help.getByRole("tab", { name: "Ask", exact: true }).click();
  await expect(help.getByText("Draft of Unsaved bench workflow")).toBeVisible();
  await help.getByRole("button", { name: "Leave out the open draft" }).click();
  await help.getByRole("button", { name: /^Ask how to use the portal/ }).click();
  await help.getByLabel("Message the assistant").fill("Does simulation send commands?");
  await page.keyboard.press("Escape");
  await expect(help).toBeHidden();
  await openHelp(page);
  await help.getByRole("tab", { name: "Ask", exact: true }).click();
  await expect(help.getByLabel("Message the assistant")).toHaveValue(
    "Does simulation send commands?",
  );
  await expect(page.getByLabel("Name", { exact: true })).toHaveValue(
    "Unsaved bench workflow",
  );
  await help.getByRole("button", { name: "Send message" }).click();
  await expect(
    help.getByText("Review the documented steps, then confirm explicitly.", {
      exact: true,
    }),
  ).toBeVisible();
  const messages = requests.filter((request) => request.path.endsWith("/messages"));
  expect(messages).toHaveLength(1);
  // The page is named by its key; nothing typed in the editor goes with a usage question.
  expect(messages[0].body).toMatchObject({
    text: "Does simulation send commands?",
    page_context: { page: "automation.simulation" },
    work: { kind: "general" },
  });
  expect(JSON.stringify(messages[0].body)).not.toContain("bench");
  await help
    .getByRole("button", { name: "Simulate a saved workflow · Steps" })
    .click();
  await expect(
    help.getByRole("heading", { name: "Simulate a saved workflow" }),
  ).toHaveCount(1);
  await expect(help.locator('[data-heading="steps"]')).toBeInViewport();
  await help.getByRole("button", { name: "Back to Ask" }).click();
  await expect(page.getByLabel("Name", { exact: true })).toHaveValue(
    "Unsaved bench workflow",
  );
  await help.getByRole("button", { name: "Close assistant" }).click();
  await expect(help).toBeHidden();
  await openAssistant(page);
  await expect(help.getByText("Review the documented steps, then confirm explicitly.")).toBeVisible();
  expect(errors).toEqual([]);
});

test("mobile Help fits the viewport, supports search and restores keyboard focus", async ({
  page,
}) => {
  const { errors } = await setup(page, false);
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(`/organizations/${org}/dashboards`);
  // Help is the last of More actions on every page (spec 056).
  const more = page.locator('[data-slot="page-header"]').getByRole("button", { name: "More actions" });
  await more.click();
  await page.getByRole("dialog", { name: "More actions" }).getByRole("button", { name: "Help", exact: true }).click();
  const help = page.getByRole("dialog", { name: "Assistant", exact: true });
  await expect(
    help.getByRole("heading", { name: "Build and use dashboards" }),
  ).toBeVisible();
  await help.getByRole("tab", { name: "All guides" }).click();
  await help.getByLabel("Search guides").fill("quasar unicorn");
  await expect(help.getByText("No matching guides")).toBeVisible();
  await help.getByLabel("Search guides").fill("unit conversions");
  await help
    .getByRole("button", { name: /Define parameters and unit conversions/ })
    .click();
  await expect(
    help.getByRole("heading", {
      name: "Define parameters and unit conversions",
    }),
  ).toBeVisible();
  await help.getByRole("tab", { name: "Ask", exact: true }).click();
  await expect(help.getByText("Assistant unavailable", { exact: true })).toBeVisible();
  expect(
    (await new AxeBuilder({ page }).include('[role="dialog"]').analyze())
      .violations,
  ).toEqual([]);
  const bounds = await help.boundingBox();
  expect(bounds?.width).toBe(390);
  expect(bounds!.height).toBeLessThanOrEqual(844);
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth,
    ),
  ).toBe(true);
  await page.keyboard.press("Escape");
  await expect(help).toBeHidden();
  await expect(more).toBeFocused();
  expect(errors).toEqual([]);
});

test("all sections offer Help; navigation retains an article and organization switching clears private drafts", async ({
  page,
}) => {
  const { errors } = await setup(page);
  for (const section of [
    "dashboards",
    "alerts",
    "devices",
    "gateways",
    "telemetry",
    "geofences",
    "discovery",
    "device-profiles",
    "integrations",
    "automation",
  ]) {
    await page.goto(`/organizations/${org}/${section}`);
    const header = page.locator('[data-slot="page-header"]').first();
    await expect(header.getByRole("button", { name: "Help", exact: true })).toBeVisible();
    await expect(header.getByRole("button", { name: "Assistant", exact: true })).toBeVisible();
  }
  await page.goto(`/organizations/${org}/dashboards`);
  await openHelp(page);
  const help = page.getByRole("complementary", { name: "Assistant", exact: true });
  await help.getByRole("tab", { name: "All guides" }).click();
  await help.getByLabel("Search guides").fill("unit conversions");
  await help
    .getByRole("button", { name: /Define parameters and unit conversions/ })
    .click();
  await page.getByRole("link", { name: "Devices", exact: true }).click();
  await expect(
    help.getByRole("heading", {
      name: "Define parameters and unit conversions",
    }),
  ).toBeVisible();
  await help.getByRole("tab", { name: "Ask", exact: true }).click();
  await help.getByRole("button", { name: /^Ask how to use the portal/ }).click();
  await help.getByLabel("Message the assistant").fill("Private Acme draft");
  await page.getByRole("button", { name: "Organization: Acme" }).click();
  await page.getByRole("option", { name: "Northstar" }).click();
  await expect(page).toHaveURL(`/organizations/${other}/devices`);
  await help.getByRole("tab", { name: "Ask", exact: true }).click();
  await expect(help.getByLabel("Message the assistant")).toHaveValue("");
  await expect(help.getByText(/· Northstar$/)).toBeVisible();
  expect(errors).toEqual([]);
});

test("the header Assistant suggests work for the page and starts it from any page", async ({
  page,
}) => {
  const { errors } = await setup(page);
  await page.goto(`/organizations/${org}/devices`);
  await openAssistant(page);
  const help = page.getByRole("complementary", { name: "Assistant", exact: true });
  await expect(help.getByRole("heading", { name: "What can I help with?" })).toBeVisible();
  const here = help.getByRole("region", { name: "Suggested here" });
  await expect(here.getByRole("button")).toHaveCount(2);
  await expect(here.getByRole("button", { name: /^Alert me when a reading crosses a limit/ })).toBeVisible();

  // The work starts beside the device list; no detour through Device profiles.
  await here.getByRole("button", { name: /^Describe a new kind of device/ }).click();
  await expect(help.getByText("Build a profile together")).toBeVisible();
  await expect(help.getByLabel("Message the assistant")).toBeFocused();
  await expect(page).toHaveURL(`/organizations/${org}/devices`);
  await help.getByRole("button", { name: "New conversation" }).click();

  // A guide question is ready to send.
  await help
    .getByRole("region", { name: "Questions about this page" })
    .getByRole("button", { name: "How do I add a device?" })
    .click();
  await expect(help.getByLabel("Message the assistant")).toHaveValue("How do I add a device?");
  await help.getByRole("button", { name: "New conversation" }).click();

  // So is an automation's request, on the page the person is on.
  await here.getByRole("button", { name: /^Alert me when a reading crosses a limit/ }).click();
  await expect(page).toHaveURL(`/organizations/${org}/devices`);
  await expect(help.getByText("Describe the behavior you want")).toBeVisible();
  await expect(help.getByLabel("Message the assistant")).toHaveValue(/above 60 °C for 5 minutes/);

  // The header button closes the panel, and opens it as it was.
  await openAssistant(page);
  await expect(help).toBeHidden();
  await openAssistant(page);
  await expect(help.getByLabel("Message the assistant")).toHaveValue(/above 60 °C for 5 minutes/);
  expect(errors).toEqual([]);
});
