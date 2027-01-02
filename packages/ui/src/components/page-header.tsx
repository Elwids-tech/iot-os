import * as React from "react"
import { Link } from "react-router-dom"
import { ChevronLeftIcon, EllipsisIcon } from "lucide-react"

import { cn } from "@iot-os/ui/lib/utils"
import { Button } from "@iot-os/ui/components/button"
import { Popover, PopoverContent, PopoverTrigger } from "@iot-os/ui/components/popover"
import { SidebarTrigger } from "@iot-os/ui/components/sidebar"
import { PageHelpContext } from "@iot-os/ui/components/page-help"
import { ShellBarContext } from "@iot-os/ui/components/shell-bar"
import { useForge } from "@iot-os/ui/components/skin"
import { useIsMobile } from "@iot-os/ui/hooks/use-mobile"

/**
 * What an app with a tab bar puts in its phone headers (spec 056). Inside it `PageHeader`
 * takes one row at phone width: a main screen has its title, the app's tools, the primary
 * action as an icon, **More actions** and the menu; an inner screen (one with `back`) has
 * back, its title, one action and **More actions**. Without it, as in the admin app, phones keep
 * the app bar with the sidebar's menu.
 */
export const PhoneBarContext = React.createContext<{
  /** In place of a main screen's title, such as the organization's name on Home. */
  title?: React.ReactNode
  /** A main screen's own icons, such as search. */
  tools?: React.ReactNode
  /** Opens the app's menu, at the right end of a main screen. */
  menu?: React.ReactNode
  /** Ends **More actions** on every screen, such as Help. */
  more?: React.ReactNode
  /** Goes back from an inner screen; true when it did, or the link goes to `back.to`. */
  onBack?: (to: string) => boolean
} | null>(null)

// The app name comes from index.html <title>: "IoT OS" (portal) or "IoT OS Admin".
const appName = document.title

/** Each action of `actions`, with fragments opened up and empty slots dropped. */
function actionList(node: React.ReactNode): React.ReactNode[] {
  return React.Children.toArray(node).flatMap((child) =>
    React.isValidElement<{ children?: React.ReactNode }>(child) && child.type === React.Fragment
      ? actionList(child.props.children)
      : [child],
  )
}

/** A primary action: a kit `Button` with the default variant. */
const isPrimary = (node: React.ReactNode) =>
  React.isValidElement<{ variant?: string | null }>(node) &&
  node.type === Button &&
  (node.props.variant ?? "default") === "default"

/**
 * Phones: the actions other than the one kept in view, behind **More actions**. Choosing
 * one closes the list, except an action that opens its own dialog or menu
 * (`aria-haspopup`): that opens above the list, which Radix treats as inside it, so the
 * dialog stays mounted.
 */
function MoreActions({ children, quiet = false }: { children: React.ReactNode; /** In the one-row header: no frame, and no help slot to sit beside. */ quiet?: boolean }) {
  const [open, setOpen] = React.useState(false)
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <Button variant={quiet ? "ghost" : "outline"} size="icon-sm" aria-label="More actions">
          <EllipsisIcon />
        </Button>
      </PopoverTrigger>
      <PopoverContent
        align="end"
        collisionPadding={8}
        aria-label="More actions"
        data-slot="page-header-more"
        onClick={(event) => {
          // React bubbles clicks from portals (a dialog an action opened); only the list's own count.
          if (!event.currentTarget.contains(event.target as Node)) return
          const chosen = (event.target as HTMLElement).closest("button, a")
          if (chosen && !chosen.hasAttribute("aria-haspopup")) setOpen(false)
        }}
        className="w-56 max-w-[calc(100vw-1rem)] gap-1 p-1 *:w-full *:justify-start [&_[data-slot=button]]:w-full [&_[data-slot=button]]:justify-start [&_[data-slot=button]]:gap-2"
      >
        {children}
      </PopoverContent>
    </Popover>
  )
}

/**
 * Page title row (the page h1) with optional back link, muted meta and right-aligned actions.
 * `children` render as a second row for tabs, filters or a time bar.
 * `heading` replaces the h1 content, e.g. a switcher menu trigger; `title` still names the tab.
 * Phones (under 768 px) get an app bar: menu, back, title and the help slot (bell,
 * Assistant, Help) on the first row, then meta and actions. One action stays in view,
 * the primary `Button` or else the first, and the rest go behind **More actions**.
 * An app with a tab bar gives `PhoneBarContext`, and its phone headers take one row.
 * In the Forge skin, from 768 px, this row is the top bar: it also carries what the app
 * passes in `ShellBarContext` (search, status, account).
 */
export function PageHeader({
  title,
  heading,
  back,
  meta,
  actions,
  phoneTools,
  phoneTitle = true,
  phoneAction = true,
  children,
  className,
  helpContext,
}: {
  title: string
  heading?: React.ReactNode
  back?: { to: string; label: string }
  meta?: React.ReactNode
  actions?: React.ReactNode
  /** In a phone's one-row header: icons of the page's own, such as its list's search and filters. */
  phoneTools?: React.ReactNode
  /** False when the page draws its own h1 under a phone's one-row header. */
  phoneTitle?: boolean
  /** False when an inner screen's actions all wait behind **More actions** in the one-row header. */
  phoneAction?: boolean
  children?: React.ReactNode
  className?: string
  helpContext?: string
}) {
  const help = React.useContext(PageHelpContext)
  const phone = useIsMobile()
  const shell = React.useContext(ShellBarContext)
  const bar = useForge() ? shell : null
  const phoneBar = React.useContext(PhoneBarContext)
  const listed = phone ? actionList(actions) : []
  const keep = Math.max(0, listed.findIndex(isPrimary))
  const kept = listed[keep]
  const rest = listed.filter((_, index) => index !== keep)
  const onHelpContextChange = help?.onContextChange
  React.useEffect(() => {
    if (!helpContext || !onHelpContextChange) return
    onHelpContextChange(helpContext)
    return () => onHelpContextChange(undefined)
  }, [helpContext, onHelpContextChange])
  React.useEffect(() => {
    document.title = `${title} · ${appName}`
    return () => {
      document.title = appName
    }
  }, [title])

  const backLink = back && (
    <Link
      to={back.to}
      className="-ml-1 tap-target inline-flex h-7 items-center max-md:min-h-9 max-md:min-w-9 max-md:justify-center gap-1 rounded-sm px-1 text-sm whitespace-nowrap text-muted-foreground outline-none hover:bg-muted hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
    >
      <ChevronLeftIcon className="size-4" />
      <span className="sr-only">Back to </span>
      <span className="max-md:sr-only @max-4xl/bar:sr-only">{back.label}</span>
    </Link>
  )

  if (phone && phoneBar) {
    const inner = Boolean(back)
    // A main screen has room for icons only, so an action without one that is not the main one waits in the list.
    const shown = phoneAction && (inner || isPrimary(kept)) ? kept : undefined
    const others = shown === undefined ? listed : rest
    return (
      <header data-slot="page-header" data-phone-bar={inner ? "inner" : "main"} className={className}>
        {/* The title keeps at least 6 rem; when that does not fit (large text), the icons wrap under it. */}
        <div className={cn("flex min-h-14 flex-wrap items-center gap-2 py-1.5 pr-3", inner ? "pl-2" : "pl-4")}>
          {back && (
            <Link
              to={back.to}
              onClick={(event) => {
                // Opening it in a new tab is the browser's.
                if (event.metaKey || event.ctrlKey || event.shiftKey || event.button !== 0) return
                if (phoneBar.onBack?.(back.to)) event.preventDefault()
              }}
              className="tap-target inline-flex size-9 shrink-0 items-center justify-center rounded-sm outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring"
            >
              <ChevronLeftIcon className="size-5" />
              <span className="sr-only">Back to {back.label}</span>
            </Link>
          )}
          {phoneTitle && (
            <h1
              className={cn(
                "line-clamp-2 min-w-0 flex-1 basis-24 font-semibold tracking-tight",
                inner ? "text-base leading-snug" : "text-2xl leading-tight",
              )}
            >
              {(inner ? undefined : phoneBar.title) ?? heading ?? title}
            </h1>
          )}
          <div className="ml-auto flex max-w-full shrink-0 items-center justify-end gap-2">
            {!inner && phoneBar.tools}
            {phoneTools}
            {shown !== undefined && (
              <div data-slot={inner ? undefined : "phone-bar-action"} className="contents">
                {shown}
              </div>
            )}
            {(others.length > 0 || phoneBar.more) && (
              <MoreActions quiet>
                {others}
                {others.length > 0 && phoneBar.more && <hr className="my-1 border-border" />}
                {phoneBar.more}
              </MoreActions>
            )}
            {!inner && phoneBar.menu}
          </div>
        </div>
        {/* A main screen says it in its content. */}
        {inner && meta && <div className="px-4 pb-2 text-meta text-muted-foreground">{meta}</div>}
        {children && (
          // A record's status reads as one with its name.
          <div className="flex min-h-10 flex-wrap items-center gap-2 px-4 py-1 has-[>[data-slot=entity-status]]:-mt-1 has-[>[data-slot=entity-status]]:min-h-0 has-[>[data-slot=entity-status]]:py-0">
            {children}
          </div>
        )}
        {help?.notice}
      </header>
    )
  }

  // Phones: an app bar. The menu, back and the help slot (bell, Assistant, Help) keep the
  // same places on every page, the title takes the rest and wraps to a second line, and
  // meta and actions share a row under it.
  if (phone)
    return (
      <header data-slot="page-header" className={cn("border-b", className)}>
        {/* The title keeps at least 5.5 rem; when that does not fit (large text), the help slot wraps under it. */}
        <div className="flex min-h-14 flex-wrap items-center px-1 py-1.5">
          <SidebarTrigger />
          {backLink}
          <h1 className="line-clamp-3 min-w-0 flex-1 basis-22 px-1 text-base leading-snug font-semibold tracking-tight">
            {heading ?? title}
          </h1>
          {help?.trigger && <div className="ml-auto flex shrink-0 items-center">{help.trigger}</div>}
        </div>
        {(meta || listed.length > 0) && (
          <div className="-mt-1 flex min-h-11 flex-wrap items-center gap-2 px-4 pb-2">
            {meta && <div className="min-w-0 flex-1 truncate text-meta text-muted-foreground">{meta}</div>}
            {listed.length > 0 && (
              <div className="ml-auto flex max-w-full flex-wrap items-center justify-end gap-2">
                {kept}
                {rest.length > 0 && <MoreActions>{rest}</MoreActions>}
              </div>
            )}
          </div>
        )}
        {children && <div className="flex min-h-10 flex-wrap items-center gap-2 border-t px-4 py-1">{children}</div>}
        {help?.notice}
      </header>
    )

  return (
    <header data-slot="page-header" className={cn("border-b", className)}>
      <div className="@container/bar flex min-h-[calc(var(--bar-h)-1px)] flex-wrap items-center gap-x-3 gap-y-1 px-4 py-2 md:flex-nowrap md:px-(--page-gutter) forge:py-1">
        <SidebarTrigger className="-ml-1 md:hidden" />
        {back && (
          <>
            {backLink}
            <span aria-hidden="true" className="h-4 w-px bg-border max-md:hidden" />
          </>
        )}
        <h1 className="min-w-0 truncate text-lg font-semibold tracking-tight forge:text-heading forge:tracking-normal forge:**:[input]:text-heading">
          {heading ?? title}
        </h1>
        {meta && (
          // Gives way before the title does when the row is tight. A status or a
          // button in it ("Unsaved changes", the star) is never cut in the top bar.
          <div
            className={cn(
              "min-w-0 shrink-[8] truncate text-sm text-muted-foreground forge:text-xs",
              bar && "has-data-[slot=status-mark]:shrink-0 has-[button]:shrink-0",
            )}
          >
            {meta}
          </div>
        )}
        {(actions || help || bar) && (
          // Wraps rather than widening the page when the actions outgrow a phone screen.
          <div
            className={cn(
              "ml-auto flex max-w-full shrink-0 flex-wrap items-center justify-end gap-2",
              // The top bar takes what the title leaves, and its search gives way before the title does.
              bar && "min-w-fit flex-1 flex-nowrap gap-2.5",
            )}
          >
            {bar?.search}
            {bar?.status}
            {actions}
            {bar ? (
              <>
                {help?.trigger && (
                  <>
                    <span aria-hidden="true" className="h-5 w-px bg-border" />
                    <div data-slot="shell-bar-tools" className="flex items-center gap-2">
                      {help.trigger}
                    </div>
                  </>
                )}
                {bar.account}
              </>
            ) : (
              help?.trigger
            )}
          </div>
        )}
      </div>
      {children && (
        <div className="flex min-h-10 flex-wrap items-center gap-2 border-t px-4 py-1 md:px-(--page-gutter)">
          {children}
        </div>
      )}
      {help?.notice}
    </header>
  )
}
