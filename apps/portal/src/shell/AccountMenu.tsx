import type { ReactNode } from "react"
import { Link } from "react-router-dom"
import type { AuthenticatedUser, Organization } from "@iot-os/api-client"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@iot-os/ui/components/dropdown-menu"
import { AppearanceMenuItems } from "@iot-os/ui/components/theme-picker"
import { BellIcon, DownloadIcon, KeyRoundIcon, LogOutIcon, ShieldIcon, VenetianMaskIcon, WalletIcon, type LucideIcon } from "lucide-react"
import { adminUrl } from "../lib/admin"
import type { useInstallApp } from "../pwa/useInstallApp"
import { sectionPath } from "./navigation"

/** Where a person makes new recovery codes (spec 034); the sign-in code step links here. */
export const SECURITY_PATH = "/account/security"

export type Account = {
  user: AuthenticatedUser
  organization?: Organization
  installApp: ReturnType<typeof useInstallApp>
  onSignOut: () => void
  onLeaveImpersonation: () => void
}
export type AccountItem = { label: string; icon: LucideIcon } & ({ to: string } | { href: string } | { onSelect: () => void })

/** What the person's own menu offers after appearance: a menu on a computer, rows of the phone's menu. */
export function accountItems({ user, organization, installApp, onSignOut, onLeaveImpersonation }: Account): AccountItem[] {
  return [
    { label: "My notifications", icon: BellIcon, to: organization ? sectionPath(organization.uuid, "settings/my-notifications") : "/notifications" },
    { label: "Security", icon: KeyRoundIcon, to: SECURITY_PATH },
    ...(user.capabilities.billing_accounts ? [{ label: "Billing accounts", icon: WalletIcon, to: "/billing" }] : []),
    ...(user.capabilities.platform_administration && adminUrl ? [{ label: "Administration", icon: ShieldIcon, href: adminUrl }] : []),
    ...(installApp.visible ? [{ label: "Install app", icon: DownloadIcon, onSelect: installApp.install }] : []),
    ...(user.impersonation ? [{ label: "Leave impersonation", icon: VenetianMaskIcon, onSelect: onLeaveImpersonation }] : []),
    { label: "Sign out", icon: LogOutIcon, onSelect: onSignOut },
  ]
}

/** The person's own menu: appearance, notifications, security, other areas and signing out. */
export function AccountMenu({
  side,
  align,
  children,
  ...account
}: Account & {
  side: "top" | "bottom"
  align: "start" | "end"
  /** The button that opens it. */
  children: ReactNode
}) {
  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger asChild>{children}</DropdownMenuTrigger>
        <DropdownMenuContent side={side} align={align} className="min-w-56">
          <DropdownMenuLabel className="truncate font-normal">
            {account.user.email}
          </DropdownMenuLabel>
          <DropdownMenuSeparator />
          <AppearanceMenuItems />
          <DropdownMenuSeparator />
          {accountItems(account).map((item) => {
            const content = <><item.icon />{item.label}</>
            return "onSelect" in item ? (
              <DropdownMenuItem key={item.label} onSelect={item.onSelect}>{content}</DropdownMenuItem>
            ) : (
              <DropdownMenuItem key={item.label} asChild>
                {"to" in item ? <Link to={item.to}>{content}</Link> : <a href={item.href}>{content}</a>}
              </DropdownMenuItem>
            )
          })}
        </DropdownMenuContent>
      </DropdownMenu>
      {account.installApp.dialog}
    </>
  )
}
