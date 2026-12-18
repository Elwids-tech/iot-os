import calendar
import json
import threading
import urllib.error
import urllib.request
import unittest

from power_monitor_cloud import (
    MAX_UNITS,
    Fleet,
    Overrides,
    create_server,
    history,
    page_body,
    power_at,
    probe_at,
    received_between,
    route,
)

NOW_S = calendar.timegm((2026, 12, 18, 18, 0, 0))
NOW_MS = NOW_S * 1000
DAY_MS = 86_400_000
UPDATE_FIELDS = {'id', 'timestamp', 'tidEvent', 'eventType', 'temperature', 'batteryLevel', 'rssi', 'humidity',
                 'barometricPressure', 'latitude', 'longitude', 'locationSource', 'networkLocation',
                 'aux1', 'aux3', 'aux5', 'aux1_json'}


def walk(fleet, overrides, start, limit, now_ms=NOW_MS):
    """Follow maxDate the way the platform's poller does, until a page is not full."""
    seen, pages = [], 0
    while True:
        rows, until = history(fleet, now_ms, overrides, start, now_ms, limit)
        body = page_body(rows, until, limit)
        pages += 1
        seen += [(record['id'], record['timestamp'], record['tidEvent']) for record in body['stream']]
        if body['total'] < limit:
            return seen, pages, body
        start = body['maxDate']


class TestRecords(unittest.TestCase):
    def test_the_same_seed_serves_the_same_records(self):
        window = (NOW_MS - DAY_MS, NOW_MS)
        first = received_between(Fleet(units=20), *window, Overrides())
        assert first and first == received_between(Fleet(units=20), *window, Overrides())
        assert first != received_between(Fleet(units=20, seed=12), *window, Overrides())

    def test_receipt_times_are_unique_and_ordered(self):
        rows = received_between(Fleet(units=50), NOW_MS - DAY_MS, NOW_MS, Overrides())
        times = [row[0] for row in rows]
        assert times == sorted(times) and len(times) == len(set(times))

    def test_message_ids_the_decoder_builds_are_unique(self):
        rows = received_between(Fleet(units=50), NOW_MS - DAY_MS, NOW_MS, Overrides())
        keys = [f"{record['id']}-{record['timestamp']}" for _, record in rows]
        assert len(keys) == len(set(keys))

    def test_updates_carry_the_fields_of_a_power_monitor(self):
        rows = received_between(Fleet(units=5), NOW_MS - DAY_MS, NOW_MS, Overrides())
        updates = [record for _, record in rows if record['eventType'] == 'UPDATE']
        assert len(updates) == 5 * 96
        for record in updates:
            assert UPDATE_FIELDS <= record.keys()
            assert record['aux1'] in (0, 1) and record['aux5'] in (0, 1)
            probe = json.loads(record['aux1_json'])['temp_probe'][0]
            assert len(probe['temp_id1']) == 16 and isinstance(probe['value'], float)
            assert isinstance(record['timestamp'], int) and len(record['id']) == 15

    def test_every_record_is_received_after_it_was_observed(self):
        for received, record in received_between(Fleet(units=20), NOW_MS - DAY_MS, NOW_MS, Overrides()):
            assert 19_000 <= received - record['timestamp'] < 21_000 + 3 * 120_000

    def test_probe_stays_near_its_set_point_while_powered(self):
        fleet = Fleet(units=40)
        for index in range(fleet.units):
            kind = fleet.kind(index)
            for seconds in range(NOW_S - 86400, NOW_S, 3600):
                if power_at(fleet, index, seconds, Overrides())[0]:
                    assert kind.set_point - 2 <= probe_at(fleet, index, seconds, Overrides()) <= kind.set_point + 50

    def test_units_are_bounded(self):
        with self.assertRaises(ValueError):
            Fleet(units=MAX_UNITS + 1)
        with self.assertRaises(ValueError):
            Fleet(units=0)


class TestPaging(unittest.TestCase):
    def test_following_max_date_neither_skips_nor_repeats(self):
        fleet, overrides = Fleet(units=30), Overrides()
        since = NOW_MS - 6 * 3600_000
        everything = [(r['id'], r['timestamp'], r['tidEvent'])
                      for _, r in received_between(fleet, since, NOW_MS, overrides)]
        for limit in (3, 50, 1000):
            seen, pages, _ = walk(fleet, overrides, since, limit)
            assert seen == everything, limit
            assert pages >= len(everything) // limit

    def test_a_page_that_is_not_full_moves_the_cursor_to_the_end_of_the_window(self):
        rows, until = history(Fleet(units=3), NOW_MS, Overrides(), NOW_MS - 60_000, NOW_MS - 1000, 1000)
        assert page_body(rows, until, 1000)['maxDate'] == NOW_MS - 1000

    def test_an_end_in_the_future_is_now(self):
        rows, until = history(Fleet(units=3), NOW_MS, Overrides(), NOW_MS - 60_000, NOW_MS + DAY_MS, 1000)
        body = page_body(rows, until, 1000)
        assert body['maxDate'] == NOW_MS and all(r['timestamp'] < NOW_MS for r in body['stream'])

    def test_history_older_than_the_retention_is_gone(self):
        rows, _ = history(Fleet(units=3, days=1), NOW_MS, Overrides(), 0, None, 1000)
        assert rows and rows[0][0] > NOW_MS - DAY_MS

    def test_new_readings_appear_as_time_passes_and_old_ones_do_not_change(self):
        fleet, overrides = Fleet(units=10), Overrides()
        before = dict(received_between(fleet, NOW_MS - 3_600_000, NOW_MS, overrides))
        after = dict(received_between(fleet, NOW_MS - 3_600_000, NOW_MS + 3_600_000, overrides))
        assert len(after) > len(before) and all(after[key] == value for key, value in before.items())


class TestEvents(unittest.TestCase):
    def test_a_power_cut_reports_events_and_warms_the_cabinet(self):
        fleet, overrides = Fleet(units=4), Overrides()
        index = 0
        cold = probe_at(fleet, index, NOW_S - 60, overrides)
        assert overrides.set(overrides.power, index, True, NOW_S)
        assert not overrides.set(overrides.power, index, True, NOW_S + 5)
        warm = probe_at(fleet, index, NOW_S + 2 * 3600, overrides)
        assert warm > cold + 3
        rows = received_between(fleet, NOW_MS, NOW_MS + 3 * 3600_000, overrides)
        mine = [record for _, record in rows if record['id'] == fleet.device_id(index)]
        assert mine[0]['eventType'] == 'EXTERNAL POWER OFF' and mine[0]['aux1'] == 0 and mine[0]['aux3'] == 0
        assert all(record['aux1'] == 0 for record in mine)
        overrides.set(overrides.power, index, False, NOW_S + 3 * 3600)
        rows = received_between(fleet, NOW_MS + 3 * 3600_000, NOW_MS + 4 * 3600_000, overrides)
        back = [record for _, record in rows if record['id'] == fleet.device_id(index)]
        assert back[0]['eventType'] == 'EXTERNAL POWER ON' and back[0]['aux1'] == 1

    def test_a_door_left_open_reports_sensor_input_one(self):
        fleet, overrides = Fleet(units=4), Overrides()
        overrides.set(overrides.door, 2, True, NOW_S)
        rows = received_between(fleet, NOW_MS, NOW_MS + 3600_000, overrides)
        mine = [record for _, record in rows if record['id'] == fleet.device_id(2)]
        assert mine[0]['eventType'] == 'SENSORIO1 ON' and all(record['aux5'] == 1 for record in mine)


class TestServer(unittest.TestCase):
    def setUp(self):
        self.server = create_server(Fleet(units=8), 'secret', 'A1', 'token', clock=lambda: NOW_S)
        threading.Thread(target=self.server.serve_forever, daemon=True).start()
        self.base = f'http://127.0.0.1:{self.server.server_address[1]}'

    def tearDown(self):
        self.server.shutdown()
        self.server.server_close()

    def get(self, path, headers=None):
        request = urllib.request.Request(self.base + path, headers=headers or {})
        try:
            with urllib.request.urlopen(request, timeout=10) as response:
                return response.status, json.load(response)
        except urllib.error.HTTPError as error:
            return error.code, json.load(error)

    def test_history_needs_the_key_in_the_token_header(self):
        path = f'/accounts/A1/streams/history?start={NOW_MS - 3600_000}&end={NOW_MS}'
        assert self.get(path)[0] == 401
        assert self.get(path, {'x-api-key': 'secret'})[0] == 401
        status, body = self.get(path, {'token': 'secret'})
        assert status == 200 and body['total'] == len(body['stream']) > 0 and body['maxDate'] == NOW_MS

    def test_unknown_account_and_bad_limit(self):
        assert self.get('/accounts/B2/streams/history', {'token': 'secret'})[0] == 404
        assert self.get('/accounts/A1/streams/history?limit=0', {'token': 'secret'})[0] == 400

    def test_controls_answer_only_loopback_clients(self):
        state = self.server.state
        assert route(state, 'GET', '/_devices', '', '', b'', local=False).status == 404
        assert route(state, 'POST', '/_events', '', '', b'{"device":"990000000000001","power":"off"}', local=False).status == 404
        devices = self.get('/_devices')[1]['units']
        assert len(devices) == 8 and devices[0]['id'] == '990000000000001'
        request = urllib.request.Request(self.base + '/_events', data=b'{"device":"990000000000001","door":"open"}',
                                         method='POST')
        with urllib.request.urlopen(request, timeout=10) as response:
            assert json.load(response)['changed'] is True

    def test_an_unknown_device_is_refused(self):
        reply = route(self.server.state, 'POST', '/_events', '', '', b'{"device":"990000000000999","door":"open"}', local=True)
        assert reply.status == 400


if __name__ == '__main__':
    unittest.main()
