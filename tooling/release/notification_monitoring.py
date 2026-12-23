"""Alertmanager routing into the durable, preference-aware notification center."""

# Alerts that mean the notification center cannot take alerts: it runs in the API,
# which needs the database host. These also go straight to the operator by SMTP,
# or they would be lost exactly when they matter. Everything else goes only through
# the center, which keeps the operator's email preferences and sends no repeats.
DIRECT = [
    ['alertname="MonitoringNotificationsFailed"'],
    ['alertname="ScrapeFailed"', 'job="api"'],
    ['alertname="ScrapeFailed"', 'role="database"'],
    ['alertname="ProbeFailed"', 'instance=~"http://api-web/health/ready|https://api[.].+/up"'],
]


def smtp(environment):
    return {
        "smtp_smarthost": "smtp-relay.brevo.com:587",
        "smtp_from": environment.get("ALERT_FROM_ADDRESS") or environment["MAIL_FROM_ADDRESS"],
        "smtp_auth_username": environment.get("ALERT_SMTP_USERNAME") or environment["MAIL_USERNAME"],
        "smtp_auth_password": environment.get("ALERT_SMTP_PASSWORD") or environment["MAIL_PASSWORD"],
        "smtp_require_tls": True,
    }


def alertmanager_config(environment):
    token = environment.get("NOTIFICATION_INGEST_TOKEN")
    routes = [{"matchers": ['severity="critical"'], "receiver": "operator", "repeat_interval": "30m"}]
    if token:
        if len(token) < 32 or any(char.isspace() for char in token):
            raise ValueError("NOTIFICATION_INGEST_TOKEN must be at least 32 characters without whitespace")
        receivers = [{
            "name": "operator",
            "webhook_configs": [{
                "url": "http://api-web/api/internal/notifications/alertmanager",
                "send_resolved": True,
                "http_config": {"authorization": {"type": "Bearer", "credentials": token}},
            }],
        }]
        global_config = {}
        if environment.get("ALERT_EMAIL"):
            receivers.append({"name": "operator-direct", "email_configs": [{"to": environment["ALERT_EMAIL"], "send_resolved": True}]})
            global_config = smtp(environment)
            # continue: the same alert still reaches the notification center when it is up.
            routes = [{"matchers": matchers, "receiver": "operator-direct", "repeat_interval": "30m", "continue": True} for matchers in DIRECT] + routes
    else:
        # Preserve existing releases until their notification-center migration is installed.
        receivers = [{"name": "operator", "email_configs": [{"to": environment["ALERT_EMAIL"], "send_resolved": True}]}]
        global_config = smtp(environment)
    return {
        "global": global_config,
        "route": {"receiver": "operator", "group_by": ["alertname", "service"], "group_wait": "30s", "group_interval": "30s", "repeat_interval": "4h", "routes": routes},
        "receivers": receivers,
    }
