import { useCallback, useRef, useState } from "react"
import type { StatBox } from "@iot-os/ui/lib/stat"

/** The size of the element the ref is on, known before it is first painted. */
export function useBox(): [(node: HTMLElement | null) => void, StatBox | null] {
  const [box, setBox] = useState<StatBox | null>(null)
  const observer = useRef<ResizeObserver | null>(null)
  const ref = useCallback((node: HTMLElement | null) => {
    observer.current?.disconnect()
    observer.current = null
    if (!node) return
    const read = () => {
      const next = { width: node.clientWidth, height: node.clientHeight }
      setBox((was) => (was?.width === next.width && was.height === next.height ? was : next))
    }
    read()
    observer.current = new ResizeObserver(read)
    observer.current.observe(node)
  }, [])
  return [ref, box]
}
