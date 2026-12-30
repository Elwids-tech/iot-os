/** The platform's features and preferences, changed in the admin app (spec 049, ADR-075). */

type Held<Key, Value> = {
  key: Key
  /** What is in effect. */
  value: Value
  /** Whether the value was saved in the admin app, or is the one the server was started with. */
  source: "saved" | "server"
  server_value: Value
  saved_value: Value | null
  /** 0 until it is first saved; sent back with a change. */
  revision: number
  updated_at: string | null
  updated_by: { user_id: number; name: string } | null
  /** Whether it may be turned on now. */
  available: boolean
  unavailable_reason: "no_signing_keys" | "no_provider_key" | "assistant_off" | "adapters_not_installed" | "no_analytics_key" | "no_privacy_notice" | null
  /** False while it is on without what it needs. */
  working: boolean
  /** What turning it off would stop. */
  effects: { connections?: number; applications?: number; overrides_in_force?: number }
}

/** A feature, on or off. */
export type PlatformSwitch = Held<"agents" | "partner_connections" | "sign_in_apps" | "assistant" | "assistant_help" | "building_writes" | "product_analytics", boolean>

/** Text, where empty is none, or the addresses agents may return to, where `*` alone is any. */
export type PlatformPreference =
  | Held<"platform_name" | "platform_url" | "map_style_url" | "product_analytics_key" | "product_analytics_region" | "privacy_notice_url", string>
  | Held<"agent_redirect_domains", string[]>

export type PlatformSetting = PlatformSwitch | PlatformPreference
