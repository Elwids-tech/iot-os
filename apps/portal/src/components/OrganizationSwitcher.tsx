import { cloneElement, useState, type ReactElement, type ReactNode } from "react"
import { Building2Icon, ChevronsUpDownIcon } from "lucide-react"
import type { Organization } from "@iot-os/api-client"
import {
  Command,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
} from "@iot-os/ui/components/command"
import { Popover, PopoverContent, PopoverTrigger } from "@iot-os/ui/components/popover"
import { SidebarMenu, SidebarMenuButton, SidebarMenuItem } from "@iot-os/ui/components/sidebar"

/**
 * Moves between organizations. Only shown when there is somewhere to go: the person
 * belongs to more than one organization, or is a super administrator (who reaches
 * every one), so the sidebar header is left to the organization's logo.
 */
export function OrganizationSwitcher({
  organizations,
  current,
  icon,
  trigger,
  onChoose,
}: {
  organizations: Organization[]
  current?: Organization
  /** In place of the building icon, such as the organization's mark. */
  icon?: ReactNode
  /** The button that opens the list, in place of the sidebar's: the phone's menu has its own. */
  trigger?: ReactElement<{ "aria-label"?: string; "aria-haspopup"?: "dialog" }>
  onChoose: (uuid: string) => void
}) {
  const [open, setOpen] = useState(false)
  const label = current?.name ?? "Choose organization"
  const name = current ? `Organization: ${current.name}` : "Choose organization"
  const switcher = (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
          {trigger ? cloneElement(trigger, { "aria-label": name, "aria-haspopup": "dialog" }) : (
          <SidebarMenuButton
            tooltip={current ? `Switch organization (${current.name})` : "Choose organization"}
            aria-label={name}
            aria-expanded={open}
            aria-haspopup="dialog"
            className="font-medium"
          >
            {icon ?? <Building2Icon className="text-muted-foreground" />}
            <span className="truncate group-data-[collapsible=icon]:sr-only">{label}</span>
            <ChevronsUpDownIcon className="ml-auto text-muted-foreground group-data-[collapsible=icon]:hidden" />
          </SidebarMenuButton>
          )}
      </PopoverTrigger>
      <PopoverContent align="start" side="bottom" className="w-64 max-w-[calc(100vw-2rem)] p-0" aria-label="Organizations">
        <Command defaultValue={current?.uuid}>
          {organizations.length > 5 && (
            <CommandInput aria-label="Search organizations" placeholder="Search organizations…" />
          )}
          <CommandList aria-label="Organizations">
            <CommandEmpty>No organizations match.</CommandEmpty>
            <CommandGroup>
              {organizations.map((item) => (
                <CommandItem
                  key={item.uuid}
                  value={item.uuid}
                  keywords={[item.name]}
                  data-checked={item.uuid === current?.uuid}
                  onSelect={() => {
                    setOpen(false)
                    if (item.uuid !== current?.uuid) onChoose(item.uuid)
                  }}
                >
                  <span className="min-w-0 truncate">{item.name}</span>
                </CommandItem>
              ))}
            </CommandGroup>
          </CommandList>
        </Command>
      </PopoverContent>
    </Popover>
  )
  if (trigger) return switcher
  return (
    <SidebarMenu>
      <SidebarMenuItem>{switcher}</SidebarMenuItem>
    </SidebarMenu>
  )
}
