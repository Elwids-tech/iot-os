import { useEffect, useState, type ReactNode } from "react"
import { apiClient } from "../lib/api-client"
import { usePolled } from "../hooks/use-polled"
import { portalUrl, securitySettingsUrl } from "../lib/portal"
import type { AuthenticatedUser } from "@iot-os/api-client"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@iot-os/ui/components/dropdown-menu"
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupContent,
  SidebarCollapse,
  SidebarHeader,
  SidebarInset,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarProvider,
  SidebarRail,
  SidebarSeparator,
  useSidebar,
} from "@iot-os/ui/components/sidebar"
import { ErrorBoundary, PageError } from "@iot-os/ui/components/error-boundary"
import { ShellAccountButton, ShellBarContext } from "@iot-os/ui/components/shell-bar"
import { useForge } from "@iot-os/ui/components/skin"
import { AppearanceMenuItems } from "@iot-os/ui/components/theme-picker"
import { TooltipProvider } from "@iot-os/ui/components/tooltip"
import {
  AppWindowIcon,
  BoxesIcon,
  Building2Icon,
  GlobeIcon,
  HistoryIcon,
  InboxIcon,
  KeyRoundIcon,
  LayersIcon,
  LogOutIcon,
  ReceiptTextIcon,
  ScrollTextIcon,
  ShieldCheckIcon,
  SparklesIcon,
  ToggleRightIcon,
  UsersIcon,
  WalletIcon,
} from "lucide-react"
import { Link, NavLink, Outlet, useLocation } from "react-router-dom"
import { homePath, organizationPaths } from "../lib/access"

const navigationGroups = [
  [
    { title: "Organizations", to: "/organizations", icon: Building2Icon },
    { title: "Billing accounts", to: "/billing-accounts", icon: WalletIcon },
    { title: "Portal addresses", to: "/portal-addresses", icon: GlobeIcon },
    { title: "Plans", to: "/plans", icon: LayersIcon },
    { title: "Invoices", to: "/billing/invoices", icon: ReceiptTextIcon },
    { title: "Users", to: "/users", icon: UsersIcon },
    { title: "Roles", to: "/roles", icon: ShieldCheckIcon },
    { title: "Sign-in apps", to: "/sign-in-apps", icon: AppWindowIcon },
    { title: "Activity", to: "/activity", icon: ScrollTextIcon },
    { title: "Tickets", to: "/tickets", icon: InboxIcon },
  ],
  [
    { title: "Platform features", to: "/settings/features", icon: ToggleRightIcon },
    { title: "Billing", to: "/settings/billing", icon: WalletIcon },
    { title: "Retention", to: "/settings/retention", icon: HistoryIcon },
    { title: "AI assistant", to: "/settings/assistant", icon: SparklesIcon },
  ],
]

/** Open tickets awaiting the team, refreshed every minute and whenever a ticket changes. */
function useAwaitingTickets(enabled: boolean) {
  const summary = usePolled(
    () => (enabled ? apiClient.adminTicketSummary() : Promise.resolve({ awaiting: 0 })),
    String(enabled),
    enabled ? 60_000 : null,
  )
  const { reload } = summary
  useEffect(() => {
    const refresh = () => void reload()
    window.addEventListener("iot-tickets-changed", refresh)
    return () => window.removeEventListener("iot-tickets-changed", refresh)
  }, [reload])
  return summary.data?.awaiting ?? 0
}

const initials = (name: string) => {
  const words = name.trim().split(/\s+/)
  return (
    words[0].slice(0, 1) + (words.length > 1 ? words[words.length - 1].slice(0, 1) : "")
  ).toUpperCase()
}

/** The person's own menu: appearance, security and signing out. */
function AccountMenu({
  user,
  isSigningOut,
  onSignOut,
  side,
  align,
  children,
}: {
  user: AuthenticatedUser
  isSigningOut: boolean
  onSignOut: () => void
  side: "top" | "bottom"
  align: "start" | "end"
  /** The button that opens it. */
  children: ReactNode
}) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>{children}</DropdownMenuTrigger>
      <DropdownMenuContent side={side} align={align} className="min-w-56">
        <DropdownMenuLabel className="truncate font-normal">
          {user.email}
        </DropdownMenuLabel>
        <DropdownMenuSeparator />
        <AppearanceMenuItems />
        <DropdownMenuSeparator />
        {/* A person's own sign-in security lives in the portal (spec 034). */}
        <DropdownMenuItem asChild>
          <a href={securitySettingsUrl}>
            <KeyRoundIcon />
            Security settings
          </a>
        </DropdownMenuItem>
        <DropdownMenuItem disabled={isSigningOut} onSelect={onSignOut}>
          <LogOutIcon />
          {isSigningOut ? "Signing out…" : "Sign out"}
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

function AdminSidebar({
  user,
  isSigningOut,
  onSignOut,
}: {
  user: AuthenticatedUser
  isSigningOut: boolean
  onSignOut: () => void
}) {
  const location = useLocation()
  const { setOpenMobile, isMobile } = useSidebar()
  // Forge (ADR-066) moves the account menu to the top bar, except on phones.
  const bar = useForge() && !isMobile
  const awaiting = useAwaitingTickets(Boolean(user.capabilities.manage_tickets))
  const closeMobile = () => setOpenMobile(false)
  const groups = navigationGroups
    .map((group) =>
      group.filter(
        (item) =>
          (!organizationPaths.includes(item.to) || user.capabilities.manage_organizations) &&
          (item.to !== "/sign-in-apps" || user.capabilities.sign_in_apps) &&
          (item.to !== "/settings/features" || user.capabilities.manage_platform_settings) &&
          (item.to !== "/settings/retention" || user.capabilities.manage_retention) &&
          (item.to !== "/settings/assistant" || user.capabilities.manage_assistant) &&
          (item.to !== "/tickets" || user.capabilities.manage_tickets),
      ),
    )
    .filter((group) => group.length)

  return (
    <Sidebar collapsible="icon">
      <SidebarHeader className="h-14 justify-center border-b border-sidebar-border">
        <SidebarMenu>
          <SidebarMenuItem>
            <SidebarMenuButton asChild tooltip="IoT OS Admin" className="font-medium">
              <Link to={homePath(user) ?? "/"} onClick={closeMobile}>
                <BoxesIcon />
                <span className="truncate group-data-[collapsible=icon]:sr-only">
                  IoT OS Admin
                </span>
              </Link>
            </SidebarMenuButton>
          </SidebarMenuItem>
        </SidebarMenu>
      </SidebarHeader>
      <SidebarContent>
        <nav aria-label="Platform">
          <SidebarGroup>
            <SidebarGroupContent>
              {groups.map((group, index) => (
                <div key={group[0].to}>
                  {index > 0 && <SidebarSeparator className="mx-0 my-2" />}
                  <SidebarMenu>
                    {group.map((item) => (
                      <SidebarMenuItem key={item.to}>
                        <SidebarMenuButton
                          asChild
                          isActive={
                            location.pathname === item.to ||
                            location.pathname.startsWith(`${item.to}/`)
                          }
                          tooltip={item.title}
                          className="text-muted-foreground hover:text-foreground data-active:text-foreground"
                        >
                          <NavLink to={item.to} onClick={closeMobile}>
                            <item.icon />
                            <span className="group-data-[collapsible=icon]:sr-only">
                              {item.title}
                            </span>
                            {item.to === "/tickets" && awaiting ? (
                              // Inside the link so screen readers announce it with the destination.
                              <span className="ml-auto font-mono text-xs group-data-[collapsible=icon]:sr-only">
                                {awaiting}
                                <span className="sr-only"> awaiting a reply</span>
                              </span>
                            ) : null}
                          </NavLink>
                        </SidebarMenuButton>
                      </SidebarMenuItem>
                    ))}
                  </SidebarMenu>
                </div>
              ))}
            </SidebarGroupContent>
          </SidebarGroup>
        </nav>
      </SidebarContent>
      <SidebarFooter className="border-t border-sidebar-border">
        <SidebarMenu>
          <SidebarCollapse />
          <SidebarMenuItem>
            <SidebarMenuButton
              asChild
              tooltip="Tenant portal"
              className="text-muted-foreground hover:text-foreground"
            >
              <a href={portalUrl}>
                <AppWindowIcon />
                <span className="group-data-[collapsible=icon]:sr-only">Tenant portal</span>
              </a>
            </SidebarMenuButton>
          </SidebarMenuItem>
          {!bar && <SidebarMenuItem>
            <AccountMenu user={user} isSigningOut={isSigningOut} onSignOut={onSignOut} side="top" align="start">
              <SidebarMenuButton
                tooltip={user.name}
                className="group-data-[collapsible=icon]:p-1.5!"
              >
                <span
                  aria-hidden="true"
                  className="grid size-5 shrink-0 place-items-center rounded-sm bg-muted text-micro font-semibold text-foreground"
                >
                  {initials(user.name)}
                </span>
                <span className="truncate group-data-[collapsible=icon]:sr-only">
                  {user.name}
                </span>
              </SidebarMenuButton>
            </AccountMenu>
          </SidebarMenuItem>}
        </SidebarMenu>
      </SidebarFooter>
      <SidebarRail />
    </Sidebar>
  )
}

export function AdminLayout({
  user,
  onSignOut,
}: {
  user: AuthenticatedUser
  onSignOut: () => Promise<void>
}) {
  const [isSigningOut, setIsSigningOut] = useState(false)
  const { pathname } = useLocation()
  const signOut = () => {
    setIsSigningOut(true)
    // A failed sign-out stays on this page, where it can be tried again.
    void onSignOut().finally(() => setIsSigningOut(false))
  }
  const shellBar = {
    account: (
      <AccountMenu user={user} isSigningOut={isSigningOut} onSignOut={signOut} side="bottom" align="end">
        <ShellAccountButton initials={initials(user.name)} name={user.name} />
      </AccountMenu>
    ),
  }

  return (
    <TooltipProvider>
      <ShellBarContext.Provider value={shellBar}>
      <SidebarProvider>
        <AdminSidebar user={user} isSigningOut={isSigningOut} onSignOut={signOut} />
        <SidebarInset className="min-w-0">
          <ErrorBoundary resetKey={pathname} fallback={PageError}>
            <Outlet />
          </ErrorBoundary>
        </SidebarInset>
      </SidebarProvider>
      </ShellBarContext.Provider>
    </TooltipProvider>
  )
}
