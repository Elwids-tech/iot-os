import type {
  AssistantConversation,
  AssistantDetail,
  AssistantRun,
} from "./assistant";

export type HelpArticleSummary = {
  slug: string;
  title: string;
  summary: string;
  section: string;
  contexts: string[];
  revision: number;
  questions: string[];
};
export type HelpArticle = HelpArticleSummary & {
  chunks: { id: string; title: string; html: string }[];
  tours: HelpTour[];
};
/** One step of a tour: `control` is a `data-guide` in the portal, on the page of a Help context. */
export type HelpTourStep = {
  page: string;
  control: string;
  text: string;
  /** The person presses the control, the next step's page opens, or they press Next. */
  done: "click" | "visit" | "manual";
  /** What they need permission for, in words, when they may not do this step. */
  needs: string | null;
};
export type HelpTour = { id: string; title: string; steps: HelpTourStep[] };
/** Something new on a page, shown until the person opens or dismisses it. */
export type HelpNews = {
  id: string;
  title: string;
  text: string;
  guide: string;
  tour: HelpTour | null;
};
export type HelpPage = {
  key: string;
  title: string;
  overview: string;
  articles: HelpArticleSummary[];
  news: HelpNews[];
};
export type HelpCitation = {
  citation_id: string;
  slug: string;
  heading: string;
  title: string;
  heading_title: string;
  revision: number;
};
export type HelpAnswer = {
  answer: string;
  supported: boolean;
  citations: HelpCitation[];
};
export type HelpRun = AssistantRun & {
  help_context: { key: string; title: string };
  help_answer: HelpAnswer | null;
};
export type HelpConversation = AssistantConversation & { scope: "help" };
export type HelpDetail = Omit<AssistantDetail, "runs"> & {
  scope: "help";
  runs: HelpRun[];
};
