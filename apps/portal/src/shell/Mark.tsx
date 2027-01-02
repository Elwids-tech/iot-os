import { cn } from "@iot-os/ui/lib/utils"

/** Square initials used for the organization and the signed-in user. */
export function Mark({ text, className }: { text: string; className?: string }) {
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

export const initials = (name: string, count = 2) => {
  const words = name.trim().split(/\s+/)
  return (count === 1 || words.length === 1
    ? words[0].slice(0, 1)
    : words[0].slice(0, 1) + words[words.length - 1].slice(0, 1)
  ).toUpperCase()
}
