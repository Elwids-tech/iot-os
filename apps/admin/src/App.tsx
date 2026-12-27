import { lazy, Suspense, useEffect, useState } from "react"
import { ApiError, TWO_STEP_SETUP_REQUIRED_EVENT, isNotAvailableHere, type AuthenticatedUser } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { EmptyState } from "@iot-os/ui/components/empty-state"
import { RouteError } from "@iot-os/ui/components/error-boundary"
import { Toaster } from "@iot-os/ui/components/sonner"
import { TriangleAlertIcon } from "lucide-react"
import { Navigate, Route, RouterProvider, Routes, createBrowserRouter } from "react-router-dom"
import { toast } from "sonner"
import { AcceptInvitationPage } from "./auth/AcceptInvitationPage"
import { AccessDeniedPage } from "./auth/AccessDeniedPage"
import { ImpersonatingPage } from "./auth/ImpersonatingPage"
import { LoginPage } from "./auth/LoginPage"
import { SessionRecovery, useSessionRecovery } from "./auth/SessionRecovery"
import { AdminLayout } from "./layout/AdminLayout"
import { homePath } from "./lib/access"
import { apiClient } from "./lib/api-client"
import { errorMessage } from "./lib/errors"
import { portalUrl, twoStepSetupUrl } from "./lib/portal"
import { ActivityPage } from "./pages/ActivityPage"
import { NewRolePage } from "./pages/NewRolePage"
import { BillingAccountPage } from "./pages/BillingAccountPage"
import { BillingAccountsPage } from "./pages/BillingAccountsPage"
import { BillingSettingsPage } from "./pages/BillingSettingsPage"
import { InvoicePage } from "./pages/InvoicePage"
import { InvoicesPage } from "./pages/InvoicesPage"
import { OrganizationPermissionsPage } from "./pages/OrganizationPermissionsPage"
import { OrganizationsPage } from "./pages/OrganizationsPage"
import { OrganizationStreamsPage } from "./pages/OrganizationStreamsPage"
import { PlanPage } from "./pages/PlanPage"
import { PlansPage } from "./pages/PlansPage"
import { PlatformFeaturesPage } from "./pages/PlatformFeaturesPage"
import { PortalAddressesPage } from "./pages/PortalAddressesPage"
import { RolePermissionsPage } from "./pages/RolePermissionsPage"
import { RolesPage } from "./pages/RolesPage"
import { SignInApplicationsPage } from "./pages/SignInApplicationsPage"
import { UsersPage } from "./pages/UsersPage"
import { RetentionPage } from "./pages/RetentionPage"
import { AssistantPage } from "./pages/AssistantPage"

type ScreenState =
  | { status: "loading" }
  | { status: "signed-out" }
  // The session could not be read: the person may well be signed in.
  | { status: "unread"; error: unknown }
  | { status: "signed-in"; user: AuthenticatedUser }
  // Someone else signed in over an open page: drop it and start again.
  | { status: "switching" }

// The ticket queue carries the rich text editor, so it loads when first opened.
const TicketsPage = lazy(() => import("./pages/TicketsPage").then((module) => ({ default: module.TicketsPage })))
const ticketsPage = (
  <Suspense fallback={<p className="p-6 text-body text-muted-foreground">Loading tickets…</p>}>
    <TicketsPage />
  </Suspense>
)

// A data router so pages can block navigation with useBlocker.
const router = createBrowserRouter([
  {
    path: "*",
    errorElement: <RouteError />,
    element: (
      <Routes>
        <Route path="accept-invitation" element={<AcceptInvitationPage />} />
        <Route path="*" element={<PlatformAdministrationApp />} />
      </Routes>
    ),
  },
])

export function App() {
  return (
    <>
      <RouterProvider router={router} />
      <Toaster closeButton duration={2500} />
    </>
  )
}

/** 401 and 419 mean the session is already gone. */
const sessionGone = (error: unknown) => error instanceof ApiError && (error.status === 401 || error.status === 419)

function PlatformAdministrationApp() {
  const [screen, setScreen] = useState<ScreenState>({ status: "loading" })
  const recovery = useSessionRecovery()

  function showAuthenticatedUser(user: AuthenticatedUser) {
    recovery.settle(false)
    // Impersonating: the person's own two-step setup is not for the super administrator.
    if (user.impersonation) {
      setScreen({ status: "signed-in", user })
      return
    }
    // Required two-step that is not set up (spec 034): setup opens in the portal at once.
    if (user.two_step_setup_required) {
      window.location.assign(twoStepSetupUrl(window.location.href))
      return
    }
    apiClient.setSelectedOrganizationUuid(null)
    setScreen({ status: "signed-in", user })
  }

  async function signOut() {
    try {
      await apiClient.logout()
    } catch (error) {
      // After any other failure the session may still be live, so the sign-in page would mislead.
      if (!sessionGone(error)) {
        toast.error("Could not sign out. You are still signed in.")
        return
      }
    }
    showSignedOut()
  }

  /** Reads again what the person may use, after a change that adds a page or takes one away. */
  function refreshUser() {
    apiClient
      .me()
      .then((user) => setScreen((current) => (current.status === "signed-in" && current.user.id === user.id ? { status: "signed-in", user } : current)))
      // The next load of the page shows it.
      .catch(() => {})
  }

  function showSignedOut() {
    recovery.settle(false)
    apiClient.setSelectedOrganizationUuid(null)
    setScreen({ status: "signed-out" })
  }

  // The person signed in again in the dialog over their page.
  function restore(current: AuthenticatedUser, user: AuthenticatedUser) {
    if (user.id !== current.id) {
      setScreen({ status: "switching" })
      recovery.settle(false)
      return
    }
    setScreen({ status: "signed-in", user })
    recovery.settle(true)
  }

  // A full load, once the other person's page and its unsaved-changes warnings are gone.
  useEffect(() => {
    if (screen.status === "switching") window.location.replace("/")
  }, [screen.status])

  // Two-step sign-in is required and not set up (spec 034): the API refuses every admin
  // request until it is, so setup opens in the portal and returns here.
  useEffect(() => {
    const setUp = () => window.location.assign(twoStepSetupUrl(window.location.href))
    window.addEventListener(TWO_STEP_SETUP_REQUIRED_EVENT, setUp)
    return () => window.removeEventListener(TWO_STEP_SETUP_REQUIRED_EVENT, setUp)
  }, [])

  const loading = screen.status === "loading"
  useEffect(() => {
    if (!loading) return
    let active = true

    apiClient
      .me()
      .then((user) => {
        if (active) showAuthenticatedUser(user)
      })
      .catch((error) => {
        if (active) setScreen(sessionGone(error) || isNotAvailableHere(error) ? { status: "signed-out" } : { status: "unread", error })
      })

    return () => {
      active = false
    }
  }, [loading])

  if (screen.status === "loading" || screen.status === "switching") {
    return (
      <main
        className="flex min-h-svh items-center justify-center text-sm text-muted-foreground"
        aria-live="polite"
      >
        Loading administration…
      </main>
    )
  }

  if (screen.status === "unread") {
    return (
      <main className="flex min-h-svh items-center justify-center p-6">
        <EmptyState
          role="alert"
          className="max-w-lg"
          icon={<TriangleAlertIcon />}
          title="Could not load administration"
          description={errorMessage(screen.error)}
          action={<Button onClick={() => setScreen({ status: "loading" })}>Try again</Button>}
        />
      </main>
    )
  }

  if (screen.status === "signed-out") {
    return <LoginPage onAuthenticated={showAuthenticatedUser} />
  }

  // The session the apps share is acting as someone else: offer to leave first. There is
  // nothing typed to keep here, and the password would be that person's.
  if (screen.user.impersonation) {
    return recovery.expired ? <LoginPage onAuthenticated={showAuthenticatedUser} /> : <ImpersonatingPage user={screen.user} />
  }

  const { user } = screen
  return (
    <>
      <Workspace user={user} onSignOut={signOut} onFeaturesChanged={refreshUser} />
      {recovery.expired ? (
        <SessionRecovery
          email={user.email}
          onSignedIn={(next) => restore(user, next)}
          onSignOut={() => {
            // The session is already gone; logout only clears what the server still holds.
            void apiClient.logout().catch(() => {}).then(showSignedOut)
          }}
        />
      ) : null}
    </>
  )
}

function Workspace({ user, onSignOut, onFeaturesChanged }: { user: AuthenticatedUser; onSignOut: () => Promise<void>; onFeaturesChanged: () => void }) {
  const home = homePath(user)
  if (!user.capabilities.platform_administration || home === null) {
    return <AccessDeniedPage user={user} onSignOut={onSignOut} />
  }
  const organizations = Boolean(user.capabilities.manage_organizations)

  return (
    <Routes>
      <Route element={<AdminLayout user={user} onSignOut={onSignOut} />}>
        <Route index element={<Navigate to={home} replace />} />
        {/* Their API needs manage-organizations (lib/access.ts). */}
        {organizations ? (
          <>
            <Route path="organizations" element={<OrganizationsPage />} />
            <Route path="organizations/:organizationUuid/permissions" element={<OrganizationPermissionsPage />} />
            <Route path="organizations/:organizationUuid/streams" element={<OrganizationStreamsPage />} />
            <Route path="billing-accounts" element={<BillingAccountsPage />} />
            <Route path="billing-accounts/:billingAccountUuid" element={<BillingAccountPage />} />
            <Route path="portal-addresses" element={<PortalAddressesPage />} />
            <Route path="plans" element={<PlansPage />} />
            <Route path="plans/:planUuid" element={<PlanPage />} />
            <Route path="billing/invoices" element={<InvoicesPage />} />
            <Route path="billing/invoices/:invoiceUuid" element={<InvoicePage />} />
            <Route path="settings/billing" element={<BillingSettingsPage />} />
            <Route path="users" element={<UsersPage currentUser={user} />} />
            <Route path="roles" element={<RolesPage />} />
            <Route path="roles/new" element={<NewRolePage />} />
            <Route path="roles/:roleId" element={<RolePermissionsPage />} />
            {user.capabilities.sign_in_apps ? <Route path="sign-in-apps" element={<SignInApplicationsPage user={user} />} /> : null}
            <Route path="activity" element={<ActivityPage />} />
          </>
        ) : null}
        <Route path="device-profiles" element={<TenantPortalRedirect />} />
        {user.capabilities.manage_retention ? (
          <Route path="settings/retention" element={<RetentionPage />} />
        ) : null}
        {user.capabilities.manage_assistant ? (
          <Route path="settings/assistant" element={<AssistantPage />} />
        ) : null}
        {user.capabilities.manage_platform_settings ? (
          <Route path="settings/features" element={<PlatformFeaturesPage onChanged={onFeaturesChanged} />} />
        ) : null}
        {user.capabilities.manage_tickets ? (
          <>
            <Route path="tickets" element={ticketsPage} />
            <Route path="tickets/:ticketUuid" element={ticketsPage} />
          </>
        ) : null}
        <Route path="*" element={<Navigate to={home} replace />} />
      </Route>
    </Routes>
  )
}

function TenantPortalRedirect() {
  useEffect(() => window.location.replace(portalUrl), [])
  return <p>Opening tenant portal…</p>
}
