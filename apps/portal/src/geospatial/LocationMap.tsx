import { runtimeConfig } from "@iot-os/api-client"
import { cn } from "@iot-os/ui/lib/utils"
import { useEffect, useRef, useState } from "react"
import * as maplibregl from "maplibre-gl"
import type { GeoJSONSource, Map as MapLibreMap, Marker, MapMouseEvent } from "maplibre-gl"
import "maplibre-gl/dist/maplibre-gl.css"
import workerUrl from "maplibre-gl/dist/maplibre-gl-worker.mjs?worker&url"
import { markerColor, trailColors } from "./presentation"

// MapLibre 6 resolves its worker relative to its original module; Vite must bundle it explicitly.
maplibregl.setWorkerUrl(workerUrl)
import "./map.css"
import type { LocationMapDevice } from "@iot-os/api-client"
import { closeRing } from "./geometry"

const FALLBACK_STYLE: maplibregl.StyleSpecification = {
  version: 8,
  sources: { osm: { type: "raster", tiles: ["https://tile.openstreetmap.org/{z}/{x}/{y}.png"], tileSize: 256, attribution: "© OpenStreetMap contributors" } },
  layers: [{ id: "osm", type: "raster", source: "osm" }],
}
const EMPTY_VERTICES: number[][] = []

/**
 * Colours a page can give the map instead of its defaults, resolved (not var()), since
 * MapLibre paints the fence and trails itself. `dim` quietens the default street tiles
 * so the devices stand out; a configured map style is left as it is.
 */
export type LocationMapPalette = {
  marker: (device: LocationMapDevice) => string
  fence: string
  trails: string[]
  dim?: "light" | "dark"
}

/** Room the fit leaves at each edge, in pixels, for what the page lays over the map. */
export type LocationMapPadding = { top: number; right: number; bottom: number; left: number }
const DEFAULT_PADDING: LocationMapPadding = { top: 48, right: 48, bottom: 48, left: 48 }

export function LocationMap({ devices, polygon, selected, onSelect, showLabels = true, editable = false,
  vertices = EMPTY_VERTICES, selectedVertex = null, onVerticesChange, onSelectedVertex, onPick, palette,
  bare = false, onMap, onAttribution, padding = DEFAULT_PADDING, fenceLabel, className }: {
  devices: LocationMapDevice[]; polygon?: number[][][] | null; selected?: string | null; onSelect?: (device: string) => void
  showLabels?: boolean; editable?: boolean; vertices?: number[][]; selectedVertex?: number | null
  onVerticesChange?: (vertices: number[][]) => void; onSelectedVertex?: (index: number | null) => void
  /** Click-to-pick a coordinate, e.g. a simulated GPS fix. */
  onPick?: (point: { latitude: number; longitude: number }) => void
  palette?: LocationMapPalette
  /**
   * No zoom buttons or attribution on the map: the page draws its own controls with
   * `onMap` and must show the `onAttribution` text, which the map's sources require.
   */
  bare?: boolean
  onMap?: (map: MapLibreMap | null) => void
  onAttribution?: (text: string) => void
  padding?: LocationMapPadding
  /** The geofence's name, written inside its top-left corner. */
  fenceLabel?: string
  className?: string
}) {
  /** The map whose style has loaded: only that one can be drawn on. */
  const [ready, setReady] = useState<MapLibreMap | null>(null)
  const container = useRef<HTMLDivElement>(null)
  const map = useRef<MapLibreMap | null>(null)
  const markers = useRef<Marker[]>([])
  const vertexMarkers = useRef<Marker[]>([])
  const labelMarker = useRef<Marker | null>(null)
  const values = useRef({ vertices, onVerticesChange, onSelectedVertex, onPick, onMap, onAttribution })
  values.current = { vertices, onVerticesChange, onSelectedVertex, onPick, onMap, onAttribution }
  const picking = Boolean(onPick)
  const fitted = useRef<string | null>(null)
  /** The person moved the view since the last fit; `framing` marks the map's own moves. */
  const moved = useRef(false)
  const framing = useRef(false)

  useEffect(() => {
    if (!container.current) return
    const instance = new maplibregl.Map({ container: container.current, style: runtimeConfig("VITE_MAP_STYLE_URL", import.meta.env.VITE_MAP_STYLE_URL) || FALLBACK_STYLE,
      center: [-114, 51], zoom: 12, attributionControl: bare ? false : {} })
    // Not "load": that waits for every tile, and with a slow tile server the fence would too.
    instance.once("style.load", () => {
      setReady(instance)
      if (!bare) return
      // The page shows the sources' attribution itself, as plain text.
      const text = Object.values(instance.getStyle().sources)
        .map((source) => ("attribution" in source ? source.attribution : undefined))
        .filter((value): value is string => Boolean(value))
        .map((html) => new DOMParser().parseFromString(html, "text/html").body.textContent?.trim() ?? "")
      values.current.onAttribution?.([...new Set(text)].filter(Boolean).join(" · "))
    })
    if (!bare) instance.addControl(new maplibregl.NavigationControl(), "top-right")
    moved.current = false
    // A drag, the wheel, the arrow keys, turning or tilting: each carries the event that asked for it.
    instance.on("movestart", (event) => { if (event.originalEvent) moved.current = true })
    // The page's own zoom buttons carry none.
    instance.on("zoomstart", () => { if (!framing.current) moved.current = true })
    const observer = new ResizeObserver(() => instance.resize())
    observer.observe(container.current)
    instance.on("contextmenu", (event: MapMouseEvent) => {
      if (!editable || !values.current.onVerticesChange) return
      event.preventDefault()
      // The person placed this point where they are looking: the view stays.
      fitted.current = "editor"
      values.current.onVerticesChange([...values.current.vertices, [event.lngLat.lng, event.lngLat.lat]])
      values.current.onSelectedVertex?.(values.current.vertices.length)
    })
    fitted.current = null
    if (picking) {
      instance.getCanvas().style.cursor = "crosshair"
      instance.on("click", (event: MapMouseEvent) => values.current.onPick?.({ latitude: event.lngLat.lat, longitude: event.lngLat.lng }))
    }
    map.current = instance
    values.current.onMap?.(instance)
    return () => { setReady(null); values.current.onMap?.(null); observer.disconnect(); markers.current.forEach((marker) => marker.remove()); vertexMarkers.current.forEach((marker) => marker.remove()); labelMarker.current?.remove(); labelMarker.current = null; instance.remove(); map.current = null }
  }, [editable, picking, bare])

  useEffect(() => {
    const instance = map.current
    // A map made anew comes before the state says that the last one is gone.
    if (!instance || ready !== instance) return
    const render = () => {
      const ring = editable ? closeRing(vertices) : polygon?.[0] ?? []
      setSource(instance, "geofence", { type: "Feature", properties: {}, geometry: { type: "Polygon", coordinates: ring.length >= 4 ? [ring] : [] } })
      if (!instance.getLayer("geofence-fill")) {
        instance.addLayer({ id: "geofence-fill", type: "fill", source: "geofence", paint: { "fill-color": "#16a34a", "fill-opacity": 0.2 } })
        instance.addLayer({ id: "geofence-outline", type: "line", source: "geofence", paint: { "line-color": "#052e16", "line-width": 6 } })
        instance.addLayer({ id: "geofence-line", type: "line", source: "geofence", paint: { "line-color": "#16a34a", "line-width": 3 } })
      }
      const fence = palette?.fence ?? "#16a34a"
      instance.setPaintProperty("geofence-fill", "fill-color", fence)
      instance.setPaintProperty("geofence-fill", "fill-opacity", palette ? 0.12 : 0.2)
      instance.setPaintProperty("geofence-outline", "line-color", palette ? "rgba(0, 0, 0, 0.35)" : "#052e16")
      instance.setPaintProperty("geofence-outline", "line-width", palette ? 4 : 6)
      instance.setPaintProperty("geofence-line", "line-color", fence)
      instance.setPaintProperty("geofence-line", "line-width", palette ? 2 : 3)
      if (instance.getLayer("osm")) {
        instance.setPaintProperty("osm", "raster-saturation", palette?.dim ? -0.75 : 0)
        instance.setPaintProperty("osm", "raster-brightness-max", palette?.dim === "dark" ? 0.5 : 1)
        instance.setPaintProperty("osm", "raster-contrast", palette?.dim === "dark" ? -0.15 : 0)
      }
      const trailPalette = palette?.trails ?? trailColors
      setSource(instance, "trails", { type: "FeatureCollection", features: devices.flatMap((device, index) => device.trail.segments
        .filter((segment) => segment.length > 1).map((segment) => ({ type: "Feature", properties: { color: trailPalette[index % trailPalette.length] },
          geometry: { type: "LineString", coordinates: segment.map((point) => [point.point.longitude, point.point.latitude]) } }))) })
      if (!instance.getLayer("trails")) instance.addLayer({ id: "trails", type: "line", source: "trails", paint: { "line-color": ["get", "color"], "line-width": 2, "line-opacity": 0.85, "line-dasharray": [3, 2] } })

      markers.current.forEach((marker) => marker.remove())
      markers.current = devices.flatMap((device) => {
        const point = device.latest?.point
        if (!point) return []
        const button = document.createElement("button")
        button.type = "button"; button.className = "location-map-marker"
        button.style.setProperty("--marker-color", palette?.marker(device) ?? markerColor(device))
        button.dataset.selected = String(selected === device.device_uuid)
        button.setAttribute("aria-label", `${device.device_name}: ${device.condition}`)
        if (showLabels) button.dataset.label = device.device_name
        button.addEventListener("click", () => onSelect?.(device.device_uuid))
        return [new maplibregl.Marker({ element: button }).setLngLat([point.longitude, point.latitude]).addTo(instance)]
      })

      labelMarker.current?.remove()
      labelMarker.current = null
      if (fenceLabel && ring.length >= 4) {
        const label = document.createElement("span")
        label.className = "location-map-fence-label"
        label.textContent = fenceLabel
        label.style.color = fence
        const west = Math.min(...ring.map((point) => point[0])), north = Math.max(...ring.map((point) => point[1]))
        labelMarker.current = new maplibregl.Marker({ element: label, anchor: "top-left", offset: [8, 6] }).setLngLat([west, north]).addTo(instance)
      }

      vertexMarkers.current.forEach((marker) => marker.remove())
      vertexMarkers.current = editable ? vertices.map((vertex, index) => {
        const button = document.createElement("button")
        button.type = "button"; button.className = "geofence-vertex"; button.dataset.selected = String(selectedVertex === index)
        button.setAttribute("aria-label", `Geofence point ${index + 1}`)
        button.addEventListener("click", (event) => { event.stopPropagation(); onSelectedVertex?.(index) })
        button.addEventListener("contextmenu", (event) => { event.preventDefault(); event.stopPropagation(); onVerticesChange?.(vertices.filter((_, current) => current !== index)); onSelectedVertex?.(null) })
        const marker = new maplibregl.Marker({ element: button, draggable: true }).setLngLat(vertex as [number, number]).addTo(instance)
        marker.on("dragend", () => { const next = vertices.map((point) => [...point]); const location = marker.getLngLat(); next[index] = [location.lng, location.lat]; onVerticesChange?.(next) })
        return marker
      }) : []

      const bounds = new maplibregl.LngLatBounds()
      ring.forEach((point) => bounds.extend(point as [number, number]))
      devices.forEach((device) => device.latest?.point && bounds.extend([device.latest.point.longitude, device.latest.point.latitude]))
      devices.forEach((device) => device.trail.segments.forEach((segment) => segment.forEach(({ point }) => bounds.extend([point.longitude, point.latitude]))))
      // A picker keeps the user's zoom after the first fit; it only pans to an off-screen pick.
      // An editor fits once, when the fence first appears; refitting would undo the person's pan and zoom.
      // A map to look at follows its devices until the person moves it; then only another fence or other devices do.
      const fitKey = editable ? "editor" : JSON.stringify(picking ? ring : [ring, devices.map((device) => device.device_uuid)])
      if (picking && fitted.current === fitKey) {
        const point = devices[0]?.latest?.point
        if (point && !instance.getBounds().contains([point.longitude, point.latitude])) instance.easeTo({ center: [point.longitude, point.latitude], duration: 200 })
      } else if (!(editable && fitted.current) && !(moved.current && fitted.current === fitKey) && !bounds.isEmpty()) {
        fitted.current = fitKey
        moved.current = false
        // Padding larger than a small map can't fit; scale it down to leave the map a third.
        const { clientWidth: width, clientHeight: height } = instance.getContainer()
        const across = Math.min(1, (width * 2) / 3 / Math.max(1, padding.left + padding.right))
        const down = Math.min(1, (height * 2) / 3 / Math.max(1, padding.top + padding.bottom))
        framing.current = true
        instance.fitBounds(bounds, { padding: { top: padding.top * down, bottom: padding.bottom * down,
          left: padding.left * across, right: padding.right * across }, maxZoom: 16, duration: 0 })
        framing.current = false
      }
    }
    render()
  }, [ready, devices, polygon, selected, showLabels, editable, vertices, selectedVertex, onSelect, onSelectedVertex, onVerticesChange, picking, palette, fenceLabel, padding.top, padding.right, padding.bottom, padding.left])

  return <div ref={container} className={cn("h-full min-h-0 w-full overflow-hidden rounded-box border", className)} aria-label={editable ? "Geofence editor map" : picking ? "Location picker map" : "GPS location map"} />
}

function setSource(map: MapLibreMap, id: string, data: object) {
  const source = map.getSource(id) as GeoJSONSource | undefined
  if (source) source.setData(data as never); else map.addSource(id, { type: "geojson", data: data as never })
}
