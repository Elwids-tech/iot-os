/** The platform's features, turned on or off in the admin app (spec 049, ADR-075). */

export type PlatformSettingKey = "agents" | "partner_connections" | "sign_in_apps" | "assistant" | "assistant_help" | "building_writes"

export type PlatformSetting = {
  key: PlatformSettingKey
  /** What is in effect. */
  value: boolean
  /** Whether the value was saved in the admin app, or is the one the server was started with. */
  source: "saved" | "server"
  server_value: boolean
  saved_value: boolean | null
  /** 0 until it is first saved; sent back with a change. */
  revision: number
  updated_at: string | null
  updated_by: { user_id: number; name: string } | null
  /** Whether it may be turned on now. */
  available: boolean
  unavailable_reason: "no_signing_keys" | "no_provider_key" | "assistant_off" | "adapters_not_installed" | null
  /** False while it is on without what it needs. */
  working: boolean
  /** What turning it off would stop. */
  effects: { connections?: number; applications?: number; overrides_in_force?: number }
}
