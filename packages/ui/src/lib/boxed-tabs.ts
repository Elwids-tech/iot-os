/**
 * The look of page tabs and table view tabs: a rounded box holding the choices, the
 * selected one filled. Tabs, PageTabs (links) and ViewTabs share it, so the state
 * selectors cover all three.
 */
export const boxedTabs =
  "flex w-fit max-w-full items-center justify-start gap-1 overflow-x-auto rounded-panel bg-card p-1 text-muted-foreground shadow-panel scrollbar-none"

export const boxedTab =
  "inline-flex h-7 max-md:h-auto max-md:min-h-11 flex-none shrink-0 items-center justify-center gap-2 rounded-md px-2.5 text-body font-medium whitespace-nowrap text-muted-foreground outline-none transition-colors hover:bg-muted hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset disabled:pointer-events-none disabled:opacity-50 data-[state=active]:bg-accent data-[state=active]:text-accent-text data-[state=on]:bg-accent data-[state=on]:text-accent-text aria-[current=page]:bg-accent aria-[current=page]:text-accent-text"
