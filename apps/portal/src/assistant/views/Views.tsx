import { lazy, Suspense } from "react"
import type { AssistantView } from "@iot-os/api-client"
import { ErrorBoundary } from "@iot-os/ui/components/error-boundary"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { cardsOf } from "./model"

// The dashboard panels come with it, which a conversation without a chart does not need.
const ViewCard = lazy(() => import("./ViewCard"))
const GroupsCard = lazy(() => import("./GroupsCard"))

/** The charts and tables of one reply (spec 045 US4). They read again, as the person who looks. */
export function Views({ views }: { views?: AssistantView[] }) {
  if (!views?.length) return null
  return (
    <div className="flex w-full min-w-0 flex-col gap-3">
      {cardsOf(views).map((card) => (
        <ErrorBoundary key={card.id}>
          <Suspense fallback={<Skeleton className="h-72 w-full" />}>
            {card.groups ? <GroupsCard view={card.groups} /> : <ViewCard card={card} />}
          </Suspense>
        </ErrorBoundary>
      ))}
    </div>
  )
}
