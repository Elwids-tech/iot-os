import { lazy, Suspense, useEffect, useMemo, useRef, useState, type MutableRefObject, type ReactNode } from "react"
import {
  ApiError,
  NOT_AVAILABLE_HERE_EVENT,
  TWO_STEP_SETUP_REQUIRED_EVENT,
  TwoStepRequiredError,
  isNotAvailableHere,
  type AdministrationCapabilities,
  type AuthenticatedUser,
  type Organization,
} from "@iot-os/api-client"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import {
  Routes,
  Route,
  Navigate,
  Outlet,
  Link,
  useNavigate,
  useLocation,
  useParams,
  NavLink,
} from "react-router-dom"
import { Controller, useForm } from "react-hook-form"
import { AcceptInvitationPage } from "@iot-os/auth/AcceptInvitationPage"
import { PasswordRecoveryPage } from "@iot-os/auth/PasswordRecoveryPage"
import { PasskeySignInButton } from "@iot-os/auth/PasskeySignInButton"
import { SignInFooter, SignInMark, signInHeader } from "@iot-os/auth/SignInBrand"
import { TwoStepChallenge } from "@iot-os/auth/TwoStepChallenge"
import { Button } from "@iot-os/ui/components/button"
import { ErrorBoundary, PageError } from "@iot-os/ui/components/error-boundary"
import {
  Card,
  CardHeader,
  CardTitle,
  CardDescription,
  CardContent,
  CardFooter,
} from "@iot-os/ui/components/card"
import { FieldGroup } from "@iot-os/ui/components/field"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import {
  AppearanceMenuItems,
  ThemePicker,
} from "@iot-os/ui/components/theme-picker"
import { PageHeader } from "@iot-os/ui/components/page-header"
import { ColorMark } from "@iot-os/ui/components/color-mark"
import { ConnectionNotice } from "@iot-os/ui/components/connection-notice"
import { OfflineScreen } from "@iot-os/ui/components/offline-screen"
import { PageHelpContext } from "@iot-os/ui/components/page-help"
import { helpContextForPath } from "./help/context"
import { TourProvider } from "./help/tour"
import { PortalCommandPalette } from "./components/PortalCommandPalette"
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
  SidebarGroupLabel,
  SidebarHeader,
  SidebarCollapse,
  SidebarInset,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarProvider,
  SidebarRail,
  useSidebar,
} from "@iot-os/ui/components/sidebar"
import { ShellAccountButton, ShellBarContext, ShellClock, ShellSearch } from "@iot-os/ui/components/shell-bar"
import { useForge } from "@iot-os/ui/components/skin"
import { TooltipProvider } from "@iot-os/ui/components/tooltip"
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
  DialogFooter,
} from "@iot-os/ui/components/dialog"
import { BrandMark } from "@iot-os/ui/components/brand-mark"
import { cn } from "@iot-os/ui/lib/utils"
import {
  BookOpenIcon,
  ActivityIcon,
  BellIcon,
  BlocksIcon,
  BoxesIcon,
  CableIcon,
  ChevronRightIcon,
  CpuIcon,
  FileChartColumnIcon,
  DownloadIcon,
  HouseIcon,
  KeyRoundIcon,
  NetworkIcon,
  PlugIcon,
  SearchIcon,
  SettingsIcon,
  LayoutGridIcon,
  LifeBuoyIcon,
  LogOutIcon,
  VenetianMaskIcon,
  HandIcon,
  RouterIcon,
  ScanSearchIcon,
  ShieldIcon,
  SparklesIcon,
  WalletIcon,
  WorkflowIcon,
  type LucideIcon,
} from "lucide-react"
import { api, apiBaseUrl } from "./lib/api"
import { isSignOutUrl } from "./agents/model"
import { adminUrl } from "./lib/admin"
import { useSupportUnread } from "./support/model"
import { OrganizationSwitcher } from "./components/OrganizationSwitcher"
import { UnsavedProvider, useDirtyContext } from "./lib/unsaved"
import { AssistantProvider } from "./assistant/session"
import { PanelProvider, usePanel } from "./panel/context"
import { TextField, RequestError, Confirm } from "./components/forms"
import { ImpersonationBanner } from "./components/ImpersonationBanner"
import { KeepSignedIn, credentials } from "./components/KeepSignedIn"
import { ProfileDirectory } from "./profiles/ProfileDirectory"
import { RuntimeStatusBanner, RuntimeStatusProvider } from "./components/RuntimeStatus"
import { AlertBellProvider } from "./alerts/bell/AlertBellProvider"
import { AlertBell } from "./alerts/bell/AlertBell"
import { useConnection } from "./pwa/connection"
import { useInstallApp } from "./pwa/useInstallApp"
import { clearPersonalState, clearPersonalStorage, dropPersonalData } from "./pwa/personal-state"
import { isConsentPath } from "./pwa/consent-path"
import { announceSession, heardLate, onSessionChange, sessionEnded, type SessionChange } from "./lib/session-signal"
import { SIGNED_OUT_HERE, unsubscribeHere } from "./pwa/push"
import { PushNavigation, PushSync } from "./pwa/PushSync"
import { standalone } from "./pwa/install"
const HomePage = lazy(() => import("./home/HomePage"))
const AutomationRoutes = lazy(() => import("./automation/Automation"))
const DashboardPage = lazy(() => import("./dashboards/DashboardPage").then(module => ({ default: module.DashboardPage })))
const ReportRoutes = lazy(() => import("./reports/Routes"))
const GeofenceRoutes = lazy(() => import("./geospatial/Geofences"))
const TelemetryViewer = lazy(() => import("./telemetry/TelemetryViewer"))
const AdapterRoutes = lazy(() => import("./adapters/Routes"))
const DeviceRoutes = lazy(() => import("./devices/Routes"))
const HierarchyRoutes = lazy(() => import("./hierarchy/Routes"))
const IntegrationRoutes = lazy(() => import("./integrations/Integrations"))
const AlertRoutes = lazy(() => import("./alerts/Alerts"))
const SettingsRoutes = lazy(() => import("./settings/Settings"))
const ConnectPage = lazy(() => import("./agents/ConnectPage"))
const ApprovePage = lazy(() => import("./sign-in-apps/ApprovePage"))
const SignOutPage = lazy(() => import("./sign-in-apps/SignOutPage"))
const SignInProblem = lazy(() => import("./sign-in-apps/ApprovePage").then(module => ({ default: module.SignInProblem })))
const AgentReviewPage = lazy(() => import("./agents/ReviewPage"))
const NotificationCenter = lazy(() => import("./notifications/NotificationCenter"))
const MyNotificationsRedirect = lazy(() => import("./notifications/NotificationCenter").then(module => ({ default: module.MyNotificationsRedirect })))
const BillingAccountsPage = lazy(() => import("./billing/BillingAccountsPage"))
const SecurityPage = lazy(() => import("./account/SecurityPage"))
const SetupRequiredPage = lazy(() => import("./account/SetupRequiredPage"))
const StopReportEmails = lazy(() => import("./reports/StopReportEmails"))
const SupportRoutes = lazy(() => import("./support/Support"))
const HelpPanel = lazy(() => import("./help/HelpPanel"))
const AssistantPage = lazy(() => import("./assistant/AssistantPage"))
const ProfileWorkspace = lazy(() =>
  import("./profiles/ProfileWorkspace").then((module) => ({
    default: module.ProfileWorkspace,
  })),
)
export function App() {
  useStandaloneClass()
  return (
    <UnsavedProvider>
      <Routes>
        <Route path="forgot-password" element={<PasswordRecoveryPage key="request" apiClient={api} mode="request" />} />
        <Route path="reset-password" element={<PasswordRecoveryPage key="reset" apiClient={api} mode="reset" />} />
        <Route
          path="accept-invitation"
          element={
            <AcceptInvitationPage apiClient={api} adminUrl={adminUrl || undefined} organizationUrl={(uuid) => sectionPath(uuid)} />
          }
        />
        {/* From an email to somebody without an account: it stops the emails of one report (spec 046). */}
        <Route path="report-emails/:token" element={<Suspense fallback={<PageFallback />}><StopReportEmails /></Suspense>} />
        <Route path="*" element={<SessionOrProblem />} />
      </Routes>
      <PushNavigation />
    </UnsavedProvider>
  )
}
/** An application's sign-in that cannot go on is explained to people who are not signed in too (spec 052). */
function SessionOrProblem() {
  const { pathname, search } = useLocation()
  const problem = pathname === AUTHORIZE_PATH ? new URLSearchParams(search).get("problem") : null
  if (problem === null) return <Session />
  return (
    <Suspense fallback={null}>
      <SignInProblem problem={problem} />
    </Suspense>
  )
}
/** Marks `<html>` while the portal runs as an installed app, for the kit's safe-area padding (spec 033). */
function useStandaloneClass() {
  useEffect(() => {
    const media = window.matchMedia?.("(display-mode: standalone)")
    const sync = () => document.documentElement.classList.toggle("standalone", standalone())
    sync()
    media?.addEventListener("change", sync)
    return () => media?.removeEventListener("change", sync)
  }, [])
}

/** Where a person makes new recovery codes (spec 034); the sign-in code step links here. */
const SECURITY_PATH = "/account/security"
const SETUP_PATH = "/account/security/setup"
/** Signing in to another application with this account (spec 052). */
const AUTHORIZE_PATH = "/authorize"
/** Where an application sends a person to sign out here. */
const SIGN_OUT_PATH = "/sign-out"

function Login({ recovered = false, notAvailableHere = false }: { recovered?: boolean; notAvailableHere?: boolean }) {
  const cache = useQueryClient()
  const toApplication = useLocation().pathname === AUTHORIZE_PATH
  const [error, setError] = useState<unknown>(null)
  // The password was right and two-step sign-in is on (spec 034): the code step replaces
  // the form, which keeps the email and the Keep me signed in choice for Back to password.
  const [twoStep, setTwoStep] = useState<TwoStepRequiredError | null>(null)
  const form = useForm({
    defaultValues: { email: "", password: "", remember: false },
  })
  const signedIn = (user: AuthenticatedUser) => {
    cache.removeQueries({
      predicate: (query) => query.queryKey[0] !== "session",
    })
    cache.setQueryData(["session"], user)
  }
  const top = (
    // The mark is centred; the theme picker keeps to the right edge.
    <div className="relative mb-4 flex w-full items-center justify-center justify-self-stretch">
      <SignInMark />
      <div className="absolute inset-y-0 right-0 flex items-center"><ThemePicker /></div>
    </div>
  )
  return (
    // Phones: the card spans the screen with 16 px sides, and its controls are 44 px tall.
    <main className="flex min-h-svh flex-col items-center justify-center gap-4 p-5 max-md:px-4">
      {/* Phones: the form fills the screen without a card's frame. */}
      <Card className="w-full max-w-md max-md:rounded-none max-md:bg-transparent max-md:shadow-none max-md:[&_[data-slot=card-footer]]:border-0 max-md:[&_[data-slot=card-footer]]:bg-transparent">
        {twoStep ? (
          <TwoStepChallenge
            apiClient={api}
            methods={twoStep.methods}
            securityHref={SECURITY_PATH}
            top={top}
            remember={form.getValues("remember")}
            onSignedIn={signedIn}
            onStartAgain={() => {
              form.setValue("password", "")
              setTwoStep(null)
            }}
          />
        ) : (
        <>
        <CardHeader className={signInHeader}>
          {top}
          <CardTitle>
            {/* The mark above names the product. */}
            <h1>Sign in</h1>
          </CardTitle>
          <CardDescription>
            {notAvailableHere
              ? "This account cannot sign in at this address. Sign in with an account that belongs here."
              : recovered
              ? "Your session expired. Sign in to reopen this workspace."
              : toApplication
              ? "Sign in here to continue to the app that sent you."
              : "Sign in to monitor devices, dashboards and alerts."}
          </CardDescription>
        </CardHeader>
        {/* `contents`: the card spaces its content and footer itself; a form in between would swallow that gap. */}
        <form
          className="contents"
          onSubmit={form.handleSubmit(async (values) => {
            setError(null)
            try {
              signedIn(
                await api.login(
                  credentials(values.email, values.password, values.remember),
                ),
              )
            } catch (reason) {
              if (reason instanceof TwoStepRequiredError) setTwoStep(reason)
              else setError(reason)
            }
          })}
        >
          <CardContent>
            <FieldGroup>
              <TextField
                label="Email address"
                type="email"
                autoComplete="username webauthn"
                required
                {...form.register("email")}
              />
              <TextField
                label="Password"
                type="password"
                autoComplete="current-password"
                required
                {...form.register("password")}
              />
              <Controller
                control={form.control}
                name="remember"
                render={({ field }) => (
                  <KeepSignedIn
                    id="login-remember"
                    checked={field.value}
                    onCheckedChange={field.onChange}
                  />
                )}
              />
              <RequestError error={error} />
              <Link to="/forgot-password" className="w-fit text-sm text-primary underline underline-offset-4 link-target">Forgot password?</Link>
            </FieldGroup>
          </CardContent>
          <CardFooter className="flex flex-col items-stretch gap-3">
            <Button className="w-full" disabled={form.formState.isSubmitting}>
              {form.formState.isSubmitting ? "Signing in…" : "Sign in"}
            </Button>
            {/* Passkeys (spec 034): a passkey alone signs in, and the email field lists them. */}
            <PasskeySignInButton
              apiClient={api}
              remember={() => form.getValues("remember")}
              onSignedIn={signedIn}
              autofill
              divider
            />
          </CardFooter>
        </form>
        </>
        )}
      </Card>
      <SignInFooter />
    </main>
  )
}
function Session() {
  const [expired, setExpired] = useState(false)
  const signedOut = useSignedOut()
  const forget = useForgetPerson()
  useEffect(() => {
    const expire = () => setExpired(true)
    window.addEventListener("iot-session-expired", expire)
    return () => window.removeEventListener("iot-session-expired", expire)
  }, [])
  // Two-step sign-in is required and not set up (spec 034, FR-022): any refused request
  // opens setup, which returns here when it is done.
  const navigate = useNavigate()
  const location = useLocation()
  useEffect(() => {
    const setUp = () => {
      const here = window.location.pathname + window.location.search + window.location.hash
      if (window.location.pathname !== SETUP_PATH) navigate(`${SETUP_PATH}?${new URLSearchParams({ return: here })}`, { replace: true })
    }
    window.addEventListener(TWO_STEP_SETUP_REQUIRED_EVENT, setUp)
    return () => window.removeEventListener(TWO_STEP_SETUP_REQUIRED_EVENT, setUp)
  }, [navigate])
  // Removing this browser's own push device ended its session on the server (spec 033, FR-028).
  useEffect(() => {
    const ended = () => void api.logout().catch(() => {}).then(signedOut)
    window.addEventListener(SIGNED_OUT_HERE, ended)
    return () => window.removeEventListener(SIGNED_OUT_HERE, ended)
  }, [signedOut])
  const cache = useQueryClient()
  // The person lost their last organization at this address (spec 036, FR-023): read the
  // session again, which now answers the same refusal and shows the sign-in page.
  // An address on its own host has ended the session by then, so the reason is kept here
  // for the sign-in page until someone signs in.
  const [refusedHere, setRefusedHere] = useState(false)
  useEffect(() => {
    const refused = () => {
      setRefusedHere(true)
      void cache.invalidateQueries({ queryKey: ["session"] })
    }
    window.addEventListener(NOT_AVAILABLE_HERE_EVENT, refused)
    return () => window.removeEventListener(NOT_AVAILABLE_HERE_EVENT, refused)
  }, [cache])
  const query = useQuery({
    queryKey: ["session"],
    queryFn: () => api.me(),
    staleTime: 60000,
    // Started offline, this fails at once to the offline screen instead of waiting.
    networkMode: "always",
    // Coming back to an open page reads who is signed in, however the session changed
    // (the admin app and invitations are not tabs this one hears). A sign-in step stays.
    refetchOnWindowFocus: (session) => (session.state.data ? "always" : false),
  })
  const signedInNow = query.data !== undefined && !query.error
  useEffect(() => {
    if (signedInNow) setRefusedHere(false)
  }, [signedInNow])
  const connection = useConnection()
  const unreachable = query.error instanceof ApiError && query.error.status === 0
  const { refetch } = query
  // Impersonating there is no password to ask for: a refused request only reads the
  // session again, which shows sign-in if it did end.
  const impersonating = Boolean(query.data?.impersonation)
  useEffect(() => {
    if (!expired || !impersonating) return
    setExpired(false)
    void refetch({ cancelRefetch: false })
  }, [expired, impersonating, refetch])
  // The offline screen goes once the API answers again, without anyone tapping.
  useEffect(() => {
    if (unreachable && connection.state === "online") void refetch()
  }, [unreachable, connection.state, refetch])
  // A session that ends under an open workspace keeps it: unsaved work stays behind the
  // recovery dialog. The sign-in page is for when there is no workspace to keep.
  const lapsed = query.error instanceof ApiError && query.error.status === 401
  // An application sent somebody to sign out who is signed out already: nothing to ask, and
  // no sign-in page. The API says where they go.
  const signOutAt = location.pathname === SIGN_OUT_PATH && lapsed ? new URLSearchParams(location.search).get("return") : null
  const leavingTo = signOutAt && isSignOutUrl(signOutAt, apiBaseUrl) ? signOutAt : undefined
  // The page that asks goes there itself once the person has agreed.
  const agreedToSignOut = useRef(false)
  useEffect(() => {
    if (leavingTo && !agreedToSignOut.current) window.location.replace(leavingTo)
  }, [leavingTo])
  // Nor when impersonating: the administrator has no password of this person's to restore it with.
  const keepWorkspace = lapsed && query.data !== undefined && !query.data.impersonation && !refusedHere
  const signedOutNow = lapsed && !keepWorkspace
  useEffect(() => {
    if (signedOutNow && expired) setExpired(false)
  }, [signedOutNow, expired])
  // Whose page this is. Someone else answering `GET me` (signed in from another tab) gets a
  // fresh page, never this one's drafts or cache, even after a sign-in page in between.
  const signInPage = signedOutNow || isNotAvailableHere(query.error)
  const current = signInPage ? undefined : query.data?.id
  const [person, setPerson] = useState<number>()
  if (person === undefined && current !== undefined) setPerson(current)
  const switched = person !== undefined && current !== undefined && person !== current
  useEffect(() => {
    if (current !== undefined) announceSession("signed-in")
  }, [current])
  // A sign-in page that took a loaded page's place keeps nothing read for that person.
  const replaced = signInPage && person !== undefined
  useEffect(() => {
    if (!replaced) return
    api.setSelectedOrganizationUuid(null)
    dropPersonalData(cache)
  }, [replaced, cache])
  const asking = (expired && !impersonating) || keepWorkspace
  /** Signed in again over this page: the dialog goes, and what failed meanwhile loads again. */
  async function recover() {
    setExpired(false)
    // A request of the ended session that is refused only now does not ask again.
    api.sessionRestored()
    window.dispatchEvent(new Event("iot-session-restored"))
    // Whatever failed while signed out loads again, the session included.
    await cache.invalidateQueries({ predicate: query => query.state.status === "error" })
    await cache.invalidateQueries({ predicate: query => query.queryKey[0] === "assistant" })
    await cache.invalidateQueries({ queryKey: ["organization"] })
    await cache.invalidateQueries({ queryKey: ["profile"] })
    await cache.invalidateQueries({ predicate: query => String(query.queryKey[0]).startsWith("device") || ["discovery", "gateways", "connections"].includes(String(query.queryKey[0])) })
  }
  const dialogUp = useRef(asking)
  dialogUp.current = asking
  // Another tab signed out or in. A tab showing nobody's page has nothing to replace.
  useEffect(() => {
    async function hear(change: SessionChange) {
      if (cache.getQueryData(["session"]) === undefined) return
      if (change === "signed-out") {
        // Someone may be signed in again since a message this tab slept through. It asks, but not for long.
        const now = heardLate() ? await Promise.race([api.me(), new Promise<undefined>((resolve) => setTimeout(resolve, 3_000))]).catch(() => undefined) : undefined
        // Signed out here, or signed in as someone else, while it asked: that answer is out of date.
        if (cache.getQueryData<AuthenticatedUser>(["session"])?.id !== person) return
        if (!now) return forget()
        cache.setQueryData(["session"], now)
      } else await cache.invalidateQueries({ queryKey: ["session"] })
      const session = cache.getQueryState<AuthenticatedUser>(["session"])
      if (session?.error || session?.data?.id !== person) return
      // Signed in as this page's person: a dialog here has nothing left to ask, nor has a
      // request of the ended session that is refused only now.
      if (dialogUp.current) return recover()
      api.sessionRestored()
    }
    return onSessionChange((change) => void hear(change))
  }, [cache, forget, person])
  // Leaving impersonation changes the person too, and already goes to its own page.
  const departing = useRef(false)
  // Back to a page the browser kept in memory from before leaving: it belongs to nobody now.
  useEffect(() => {
    const shown = (event: PageTransitionEvent) => {
      if (event.persisted && departing.current) window.location.reload()
    }
    window.addEventListener("pageshow", shown)
    return () => window.removeEventListener("pageshow", shown)
  }, [])
  useEffect(() => {
    if (!switched || departing.current) return
    clearPersonalStorage()
    // A consent page belongs to whoever signs in: the app or agent asking still waits there.
    if (isConsentPath(window.location.pathname)) window.location.reload()
    else window.location.replace("/")
  }, [switched])
  if (query.isPending || switched || leavingTo)
    return (
      <main
        className="mx-auto flex max-w-4xl flex-col gap-5 p-8"
        aria-label="Loading workspace"
      >
        <Skeleton className="h-12 w-64" />
        <Skeleton className="h-64 w-full" />
      </main>
    )
  if (signedOutNow) return <Login notAvailableHere={refusedHere} />
  if (isNotAvailableHere(query.error)) return <Login notAvailableHere />
  // Started offline: nothing from an earlier session is shown, the cache lives in memory
  // only (FR-012). Offline later, the open page stays with its offline notice (FR-013).
  if (unreachable && !query.data)
    return <OfflineScreen retrying={query.isFetching} onRetry={() => void refetch()} />
  // A later read that fails (the server is busy or broken) leaves a loaded workspace alone.
  if (query.error && !query.data)
    return (
      <main className="mx-auto max-w-lg p-8">
        <RequestError error={query.error} />
        <Button variant="outline" onClick={() => query.refetch()}>
          Retry connection
        </Button>
      </main>
    )
  const user = query.data!
  // Straight after the password, before any page is refused (spec 034, FR-022).
  if (user.two_step_setup_required && location.pathname !== SETUP_PATH && location.pathname !== SIGN_OUT_PATH)
    return <Navigate to={`${SETUP_PATH}?${new URLSearchParams({ return: location.pathname + location.search + location.hash })}`} replace />
  return (
    <>
      {/* This browser is the super administrator's: it never takes the person's pushes. */}
      {!user.impersonation && <PushSync user={user.id} elsewhere={user.push_devices_elsewhere} />}
      <Routes>
        {/* An AI agent asking to connect: a standalone page, outside the workspace shell. */}
        <Route path="connect" element={<Suspense fallback={<PageFallback />}><ConnectPage /></Suspense>} />
        {/* Signing in to another application: a standalone page too. */}
        <Route
          path="authorize"
          element={
            <Suspense fallback={<PageFallback />}>
              <ApprovePage
                onOtherAccount={async (url) => {
                  await api.logout()
                  await signedOut()
                  window.location.assign(url)
                }}
              />
            </Suspense>
          }
        />
        <Route
          path="sign-out"
          element={
            <Suspense fallback={<PageFallback />}>
              <SignOutPage
                email={user.email}
                onSignOut={async () => {
                  await api.logout().catch((error) => {
                    if (!(error instanceof ApiError && error.status === 401)) throw error
                  })
                  agreedToSignOut.current = true
                  await signedOut()
                }}
              />
            </Suspense>
          }
        />
        {/* Required two-step that is not set up yet: only setup and sign-out (spec 034). */}
        <Route path="account/security/setup" element={<Suspense fallback={<PageFallback />}><SetupRequiredPage /></Suspense>} />
        <Route element={<PortalShell user={user} departing={departing} />}>
          <Route path="notifications" element={<Suspense fallback={<PageFallback />}><NotificationCenter /></Suspense>} />
          {/* The test push opens My notifications without naming an organization. */}
          <Route path="settings/my-notifications" element={<Suspense fallback={<PageFallback />}><MyNotificationsRedirect /></Suspense>} />
          <Route path="billing" element={<Suspense fallback={<PageFallback />}><BillingAccountsPage /></Suspense>} />
          <Route path="account/security" element={<Suspense fallback={<PageFallback />}><SecurityPage /></Suspense>} />
          <Route path="organizations/:organizationUuid/notifications" element={<Suspense fallback={<PageFallback />}><NotificationCenter /></Suspense>} />
          <Route path="organizations/:organizationUuid/home" element={<HomeRoute organizations={user.organizations} />} />
          <Route path="organizations/:organizationUuid/assistant/:conversation?" element={<Suspense fallback={<PageFallback />}><AssistantPage /></Suspense>} />
          <Route path="organizations/:organizationUuid/device-adapters/*" element={<Suspense fallback={<PageFallback />}><AdapterRoutes /></Suspense>} />
          <Route path="organizations/:organizationUuid/devices/*" element={<Suspense fallback={<PageFallback />}><DeviceRoutes /></Suspense>} />
          <Route path="organizations/:organizationUuid/integrations/*" element={<Suspense fallback={<PageFallback />}><IntegrationRoutes /></Suspense>} />
          <Route path="organizations/:organizationUuid/automation/*" element={<Suspense fallback={<PageFallback />}><AutomationRoutes /></Suspense>} />
          <Route path="organizations/:organizationUuid/alerts/*" element={<Suspense fallback={<PageFallback />}><AlertRoutes /></Suspense>} />
          <Route path="organizations/:organizationUuid/discovery" element={<Suspense fallback={<PageFallback />}><DeviceRoutes page="discovery" /></Suspense>} />
          <Route path="organizations/:organizationUuid/telemetry" element={<Suspense fallback={<PageFallback />}><TelemetryViewer /></Suspense>} />
          <Route path="organizations/:organizationUuid/settings/*" element={<Suspense fallback={<PageFallback />}><SettingsRoutes /></Suspense>} />
          <Route path="organizations/:organizationUuid/support/*" element={<Suspense fallback={<PageFallback />}><SupportRoutes /></Suspense>} />
          {/* Members and roles moved into Settings; older links still land there. */}
          <Route path="organizations/:organizationUuid/members" element={<MovedTo from="members" section="settings/members" />} />
          <Route path="organizations/:organizationUuid/roles/*" element={<MovedTo from="roles" section="settings/roles" />} />
          <Route path="organizations/:organizationUuid/connections" element={<Suspense fallback={<PageFallback />}><DeviceRoutes page="connections" /></Suspense>} />
          <Route path="organizations/:organizationUuid/overrides" element={<Suspense fallback={<PageFallback />}><DeviceRoutes page="overrides" /></Suspense>} />
                  <Route path="organizations/:organizationUuid/gateways/*" element={<Suspense fallback={<PageFallback />}><DeviceRoutes page="gateways" /></Suspense>} />
                  {/* Locations became Hierarchy (spec 009): sites are entities of the Site type. */}
                  <Route path="organizations/:organizationUuid/sites" element={<MovedTo from="sites" section="hierarchy" />} />
                  <Route path="organizations/:organizationUuid/hierarchy/*" element={<Suspense fallback={<PageFallback />}><HierarchyRoutes /></Suspense>} />
          <Route path="organizations/:organizationUuid/dashboards/:dashboardUuid?" element={<DashboardRoute />} />
          <Route path="organizations/:organizationUuid/reports/*" element={<Suspense fallback={<PageFallback />}><ReportRoutes /></Suspense>} />
          {/* What an AI agent prepared, applied here (spec 004 User Story 5). */}
          <Route path="organizations/:organizationUuid/agent-reviews/:group" element={<Suspense fallback={<PageFallback />}><AgentReviewPage /></Suspense>} />
          <Route path="organizations/:organizationUuid/geofences/*" element={<Suspense fallback={<PageFallback />}><GeofenceRoutes /></Suspense>} />
          <Route
            path="organizations/:organizationUuid/device-profiles"
            element={<ProfileDirectory />}
          />
          <Route
            path="organizations/:organizationUuid/device-profiles/:profileUuid/:section?"
            element={
              <Suspense fallback={<PageFallback />}>
                <ProfileWorkspace />
              </Suspense>
            }
          />
          <Route
            path="*"
            element={<OrganizationLanding userId={user.id} organizations={user.organizations} ownsBillingAccount={user.capabilities.billing_accounts === true} />}
          />
        </Route>
      </Routes>
      {asking && (
        <SessionRecovery
          email={user.email}
          onRecovered={async () => {
            // The other tabs close their dialogs, or reload if someone else had signed in there.
            announceSession("signed-in")
            await recover()
          }}
          onSignOut={async () => {
            // Refused, the person may still be signed in: what is kept here stays, and the dialog says why.
            await sessionEnded(api.logout())
            setExpired(false)
            await signedOut()
          }}
        />
      )}
    </>
  )
}

/**
 * Placeholder while a lazily loaded page's code arrives. It mirrors the page
 * shell (header row, filter row, list rows) so the real page replaces it in
 * place instead of popping in under a blank block.
 */
function PageFallback() {
  return (
    <div aria-busy="true" aria-label="Loading page" role="status">
      <div className="flex min-h-14 items-center gap-3 border-b px-4 md:min-h-(--bar-h) py-2 md:px-(--page-gutter)">
        <Skeleton className="h-5 w-36" />
        <Skeleton className="ml-auto h-8 w-24" />
      </div>
      <div className="flex flex-col gap-3 p-4 md:p-(--page-gutter)">
        <div className="flex items-center gap-3">
          <Skeleton className="h-8 w-64" />
          <Skeleton className="h-8 w-28" />
        </div>
        {Array.from({ length: 5 }, (_, index) => (
          <Skeleton key={index} className="h-9 w-full" />
        ))}
      </div>
    </div>
  )
}

/** After signing out here: the other tabs hear it, and this one clears up. */
function useSignedOut() {
  const forget = useForgetPerson()
  return async () => {
    announceSession("signed-out")
    await forget()
  }
}

/** Clears client state after the server session ends and returns to sign in. */
function useForgetPerson() {
  const cache = useQueryClient()
  const navigate = useNavigate()
  const { setDirty } = useDirtyContext()
  return async () => {
    api.setSelectedOrganizationUuid(null)
    setDirty(false)
    // Push stops here; the API already forgot the device with the session (spec 033, FR-028).
    await unsubscribeHere()
    // Everything kept for this person goes, so the next person on this device starts clean (FR-015).
    await clearPersonalState(cache)
    navigate("/", { replace: true })
  }
}

const sectionPath = (uuid: string, section = "home") =>
  `/organizations/${encodeURIComponent(uuid)}/${section}`

/** Remembers each user's last organization, so the chooser is needed once per sign-in; signing out clears it (spec 033). */
const lastOrganizationKey = (userId: number) => `iot-os:last-organization:${userId}`
function rememberedOrganization(userId: number): string | null {
  try {
    return window.localStorage.getItem(lastOrganizationKey(userId))
  } catch {
    return null
  }
}
function rememberOrganization(userId: number, uuid: string) {
  try {
    window.localStorage.setItem(lastOrganizationKey(userId), uuid)
  } catch {
    // Storage can be unavailable (private windows); the chooser still works.
  }
}

function OrganizationLanding({
  userId,
  organizations,
  ownsBillingAccount,
}: {
  userId: number
  organizations: Organization[]
  ownsBillingAccount: boolean
}) {
  const preferred = api.getSelectedOrganizationUuid() ?? rememberedOrganization(userId)
  const selected =
    organizations.find((item) => item.uuid === preferred) ??
    (organizations.length === 1 ? organizations[0] : null)
  if (selected) return <Navigate to={sectionPath(selected.uuid)} replace />
  return (
    <>
      <PageHeader title="Choose an organization" />
      <div className="p-4 md:p-(--page-gutter)">
        <OrganizationLinks organizations={organizations} ownsBillingAccount={ownsBillingAccount} />
      </div>
    </>
  )
}

function WorkspaceUnavailable({
  organizations,
  ownsBillingAccount,
  onAddress = false,
}: {
  organizations: Organization[]
  ownsBillingAccount: boolean
  /** On a billing account's address only its organizations can be opened (spec 036, FR-021). */
  onAddress?: boolean
}) {
  return (
    <>
      <PageHeader title={onAddress ? "Not available at this address" : "Workspace unavailable"} />
      <div className="flex flex-col gap-4 p-4 md:p-(--page-gutter)">
        <p className="text-muted-foreground">
          {onAddress
            ? "This organization cannot be opened at this address. Open it where you usually sign in."
            : "You don't have access to this organization."}
        </p>
        <OrganizationLinks organizations={organizations} ownsBillingAccount={ownsBillingAccount} />
      </div>
    </>
  )
}

function OrganizationLinks({
  organizations,
  ownsBillingAccount,
}: {
  organizations: Organization[]
  /** A billing account owner can create their first organization instead of waiting for an invitation (spec 023). */
  ownsBillingAccount: boolean
}) {
  if (!organizations.length)
    return ownsBillingAccount ? (
      <p className="text-muted-foreground">
        You don't belong to an organization yet. Create one under your billing
        account in{" "}
        <Link to="/billing" className="font-medium text-foreground underline underline-offset-4">
          Billing accounts
        </Link>
        .
      </p>
    ) : (
      <p className="text-muted-foreground">
        You don't belong to an organization yet. Ask your organization
        administrator for an invitation.
      </p>
    )
  return (
    <ul className="max-w-xl divide-y rounded-panel border bg-card">
      {organizations.map((org) => (
        <li key={org.uuid}>
          <Link
            to={sectionPath(org.uuid)}
            className="flex h-12 items-center gap-3 px-4 outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring"
          >
            <Mark text={initials(org.name, 1)} className="bg-foreground text-background" />
            <span className="truncate font-medium">{org.name}</span>
            <span className="truncate text-sm text-muted-foreground">{org.slug}</span>
            <ChevronRightIcon className="ml-auto size-4 shrink-0 text-muted-foreground" />
          </Link>
        </li>
      ))}
    </ul>
  )
}

/** Square initials used for the organization and the signed-in user. */
function Mark({ text, className }: { text: string; className?: string }) {
  return (
    <span
      aria-hidden="true"
      className={cn(
        "grid size-5 shrink-0 place-items-center rounded-sm text-micro font-semibold",
        className,
      )}
    >
      {text}
    </span>
  )
}

const initials = (name: string, count = 2) => {
  const words = name.trim().split(/\s+/)
  return (count === 1 || words.length === 1
    ? words[0].slice(0, 1)
    : words[0].slice(0, 1) + words[words.length - 1].slice(0, 1)
  ).toUpperCase()
}

function HomeRoute({ organizations }: { organizations: Organization[] }) {
  const { organizationUuid } = useParams()
  const org = organizations.find((item) => item.uuid === organizationUuid)
  return org ? <Suspense fallback={<PageFallback />}><HomePage organizationName={org.name} /></Suspense> : null
}

function DashboardRoute() {
  const { organizationUuid, dashboardUuid } = useParams()
  return organizationUuid ? <Suspense fallback={<PageFallback />}><DashboardPage org={organizationUuid} id={dashboardUuid} /></Suspense> : null
}

type NavigationItem = {
  path: string
  label: string
  icon: LucideIcon
  /** Other sections that light this item, e.g. Geofences under Hierarchy. */
  also?: string[]
  /** Older payloads without capabilities keep the link; the API still authorizes every request. */
  visible?: (organization: Organization) => boolean
}

/** Sends an old section URL to where it lives now, keeping the rest of the path and the query. */
function MovedTo({ from, section }: { from: string; section: string }) {
  const { organizationUuid = "" } = useParams()
  const { pathname, search } = useLocation()
  // The outer routes are a splat, so take the remainder from the path rather than useParams()["*"].
  const rest = pathname.slice(sectionPath(organizationUuid, from).length)
  return <Navigate to={`${sectionPath(organizationUuid, section)}${rest}${search}`} replace />
}

const devicesCan = (permission: "view" | "manage") => (organization: Organization) =>
  organization.capabilities?.devices?.[permission] !== false
const profilesEditable = (organization: Organization) => {
  const profiles = organization.capabilities?.device_profiles
  return !profiles || profiles.create || profiles.update
}
// Integrations and the telemetry viewer need device view and manage (I5).
const devicesAdministered = (organization: Organization) => devicesCan("view")(organization) && devicesCan("manage")(organization)
// Member and role screens stay hidden unless the payload grants them; older payloads omit the flags.
const administers = (capability: keyof AdministrationCapabilities) => (organization: Organization) =>
  organization.capabilities?.administration?.[capability] === true

/**
 * Grouped by job. Monitor: what's happening. Fleet: what you have. Build:
 * anything with a draft and a publish. Connect: data in and out. Tools and
 * Settings sit at the foot of the sidebar.
 */
const navigationGroups: { label?: string; items: NavigationItem[] }[] = [
  { items: [{ path: "assistant", label: "Assistant", icon: SparklesIcon }] },
  {
    label: "Monitor",
    items: [
      { path: "home", label: "Home", icon: HouseIcon, visible: devicesCan("view") },
      { path: "dashboards", label: "Dashboards", icon: LayoutGridIcon, visible: (organization) => organization.capabilities?.dashboards?.view !== false },
      { path: "reports", label: "Reports", icon: FileChartColumnIcon, visible: (organization) => Object.values(organization.capabilities?.reports ?? {}).some(Boolean) },
      { path: "alerts", label: "Alerts", icon: BellIcon, visible: devicesCan("view") },
    ],
  },
  {
    label: "Fleet",
    items: [
      { path: "devices", label: "Devices", icon: CpuIcon, visible: devicesCan("view") },
      { path: "gateways", label: "Gateways", icon: RouterIcon, visible: devicesCan("view") },
      // Equipment out of automatic (spec 040): only where devices are collected from a building's server.
      { path: "overrides", label: "Overrides", icon: HandIcon, visible: (organization) => organization.capabilities?.features?.device_adapters === true && devicesCan("view")(organization) },
      { path: "hierarchy", label: "Hierarchy", icon: NetworkIcon, also: ["geofences", "sites"], visible: (organization) => organization.capabilities?.entities?.view ?? devicesCan("view")(organization) },
    ],
  },
  {
    label: "Build",
    items: [
      { path: "automation", label: "Automations", icon: WorkflowIcon },
      { path: "device-profiles", label: "Device profiles", icon: BoxesIcon, visible: profilesEditable },
      { path: "device-adapters", label: "Device adapters", icon: CableIcon, visible: (organization) => organization.capabilities?.features?.device_adapters === true && devicesCan("manage")(organization) },
    ],
  },
  {
    label: "Connect",
    items: [
      { path: "discovery", label: "Discovery", icon: ScanSearchIcon, visible: devicesCan("manage") },
      { path: "integrations", label: "Integrations", icon: BlocksIcon, visible: devicesAdministered },
      { path: "connections", label: "Connections", icon: PlugIcon, visible: devicesCan("view") },
    ],
  },
]
const activeFor = (item: NavigationItem, organization: string, pathname: string) =>
  [item.path, ...(item.also ?? [])].some((path) => {
    const to = sectionPath(organization, path)
    return pathname === to || pathname.startsWith(`${to}/`)
  })

/** Tools and Settings sit at the foot of the sidebar, above help and the account menu. */
const footerItems: NavigationItem[] = [
  { path: "telemetry", label: "Telemetry viewer", icon: ActivityIcon, visible: devicesAdministered },
  { path: "support", label: "Support", icon: LifeBuoyIcon },
  { path: "settings", label: "Settings", icon: SettingsIcon, also: ["members", "roles"] },
]

/**
 * The sidebar header's identity: a link to the organization's Home once one is open. The
 * header has no landmark of its own, so this one names it (axe's region rule).
 */
function OrganizationHome({ organization, onNavigate, children }: { organization?: Organization; onNavigate: () => void; children: ReactNode }) {
  const className =
    "flex h-11 min-w-0 items-center gap-2 rounded-md px-2 outline-hidden focus-visible:ring-2 focus-visible:ring-sidebar-ring group-data-[collapsible=icon]:justify-center group-data-[collapsible=icon]:px-0"
  return (
    <nav aria-label="Organization" className="min-w-0">
      {organization ? (
        <Link to={sectionPath(organization.uuid, "home")} onClick={onNavigate} title={organization.name} className={className}>
          {children}
        </Link>
      ) : (
        <div className={className}>{children}</div>
      )}
    </nav>
  )
}

/** The person's own menu: appearance, notifications, security, other areas and signing out. */
function AccountMenu({
  user,
  organization,
  installApp,
  onSignOut,
  onLeaveImpersonation,
  side,
  align,
  children,
}: {
  user: AuthenticatedUser
  organization?: Organization
  installApp: ReturnType<typeof useInstallApp>
  onSignOut: () => void
  onLeaveImpersonation: () => void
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
            {user.email}
          </DropdownMenuLabel>
          <DropdownMenuSeparator />
          <AppearanceMenuItems />
          <DropdownMenuSeparator />
          <DropdownMenuItem asChild>
            <Link to={organization ? sectionPath(organization.uuid, "settings/my-notifications") : "/notifications"}><BellIcon />My notifications</Link>
          </DropdownMenuItem>
          <DropdownMenuItem asChild>
            <Link to={SECURITY_PATH}><KeyRoundIcon />Security</Link>
          </DropdownMenuItem>
          {user.capabilities.billing_accounts && (
            <DropdownMenuItem asChild>
              <Link to="/billing">
                <WalletIcon />
                Billing accounts
              </Link>
            </DropdownMenuItem>
          )}
          {user.capabilities.platform_administration && adminUrl && (
            <DropdownMenuItem asChild>
              <a href={adminUrl}>
                <ShieldIcon />
                Administration
              </a>
            </DropdownMenuItem>
          )}
          {installApp.visible && (
            <DropdownMenuItem onSelect={installApp.install}>
              <DownloadIcon />
              Install app
            </DropdownMenuItem>
          )}
          {user.impersonation && (
            <DropdownMenuItem onSelect={onLeaveImpersonation}>
              <VenetianMaskIcon />
              Leave impersonation
            </DropdownMenuItem>
          )}
          <DropdownMenuItem onSelect={onSignOut}>
            <LogOutIcon />
            Sign out
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
      {installApp.dialog}
    </>
  )
}

/** What needs attention in the organization. Home, the sidebar badges and the top bar share one request. */
const useOverview = (organization?: Organization) =>
  useQuery({
    queryKey: ["overview", organization?.uuid],
    queryFn: () => api.overview(organization?.uuid ?? ""),
    enabled: Boolean(organization) && organization?.capabilities?.devices?.view !== false,
    refetchInterval: 30000,
  })

/** The Forge top bar's status: how many alerts are active, and the time (ADR-066). */
function ShellStatus({ organization }: { organization: Organization }) {
  const active = useOverview(organization).data?.alerts?.active
  return (
    <span className="flex shrink-0 items-center gap-3">
      {active !== undefined && (
        <Link
          to={sectionPath(organization.uuid, "alerts")}
          className={cn(
            "flex items-center gap-1.5 rounded-sm text-xs font-semibold whitespace-nowrap outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring",
            active ? "text-destructive" : "font-normal text-muted-foreground",
          )}
        >
          <ColorMark className={active ? "bg-destructive" : "bg-success"} />
          <span>
            {active ? active.toLocaleString() : "No"}
            <span className="@max-4xl/bar:sr-only"> active {active === 1 ? "alert" : "alerts"}</span>
          </span>
        </Link>
      )}
      <ShellClock />
    </span>
  )
}

function PortalSidebar({
  user,
  organization,
  onOrganization,
  helpOpen,
  onHelp,
  onSignOut,
  onLeaveImpersonation,
  onSearch,
}: {
  onSearch: () => void
  user: AuthenticatedUser
  organization?: Organization
  onOrganization: (uuid: string) => void
  helpOpen: boolean
  onHelp: () => void
  onSignOut: () => void
  onLeaveImpersonation: () => void
}) {
  const location = useLocation()
  const { setOpenMobile, isMobile } = useSidebar()
  const closeMobile = () => setOpenMobile(false)
  const overview = useOverview(organization)
  const unreadTickets = useSupportUnread(organization?.uuid)
  const installApp = useInstallApp()
  // Forge (ADR-066) keeps navigation here and moves the rest to the top bar, except on phones.
  const forge = useForge()
  const bar = forge && !isMobile
  const canSwitch = user.is_super_admin || user.organizations.length > 1
  // Forge names the organization once: the switcher takes the header unless a logo is there.
  const switcherInHeader = forge && canSwitch && !organization?.brand?.logo
  const switcher = (icon?: ReactNode) => (
    <OrganizationSwitcher
      organizations={user.organizations}
      current={organization}
      icon={icon}
      onChoose={(uuid) => {
        onOrganization(uuid)
        closeMobile()
      }}
    />
  )
  const badges: Record<string, [number | undefined, string]> = {
    alerts: [overview.data?.alerts?.active_unacknowledged, "unacknowledged"],
    discovery: [overview.data?.discovery?.pending, "waiting"],
    support: [unreadTickets, "unread"],
  }

  return (
    <Sidebar collapsible="icon">
      <SidebarHeader className="h-14 justify-center border-b border-sidebar-border">
        {/* The organization's logo (spec 036) gets the whole header; moving between
            organizations is the switcher below, shown only when there is a choice. */}
        {/* A link to Home, as a logo usually is. */}
        {switcherInHeader ? (
          <nav aria-label="Organization" className="min-w-0">
            {switcher(<Mark text={organization ? initials(organization.name, 1) : "?"} className="bg-primary text-primary-foreground" />)}
          </nav>
        ) : (
        <OrganizationHome organization={organization} onNavigate={closeMobile}>
          <Mark
            text={organization ? initials(organization.name, 1) : "?"}
            className={cn(
              "bg-foreground text-micro text-background forge:bg-primary forge:text-primary-foreground",
              organization?.brand?.logo && "hidden group-data-[collapsible=icon]:grid",
            )}
          />
          {organization?.brand?.logo ? (
            <BrandMark
              name={organization.name}
              logo={organization.brand.logo}
              logoDark={organization.brand.logo_dark}
              size="lg"
              className="group-data-[collapsible=icon]:hidden"
            />
          ) : (
            <span className="truncate font-medium group-data-[collapsible=icon]:sr-only">
              {organization?.name ?? "Workspace"}
            </span>
          )}
        </OrganizationHome>
        )}
      </SidebarHeader>
      <SidebarContent>
        {canSwitch && !switcherInHeader && <SidebarGroup className="pb-0">{switcher()}</SidebarGroup>}
        {organization && !bar && (
          <SidebarGroup className="pb-0" role="search" aria-label="Workspace search">
            <SidebarMenu>
              <SidebarMenuItem>
                <SidebarMenuButton
                  tooltip="Search or jump to (⌘K)"
                  onClick={() => {
                    onSearch()
                    closeMobile()
                  }}
                  className="border bg-background text-muted-foreground shadow-panel hover:text-foreground"
                >
                  <SearchIcon />
                  <span className="group-data-[collapsible=icon]:sr-only">Search or jump to…</span>
                  <kbd className="ml-auto font-mono text-meta text-muted-foreground group-data-[collapsible=icon]:hidden">⌘K</kbd>
                </SidebarMenuButton>
              </SidebarMenuItem>
            </SidebarMenu>
          </SidebarGroup>
        )}
        {organization && (
          <nav aria-label="Workspace">
            {navigationGroups.map((group) => {
              const items = group.items.filter((item) => item.visible?.(organization) ?? true)
              if (!items.length) return null
              return (
                <SidebarGroup key={group.label ?? "assistant"}>
                  {group.label && <SidebarGroupLabel>{group.label}</SidebarGroupLabel>}
                  <SidebarGroupContent>
                    <SidebarMenu>
                      {items.map((item) => {
                        const to = sectionPath(organization.uuid, item.path)
                        const [count, countLabel] = badges[item.path] ?? []
                        return (
                          <SidebarMenuItem key={item.path}>
                            <SidebarMenuButton
                              asChild
                              tooltip={item.label}
                              isActive={activeFor(item, organization.uuid, location.pathname)}
                              className="text-muted-foreground hover:text-foreground data-active:text-foreground"
                            >
                              <NavLink to={to} onClick={closeMobile}>
                                <item.icon />
                                <span className="group-data-[collapsible=icon]:sr-only">{item.label}</span>
                                {count ? (
                                  // Inside the link so screen readers announce it with the destination.
                                  <span className="ml-auto font-mono text-xs group-data-[collapsible=icon]:sr-only">
                                    {count}
                                    <span className="sr-only"> {countLabel}</span>
                                  </span>
                                ) : null}
                              </NavLink>
                            </SidebarMenuButton>
                          </SidebarMenuItem>
                        )
                      })}
                    </SidebarMenu>
                  </SidebarGroupContent>
                </SidebarGroup>
              )
            })}
          </nav>
        )}
        {organization && (
          <nav aria-label="Tools and settings" className="mt-auto">
          <SidebarGroup>
            <SidebarGroupContent>
              <SidebarMenu>
                {footerItems
                  .filter((item) => item.visible?.(organization) ?? true)
                  .map((item) => {
                    const [count, countLabel] = badges[item.path] ?? []
                    return (
                    <SidebarMenuItem key={item.path}>
                      <SidebarMenuButton
                        asChild
                        tooltip={item.label}
                        isActive={activeFor(item, organization.uuid, location.pathname)}
                        className="text-muted-foreground hover:text-foreground data-active:text-foreground"
                      >
                        <NavLink to={sectionPath(organization.uuid, item.path)} onClick={closeMobile}>
                          <item.icon />
                          <span className="group-data-[collapsible=icon]:sr-only">{item.label}</span>
                          {count ? (
                            <span className="ml-auto font-mono text-xs group-data-[collapsible=icon]:sr-only">
                              {count}
                              <span className="sr-only"> {countLabel}</span>
                            </span>
                          ) : null}
                        </NavLink>
                      </SidebarMenuButton>
                    </SidebarMenuItem>
                    )
                  })}
              </SidebarMenu>
            </SidebarGroupContent>
          </SidebarGroup>
          </nav>
        )}
      </SidebarContent>
      <SidebarFooter className="border-t border-sidebar-border">
        <SidebarMenu>
          <SidebarCollapse />
          {organization && !bar && <SidebarMenuItem>
            <SidebarMenuButton tooltip="Help" aria-expanded={helpOpen} onClick={() => { onHelp(); closeMobile() }} className="text-muted-foreground hover:text-foreground">
              <BookOpenIcon /><span className="group-data-[collapsible=icon]:sr-only">Help</span>
            </SidebarMenuButton>
          </SidebarMenuItem>}
          {!bar && <SidebarMenuItem>
            <AccountMenu
              user={user}
              organization={organization}
              installApp={installApp}
              onSignOut={onSignOut}
              onLeaveImpersonation={onLeaveImpersonation}
              side="top"
              align="start"
            >
              <SidebarMenuButton
                tooltip={user.name}
                className="group-data-[collapsible=icon]:p-1.5!"
              >
                <Mark text={initials(user.name)} className="bg-muted text-foreground" />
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

/** The conversation belongs to an organization, so it is there only inside one. */
function WithAssistant({ organization, page, children }: { organization?: Organization; page: string; children: ReactNode }) {
  if (!organization) return children
  return (
    <AssistantProvider key={organization.uuid} org={organization.uuid} organizationName={organization.name} page={page}>
      <TourProvider org={organization.uuid} organizationName={organization.name} page={page}>
        {children}
      </TourProvider>
    </AssistantProvider>
  )
}

/** `departing` says this page is leaving for another one, so a change of person is expected. */
type ShellProps = { user: AuthenticatedUser; departing: MutableRefObject<boolean> }

function PortalShell({ user, departing }: ShellProps) {
  return (
    <PanelProvider>
      <PortalShellContent user={user} departing={departing} />
    </PanelProvider>
  )
}

function PortalShellContent({ user, departing }: ShellProps) {
  const params = useParams()
  const org = user.organizations.find(
    (item) => item.uuid === params.organizationUuid,
  )
  const navigate = useNavigate()
  const location = useLocation()
  const signedOut = useSignedOut()
  const { dirty } = useDirtyContext()
  const [logoutConfirm, setLogoutConfirm] = useState(false)
  const panel = usePanel()
  const assistantOpen = panel.open && panel.tab === "ask"
  const helpOpen = panel.open && panel.tab !== "ask"
  // The panel's code loads on first open and then stays mounted, so conversations and drafts survive closing it.
  const [panelLoaded, setPanelLoaded] = useState(false)
  useEffect(() => {
    if (panel.open) setPanelLoaded(true)
  }, [panel.open])
  const [helpOverride, setHelpOverride] = useState<string>()
  const [logoutError, setLogoutError] = useState<unknown>(null)
  async function logout() {
    try {
      await sessionEnded(api.logout())
    } catch (error) {
      setLogoutError(error)
      throw error
    }
    await signedOut()
  }
  // Leaving impersonation returns to the admin page it started from (a full page load,
  // so nothing of the person's stays in memory).
  const [leaveConfirm, setLeaveConfirm] = useState(false)
  const [leaving, setLeaving] = useState(false)
  async function leaveImpersonation() {
    setLeaving(true)
    departing.current = true
    try {
      const returnTo = await api.leaveImpersonation()
      announceSession("signed-in")
      window.location.assign(returnTo)
    } catch (error) {
      departing.current = false
      setLeaving(false)
      setLogoutError(error)
      throw error
    }
  }
  const requestSignOut = () => (dirty ? setLogoutConfirm(true) : void logout().catch(() => {}))
  const requestLeave = () => (dirty ? setLeaveConfirm(true) : void leaveImpersonation().catch(() => {}))
  useEffect(() => {
    if (!org) return
    api.setSelectedOrganizationUuid(org.uuid)
    rememberOrganization(user.id, org.uuid)
  }, [org?.uuid, user.id])
  // "/organizations/{org}/{section}/..." keeps its section when switching organization (N1).
  const section = location.pathname.split("/")[3] || "home"
  const openHelp = () => panel.togglePanel("page")
  // What the panel takes from the page's right side from xl; sheets over the page stand to its left.
  const docked = panel.open && Boolean(org)
  useEffect(() => {
    document.documentElement.style.setProperty("--docked-right", docked ? "440px" : "0px")
  }, [docked])
  // One conversation everywhere: beside the page in the panel's Ask tab, or on its own page.
  const openAssistant = () => panel.togglePanel("ask")
  const page = location.pathname.split("/")[3]
  const assistantPage = Boolean(org) && page === "assistant"
  const helpContext = helpOverride ?? helpContextForPath(location.pathname)
  // A dashboard in kiosk mode is for watching: its header keeps the alert bell but not the Assistant or Help.
  const kiosk = page === "dashboards" && new URLSearchParams(location.search).get("kiosk") === "1"
  useEffect(() => {
    if (kiosk) panel.closePanel()
  }, [kiosk])
  // Every page header carries the alert bell, the Assistant and Help; on phones they shrink to their icons.
  const bellVisible = Boolean(org && devicesCan("view")(org))
  const connection = useConnection()
  // While offline every page header says so; values keep their own age labels (FR-013).
  const notice = useMemo(
    () =>
      connection.state === "offline" ? (
        <ConnectionNotice at={new Date(connection.lastSuccessAt ?? connection.since).toISOString()} />
      ) : null,
    [connection],
  )
  const forge = useForge()
  const helpIntegration = useMemo(() => org ? {
    trigger: (
      <>
        {bellVisible && <AlertBell />}
        {!kiosk && (
          <>
            {!assistantPage && (
              <Button variant="ghost" size="sm" title={forge ? "Assistant" : undefined} aria-expanded={assistantOpen} onClick={openAssistant}>
                <SparklesIcon data-icon="inline-start" />
                <span className="max-sm:sr-only @max-5xl/bar:sr-only">Assistant</span>
              </Button>
            )}
            <Button variant="ghost" size="sm" title={forge ? "Help" : undefined} aria-expanded={helpOpen} onClick={openHelp}>
              <BookOpenIcon data-icon="inline-start" />
              <span className="max-sm:sr-only @max-5xl/bar:sr-only">Help</span>
            </Button>
          </>
        )}
      </>
    ),
    onContextChange: setHelpOverride,
    notice,
  } : notice ? { trigger: null, onContextChange: setHelpOverride, notice } : null, [org?.uuid, bellVisible, assistantOpen, helpOpen, panel, notice, kiosk, forge, assistantPage])

  // ⌘K / Ctrl+K opens search from anywhere in the workspace.
  const [searchOpen, setSearchOpen] = useState(false)
  useEffect(() => {
    if (!org) return
    const onKey = (event: KeyboardEvent) => {
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "k") {
        event.preventDefault()
        setSearchOpen((open) => !open)
      }
    }
    window.addEventListener("keydown", onKey)
    return () => window.removeEventListener("keydown", onKey)
  }, [org])
  const installApp = useInstallApp()
  // The Forge top bar's contents; PageHeader shows them in that skin only. A kiosk shows a dashboard, not the shell.
  const shellBar = kiosk ? null : {
    search: org && <ShellSearch label="Search or jump to…" onClick={() => setSearchOpen(true)} />,
    status: org && <ShellStatus organization={org} />,
    account: (
      <AccountMenu
        user={user}
        organization={org}
        installApp={installApp}
        onSignOut={requestSignOut}
        onLeaveImpersonation={requestLeave}
        side="bottom"
        align="end"
      >
        <ShellAccountButton initials={initials(user.name)} name={user.name} />
      </AccountMenu>
    ),
  }
  const palettePages = org
    ? [...navigationGroups.flatMap((group) => group.items), ...footerItems].filter(
        (item) => item.visible?.(org) ?? true,
      )
    : []

  return (
    <TooltipProvider>
      {org && (
        <PortalCommandPalette
          org={org.uuid}
          pages={palettePages}
          canManageDevices={devicesCan("manage")(org)}
          canViewDashboards={org.capabilities?.dashboards?.view !== false}
          canCreateReports={org.capabilities?.reports?.create === true}
          open={searchOpen}
          onOpenChange={setSearchOpen}
        />
      )}
      <PageHelpContext.Provider value={helpIntegration}>
      <ShellBarContext.Provider value={shellBar}>
      <RuntimeStatusProvider org={org?.uuid}>
      <AlertBellProvider
        key={org?.uuid}
        org={org?.uuid}
        userId={user.id}
        enabled={bellVisible}
        manage={Boolean(org && devicesCan("manage")(org))}
      >
      <WithAssistant organization={org} page={helpContext}>
      <SidebarProvider>
        <PortalSidebar
          onSearch={() => setSearchOpen(true)}
          user={user}
          organization={org}
          onOrganization={(uuid) => navigate(sectionPath(uuid, section))}
          helpOpen={helpOpen}
          onHelp={openHelp}
          onSignOut={requestSignOut}
          onLeaveImpersonation={requestLeave}
        />
        <SidebarInset
          className={cn(
            "min-w-0 transition-[padding] duration-200 ease-out",
            // Below xl the assistant overlays the page; from xl it docks beside it.
            docked && "xl:pr-[440px]",
            // The assistant's page scrolls its columns, not itself.
            assistantPage && "h-svh overflow-hidden",
          )}
        >
          <ImpersonationBanner user={user} leaving={leaving} onLeave={requestLeave} />
          {logoutError ? (
            <div className="p-4 md:px-(--page-gutter)">
              <RequestError error={logoutError} />
            </div>
          ) : null}
          {params.organizationUuid && !org ? (
            <WorkspaceUnavailable organizations={user.organizations} ownsBillingAccount={user.capabilities.billing_accounts === true} onAddress={user.address != null} />
          ) : (
            <>
              {org && <RuntimeStatusBanner />}
              {/* Keyed by section so moving between areas fades the new page in; routes inside a section keep their state. */}
              <div
                key={section}
                className="flex min-h-0 flex-1 flex-col animate-in fade-in-0 duration-150"
              >
                <ErrorBoundary resetKey={location.pathname} fallback={PageError}>
                  <Outlet />
                </ErrorBoundary>
              </div>
            </>
          )}
        </SidebarInset>
        {org && panelLoaded && (
          <Suspense fallback={null}>
            <HelpPanel
              key={org.uuid}
              org={org.uuid}
              organizationName={org.name}
              context={helpContext}
              viewedProfile={params.profileUuid}
            />
          </Suspense>
        )}
        <Confirm
          open={logoutConfirm}
          title="Sign out without saving?"
          description="Unsaved form changes will be discarded."
          action="Sign out"
          onClose={() => setLogoutConfirm(false)}
          onConfirm={logout}
        />
        <Confirm
          open={leaveConfirm}
          title="Leave without saving?"
          description="Unsaved form changes will be discarded."
          action="Leave impersonation"
          onClose={() => setLeaveConfirm(false)}
          onConfirm={leaveImpersonation}
        />
      </SidebarProvider>
      </WithAssistant>
      </AlertBellProvider>
      </RuntimeStatusProvider>
      </ShellBarContext.Provider>
      </PageHelpContext.Provider>
    </TooltipProvider>
  )
}

function SessionRecovery({
  email,
  onRecovered,
  onSignOut,
}: {
  email: string
  onRecovered: () => Promise<void>
  onSignOut: () => Promise<void>
}) {
  const [password, setPassword] = useState(""),
    [error, setError] = useState<unknown>(null),
    [busy, setBusy] = useState(false),
    [signingOut, setSigningOut] = useState(false),
    [confirmDiscard, setConfirmDiscard] = useState(false),
    [remember, setRemember] = useState(false),
    [twoStep, setTwoStep] = useState<TwoStepRequiredError | null>(null)
  const { dirty } = useDirtyContext()
  return (
    <Dialog open>
      <DialogContent
        onEscapeKeyDown={(event) => event.preventDefault()}
        onPointerDownOutside={(event) => event.preventDefault()}
      >
        {/* Two-step sign-in (spec 034): the code step, with the unsaved form still behind it. */}
        {twoStep ? (
          <TwoStepChallenge
            apiClient={api}
            methods={twoStep.methods}
            securityHref={SECURITY_PATH}
            variant="dialog"
            remember={remember}
            onSignedIn={() => void onRecovered()}
            onStartAgain={() => {
              setPassword("")
              setTwoStep(null)
            }}
          />
        ) : (
        <>
        <DialogHeader>
          <DialogTitle>Restore your session</DialogTitle>
          <DialogDescription>
            Your unsaved form is still here. Sign in again as {email} to
            continue. The latest server revision will be checked before saving.
          </DialogDescription>
        </DialogHeader>
        <form
          onSubmit={async (event) => {
            event.preventDefault()
            setBusy(true)
            setError(null)
            try {
              await api.login(credentials(email, password, remember))
              await onRecovered()
            } catch (reason) {
              if (reason instanceof TwoStepRequiredError) setTwoStep(reason)
              else setError(reason)
            } finally {
              setBusy(false)
            }
          }}
        >
          <FieldGroup>
            <TextField
              label="Session password"
              type="password"
              autoComplete="current-password"
              required
              value={password}
              onChange={(event) => setPassword(event.target.value)}
            />
            <KeepSignedIn
              id="recovery-remember"
              checked={remember}
              onCheckedChange={setRemember}
            />
            <RequestError error={error} />
            {confirmDiscard && (
              <p className="text-sm" role="alert">
                Signing out discards your unsaved changes.
              </p>
            )}
          </FieldGroup>
          <DialogFooter className="mt-5">
            {confirmDiscard && (
              <Button
                type="button"
                variant="ghost"
                disabled={signingOut}
                onClick={() => setConfirmDiscard(false)}
              >
                Keep editing
              </Button>
            )}
            <Button
              type="button"
              variant={confirmDiscard ? "destructive" : "outline"}
              disabled={busy || signingOut}
              onClick={() => {
                if (dirty && !confirmDiscard) return setConfirmDiscard(true)
                setSigningOut(true)
                setError(null)
                onSignOut().catch((reason: unknown) => {
                  setSigningOut(false)
                  setError(reason)
                })
              }}
            >
              {confirmDiscard ? "Discard and sign out" : "Sign out"}
            </Button>
            <Button disabled={busy || signingOut}>
              {busy ? "Signing in…" : "Restore session"}
            </Button>
          </DialogFooter>
        </form>
        </>
        )}
      </DialogContent>
    </Dialog>
  )
}
