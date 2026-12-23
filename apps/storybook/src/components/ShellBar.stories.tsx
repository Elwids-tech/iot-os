import type { Meta, StoryObj } from "@storybook/react-vite"
import { BookOpenIcon, CpuIcon, HouseIcon, LayoutGridIcon, PlusIcon, SparklesIcon } from "lucide-react"
import { Button } from "@iot-os/ui/components/button"
import { NotificationBell } from "@iot-os/ui/components/notification-bell"
import { PageHeader } from "@iot-os/ui/components/page-header"
import { PageHelpContext } from "@iot-os/ui/components/page-help"
import { Panel, PanelContent, PanelHeader, PanelTitle } from "@iot-os/ui/components/panel"
import { ShellAccountButton, ShellBarContext, ShellClock, ShellSearch } from "@iot-os/ui/components/shell-bar"
import {
  Sidebar,
  SidebarCollapse,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupContent,
  SidebarGroupLabel,
  SidebarHeader,
  SidebarInset,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarProvider,
} from "@iot-os/ui/components/sidebar"

const meta: Meta = {
  title: "Components/ShellBar",
  parameters: { layout: "fullscreen" },
  globals: { skin: "forge", palette: "graphite" },
}
export default meta

const bar = {
  search: <ShellSearch label="Search or jump to…" />,
  status: (
    <span className="flex shrink-0 items-center gap-3 text-xs font-semibold whitespace-nowrap text-destructive">
      5 active alerts
      <ShellClock />
    </span>
  ),
  account: <ShellAccountButton initials="OP" name="Operator" />,
}
const help = {
  trigger: (
    <>
      <NotificationBell count={3} open={false} onOpenChange={() => {}} items={[]} />
      <Button variant="ghost" size="sm" title="Assistant">
        <SparklesIcon data-icon="inline-start" />
        <span>Assistant</span>
      </Button>
      <Button variant="ghost" size="sm" title="Help">
        <BookOpenIcon data-icon="inline-start" />
        <span>Help</span>
      </Button>
    </>
  ),
  onContextChange: () => {},
}

function Shell({ title }: { title: string }) {
  return (
    <ShellBarContext.Provider value={bar}>
      <PageHelpContext.Provider value={help}>
        <SidebarProvider className="-m-6 w-auto">
          <Sidebar collapsible="icon">
            <SidebarHeader className="justify-center border-b border-sidebar-border">
              <nav aria-label="Organization" className="px-2 text-heading">Demo Org</nav>
            </SidebarHeader>
            <SidebarContent>
              <nav aria-label="Workspace">
                <SidebarGroup>
                  <SidebarGroupLabel>Monitor</SidebarGroupLabel>
                  <SidebarGroupContent>
                    <SidebarMenu>
                      {[
                        { label: "Home", icon: HouseIcon },
                        { label: "Dashboards", icon: LayoutGridIcon },
                        { label: "Devices", icon: CpuIcon },
                      ].map((item) => (
                        <SidebarMenuItem key={item.label}>
                          <SidebarMenuButton tooltip={item.label} isActive={item.label === "Devices"}>
                            <item.icon />
                            <span>{item.label}</span>
                          </SidebarMenuButton>
                        </SidebarMenuItem>
                      ))}
                    </SidebarMenu>
                  </SidebarGroupContent>
                </SidebarGroup>
              </nav>
            </SidebarContent>
            <SidebarFooter className="border-t border-sidebar-border">
              <SidebarMenu>
                <SidebarCollapse />
              </SidebarMenu>
            </SidebarFooter>
          </Sidebar>
          <SidebarInset className="min-w-0">
            <PageHeader
              title={title}
              actions={
                <Button size="sm">
                  <PlusIcon data-icon="inline-start" />
                  Add device
                </Button>
              }
            />
            <div className="p-4 md:p-(--page-gutter)">
              <Panel>
                <PanelHeader>
                  <PanelTitle>Boiler room</PanelTitle>
                </PanelHeader>
                <PanelContent>The top bar is the page header; the sidebar keeps navigation only.</PanelContent>
              </Panel>
            </div>
          </SidebarInset>
        </SidebarProvider>
      </PageHelpContext.Provider>
    </ShellBarContext.Provider>
  )
}

/** The Forge shell from 768 px. The older skins ignore `ShellBarContext`. */
export const Forge: StoryObj = { render: () => <Shell title="Devices" /> }
/** Mist, the light palette. */
export const Light: StoryObj = { globals: { theme: "light", palette: "mist" }, render: () => <Shell title="Devices" /> }
/** The search gives way first, so a long title keeps its room. */
export const LongTitle: StoryObj = {
  render: () => <Shell title="Chilled water plant, north building, basement 2: energy, flow and temperature readings" />,
}
