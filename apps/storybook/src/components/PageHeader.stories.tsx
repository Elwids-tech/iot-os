import type { Meta, StoryObj } from "@storybook/react-vite"
import { BookOpenIcon, LinkIcon, MenuIcon, MonitorIcon, PencilIcon, PlusIcon, SparklesIcon, SearchIcon } from "lucide-react"
import { Button } from "@iot-os/ui/components/button"
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle, DialogTrigger } from "@iot-os/ui/components/dialog"
import { NotificationBell } from "@iot-os/ui/components/notification-bell"
import { PageHeader, PhoneBarContext } from "@iot-os/ui/components/page-header"
import { PageHelpContext } from "@iot-os/ui/components/page-help"
import { SidebarProvider } from "@iot-os/ui/components/sidebar"

const meta: Meta = { title: "Components/PageHeader", parameters: { layout: "fullscreen" } }
export default meta

/** The portal's help slot: the bell, Assistant and Help, which stay visible at every width. */
const help = {
  trigger: (
    <>
      <NotificationBell count={2} open={false} onOpenChange={() => {}} items={[]} />
      <Button variant="ghost" size="sm">
        <SparklesIcon data-icon="inline-start" />
        <span className="max-sm:sr-only">Assistant</span>
      </Button>
      <Button variant="ghost" size="sm">
        <BookOpenIcon data-icon="inline-start" />
        <span className="max-sm:sr-only">Help</span>
      </Button>
    </>
  ),
  onContextChange: () => {},
}

function Header() {
  return (
    <SidebarProvider className="-m-6 block min-h-svh">
      <PageHelpContext.Provider value={help}>
        <PageHeader
          title="Plant room energy"
          back={{ to: "#dashboards", label: "Dashboards" }}
          meta="3 panels"
          actions={
            <>
              <Button variant="outline">
                <LinkIcon data-icon="inline-start" />
                <span className="max-sm:sr-only">Copy link</span>
              </Button>
              <Button variant="outline">
                <MonitorIcon data-icon="inline-start" />
                <span className="max-sm:sr-only">Kiosk</span>
              </Button>
              {/* An action that opens a dialog keeps working from the phone's More actions list. */}
              <Dialog>
                <DialogTrigger asChild>
                  <Button variant="outline">Rename</Button>
                </DialogTrigger>
                <DialogContent>
                  <DialogHeader>
                    <DialogTitle>Rename dashboard</DialogTitle>
                    <DialogDescription>Opened from the header's actions.</DialogDescription>
                  </DialogHeader>
                </DialogContent>
              </Dialog>
              <Button>
                <PencilIcon data-icon="inline-start" />
                Edit
              </Button>
            </>
          }
        />
      </PageHelpContext.Provider>
    </SidebarProvider>
  )
}

/** From 768 px every action sits in the title row, before the bell, Assistant and Help. */
export const Computer: StoryObj = {
  globals: { viewport: { value: "computer", isRotated: false } },
  render: () => <Header />,
}

/** What an app with a tab bar gives: its tools and menu on main screens, and the end of More actions. */
const phoneBar = {
  tools: <NotificationBell count={2} open={false} onOpenChange={() => {}} items={[]} />,
  menu: (
    <Button variant="ghost" size="icon-sm" aria-label="Menu">
      <MenuIcon />
    </Button>
  ),
  more: (
    <Button variant="ghost" size="sm">
      <BookOpenIcon data-icon="inline-start" />
      Help
    </Button>
  ),
}

/**
 * A main screen of an app with a tab bar (`PhoneBarContext`): one row with the title, the app's tools,
 * the primary action as an icon, More actions and the menu. Meta is left out.
 */
export const PhoneMain: StoryObj = {
  globals: { viewport: { value: "phone", isRotated: false } },
  render: () => (
    <SidebarProvider className="-m-6 block min-h-svh">
      <PhoneBarContext.Provider value={phoneBar}>
        <PageHeader
          title="Dashboards"
          meta="12 dashboards"
          actions={
            <Button>
              <PlusIcon data-icon="inline-start" />
              New dashboard
            </Button>
          }
        />
      </PhoneBarContext.Provider>
    </SidebarProvider>
  ),
}

/** A screen further in, in the same app: back, the title, one action and More actions, with meta under them. */
export const PhoneInner: StoryObj = {
  globals: { viewport: { value: "phone", isRotated: false } },
  render: () => (
    <PhoneBarContext.Provider value={phoneBar}>
      <Header />
    </PhoneBarContext.Provider>
  ),
}

/** With `phoneTools`: the icons of the page's own list, before More actions. */
export const PhoneTools: StoryObj = {
  globals: { viewport: { value: "phone", isRotated: false } },
  render: () => (
    <PhoneBarContext.Provider value={{ ...phoneBar, tools: undefined }}>
      <PageHeader
        title="Alerts"
        phoneTools={
          <Button variant="ghost" size="icon-sm" aria-label="Search alerts">
            <SearchIcon />
          </Button>
        }
        actions={
          <Button variant="ghost" size="sm">
            Event log
          </Button>
        }
      />
    </PhoneBarContext.Provider>
  ),
}

/**
 * Phones (under 768 px) without `PhoneBarContext`, as in the admin app: an app bar. Menu, back, the title and the bell, Assistant and
 * Help on the first row; meta and the primary action (Edit) under it, with the rest
 * behind More actions, where Rename still opens its dialog.
 */
export const Phone: StoryObj = {
  globals: { viewport: { value: "phone", isRotated: false } },
  render: () => <Header />,
}
