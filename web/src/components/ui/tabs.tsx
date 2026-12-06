import * as React from 'react'
import { Tabs as TabsPrimitive } from 'radix-ui'

import { cn } from '@/lib/utils'

// Tabs — styled wrapper of the radix-ui primitive, in the SAME pattern as
// DropdownMenu/Sheet/Tooltip (unified `radix-ui` package, no new dependency).
// It divides the detail of an entity into sub-pages without changing the URL
// ownership: the caller decides whether the selected tab lives in a search param
// (deep-linkable, the same rule as the series `ordering`) or in local state.
//
// Keyboard/ARIA come from the primitive: arrow keys move between triggers, the
// panel is `role="tabpanel"` and `aria-labelledby` points at its trigger. Nothing
// about the content is duplicated between panels — an unmounted panel renders
// nothing, which is what keeps the artwork query of a closed tab from firing.

function Tabs({
  className,
  ...props
}: React.ComponentProps<typeof TabsPrimitive.Root>) {
  return (
    <TabsPrimitive.Root
      data-slot="tabs"
      className={cn('flex flex-col gap-4', className)}
      {...props}
    />
  )
}

function TabsList({
  className,
  ...props
}: React.ComponentProps<typeof TabsPrimitive.List>) {
  return (
    <TabsPrimitive.List
      data-slot="tabs-list"
      className={cn(
        // Horizontal strip that scrolls instead of pushing the page sideways on a
        // 390 px screen (`overflow-x-auto` + `scrollbar-none`): the same fix as the
        // order selector of the series detail.
        'flex w-full items-center gap-1 overflow-x-auto border-b border-foreground/10 pb-0',
        className,
      )}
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
        'inline-flex shrink-0 items-center gap-1.5 whitespace-nowrap rounded-t-md border-b-2 border-transparent px-3 py-2 text-sm text-muted-foreground transition-colors',
        'hover:text-foreground',
        'data-[state=active]:border-primary data-[state=active]:font-medium data-[state=active]:text-foreground',
        'focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none',
        'disabled:pointer-events-none disabled:opacity-50',
        className,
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
      className={cn('flex flex-col gap-6 outline-none', className)}
      {...props}
    />
  )
}

export { Tabs, TabsList, TabsTrigger, TabsContent }
