import * as React from "react"
import { cva, type VariantProps } from "class-variance-authority"
import { boxedTabs } from "@iot-os/ui/lib/boxed-tabs"
import { cn } from "@iot-os/ui/lib/utils"
import { Tabs as TabsPrimitive } from "radix-ui"

function Tabs({
  className,
  orientation = "horizontal",
  ...props
}: React.ComponentProps<typeof TabsPrimitive.Root>) {
  return (
    <TabsPrimitive.Root
      data-slot="tabs"
      orientation={orientation}
      data-orientation={orientation}
      className={cn(
        "group/tabs flex gap-2 data-[orientation=horizontal]:flex-col",
        className
      )}
      {...props}
    />
  )
}

const tabsListVariants = cva(
  "group/tabs-list inline-flex w-fit items-center justify-center rounded-lg p-[3px] text-muted-foreground group-data-[orientation=horizontal]/tabs:h-8 max-md:group-data-[orientation=horizontal]/tabs:h-auto group-data-[orientation=vertical]/tabs:h-fit group-data-[orientation=vertical]/tabs:flex-col",
  {
    variants: {
      variant: {
        // The same track as SegmentedControl, so a switch inside a panel and a filter look alike.
        default: "rounded-box bg-sunken p-0.5 shadow-[inset_0_0_0_1px_var(--border)]",
        // Page tabs: boxed on the canvas, above the content they switch.
        boxed: cn(boxedTabs, "group-data-[orientation=horizontal]/tabs:h-auto"),
      },
    },
    defaultVariants: {
      variant: "default",
    },
  }
)

function TabsList({
  className,
  variant = "default",
  ...props
}: React.ComponentProps<typeof TabsPrimitive.List> &
  VariantProps<typeof tabsListVariants>) {
  return (
    <TabsPrimitive.List
      data-slot="tabs-list"
      data-variant={variant}
      className={cn(tabsListVariants({ variant }), className)}
      {...props}
    />
  )
}

function TabsTrigger({
  className,
  ...props
}: React.ComponentProps<typeof TabsPrimitive.Trigger>) {
  return (
    <TabsPrimitive.Trigger
      data-slot="tabs-trigger"
      className={cn(
        "tap-target relative inline-flex h-[calc(100%-1px)] max-md:min-h-8 flex-1 items-center justify-center gap-1.5 rounded-md border border-transparent px-1.5 py-0.5 text-sm font-medium whitespace-nowrap text-muted-foreground transition-all group-data-[orientation=vertical]/tabs:w-full group-data-[orientation=vertical]/tabs:justify-start hover:text-foreground focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:outline-1 focus-visible:outline-ring disabled:pointer-events-none disabled:opacity-50 has-data-[icon=inline-end]:pr-1 has-data-[icon=inline-start]:pl-1 group-data-[variant=default]/tabs-list:data-[state=active]:shadow-sm [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4",
        // The selected tab carries the primary colour: filled in the default list, text on a tint in the boxed one.
        "group-data-[variant=default]/tabs-list:data-[state=active]:bg-primary group-data-[variant=default]/tabs-list:data-[state=active]:text-primary-foreground group-data-[variant=default]/tabs-list:data-[state=active]:hover:bg-primary/90 group-data-[variant=default]/tabs-list:data-[state=active]:hover:text-primary-foreground",
        // In the default list a tab has a segment's size: 28 px in a 32 px track.
        "group-data-[variant=default]/tabs-list:group-data-[orientation=horizontal]/tabs:h-7 group-data-[variant=default]/tabs-list:px-2 group-data-[variant=default]/tabs-list:text-[0.8rem]",
        "group-data-[variant=boxed]/tabs-list:h-7 max-md:group-data-[variant=boxed]/tabs-list:h-9 group-data-[variant=boxed]/tabs-list:flex-none group-data-[variant=boxed]/tabs-list:gap-2 group-data-[variant=boxed]/tabs-list:border-0 group-data-[variant=boxed]/tabs-list:px-2.5 group-data-[variant=boxed]/tabs-list:text-body group-data-[variant=boxed]/tabs-list:hover:bg-muted group-data-[variant=boxed]/tabs-list:focus-visible:ring-2 group-data-[variant=boxed]/tabs-list:focus-visible:ring-ring group-data-[variant=boxed]/tabs-list:focus-visible:ring-inset",
        "group-data-[variant=boxed]/tabs-list:data-[state=active]:bg-accent group-data-[variant=boxed]/tabs-list:data-[state=active]:text-accent-text",
        className
      )}
      {...props}
    />
  )
}

function TabsContent({
  className,
  ...props
}: React.ComponentProps<typeof TabsPrimitive.Content>) {
  return (
    <TabsPrimitive.Content
      data-slot="tabs-content"
      className={cn("flex-1 text-sm outline-none", className)}
      {...props}
    />
  )
}

export { Tabs, TabsList, TabsTrigger, TabsContent, tabsListVariants }
