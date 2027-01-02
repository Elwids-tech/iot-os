import { useEffect, useRef, useState } from "react";
import { skipToken, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useLocation, useNavigate } from "react-router-dom";
import type { DeviceDetail, HelpArticle, HelpArticleSummary, HelpNews, HelpPage } from "@iot-os/api-client";
import { Button } from "@iot-os/ui/components/button";
import { Badge } from "@iot-os/ui/components/badge";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@iot-os/ui/components/tabs";
import {
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
  SheetDescription,
} from "@iot-os/ui/components/sheet";
import { keepToastsLeftOf } from "@iot-os/ui/components/sonner";
import {
  Empty,
  EmptyHeader,
  EmptyTitle,
  EmptyDescription,
} from "@iot-os/ui/components/empty";
import { Skeleton } from "@iot-os/ui/components/skeleton";
import { Field, FieldLabel } from "@iot-os/ui/components/field";
import { Input } from "@iot-os/ui/components/input";
import { SearchableSelect } from "@iot-os/ui/components/searchable-select";
import {
  ArrowLeftIcon,
  BookOpenIcon,
  Maximize2Icon,
  PlusIcon,
  SparklesIcon,
  XIcon,
} from "lucide-react";
import { Conversation } from "../assistant/Conversation";
import { ConversationMenu, useConversations } from "../assistant/History";
import { assistantPath, useAssistant } from "../assistant/session";
import { Suggestions, useMayReport } from "../assistant/SuggestionList";
import { assistantSuggestions } from "../assistant/suggestions";
import { Welcome } from "../assistant/Welcome";
import { WorkingOn } from "../assistant/WorkingOn";
import { useVisiblePart } from "@iot-os/ui/hooks/use-keyboard";
import { useIsMobile } from "@iot-os/ui/hooks/use-mobile";
import { RequestError } from "../components/forms";
import { api } from "../lib/api";
import { usePanel, type Guide, type PanelTab } from "../panel/context";
import { newTicketPath, supportPath } from "../support/model";
import { ShowMe } from "./tour";


function ArticleReader({
  article,
  heading,
  onOpen,
}: {
  article: HelpArticle;
  heading?: string;
  onOpen: (target: Guide) => void;
}) {
  const root = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!heading) {
      root.current?.scrollTo({ top: 0 });
      return;
    }
    const section = root.current?.querySelector(
      `[data-heading="${CSS.escape(heading)}"]`,
    );
    section?.scrollIntoView({ block: "start" });
  }, [article.slug, heading]);
  return (
    <div
      ref={root}
      className="min-h-0 flex-1 overflow-y-auto p-4"
      onClick={(event) => {
        const link = (event.target as HTMLElement).closest("a");
        if (!link) return;
        event.preventDefault();
        const match = /^\/help\/([a-z][a-z0-9-]*)(?:#([a-z0-9-]+))?$/.exec(
          link.getAttribute("href") ?? "",
        );
        if (match) onOpen({ slug: match[1], heading: match[2] });
      }}
    >
      <div className="mb-5 flex flex-col gap-2">
        <Badge variant="secondary">{article.section}</Badge>
        <h3 className="text-lg font-semibold">{article.title}</h3>
        <span className="text-xs text-muted-foreground">
          Guide revision {article.revision}
        </span>
      </div>
      {article.tours?.length > 0 && (
        <ul aria-label="Shown on the page" className="mb-5 flex flex-col divide-y rounded-box border">
          {article.tours.map((tour) => (
            <li key={tour.id} className="flex items-center gap-3 px-3 py-2">
              <span className="min-w-0 flex-1 text-body">{tour.title}</span>
              <ShowMe tour={tour} variant="outline" />
            </li>
          ))}
        </ul>
      )}
      <div className="flex flex-col gap-5">
        {article.chunks.map((chunk) => (
          <section
            key={chunk.id}
            data-heading={chunk.id}
            className="scroll-mt-4"
          >
            <h4 className="mb-2 font-medium">{chunk.title}</h4>
            {/* API renders only reviewed Markdown with raw HTML and unsafe links disabled. */}
            <div
              className="text-sm leading-relaxed [&_p]:mb-2 [&_ol]:list-decimal [&_ol]:pl-5 [&_ul]:list-disc [&_ul]:pl-5 [&_li]:mb-2 [&_a]:text-primary [&_a]:underline [&_code]:font-mono"
              dangerouslySetInnerHTML={{ __html: chunk.html }}
            />
          </section>
        ))}
      </div>
    </div>
  );
}

function GuideList({
  articles,
  onOpen,
}: {
  articles: HelpArticleSummary[];
  onOpen: (target: Guide) => void;
}) {
  const groups = new Map<string, HelpArticleSummary[]>();
  for (const article of articles)
    groups.set(article.section, [
      ...(groups.get(article.section) ?? []),
      article,
    ]);
  return (
    <div className="flex flex-col gap-5">
      {[...groups].map(([section, guides]) => (
        <section key={section}>
          <h3 className="mb-2 text-sm font-medium">{section}</h3>
          <div className="flex flex-col gap-2">
            {guides.map((article) => (
              <Button
                key={article.slug}
                variant="outline"
                className="h-auto w-full justify-start whitespace-normal py-3 text-left"
                onClick={() => onOpen({ slug: article.slug })}
              >
                <BookOpenIcon data-icon="inline-start" />
                <span className="min-w-0">
                  <span className="block">{article.title}</span>
                  <span className="mt-1 block text-xs font-normal text-muted-foreground">
                    {article.summary}
                  </span>
                </span>
              </Button>
            ))}
          </div>
        </section>
      ))}
    </div>
  );
}

/** What is new on this page, until the person opens or dismisses it (spec 045, FR-037). */
function NewHere({ org, news, onOpen }: { org: string; news: HelpNews[]; onOpen: (target: Guide) => void }) {
  const cache = useQueryClient();
  const seen = useMutation({
    mutationFn: (id: string) => api.helpNewsSeen(org, id),
    // Gone at once; if it could not be kept, it is offered again another time.
    onMutate: (id) =>
      cache.setQueriesData<HelpPage>({ queryKey: ["help", org, "page"] }, (page) =>
        page && { ...page, news: page.news.filter((item) => item.id !== id) },
      ),
  });
  return (
    <section aria-label="New on this page" className="max-h-1/2 shrink-0 overflow-y-auto border-b p-4">
      <h3 className="skin-label mb-2 text-meta font-medium text-muted-foreground">New on this page</h3>
      <ul className="flex flex-col gap-4">
        {news.map((item) => (
          <li key={item.id} className="flex flex-col gap-2">
            <div>
              <p className="text-body font-medium">{item.title}</p>
              <p className="text-body text-muted-foreground">{item.text}</p>
            </div>
            <div className="flex flex-wrap gap-2">
              {item.tour && <ShowMe tour={item.tour} onStart={() => seen.mutate(item.id)} />}
              <Button
                size="sm"
                variant="outline"
                onClick={() => {
                  seen.mutate(item.id);
                  onOpen({ slug: item.guide });
                }}
              >
                Read the guide
              </Button>
              <Button size="sm" variant="ghost" onClick={() => seen.mutate(item.id)}>
                Dismiss
              </Button>
            </div>
          </li>
        ))}
      </ul>
    </section>
  );
}

/**
 * The Ask tab: the person's conversation with the assistant beside the page, the same one
 * its own page shows. Before anything is asked it offers the work that fits this page.
 */
function Ask({ viewedProfile, page, questions }: { viewedProfile?: string; page?: string; questions: string[] }) {
  const session = useAssistant();
  const { org, selected, detail, availability, attached, about, draft } = session;
  const location = useLocation();
  const [search, setSearch] = useState("");
  const conversations = useConversations(org, search);
  // On a device's page, the device the page already loaded names the profile to improve.
  const [, , , section, resource] = location.pathname.split("/");
  const device = useQuery<DeviceDetail>({
    queryKey: ["device", org, resource],
    queryFn: skipToken,
    enabled: section === "devices" && Boolean(resource),
  });
  const kinds = availability?.kinds;
  const mayReport = useMayReport();
  const suggestions = kinds && assistantSuggestions({
    pathname: location.pathname,
    profile: viewedProfile,
    deviceProfile: device.data?.profile,
    kinds,
    reports: mayReport,
  });
  // Work that was chosen, or that the page is for, starts with what to say about it.
  const work =
    draft.work ?? (attached ? { kind: "automation" as const } : about?.kind === "onboarding" ? about : null);
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="flex flex-col gap-1.5 border-b px-3 py-2">
        <div className="flex items-center gap-1">
          <div className="min-w-0 flex-1">
            <SearchableSelect
              label="Conversation"
              labelHidden
              value={selected ?? ""}
              selectedLabel={detail?.title}
              options={conversations.rows.map((row) => ({ value: row.id, label: row.title }))}
              search={search}
              onSearchChange={setSearch}
              loading={conversations.isPending}
              onChange={session.open}
              placeholder="New conversation"
              emptyText="No conversation has these words."
            />
          </div>
          <Button
            variant="ghost"
            size="icon-sm"
            aria-label="New conversation"
            title="New conversation"
            disabled={!selected && !draft.work}
            onClick={() => (selected ? session.open(null) : session.updateDraft({ work: undefined }))}
          >
            <PlusIcon />
          </Button>
          <ConversationMenu />
        </div>
        <WorkingOn />
      </div>
      <Conversation
        start={
          !availability ? (
            session.availabilityError ? null : <Skeleton className="h-60" />
          ) : work && availability.kinds[work.kind] ? (
            <Welcome kind={work.kind} uuid={"uuid" in work ? work.uuid : undefined} />
          ) : (
            availability.enabled && (
              <Suggestions
                page={page}
                here={suggestions?.here ?? []}
                more={suggestions?.more ?? []}
                questions={availability.kinds.general ? questions : []}
              />
            )
          )
        }
      />
    </div>
  );
}

/**
 * The workspace panel: one docked rail (a sheet below xl) with an Ask tab for the
 * assistant and two tabs of guides. The conversation in Ask can move to a page of its
 * own (assistant/AssistantPage.tsx) and back; on that page the panel holds the guides only.
 */
export default function HelpPanel({
  org,
  organizationName,
  context,
  viewedProfile,
}: {
  org: string;
  organizationName: string;
  context: string;
  viewedProfile?: string;
}) {
  const location = useLocation();
  const navigate = useNavigate();
  const { selected, fullPage } = useAssistant();
  const { open, tab, setTab, guide, setGuide, closePanel: onClose } = usePanel();
  const [search, setSearch] = useState("");
  const [debouncedSearch, setDebouncedSearch] = useState("");
  const [mobile, setMobile] = useState(
    () => !window.matchMedia("(min-width: 1280px)").matches,
  );
  const phone = useIsMobile();
  const visible = useVisiblePart();
  const panel = useRef<HTMLElement>(null);
  const trigger = useRef<HTMLElement | null>(null);
  const onCloseRef = useRef(onClose);
  onCloseRef.current = onClose;
  useEffect(() => {
    const media = window.matchMedia("(min-width: 1280px)");
    const change = () => setMobile(!media.matches);
    media.addEventListener("change", change);
    return () => media.removeEventListener("change", change);
  }, []);
  // Docked beside the page, toasts stack to the panel's left.
  useEffect(() => keepToastsLeftOf(panel.current), [mobile]);
  useEffect(() => {
    const timer = window.setTimeout(() => setDebouncedSearch(search), 250);
    return () => window.clearTimeout(timer);
  }, [search]);
  useEffect(() => {
    if (!open) return;
    trigger.current =
      document.activeElement instanceof HTMLElement
        ? document.activeElement
        : null;
    if (!mobile) panel.current?.focus();
    // An open picker, menu or popover takes Escape; the panel closes only on a later one.
    // Noted before any handler runs, since the layer may close before this Escape reaches the panel.
    let layerOpen = false;
    const before = (event: KeyboardEvent) => {
      layerOpen =
        event.key === "Escape" &&
        !!document.querySelector(
          '[data-radix-popper-content-wrapper], [data-slot="select-content"], [role="menu"]',
        );
    };
    const escape = (event: KeyboardEvent) => {
      if (
        event.key === "Escape" &&
        !event.defaultPrevented &&
        !layerOpen &&
        !mobile &&
        !(event.target as HTMLElement)?.closest('[role="dialog"]')
      ) {
        onCloseRef.current();
      }
    };
    window.addEventListener("keydown", before, true);
    document.addEventListener("keydown", escape);
    return () => {
      window.removeEventListener("keydown", before, true);
      document.removeEventListener("keydown", escape);
      trigger.current?.focus();
    };
  }, [open, mobile]);

  const page = useQuery({
    queryKey: ["help", org, "page", context],
    queryFn: () => api.helpPage(org, context),
    enabled: open,
    staleTime: 60000,
  });
  const news = page.data?.news ?? [];
  const articles = useQuery({
    queryKey: ["help", org, "articles", debouncedSearch],
    queryFn: () => api.helpArticles(org, debouncedSearch),
    enabled: open && tab === "guides",
    staleTime: 60000,
  });
  const overview = useQuery({
    queryKey: ["help", org, "article", page.data?.overview],
    queryFn: () => api.helpArticle(org, page.data!.overview),
    enabled: open && tab === "page" && !guide && Boolean(page.data),
    staleTime: 60000,
  });
  const articleQuery = useQuery({
    queryKey: ["help", org, "article", guide?.slug],
    queryFn: () => api.helpArticle(org, guide!.slug),
    enabled: open && Boolean(guide),
    staleTime: 60000,
  });
  const content = (
    <div className="flex h-full min-h-0 flex-col">
      <div className="flex items-start gap-1 border-b px-4 py-3">
        <div className="min-w-0 flex-1">
          <h2 id="help-title" className="flex items-center gap-2 font-semibold">
            {fullPage ? <BookOpenIcon className="size-4" /> : <SparklesIcon className="size-4" />}
            {fullPage ? "Help" : "Assistant"}
          </h2>
          <p id="help-description" className="truncate text-xs text-muted-foreground">
            {tab === "ask" ? "One conversation for questions and setup" : "Guides"} · {organizationName}
          </p>
        </div>
        {tab === "ask" && (
          <Button
            size="icon"
            variant="ghost"
            aria-label="Open full page"
            title="Open full page"
            onClick={() => navigate(assistantPath(org, selected))}
          >
            <Maximize2Icon />
          </Button>
        )}
        <Button size="icon" variant="ghost" aria-label="Close assistant" onClick={onClose}>
          <XIcon />
        </Button>
      </div>
      <Tabs
        value={tab}
        onValueChange={(value) => setTab(value as PanelTab)}
        className="flex min-h-0 flex-1 flex-col gap-0"
      >
        <div className="border-b px-3 py-2">
          <TabsList variant="boxed" aria-label="Assistant views">
            {!fullPage && <TabsTrigger value="ask">Ask</TabsTrigger>}
            <TabsTrigger value="page">
              This page
              {news.length > 0 && <Badge variant="secondary">{news.length} new</Badge>}
            </TabsTrigger>
            <TabsTrigger value="guides">All guides</TabsTrigger>
          </TabsList>
        </div>
        <TabsContent value={tab} className="flex min-h-0 flex-1 flex-col">
          {guide ? (
            <>
              <div className="border-b p-3">
                <Button variant="ghost" size="sm" onClick={() => setGuide(null)}>
                  <ArrowLeftIcon data-icon="inline-start" />
                  Back to {tab === "ask" ? "Ask" : tab === "guides" ? "all guides" : "this page"}
                </Button>
              </div>
              {articleQuery.isPending ? (
                <Skeleton className="m-4 h-40" />
              ) : articleQuery.error ? (
                <div className="p-4">
                  <RequestError error={articleQuery.error} />
                </div>
              ) : (
                articleQuery.data && (
                  <ArticleReader article={articleQuery.data} heading={guide.heading} onOpen={setGuide} />
                )
              )}
            </>
          ) : tab === "ask" ? (
            <Ask viewedProfile={viewedProfile} page={page.data?.title} questions={page.data?.articles[0]?.questions ?? []} />
          ) : tab === "page" ? (
            <div className="flex min-h-0 flex-1 flex-col">
              {news.length > 0 && <NewHere org={org} news={news} onOpen={setGuide} />}
              {page.isPending || (page.data && overview.isPending) ? (
                <Skeleton className="m-4 h-40" />
              ) : page.error || overview.error ? (
                <div className="p-4">
                  <RequestError error={page.error || overview.error} />
                </div>
              ) : (
                overview.data && (
                  <ArticleReader article={overview.data} onOpen={setGuide} />
                )
              )}
            </div>
          ) : (
            <div className="flex min-h-0 flex-1 flex-col">
              <div className="p-4">
                <Field>
                  <FieldLabel htmlFor="help-search">Search guides</FieldLabel>
                  <Input
                    id="help-search"
                    placeholder="Try units, activation, or commands…"
                    value={search}
                    onChange={(event) => setSearch(event.target.value)}
                  />
                </Field>
              </div>
              <div className="min-h-0 flex-1 overflow-y-auto px-4 pb-4">
                {articles.isPending ? (
                  <Skeleton className="h-40" />
                ) : articles.error ? (
                  <RequestError error={articles.error} />
                ) : articles.data?.length ? (
                  <GuideList articles={articles.data} onOpen={setGuide} />
                ) : (
                  <Empty>
                    <EmptyHeader>
                      <EmptyTitle>No matching guides</EmptyTitle>
                      <EmptyDescription>
                        Try a shorter phrase or a different feature name.
                      </EmptyDescription>
                    </EmptyHeader>
                  </Empty>
                )}
              </div>
            </div>
          )}
        </TabsContent>
      </Tabs>
      <nav
        aria-label="Support"
        className="flex flex-wrap items-center gap-x-3 gap-y-1 border-t px-4 py-2 text-meta"
      >
        <Link className="text-primary hover:underline" to={newTicketPath(org, "bug", location.pathname)} onClick={onClose}>
          Report a problem
        </Link>
        <Link className="text-primary hover:underline" to={newTicketPath(org, "improvement", location.pathname)} onClick={onClose}>
          Suggest an improvement
        </Link>
        <Link className="text-primary hover:underline" to={supportPath(org)} onClick={onClose}>
          Your tickets
        </Link>
      </nav>
    </div>
  );

  if (mobile)
    return (
      <Sheet open={open} onOpenChange={(value) => !value && onClose()}>
        <SheetContent
          showCloseButton={false}
          // Full width on phones (under 768 px, FR-005); a 440 px panel from there to 1280 px.
          className="w-full! max-w-none! gap-0 p-0 md:w-[440px]!"
          // The message box stays above a phone's keyboard.
          style={phone && visible ? { top: visible.top, height: visible.height, bottom: "auto" } : undefined}
          onCloseAutoFocus={(event) => {
            event.preventDefault();
            trigger.current?.focus();
          }}
        >
          <SheetHeader className="sr-only">
            <SheetTitle>Assistant</SheetTitle>
            <SheetDescription>
              Your conversation and the guides for {organizationName}
            </SheetDescription>
          </SheetHeader>
          {content}
        </SheetContent>
      </Sheet>
    );
  return (
    <aside
      ref={panel}
      inert={!open}
      data-state={open ? "open" : "closed"}
      tabIndex={-1}
      aria-labelledby="help-title"
      aria-describedby="help-description"
      // Slides in from the right edge; closed it is off-screen, invisible and inert.
      className="fixed inset-y-0 right-0 w-[440px] border-l bg-background outline-none transition-[transform,visibility] duration-200 ease-out data-closed:invisible data-closed:translate-x-full"
    >
      {content}
    </aside>
  );
}
