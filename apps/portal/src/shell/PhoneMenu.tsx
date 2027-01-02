import { useEffect, useRef, type ReactNode } from "react"
import { Link, useLocation } from "react-router-dom"
import { BookOpenIcon, ChevronDownIcon, ChevronRightIcon, ChevronsUpDownIcon, SearchIcon, SunMoonIcon, type LucideIcon } from "lucide-react"
import { useTheme } from "next-themes"
import { BrandMark } from "@iot-os/ui/components/brand-mark"
import { DropdownMenu, DropdownMenuContent, DropdownMenuTrigger } from "@iot-os/ui/components/dropdown-menu"
import { Sheet, SheetContent, SheetDescription, SheetTitle } from "@iot-os/ui/components/sheet"
import { AppearanceMenuItems } from "@iot-os/ui/components/theme-picker"
import { OrganizationSwitcher } from "../components/OrganizationSwitcher"
import { useSupportUnread } from "../support/model"
import { accountItems, type Account } from "./AccountMenu"
import { initials, Mark } from "./Mark"
import { activeFor, sectionPath, type NavigationItem, type phoneNavigation } from "./navigation"
import { useOverview } from "./useOverview"

const row =
  "flex min-h-12 w-full items-center gap-[min(--spacing(3),14px)] px-[min(--spacing(3.5),16px)] py-2 text-left text-base font-medium outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset aria-[current]:bg-muted aria-[current]:[&>svg:first-child]:text-primary"

function Row({ icon: Icon, label, note, end }: { icon: LucideIcon; label: string; note?: ReactNode; end?: ReactNode }) {
  return (
    <>
      <Icon aria-hidden="true" className="size-[min(--spacing(5),24px)] shrink-0 text-muted-foreground" />
      {/* With large text the note goes under the name, and the icons leave the words their room. */}
      <span className="flex min-w-0 flex-1 flex-wrap items-baseline justify-between gap-x-3">
        <span className="max-w-full wrap-anywhere">{label}</span>
        {note && <span className="text-meta font-normal text-muted-foreground">{note}</span>}
      </span>
      {end}
    </>
  )
}
const onward = <ChevronRightIcon aria-hidden="true" className="size-[min(--spacing(4),18px)] shrink-0 text-muted-foreground" />

/** A group of the menu: a list with a name, drawn or only said. */
function Group({ title, quiet = false, children }: { title: string; quiet?: boolean; children: ReactNode[] }) {
  return (
    <section aria-label={title}>
      <h2 className={quiet ? "sr-only" : "mt-2 mb-2 truncate text-heading"}>{title}</h2>
      <ul className="divide-y overflow-hidden rounded-panel border bg-card">
        {children.flat().filter(Boolean).map((child, index) => <li key={index}>{child}</li>)}
      </ul>
    </section>
  )
}

/**
 * The phone's menu, in place of the side menu: everything that is not a tab, the
 * organization, search, help and the person's own pages (spec 056, FR-004).
 */
export function PhoneMenu({
  open,
  onOpenChange,
  navigation,
  onOrganization,
  onSearch,
  onHelp,
  ...account
}: Account & {
  open: boolean
  onOpenChange: (open: boolean) => void
  /** Empty before an organization is open. */
  navigation?: ReturnType<typeof phoneNavigation>
  onOrganization: (uuid: string) => void
  onSearch: () => void
  onHelp: () => void
}) {
  const { user, organization } = account
  const { key, pathname } = useLocation()
  const { theme = "system" } = useTheme()
  const overview = useOverview(organization, open)
  const unread = useSupportUnread(open ? organization?.uuid : undefined)
  // A phone's back gesture changes the page under it; so does anything chosen here.
  useEffect(() => onOpenChange(false), [key])
  const opener = useRef<HTMLElement | null>(null)
  const notes: Record<string, string | undefined> = {
    discovery: overview.data?.discovery?.pending ? `${overview.data.discovery.pending} waiting` : undefined,
    support: unread ? `${unread} unread` : undefined,
  }
  const close = () => onOpenChange(false)
  const link = (item: NavigationItem) => (
    <Link
      to={sectionPath(organization!.uuid, item.path)}
      onClick={close}
      aria-current={activeFor(item, organization!.uuid, pathname) ? "page" : undefined}
      className={row}
    >
      <Row icon={item.icon} label={item.label} note={notes[item.path]} end={onward} />
    </Link>
  )
  const canSwitch = user.is_super_admin || user.organizations.length > 1
  const name = organization?.name ?? "Choose organization"
  const identity = (
    <>
      {organization?.brand?.logo ? (
        <span className="flex min-w-0 flex-1 flex-col items-start gap-1">
          <BrandMark name={organization.name} logo={organization.brand.logo} logoDark={organization.brand.logo_dark} size="lg" />
          {canSwitch && <span className="text-meta text-muted-foreground">Switch organization</span>}
        </span>
      ) : (
        <>
          <Mark text={organization ? initials(organization.name, 1) : "?"} className="size-[min(--spacing(9),48px)] bg-primary/20 text-body text-primary" />
          <span className="min-w-0 flex-1">
            <span className="line-clamp-2 text-base font-semibold">{name}</span>
            {canSwitch && organization && <span className="block text-meta text-muted-foreground">Switch organization</span>}
          </span>
        </>
      )}
    </>
  )
  const box = "flex min-h-14 w-full items-center gap-3 rounded-panel border bg-card px-3.5 py-2 text-left outline-none focus-visible:ring-2 focus-visible:ring-ring"
  return (
    <>
      <Sheet open={open} onOpenChange={onOpenChange}>
        <SheetContent
          side="right"
          data-mobile="true"
          onOpenAutoFocus={() => (opener.current = document.activeElement as HTMLElement | null)}
          // Back to the button that opened it, unless search or Help has taken over.
          onCloseAutoFocus={(event) => {
            event.preventDefault()
            if (document.activeElement === document.body) opener.current?.focus()
          }}
          className="gap-0 bg-background data-[side=right]:w-full data-[side=right]:max-w-none data-[side=right]:border-l-0 [&>[data-slot=sheet-close]]:top-[calc(env(safe-area-inset-top)+--spacing(2.5))]"
        >
          <div className="flex min-h-14 items-center pr-14 pl-4">
            <SheetTitle asChild className="text-2xl font-semibold tracking-tight"><h1>Menu</h1></SheetTitle>
            <SheetDescription className="sr-only">Pages without a tab, search, help and your account.</SheetDescription>
          </div>
          <div className="flex min-h-0 flex-1 flex-col gap-2.5 overflow-y-auto overscroll-contain px-[min(--spacing(4),20px)] pt-1 pb-6 *:shrink-0">
            {canSwitch ? (
              <OrganizationSwitcher
                organizations={user.organizations}
                current={organization}
                onChoose={(uuid) => {
                  onOrganization(uuid)
                  close()
                }}
                trigger={
                  <button type="button" className={box}>
                    {identity}
                    <ChevronsUpDownIcon aria-hidden="true" className="size-4 shrink-0 text-muted-foreground" />
                  </button>
                }
              />
            ) : organization ? (
              <Link to={sectionPath(organization.uuid)} onClick={close} className={box}>{identity}</Link>
            ) : null}
            {organization && navigation && (
              <>
                <button
                  type="button"
                  className="flex min-h-11 w-full items-center gap-2 rounded-md border border-input bg-input-fill px-3 text-left text-base text-muted-foreground outline-none focus-visible:ring-2 focus-visible:ring-ring"
                  onClick={() => {
                    close()
                    onSearch()
                  }}
                >
                  <SearchIcon aria-hidden="true" className="size-4.5" />
                  Search or jump to
                </button>
                <nav aria-label="Workspace" className="flex flex-col gap-2.5">
                  {navigation.pages.length > 0 && <Group title="Pages" quiet>{navigation.pages.map(link)}</Group>}
                  {navigation.computer.length > 0 && <Group title="Made for a computer">{navigation.computer.map(link)}</Group>}
                </nav>
                <Group title="Help">
                  <button
                    type="button"
                    className={row}
                    onClick={() => {
                      close()
                      onHelp()
                    }}
                  >
                    <Row icon={BookOpenIcon} label="Help" end={onward} />
                  </button>
                  {navigation.support.map(link)}
                </Group>
              </>
            )}
            <Group title={user.name}>
              <DropdownMenu>
                <DropdownMenuTrigger className={row}>
                  <Row
                    icon={SunMoonIcon}
                    label="Appearance"
                    note={theme.slice(0, 1).toUpperCase() + theme.slice(1)}
                    end={<ChevronDownIcon aria-hidden="true" className="size-[min(--spacing(4),18px)] shrink-0 text-muted-foreground" />}
                  />
                </DropdownMenuTrigger>
                <DropdownMenuContent align="end" className="min-w-56"><AppearanceMenuItems /></DropdownMenuContent>
              </DropdownMenu>
              {accountItems(account).map((item) =>
                "onSelect" in item ? (
                  <button
                    type="button"
                    className={row}
                    onClick={() => {
                      close()
                      item.onSelect()
                    }}
                  >
                    <Row icon={item.icon} label={item.label} />
                  </button>
                ) : "to" in item ? (
                  <Link to={item.to} onClick={close} className={row}><Row icon={item.icon} label={item.label} end={onward} /></Link>
                ) : (
                  <a href={item.href} className={row}><Row icon={item.icon} label={item.label} end={onward} /></a>
                ),
              )}
            </Group>
          </div>
        </SheetContent>
      </Sheet>
      {account.installApp.dialog}
    </>
  )
}
