/** A reading's newest value, how far to trust it, and when it was measured and received (spec 056). */
export type ReadingNow = {
  /** Null when the source reported no valid value, and for a value of several parts. */
  value: number | string | boolean | null;
  /** `inactive`: the device is not set up or is deactivated, and this is what it last said. */
  quality: "good" | "stale" | "uncertain" | "invalid" | "inactive";
  /** Its source doubted the value, also once it is stale. */
  uncertain: boolean;
  /** Its source reported that it has no valid value. */
  source_bad: boolean;
  observed_at: string | null;
  received_at: string | null;
};
/** `readings_available` false: readings could not be read now, which does not mean never reported. */
export type ReadingsPage<T> = { data: T[]; meta: { readings_available: boolean } };
