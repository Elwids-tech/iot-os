#!/usr/bin/env python3
"""Stands in for PostHog while product analytics is worked on (spec 055).

Prints every activity the API sends, one a line, and answers as PostHog does. Point the API
at it with IOT_PRODUCT_ANALYTICS_HOST=http://host.docker.internal:8900 (see .env.example).

  python3 tooling/analytics/receiver.py              print and accept
  python3 tooling/analytics/receiver.py --silent     take each request and never answer it
  python3 tooling/analytics/receiver.py --status 401 refuse each request
"""

import argparse
import json
import sys
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PATH = "/i/v1/analytics/events"
# What the platform adds to every activity; the rest are the activity's own details.
COMMON = ("organization", "module", "can_manage", "device", "installed", "app_version", "$geoip_disable")


def line(event: dict) -> str:
    properties = event.get("properties", {})
    details = {name: value for name, value in properties.items() if name not in COMMON}
    common = {name: properties.get(name) for name in COMMON}
    return " ".join([event.get("timestamp", "?"), event.get("distinct_id", "?"), event.get("event", "?"),
                     json.dumps(details, sort_keys=True), json.dumps(common), "session", str(event.get("session_id"))])


class Receiver(BaseHTTPRequestHandler):
    silent = False
    status = 200

    def do_POST(self) -> None:
        body = self.rfile.read(int(self.headers.get("Content-Length", 0)))
        if self.path != PATH or not self.headers.get("Authorization", "").startswith("Bearer phc_"):
            print(f"refused: {self.path}, or no project key", flush=True)
            self.answer(401, {"error": "invalid_api_key"})
            return
        try:
            batch = json.loads(body)["batch"]
        except (ValueError, KeyError, TypeError):
            print("refused: not a batch", flush=True)
            self.answer(400, {"error": "invalid_payload"})
            return
        for event in batch:
            print(line(event), flush=True)
        if self.silent:
            threading.Event().wait()
        self.answer(self.status, {"status": 1} if self.status == 200 else {"error": "refused"})

    def answer(self, status: int, body: dict) -> None:
        content = json.dumps(body).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(content)))
        self.end_headers()
        self.wfile.write(content)

    def log_message(self, *_: object) -> None:
        pass


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--host", default="127.0.0.1")
    parser.add_argument("--port", type=int, default=8900)
    parser.add_argument("--silent", action="store_true", help="never answer")
    parser.add_argument("--status", type=int, default=200, help="answer every batch with this status")
    options = parser.parse_args()
    Receiver.silent, Receiver.status = options.silent, options.status
    server = ThreadingHTTPServer((options.host, options.port), Receiver)
    server.daemon_threads = True
    print(f"listening on http://{options.host}:{options.port}{PATH}", file=sys.stderr, flush=True)
    try:
        server.serve_forever()
    except KeyboardInterrupt:
        pass


if __name__ == "__main__":
    main()
