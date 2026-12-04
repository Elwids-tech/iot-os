#!/bin/sh
set -eu
# jq encodes values as data, never executable shell/JavaScript interpolation.
# PLATFORM_NAME is the deployment's name for the platform, drawn as its wordmark on the
# sign-in pages; left empty, the key is absent and the apps use their built-in name.
jq -n --arg api "${PUBLIC_API_URL:-}" --arg portal "${PUBLIC_PORTAL_URL:-}" \
  --arg admin "${PUBLIC_ADMIN_URL:-}" --arg map "${PUBLIC_MAP_STYLE_URL:-}" \
  --arg environment "${DEPLOY_ENVIRONMENT:-local}" --arg platform "${PLATFORM_NAME:-}" \
  '{VITE_API_URL:$api,VITE_PORTAL_URL:$portal,VITE_ADMIN_URL:$admin,VITE_MAP_STYLE_URL:$map,environment:$environment}
   + (if $platform == "" then {} else {platform_name:$platform} end)' \
  | sed '1s/^/window.__IOT_CONFIG__ = /;$s/$/;/' > /usr/share/nginx/html/runtime-config.js
