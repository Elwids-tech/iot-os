export { EChart, type ChartEvents } from "./EChart"
export type { ChartOption } from "./core"
export { escapeHtml, parseRgb, useChartTheme, withAlpha, type ChartTheme } from "./theme"
export { axisStyle, tooltipStyle } from "./styles"
export {
  timeSeriesOption,
  mergeAreas,
  type TimeArea,
  type LimitLine,
  type TimeLine,
  type TimeMarker,
  type TimePoint,
  type TimeSeriesInput,
  type ValueBand,
  type ValueLine,
} from "./timeSeries"
export { timelineOption, type TimelineInput, type TimeSegment } from "./timeline"
export { GAUGE_ASPECT, gaugeAspect, gaugeCentre, gaugeEndInset, gaugeLimitAnchor, gaugeOption, gaugeThickness, type GaugeInput } from "./gauge"
export {
  OTHERS_COLOR,
  SHARE_COLORS,
  inkOn,
  reportBarsOption,
  reportLinesOption,
  reportSharesOption,
  type ReportAxis,
  type ReportBarsInput,
  type ReportLinePoint,
  type ReportLinesInput,
  type ReportRule,
  type ReportSharesInput,
} from "./report"
