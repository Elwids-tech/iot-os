import type { ComponentProps } from "react"
import { Link } from "react-router-dom"
import { useAssistantActions } from "../session"

/** A link to where the person does something: the conversation stays beside that page where there is room. */
export function WorkLink({ onClick, ...props }: ComponentProps<typeof Link>) {
  const { leave } = useAssistantActions()
  return (
    <Link
      {...props}
      onClick={(event) => {
        onClick?.(event)
        // A new tab or window leaves this one as it is.
        if (!event.defaultPrevented && !event.metaKey && !event.ctrlKey && !event.shiftKey) leave()
      }}
    />
  )
}
