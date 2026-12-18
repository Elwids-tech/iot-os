#!/usr/bin/env python3
"""Serve a cellular power-monitor vendor's stream history API, in BeWhere's record shape.

A fleet of refrigeration units (walk-in coolers and freezers, reach-in refrigerators,
display cases), each watched by a cellular power monitor with a door contact on sensor
input 1 and a temperature probe in the cabinet. The records follow the shape of BeWhere's
`GET /accounts/<account>/streams/history` (a public product used here as an example):
epoch-millisecond times, power on `aux1`, supply millivolts on `aux3`, sensor input 1 on
`aux5` and the probe in `aux1_json`. Event names and `tidEvent` numbers of the event
records are approximations.

Monitors take a reading every --reading-every seconds and also report door and power
changes as events; uploads go out every --upload-every seconds. Clients page by receipt
time: `start` (exclusive) and `end` (inclusive) in epoch milliseconds, `limit` up to 1000.
`maxDate` is the receipt time of the last record when the page is full, otherwise the end
of the window asked for, so a poller following it never skips or repeats a record.

The data is a pure function of the clock, --seed and the events set below, so a restarted
simulator serves the same records (events set through /_events are kept in memory only).

Controls, answered only to loopback clients (inside the container), no key needed:
  GET  /_health
  GET  /_devices                 every unit: id, kind, site, probe set point
  POST /_events {"device": "<id>", "power": "off|on"} or {"device": "<id>", "door": "open|closed"}
  POST /_control {"fault": "none|429|500|401|slow", "count": 3, "retry_after": 5}
Standard library only; no platform code is used here.
"""
import argparse
import hmac
import ipaddress
import json
import math
import re
import signal
import threading
import time
from dataclasses import dataclass, field
from functools import lru_cache
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlsplit

from vendor_tracker_api import Reply, format_time, handle_control, parse_time, unit

MAX_LIMIT = 1000
MAX_UNITS = 1000  # receipt milliseconds carry the unit's index, which keeps them unique
NETWORK_SECONDS = 20  # a record is uploaded at the first upload after it is this old
DOOR_SLOT = 900
OUTAGE_CHANCE = 0.04  # chance per unit per day of a power cut
FAULT_CHANCE = 0.03  # chance per unit per day of a weak compressor from 06:00
HISTORY_PATH = re.compile(r'^/accounts/([^/]+)/streams/history/?$')


@dataclass(frozen=True)
class Kind:
    key: str
    label: str
    weight: float
    set_point: float
    cycle: float  # compressor swing, peak to peak, °C
    defrost: float  # rise at the end of a defrost, °C (0: no defrost)
    door_per_hour: float  # openings per hour in opening hours
    door_rise: float  # °C per minute the door stays open
    warm_hours: float  # time constant of warming with the power off


KINDS = (
    Kind('walk_in_cooler', 'Walk-in cooler', 0.3, 3.0, 1.2, 6.0, 2.0, 1.1, 5.0),
    Kind('walk_in_freezer', 'Walk-in freezer', 0.2, -20.0, 1.6, 12.0, 1.0, 2.2, 7.0),
    Kind('reach_in_refrigerator', 'Reach-in refrigerator', 0.3, 4.0, 1.0, 0.0, 4.0, 1.4, 3.0),
    Kind('display_case', 'Display case', 0.2, 2.0, 1.4, 5.0, 0.0, 0.0, 2.5),
)
SITE_UNITS = 4  # units per site, on average


@dataclass(frozen=True)
class Fleet:
    seed: int = 11
    units: int = 100
    reading_every: int = 900
    upload_every: int = 120
    days: float = 3.0
    latitude: float = 51.04
    longitude: float = -114.07
    radius_km: float = 25.0

    def __post_init__(self):
        if not 1 <= self.units <= MAX_UNITS:
            raise ValueError(f'--units must be from 1 to {MAX_UNITS}')
        if self.reading_every < 60:
            raise ValueError('--reading-every must be at least 60 seconds')
        if not 10 <= self.upload_every <= 600:
            raise ValueError('--upload-every must be from 10 to 600 seconds')
        if not math.isfinite(self.days) or self.days <= 0:
            raise ValueError('--days must be positive')
        if not (-90 <= self.latitude <= 90 and -180 <= self.longitude <= 180 and self.radius_km >= 0):
            raise ValueError('--area must be a latitude, a longitude and a radius in km')

    def device_id(self, index: int) -> str:
        return f'{990000000000000 + index + 1}'

    def index_of(self, device_id: str) -> int | None:
        if not re.fullmatch(r'\d{15}', device_id):
            return None
        index = int(device_id) - 990000000000001
        return index if 0 <= index < self.units else None

    def kind(self, index: int) -> Kind:
        roll, total = unit(self.seed, 'kind', index), 0.0
        for kind in KINDS:
            total += kind.weight
            if roll < total:
                return kind
        return KINDS[-1]

    def site(self, index: int) -> int:
        return index // SITE_UNITS + 1

    def position(self, index: int) -> tuple[float, float]:
        site = self.site(index)
        distance = self.radius_km * math.sqrt(unit(self.seed, 'site-distance', site))
        bearing = math.tau * unit(self.seed, 'site-bearing', site)
        lat = self.latitude + distance / 111.32 * math.cos(bearing)
        lon = self.longitude + distance / (111.32 * math.cos(math.radians(self.latitude))) * math.sin(bearing)
        return round(lat, 6), round(lon, 6)

    def utc_offset(self) -> float:
        return self.longitude / 15 * 3600

    def local_hour(self, seconds: float) -> float:
        return ((seconds + self.utc_offset()) / 3600) % 24

    def reading_phase(self, index: int) -> int:
        return int(unit(self.seed, 'reading-phase', index) * self.reading_every)

    def upload_phase(self, index: int) -> int:
        return int(unit(self.seed, 'upload-phase', index) * self.upload_every)

    def probe_id(self, index: int) -> str:
        return f'{int(unit(self.seed, "probe", index) * 2**56):014x}28'


@dataclass
class Overrides:
    """Power cuts and door openings asked for through /_events, per unit index."""
    power: dict = field(default_factory=dict)  # index -> [[start_s, end_s or None], ...]
    door: dict = field(default_factory=dict)
    lock: threading.Lock = field(default_factory=threading.Lock)

    def windows(self, table: dict, index: int) -> tuple:
        with self.lock:
            return tuple((start, end) for start, end in table.get(index, ()))

    def set(self, table: dict, index: int, on: bool, now_s: int) -> bool:
        """Open or close a window at now_s; False when it is already in that state."""
        with self.lock:
            windows = table.setdefault(index, [])
            open_now = bool(windows) and windows[-1][1] is None
            if on == open_now:
                return False
            if on:
                windows.append([now_s, None])
            else:
                windows[-1][1] = now_s
            return True


# ---- the model: pure functions of (fleet, unit, time) plus overrides -------------------------------


@lru_cache(maxsize=1 << 16)
def natural_outage(fleet: Fleet, index: int, day: int) -> tuple[int, int] | None:
    if unit(fleet.seed, 'outage', index, day) >= OUTAGE_CHANCE:
        return None
    start = day * 86400 + int(unit(fleet.seed, 'outage-at', index, day) * 86400)
    return start, start + 1200 + int(unit(fleet.seed, 'outage-length', index, day) * 10800)


def outages(fleet: Fleet, index: int, start_s: int, end_s: int, overrides: Overrides) -> list[tuple[int, int | None]]:
    """Power cuts that overlap [start_s, end_s], natural and asked for, oldest first."""
    found = []
    for day in range(start_s // 86400 - 1, end_s // 86400 + 1):
        window = natural_outage(fleet, index, day)
        if window and window[0] <= end_s and window[1] >= start_s:
            found.append(window)
    for start, end in overrides.windows(overrides.power, index):
        if start <= end_s and (end is None or end >= start_s):
            found.append((start, end))
    return sorted(found, key=lambda window: window[0])


def power_at(fleet: Fleet, index: int, seconds: int, overrides: Overrides) -> tuple[bool, float, float]:
    """(powered, seconds since the latest cut started, seconds since power came back)."""
    windows = outages(fleet, index, seconds - 6 * 3600, seconds, overrides)
    latest = None
    for start, end in windows:
        if start <= seconds:
            if end is None or seconds < end:
                return False, seconds - start, 0.0
            latest = (start, end)
    if latest:
        return True, latest[1] - latest[0], seconds - latest[1]
    return True, 0.0, math.inf


def door_openings(fleet: Fleet, index: int, slot: int, overrides: Overrides) -> list[tuple[int, int | None]]:
    """Door openings that start in this slot of DOOR_SLOT seconds."""
    kind = fleet.kind(index)
    begin = slot * DOOR_SLOT
    found = []
    hour = fleet.local_hour(begin)
    rate = kind.door_per_hour * (1.0 if 7 <= hour < 22 else 0.08)
    if unit(fleet.seed, 'door', index, slot) < rate * DOOR_SLOT / 3600:
        opened = begin + int(unit(fleet.seed, 'door-at', index, slot) * (DOOR_SLOT - 300))
        found.append((opened, opened + 15 + int(unit(fleet.seed, 'door-for', index, slot) * 165)))
    for start, end in overrides.windows(overrides.door, index):
        if begin <= start < begin + DOOR_SLOT:
            found.append((start, end))
    return found


def door_at(fleet: Fleet, index: int, seconds: int, overrides: Overrides) -> tuple[bool, float]:
    """(open now, °C the door openings of the last hour still add to the probe)."""
    kind = fleet.kind(index)
    is_open, rise = False, 0.0
    slot = seconds // DOOR_SLOT
    for earlier in range(slot - 4, slot + 1):
        for start, end in door_openings(fleet, index, earlier, overrides):
            if start > seconds:
                continue
            if end is None or seconds < end:
                is_open = True
                rise += kind.door_rise * min(30.0, (seconds - start) / 60)
            else:
                rise += kind.door_rise * min(30.0, (end - start) / 60) * math.exp(-(seconds - end) / 600)
    # A long-open door (asked for) may have started before the slots above.
    for start, end in overrides.windows(overrides.door, index):
        if start < (slot - 4) * DOOR_SLOT and start <= seconds and (end is None or seconds < end):
            is_open = True
            rise += kind.door_rise * min(30.0, (seconds - start) / 60)
    return is_open, rise


def ambient(fleet: Fleet, index: int, seconds: int) -> float:
    hour = fleet.local_hour(seconds)
    daily = math.sin(math.tau * (hour - 9) / 24)
    return 21.5 + 2.5 * daily + 2 * (unit(fleet.seed, 'room', fleet.site(index)) - 0.5) \
        + (unit(fleet.seed, 'room-noise', index, seconds // 60) - 0.5) * 0.4


def defrost_rise(fleet: Fleet, index: int, seconds: int) -> float:
    kind = fleet.kind(index)
    if not kind.defrost:
        return 0.0
    every, length = 6 * 3600, 25 * 60
    since = (seconds + fleet.utc_offset() - 2 * 3600 - unit(fleet.seed, 'defrost', index) * 1800) % every
    if since < length:
        return kind.defrost * since / length
    if since < length + 1200:
        return kind.defrost * (1 - (since - length) / 1200)
    return 0.0


def fault_rise(fleet: Fleet, index: int, seconds: int) -> float:
    local = seconds + fleet.utc_offset()
    day = int(local // 86400)
    if unit(fleet.seed, 'fault', index, day) >= FAULT_CHANCE:
        return 0.0
    hours = (local % 86400) / 3600 - 6
    return 0.0 if hours <= 0 else min(8.0, 0.7 * hours)


def probe_at(fleet: Fleet, index: int, seconds: int, overrides: Overrides) -> float:
    kind = fleet.kind(index)
    period = 1800 + int(unit(fleet.seed, 'cycle', index) * 1200)
    phase = ((seconds + unit(fleet.seed, 'cycle-phase', index) * period) % period) / period
    swing = kind.cycle * (abs(2 * phase - 1) - 0.5)
    noise = (unit(fleet.seed, 'probe-noise', index, seconds // 30) - 0.5) * 0.2
    value = kind.set_point + swing + noise + defrost_rise(fleet, index, seconds) + fault_rise(fleet, index, seconds)
    value += door_at(fleet, index, seconds, overrides)[1]
    powered, off_for, back_for = power_at(fleet, index, seconds, overrides)
    room = ambient(fleet, index, seconds)
    warming = 1 - math.exp(-off_for / (kind.warm_hours * 3600))
    if not powered:
        value += (room - value) * warming
    elif back_for < math.inf:
        value += (room - kind.set_point) * warming * math.exp(-back_for / 1800)
    return round(value, 2)


def supply_mv(fleet: Fleet, index: int, seconds: int, powered: bool) -> int:
    if not powered:
        return 0
    return 12000 + int(unit(fleet.seed, 'supply', index) * 300) + int(unit(fleet.seed, 'supply-noise', index, seconds // 60) * 120)


def battery_volts(fleet: Fleet, index: int, seconds: int, overrides: Overrides) -> float:
    powered, off_for, _ = power_at(fleet, index, seconds, overrides)
    full = 4.15 + unit(fleet.seed, 'battery', index) * 0.05
    return round(full - (0 if powered else min(0.6, off_for / 3600 * 0.02)), 2)


def update_record(fleet: Fleet, index: int, seconds: int, millis: int, overrides: Overrides) -> dict:
    powered = power_at(fleet, index, seconds, overrides)[0]
    is_open = door_at(fleet, index, seconds, overrides)[0]
    lat, lon = fleet.position(index)
    room = ambient(fleet, index, seconds)
    probe = json.dumps({'temp_probe': [{'temp_id1': fleet.probe_id(index), 'value': probe_at(fleet, index, seconds, overrides)}]},
                       separators=(',', ':'))
    return {
        'speed': 0, 'direction': 0, 'numSvc': 0, 'hdop': 99.99, 'navStatus': 0,
        'id': fleet.device_id(index),
        'timestamp': seconds * 1000 + millis,
        'tidEvent': 1,
        'eventType': 'UPDATE',
        'batteryLevel': battery_volts(fleet, index, seconds, overrides),
        'rssi': -95 - int(unit(fleet.seed, 'rssi', index, seconds // 3600) * 15),
        'temperature': round(room + 1.5, 2),
        'light': 0,
        'humidity': round(45 - 8 * math.sin(math.tau * (fleet.local_hour(seconds) - 9) / 24)
                          + (unit(fleet.seed, 'humidity', index, seconds // 900) - 0.5) * 3),
        'barometricPressure': round(101.3 + 0.6 * math.sin(math.tau * seconds / (4.3 * 86400)), 3),
        'latitude': lat, 'longitude': lon, 'fix': 0, 'locationSource': 3,
        'networkLocation': {'latitude': lat, 'longitude': lon, 'accuracy': 150 + int(unit(fleet.seed, 'cell', index) * 900)},
        'aux1': 1 if powered else 0,
        'aux2': 1,
        'aux3': supply_mv(fleet, index, seconds, powered),
        'aux4': 0,
        'aux5': 1 if is_open else 0,
        'aux6': 0,
        'aux1_json': probe,
    }


EVENTS = {
    ('door', True): (39, 'SENSORIO1 ON'),
    ('door', False): (40, 'SENSORIO1 OFF'),
    ('power', False): (41, 'EXTERNAL POWER OFF'),
    ('power', True): (42, 'EXTERNAL POWER ON'),
}


def event_record(fleet: Fleet, index: int, seconds: int, what: str, state: bool, overrides: Overrides) -> dict:
    powered = power_at(fleet, index, seconds, overrides)[0]
    is_open = door_at(fleet, index, seconds, overrides)[0]
    tid, name = EVENTS[(what, state)]
    return {
        'id': fleet.device_id(index),
        'timestamp': seconds * 1000 + 500,
        'tidEvent': tid,
        'eventType': name,
        'aux1': 1 if powered else 0,
        'aux3': supply_mv(fleet, index, seconds, powered),
        'aux5': 1 if is_open else 0,
    }


def observed_between(fleet: Fleet, index: int, after_s: int, until_s: int, overrides: Overrides) -> list[tuple[int, dict]]:
    """(observed second, record) for readings and events with after_s < second <= until_s."""
    rows = []
    phase = fleet.reading_phase(index)
    first = (after_s - phase) // fleet.reading_every + 1
    for k in range(first, (until_s - phase) // fleet.reading_every + 1):
        seconds = k * fleet.reading_every + phase
        millis = int(unit(fleet.seed, 'reading-ms', index, k) * 400)
        rows.append((seconds, update_record(fleet, index, seconds, millis, overrides)))
    changes = []
    for slot in range(after_s // DOOR_SLOT - 1, until_s // DOOR_SLOT + 1):
        for start, end in door_openings(fleet, index, slot, overrides):
            changes += [(start, 'door', True), (end, 'door', False)]
    for start, end in outages(fleet, index, after_s, until_s, overrides):
        changes += [(start, 'power', False), (end, 'power', True)]
    for seconds, what, state in changes:
        if seconds is not None and after_s < seconds <= until_s:
            rows.append((seconds, event_record(fleet, index, seconds, what, state, overrides)))
    rows.sort(key=lambda row: (row[0], row[1]['timestamp']))
    return rows


def received_between(fleet: Fleet, after_ms: int, until_ms: int, overrides: Overrides) -> list[tuple[int, dict]]:
    """(receipt ms, record) with after_ms < receipt <= until_ms, in receipt order.

    A record observed at s goes up with the unit's first upload at or after s + NETWORK_SECONDS;
    the j-th record of one upload is received j seconds after it, at millisecond <unit index>,
    so receipt times are unique across the fleet and never go backwards for one unit.
    """
    rows = []
    period = fleet.upload_every
    for index in range(fleet.units):
        offset = fleet.upload_phase(index)
        first_upload = (after_ms // 1000 - period - offset) // period * period + offset
        last_upload = (until_ms // 1000 - offset) // period * period + offset
        observed = observed_between(fleet, index, first_upload - period - NETWORK_SECONDS,
                                    last_upload - NETWORK_SECONDS, overrides)
        position, upload = 0, None
        for seconds, record in observed:
            target = -(-(seconds + NETWORK_SECONDS - offset) // period) * period + offset
            position = position + 1 if target == upload else 0
            upload = target
            received = (target + position) * 1000 + index
            if after_ms < received <= until_ms:
                rows.append((received, record))
    rows.sort(key=lambda row: row[0])
    return rows


def history(fleet: Fleet, now_ms: int, overrides: Overrides, start_ms: int | None = None,
            end_ms: int | None = None, limit: int = MAX_LIMIT) -> tuple[list[tuple[int, dict]], int]:
    """(page, window end): scans forward an hour at a time until the page is full."""
    oldest = now_ms - int(fleet.days * 86_400_000)
    after = oldest - 1 if start_ms is None else max(start_ms, oldest - 1)
    until = now_ms if end_ms is None else min(end_ms, now_ms)
    rows, cursor = [], after
    while cursor < until and len(rows) < limit:
        step = min(until, cursor + 3_600_000)
        rows += received_between(fleet, cursor, step, overrides)
        cursor = step
    return rows[:limit], max(until, after)


def page_body(rows: list[tuple[int, dict]], until_ms: int, limit: int) -> dict:
    full = len(rows) >= limit
    return {
        'total': len(rows),
        'maxDate': rows[-1][0] if full else until_ms,
        'stream': [row[1] for row in rows],
    }


def parse_limit(value: str) -> int:
    if not re.fullmatch(r'\d{1,6}', value) or not 1 <= int(value) <= MAX_LIMIT:
        raise ValueError(f'limit must be a whole number from 1 to {MAX_LIMIT}')
    return int(value)


# ---- the server -------------------------------------------------------------------------------------


class CloudState:
    def __init__(self, fleet: Fleet, api_key: str, account: str, key_header: str, clock=time.time,
                 sleep=time.sleep, slow_seconds: float = 35.0):
        self.fleet, self.api_key, self.account, self.key_header = fleet, api_key, account, key_header
        self.clock, self.sleep, self.slow_seconds = clock, sleep, slow_seconds
        self.overrides = Overrides()
        self.lock = threading.Lock()
        self.fault, self.fault_count, self.retry_after = 'none', 0, 5.0

    def now_ms(self) -> int:
        return int(self.clock() * 1000)

    # handle_control from vendor_tracker_api calls these two.
    def set_fault(self, fault: str, count: int, retry_after: float) -> None:
        with self.lock:
            self.fault, self.fault_count, self.retry_after = fault, (count if fault != 'none' else 0), retry_after

    def take_fault(self) -> tuple[str, float] | None:
        with self.lock:
            if self.fault == 'none' or self.fault_count < 1:
                return None
            self.fault_count -= 1
            return self.fault, self.retry_after


def handle_history(state: CloudState, account: str, supplied_key: str, query: str) -> Reply:
    if not hmac.compare_digest(supplied_key.encode(), state.api_key.encode()):
        return Reply(401, {'error': 'unauthorized'})
    if account != state.account:
        return Reply(404, {'error': 'account_not_found'})
    note = ''
    fault = state.take_fault()
    if fault:
        kind, retry_after = fault
        note = f' fault={kind}'
        if kind == '429':
            return Reply(429, {'error': 'rate_limited'}, {'Retry-After': f'{retry_after:g}'}, note=note)
        if kind == '500':
            return Reply(500, {'error': 'internal_error'}, note=note)
        if kind == '401':
            return Reply(401, {'error': 'unauthorized'}, note=note)
        state.sleep(state.slow_seconds)
    params = {name: values[0] for name, values in parse_qs(query, keep_blank_values=True).items()}
    try:
        start = parse_time(params['start']) if params.get('start') else None
        end = parse_time(params['end']) if params.get('end') else None
        limit = parse_limit(params['limit']) if 'limit' in params else MAX_LIMIT
    except ValueError as error:
        return Reply(400, {'error': 'bad_request', 'message': str(error)}, note=note)
    rows, until = history(state.fleet, state.now_ms(), state.overrides, start, end, limit)
    return Reply(200, page_body(rows, until, limit), count=len(rows), note=note)


def handle_event(state: CloudState, raw: bytes) -> Reply:
    try:
        request = json.loads(raw or b'{}')
        if not isinstance(request, dict):
            raise ValueError('the body must be a JSON object')
        index = state.fleet.index_of(str(request.get('device', '')))
        if index is None:
            raise ValueError('device must be the id of one of the units')
        if request.get('power') in ('off', 'on'):
            table, on = state.overrides.power, request['power'] == 'off'
        elif request.get('door') in ('open', 'closed'):
            table, on = state.overrides.door, request['door'] == 'open'
        else:
            raise ValueError('give "power": "off|on" or "door": "open|closed"')
    except ValueError as error:
        return Reply(400, {'error': 'bad_request', 'message': str(error)})
    changed = state.overrides.set(table, index, on, state.now_ms() // 1000)
    return Reply(200, {'device': state.fleet.device_id(index), 'changed': changed, **{k: request[k] for k in ('power', 'door') if k in request}})


def describe(fleet: Fleet) -> list[dict]:
    units = []
    for index in range(fleet.units):
        kind = fleet.kind(index)
        units.append({'id': fleet.device_id(index), 'kind': kind.key, 'label': kind.label, 'site': fleet.site(index),
                      'set_point': kind.set_point, 'position': fleet.position(index)})
    return units


def route(state: CloudState, method: str, path: str, query: str, key: str, body: bytes, local: bool) -> Reply:
    if path.startswith('/_'):
        if not local:
            return Reply(404, {'error': 'not_found'})
        if path == '/_health':
            return Reply(200, {'status': 'ok', 'units': state.fleet.units})
        if path == '/_devices' and method == 'GET':
            return Reply(200, {'units': describe(state.fleet)})
        if path == '/_events' and method == 'POST':
            return handle_event(state, body)
        if path == '/_control' and method == 'POST':
            return handle_control(state, body)
        return Reply(404, {'error': 'not_found'})
    match = HISTORY_PATH.match(path)
    if match:
        if method != 'GET':
            return Reply(405, {'error': 'method_not_allowed'})
        return handle_history(state, match.group(1), key, query)
    return Reply(404, {'error': 'not_found'})


def is_loopback(address: str) -> bool:
    try:
        return ipaddress.ip_address(address).is_loopback
    except ValueError:
        return False


class CloudHandler(BaseHTTPRequestHandler):
    protocol_version = 'HTTP/1.1'
    server_version = 'PowerMonitorCloud/1.0'

    def log_message(self, format, *args):  # noqa: A002 - one line per request is logged below
        pass

    def handle_request(self, method: str) -> None:
        state: CloudState = self.server.state
        parts = urlsplit(self.path)
        try:
            length = int(self.headers.get('Content-Length') or 0)
        except ValueError:
            length = 0
        if length > 65536:
            self.close_connection = True
        body = self.rfile.read(min(max(length, 0), 65536)) if length else b''
        try:
            reply = route(state, method, parts.path, parts.query, self.headers.get(state.key_header, ''), body,
                          is_loopback(self.client_address[0]))
        except Exception as error:  # a simulator bug must not look like a vendor outage
            reply = Reply(500, {'error': 'internal_error', 'message': type(error).__name__})
        payload = json.dumps(reply.body, separators=(',', ':')).encode()
        self.send_response(reply.status)
        self.send_header('Content-Type', 'application/json')
        self.send_header('Content-Length', str(len(payload)))
        for name, value in (reply.headers or {}).items():
            self.send_header(name, value)
        self.end_headers()
        try:
            self.wfile.write(payload)
            self.wfile.flush()
        except OSError:
            reply.note += ' client_gone'
        count = '-' if reply.count is None else reply.count
        stamp = format_time(state.now_ms())[:-5] + 'Z'
        # Only the path is logged: the query holds nothing secret, but keep lines short.
        print(f'{stamp} {method} {parts.path} {reply.status} count={count}{reply.note}', flush=True)

    def do_GET(self):
        self.handle_request('GET')

    def do_POST(self):
        self.handle_request('POST')


class CloudServer(ThreadingHTTPServer):
    daemon_threads = True

    def __init__(self, address, state: CloudState):
        super().__init__(address, CloudHandler)
        self.state = state


def create_server(fleet: Fleet, api_key: str, account: str = 'A1', key_header: str = 'token', host: str = '127.0.0.1',
                  port: int = 0, clock=time.time, sleep=time.sleep, slow_seconds: float = 35.0) -> CloudServer:
    return CloudServer((host, port), CloudState(fleet, api_key, account, key_header, clock, sleep, slow_seconds))


def parse_area(value: str) -> tuple[float, float, float]:
    parts = value.split(',')
    if len(parts) != 3:
        raise argparse.ArgumentTypeError('use LAT,LON,RADIUS_KM, for example 51.04,-114.07,25')
    try:
        return float(parts[0]), float(parts[1]), float(parts[2])
    except ValueError:
        raise argparse.ArgumentTypeError('use LAT,LON,RADIUS_KM with numbers') from None


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument('--host', default='127.0.0.1', help='Bind address; use 0.0.0.0 in a container')
    parser.add_argument('--port', type=int, default=8097)
    parser.add_argument('--api-key', required=True, help='Value clients must send in the key header')
    parser.add_argument('--key-header', default='token', help='Request header that carries the API key')
    parser.add_argument('--account', default='A1', help='The one account id the API serves')
    parser.add_argument('--units', type=int, default=100, help=f'Refrigeration units, 1 to {MAX_UNITS}')
    parser.add_argument('--reading-every', type=int, default=900, help='Seconds between a unit\'s readings')
    parser.add_argument('--upload-every', type=int, default=120, help='Seconds between a unit\'s uploads')
    parser.add_argument('--days', type=float, default=3, help='History depth: receipts older than this are dropped')
    parser.add_argument('--area', type=parse_area, default=(51.04, -114.07, 25.0),
                        help='Where the sites are: LAT,LON,RADIUS_KM; local time follows the longitude')
    parser.add_argument('--seed', type=int, default=11)
    parser.add_argument('--slow-seconds', type=float, default=35)
    args = parser.parse_args(argv)
    try:
        fleet = Fleet(seed=args.seed, units=args.units, reading_every=args.reading_every, upload_every=args.upload_every,
                      days=args.days, latitude=args.area[0], longitude=args.area[1], radius_km=args.area[2])
    except ValueError as error:
        parser.error(str(error))
    if not args.api_key or args.slow_seconds < 0 or not args.key_header:
        parser.error('Use a non-empty API key and key header, and a nonnegative --slow-seconds')
    server = create_server(fleet, args.api_key, args.account, args.key_header.lower(), args.host, args.port,
                           slow_seconds=args.slow_seconds)

    def stop(*_):
        threading.Thread(target=server.shutdown, daemon=True).start()

    signal.signal(signal.SIGINT, stop)
    signal.signal(signal.SIGTERM, stop)
    print(f'Power monitor cloud on http://{args.host}:{server.server_address[1]}/accounts/{args.account}/streams/history '
          f'({fleet.units} units, reading every {fleet.reading_every}s, upload every {fleet.upload_every}s)', flush=True)
    try:
        server.serve_forever()
    finally:
        server.server_close()


if __name__ == '__main__':
    main()
