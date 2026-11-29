"""Every building scenario's effect, and both naming styles exposing the same points.

The server scenarios (restart, certificate, clock, sessions, browsing) are checked
through a client in test_bms_server.py.
"""
import unittest
from datetime import datetime, timedelta, timezone

from bms.model import build, load
from bms.naming import flat_tags, point_tag
from bms.physics import SimpleBuilding
from bms.scenarios import BY_NAME, CATALOGUE, SERVER_SCENARIOS, ScenarioError, Scenarios

WEDNESDAY = datetime(2026, 7, 15, tzinfo=timezone.utc)
MODEL = load()
STANDARD = build(MODEL, 'standard')
TOWER = build(MODEL, 'tower')
DEMO = build(MODEL, 'demo')


def running(building=STANDARD, hour=10.0, warm=1800):
    physics = SimpleBuilding(building, start=WEDNESDAY + timedelta(hours=hour))
    physics.step(warm)
    return physics, Scenarios(physics)


class CatalogueTest(unittest.TestCase):
    def test_the_twenty_one_scenarios_of_the_contract(self):
        self.assertEqual(len(CATALOGUE), 21)
        self.assertEqual({s.name for s in CATALOGUE}, {
            'damper_stuck', 'filter_alarm', 'chiller_trip', 'controller_offline', 'sensor_failure', 'uncertain_value',
            'server_restart', 'certificate_changed', 'clock_wrong', 'meter_replaced', 'session_limit', 'slow_browse',
            'hand_mode', 'power_outage', 'water_leak', 'car_park_co', 'lift_fault', 'cold_room_door', 'auditorium_event', 'irrigation_blocked', 'fire_alarm'})

    def test_defaults_exist_at_the_standard_size_where_they_can(self):
        _, scenarios = running(warm=0)
        listed = {s['name']: s for s in scenarios.catalogue()}
        for name in ('damper_stuck', 'filter_alarm', 'chiller_trip', 'controller_offline', 'sensor_failure', 'meter_replaced',
                     'hand_mode', 'water_leak', 'fire_alarm'):
            self.assertIsNotNone(listed[name]['default'], name)
        self.assertIsNone(listed['car_park_co']['default'])  # the car parks run only in the tower
        with self.assertRaisesRegex(ScenarioError, 'larger size'):
            scenarios.switch('car_park_co', True)

    def test_unknown_scenarios_and_wrong_targets_are_refused(self):
        _, scenarios = running(warm=0)
        with self.assertRaisesRegex(ScenarioError, 'no scenario called'):
            scenarios.switch('earthquake', True)
        with self.assertRaisesRegex(ScenarioError, 'not a zone box'):
            scenarios.switch('damper_stuck', True, 'L03-AHU-1')
        with self.assertRaisesRegex(ScenarioError, 'no point'):
            scenarios.switch('sensor_failure', True, 'L03-VAV-2.weather')
        with self.assertRaisesRegex(ScenarioError, 'needs the OPC UA server'):
            scenarios.switch('server_restart', True)
        self.assertEqual(set(SERVER_SCENARIOS), {n for n, s in BY_NAME.items() if n in SERVER_SCENARIOS})


class BuildingScenariosTest(unittest.TestCase):
    def test_a_stuck_damper_holds_and_the_zone_drifts(self):
        # A cooling-only zone: with reheat, the valve would hide a stuck damper.
        p, scenarios = running(hour=8, warm=2 * 3600)
        before = p.read()['L03-VAV-5.damper_position']
        scenarios.switch('damper_stuck', True, 'L03-VAV-5')
        p.apply('L03-VAV-5.temperature_setpoint', 21.0)  # a healthy zone gets there in half an hour
        p.step(3600)
        values = p.read()
        self.assertEqual(values['L03-VAV-5.damper_position'], before)
        self.assertGreater(values['L03-VAV-5.zone_temperature'] - values['L03-VAV-5.effective_setpoint'], 0.7)
        scenarios.switch('damper_stuck', False)
        p.step(1800)
        self.assertNotEqual(p.read()['L03-VAV-5.damper_position'], before)
        self.assertAlmostEqual(p.read()['L03-VAV-5.zone_temperature'], 21.0, delta=0.5)

    def test_a_filter_loads_up_until_its_alarm(self):
        p, scenarios = running()
        self.assertFalse(p.read()['L03-AHU-1.filter_alarm'])
        scenarios.switch('filter_alarm', True)
        p.step(300)
        self.assertTrue(p.read()['L03-AHU-1.filter_alarm'])
        self.assertGreater(p.read()['L03-AHU-1.filter_pressure_drop'], 250)
        scenarios.switch('filter_alarm', False)
        p.step(10)
        self.assertFalse(p.read()['L03-AHU-1.filter_alarm'])

    def test_a_chiller_trips_chilled_water_warms_and_the_next_one_starts(self):
        p, scenarios = running(hour=11)
        lead = next(k for k in ('L10-CH-1', 'L10-CH-2', 'L10-CH-3') if p.read()[f'{k}.status'])
        self.assertEqual(scenarios.switch('chiller_trip', True), lead)
        p.step(40)
        values = p.read()
        self.assertTrue(values[f'{lead}.fault'])
        self.assertEqual(values[f'{lead}.operating_state'], 'Fault')
        self.assertTrue(values[f'{lead}.alarm_code'])
        self.assertGreater(values['L10-CHP-1.supply_temperature'], 6.6)  # warming while the next starts
        p.step(600)
        values = p.read()
        others = [k for k in ('L10-CH-1', 'L10-CH-2', 'L10-CH-3') if k != lead]
        self.assertTrue(any(values[f'{k}.status'] for k in others))
        self.assertAlmostEqual(values['L10-CHP-1.supply_temperature'], 6.5, delta=0.5)

    def test_an_offline_controller_turns_its_points_bad_and_the_rest_stay_good(self):
        p, scenarios = running()
        before = p.read()['L03-VAV-2.zone_temperature']
        scenarios.switch('controller_offline', True)
        p.step(1800)
        for point in p.b.equipment['L03-VAV-2'].points:
            self.assertEqual(p.quality(point), 'BadNoCommunication')
        self.assertEqual(p.read()['L03-VAV-2.zone_temperature'], before)  # its last value, held
        for point in p.b.equipment['L03-VAV-3'].points:
            self.assertEqual(p.quality(point), 'Good')
        scenarios.switch('controller_offline', False)
        self.assertEqual(p.quality('L03-VAV-2.zone_temperature'), 'Good')
        self.assertNotEqual(p.read()['L03-VAV-2.zone_temperature'], before)

    def test_a_failed_sensor_and_an_uncertain_value(self):
        p, scenarios = running()
        scenarios.switch('sensor_failure', True)
        scenarios.switch('uncertain_value', True, 'L03-AHU-1.supply_air_temperature')
        self.assertEqual(p.quality('L03-VAV-2.zone_temperature'), 'BadSensorFailure')
        self.assertEqual(p.quality('L03-AHU-1.supply_air_temperature'), 'UncertainLastUsableValue')
        self.assertEqual(p.quality('L03-VAV-2.zone_co2'), 'Good')
        scenarios.clear()
        self.assertEqual(p.quality('L03-VAV-2.zone_temperature'), 'Good')
        self.assertEqual(scenarios.state(), {})

    def test_a_replaced_meter_starts_again_from_zero_and_rises(self):
        p, scenarios = running()
        self.assertGreater(p.read()['L03-EM-1.energy'], 1000)
        scenarios.switch('meter_replaced', True)
        self.assertEqual(p.read()['L03-EM-1.energy'], 0.0)
        self.assertNotIn('meter_replaced', scenarios.state())  # it happens once
        p.step(3600)
        self.assertGreater(p.read()['L03-EM-1.energy'], 0.0)

    def test_hand_mode_accepts_a_write_and_ignores_it(self):
        p, scenarios = running()
        scenarios.switch('hand_mode', True)
        p.apply('L03-AHU-1.mode', 'Off')
        p.step(60)
        values = p.read()
        self.assertEqual(values['L03-AHU-1.mode'], 'Off')
        self.assertEqual(values['L03-AHU-1.operating_state'], 'Hand')
        self.assertGreater(values['L03-VAV-2.airflow'], 0)  # the fans keep running

    def test_a_power_outage_starts_the_generator_and_the_supply_runs_on_battery_until_then(self):
        p, scenarios = running(TOWER, warm=600)
        scenarios.switch('power_outage', True)
        p.step(5)
        values = p.read()
        self.assertEqual(values['L02-UPS-1.operating_state'], 'On battery')
        self.assertTrue(values['L02-UPS-1.on_battery_alarm'])
        self.assertLess(values['L02-UPS-1.battery_charge'], 100)
        p.step(30)
        values = p.read()
        self.assertEqual(values['B1-ATS-1.source'], 'Generator')
        self.assertTrue(values['B1-GEN-1.status'])
        self.assertEqual(values['B1-MM-1.power'], 0.0)
        self.assertEqual(values['L02-UPS-1.operating_state'], 'Online')
        scenarios.switch('power_outage', False)
        p.step(10)
        self.assertEqual(p.read()['B1-ATS-1.source'], 'Mains')

    def test_a_water_leak_trips_its_detector_and_the_flow_rises(self):
        p, scenarios = running(TOWER, warm=600)
        p.step(3600)
        quiet = p.read()['B1-BP-1.power']
        scenarios.switch('water_leak', True, 'L05')
        p.step(60)
        values = p.read()
        self.assertTrue(values['L05-SEN-1.leak_detector'])
        self.assertFalse(values['L06-SEN-1.leak_detector'])
        self.assertGreater(values['B1-BP-1.power'], quiet)  # the boosters supply the leak

    def test_car_park_carbon_monoxide_rises_and_its_fans_speed_up(self):
        p, scenarios = running(TOWER, hour=14, warm=600)
        before = p.read()
        scenarios.switch('car_park_co', True, 'B2')
        p.step(120)
        after = p.read()
        self.assertGreater(after['B2-CPV-1.highest_co'], before['B2-CPV-1.highest_co'] + 30)
        self.assertGreater(after['B2-CPF-1.speed'], before['B2-CPF-1.speed'])
        self.assertAlmostEqual(after['B1-CPV-1.highest_co'], before['B1-CPV-1.highest_co'], delta=10)

    def test_a_lift_goes_out_of_service(self):
        p, scenarios = running(TOWER, warm=600)
        scenarios.switch('lift_fault', True)
        trips = p.read()['G-LIFT-1.trips']
        p.step(1800)
        values = p.read()
        self.assertEqual(values['G-LIFT-1.mode'], 'Out of service')
        self.assertTrue(values['G-LIFT-1.fault'])
        self.assertEqual(values['G-LIFT-1.trips'], trips)
        self.assertEqual(values['G-LIFT-2.mode'], 'Normal')

    def test_a_fire_alarm_stops_its_floor_air_handling_unit(self):
        p, scenarios = running(TOWER, warm=600)
        scenarios.switch('fire_alarm', True, 'L04')
        p.step(120)
        values = p.read()
        self.assertTrue(values['B1-FIRE-1.fire_alarm_l04'])
        self.assertTrue(values['B1-FIRE-1.any_fire_alarm'])
        self.assertFalse(values['B1-FIRE-1.system_normal'])
        self.assertEqual(values['L04-AHU-1.operating_state'], 'Shut down')
        self.assertFalse(values['L04-AHU-1.supply_fan_status'])
        self.assertTrue(values['L05-AHU-1.supply_fan_status'])
        self.assertTrue(values['RF-SPF-1.status'])
        self.assertEqual(values['G-LIFT-1.mode'], 'Fire')
        scenarios.switch('fire_alarm', False)
        p.step(60)
        self.assertNotEqual(p.read()['L04-AHU-1.operating_state'], 'Shut down')


class NamingTest(unittest.TestCase):
    def test_both_styles_expose_the_same_points(self):
        for building in (STANDARD, TOWER):
            tags = flat_tags(building)
            self.assertEqual(set(tags), set(building.points))
            self.assertEqual(len(set(tags.values())), len(building.points))

    def test_flat_tags_read_like_a_vendors(self):
        tags = flat_tags(STANDARD)
        self.assertEqual(tags['L03-VAV-2.zone_temperature'], 'ET_L03_VAV_2.ZN-T')
        self.assertEqual(point_tag('temperature_setpoint'), 'T-SP')
        for tag in tags.values():
            self.assertRegex(tag, r'^ET_(B[0-9]|G|L[0-9]{2}|RF)_[A-Z]+_[0-9]+\.[A-Z0-9-]+$')



class AmenityFloorTest(unittest.TestCase):
    """Level 1's cold stores and indoor garden (tower size and up)."""

    def test_a_cold_store_holds_its_setpoint_and_a_freezer_its_own(self):
        # Early afternoon: neither store is in a defrost.
        physics, _ = running(TOWER, hour=13.0, warm=3600)
        values = physics.read()
        self.assertLess(abs(values['L01-CR-1.room_temperature'] - 3.0), 1.5)
        self.assertLess(abs(values['L01-FR-1.room_temperature'] - -20.0), 1.5)
        for store in ('L01-CR-1', 'L01-FR-1'):
            self.assertFalse(values[f'{store}.door_open'])
            self.assertFalse(values[f'{store}.high_temperature_alarm'])
            self.assertGreater(values[f'{store}.power'], 0.1)

    def test_a_door_left_open_warms_the_store_and_raises_both_alarms_within_minutes(self):
        physics, scenarios = running(TOWER, hour=13.0, warm=3600)
        before = physics.read()['L01-FR-1.room_temperature']
        self.assertEqual(scenarios.switch('cold_room_door', True, 'L01-FR-1'), 'L01-FR-1')
        physics.step(60)
        values = physics.read()
        self.assertTrue(values['L01-FR-1.door_open'])
        self.assertGreater(values['L01-FR-1.room_temperature'], before + 1.5)
        self.assertFalse(values['L01-FR-1.door_open_alarm'])  # not yet: two minutes
        physics.step(300)
        values = physics.read()
        self.assertTrue(values['L01-FR-1.door_open_alarm'])
        self.assertTrue(values['L01-FR-1.high_temperature_alarm'])
        self.assertTrue(values['L01-FR-1.compressor_status'])
        # The other store is untouched, and the food warms more slowly than the air.
        self.assertFalse(values['L01-CR-1.door_open'])
        self.assertLess(values['L01-FR-1.product_temperature'], values['L01-FR-1.room_temperature'])
        scenarios.switch('cold_room_door', False)
        physics.step(1800)
        values = physics.read()
        self.assertFalse(values['L01-FR-1.door_open'])
        self.assertFalse(values['L01-FR-1.door_open_alarm'])
        self.assertFalse(values['L01-FR-1.high_temperature_alarm'])
        self.assertLess(values['L01-FR-1.room_temperature'], -17.0)

    def test_the_door_scenario_takes_a_cold_store_only_and_needs_the_tower(self):
        _, scenarios = running(TOWER, warm=0)
        with self.assertRaises(ScenarioError):
            scenarios.switch('cold_room_door', True, 'L03-VAV-2')
        _, standard = running(warm=0)
        with self.assertRaises(ScenarioError):
            standard.switch('cold_room_door', True)

    def test_a_defrost_warms_a_store_without_its_alarm(self):
        physics = SimpleBuilding(TOWER, start=WEDNESDAY)
        seen_defrost = False
        for _ in range(8 * 60):  # eight hours, a minute at a time: more than one defrost
            physics.step(60)
            values = physics.read()
            seen_defrost = seen_defrost or values['L01-CR-1.defrost_active']
            if values['L01-CR-1.defrost_active']:
                self.assertFalse(values['L01-CR-1.compressor_status'])
            self.assertFalse(values['L01-CR-1.high_temperature_alarm'], f'{physics.now:%H:%M}')
            self.assertLess(values['L01-CR-1.room_temperature'], 8.0 + 1.0)
        self.assertTrue(seen_defrost)

    def test_grow_lights_follow_their_hours_their_level_and_their_mode(self):
        night, _ = running(TOWER, hour=2.0, warm=600)
        self.assertFalse(night.read()['L01-GL-1.lights_on'])
        self.assertEqual(night.read()['L01-GL-1.light_level'], 0.0)
        day, _ = running(TOWER, hour=10.0, warm=600)
        values = day.read()
        self.assertTrue(values['L01-GL-1.lights_on'])
        self.assertAlmostEqual(values['L01-GL-1.light_level'], 350.0, delta=10)
        self.assertGreater(values['L01-GL-1.power'], 4.0)
        self.assertGreater(values['L01-GL-1.daily_light'], 0.0)
        day.apply('L01-GL-1.level', 20.0)
        day.step(60)
        self.assertAlmostEqual(day.read()['L01-GL-1.light_level'], 100.0, delta=5)
        day.apply('L01-GL-1.mode', 'Off')
        day.step(60)
        self.assertFalse(day.read()['L01-GL-1.lights_on'])
        night.apply('L01-GL-1.mode', 'On')
        night.step(60)
        self.assertTrue(night.read()['L01-GL-1.lights_on'])

    def test_ultraviolet_runs_only_enabled_lit_and_with_nobody_in_the_room(self):
        # In the evening the lights are still on and the hall has emptied.
        physics, _ = running(TOWER, hour=19.0, warm=600)
        values = physics.read()
        self.assertTrue(values['L01-GL-1.lights_on'])
        self.assertTrue(values['L01-GL-1.uv_on'])
        self.assertFalse(values['L01-GL-1.uv_lockout'])
        physics.apply('L01-GL-1.uv_enable', False)
        physics.step(60)
        self.assertFalse(physics.read()['L01-GL-1.uv_on'])
        # Never both, at any hour of a working day.
        day = SimpleBuilding(TOWER, start=WEDNESDAY)
        locked = False
        for _ in range(24 * 4):
            day.step(900)
            values = day.read()
            self.assertFalse(values['L01-GL-1.uv_on'] and values['L01-GL-1.uv_lockout'])
            if values['L01-GL-1.uv_on'] or values['L01-GL-1.uv_lockout']:
                self.assertTrue(values['L01-GL-1.lights_on'])
            locked = locked or values['L01-GL-1.uv_lockout']
        self.assertTrue(locked, 'the hall is never occupied with the lights on')

    def test_the_garden_reads_its_room_and_its_tank(self):
        physics, _ = running(TOWER, hour=10.0, warm=3600)
        values = physics.read()
        self.assertTrue(18 < values['L01-GDN-1.air_temperature'] < 32)
        self.assertTrue(40 < values['L01-GDN-1.humidity'] < 80)
        self.assertTrue(20 <= values['L01-GDN-1.tank_level'] <= 95)
        self.assertFalse(values['L01-GDN-1.low_tank_alarm'])
        self.assertFalse(values['L01-GDN-1.leak_detector'])

    def test_the_stores_and_the_lights_are_on_the_cafe_and_kitchen_meter(self):
        physics, _ = running(TOWER, hour=10.0, warm=1800)
        values = physics.read()
        loads = sum(values[f'{key}.power'] for key in ('L01-CR-1', 'L01-FR-1', 'L01-GL-1', 'L01-GL-2'))
        self.assertGreater(loads, 8.0)
        self.assertGreater(values['L01-EM-2.power'], loads)



class DemoBuildingTest(unittest.TestCase):
    """The nine-level building made to be shown: an auditorium level and a garden floor."""

    def test_it_is_nine_levels_with_the_plant_and_the_roof_brought_down(self):
        self.assertEqual(list(DEMO.levels), ['B2', 'B1', 'G', 'L01', 'L02', 'L03', 'L04', 'L10', 'RF'])
        self.assertEqual((DEMO.levels['L04'].name, DEMO.levels['L04'].plan), ('Garden floor', 'garden-floor'))
        self.assertEqual((DEMO.levels['L10'].name, DEMO.levels['L10'].floor_z), ('Plant floor', 23.0))
        self.assertEqual(DEMO.levels['RF'].floor_z, 28.0)
        self.assertEqual(DEMO.levels['L01'].plan, 'auditorium-level')
        # No floor overlaps the one above it.
        ordered = list(DEMO.levels.values())
        for below, above in zip(ordered, ordered[1:]):
            self.assertAlmostEqual(below.floor_z + below.height, above.floor_z, msg=f'{below.key} to {above.key}')
        # The tower is untouched: its Level 1 still has its café and its Level 4 is an office floor.
        self.assertEqual((TOWER.levels['L01'].plan, TOWER.levels['L04'].plan, TOWER.levels['L10'].name), ('level-1', 'office', 'Level 10'))

    def test_every_zone_of_the_new_floors_fits_the_building_and_none_overlaps(self):
        for level in ('L01', 'L04'):
            boxes = []
            for key in DEMO.levels[level].zones:
                xs = [x for x, _ in DEMO.zones[key].outline]
                ys = [y for _, y in DEMO.zones[key].outline]
                box = (min(xs), min(ys), max(xs), max(ys))
                self.assertTrue(0 <= box[0] and box[2] <= 48 and 0 <= box[1] and box[3] <= 30, key)
                # Clear of the core.
                self.assertFalse(box[0] < 33 and 15 < box[2] and box[1] < 21 and 9 < box[3], key)
                for other in boxes:
                    self.assertFalse(box[0] < other[2] and other[0] < box[2] and box[1] < other[3] and other[1] < box[3], key)
                boxes.append(box)

    def test_an_event_fills_the_auditorium_and_its_air_follows_within_minutes(self):
        physics, scenarios = running(DEMO, hour=10.0, warm=1800)
        before = physics.read()
        self.assertLess(before['L01-AUD-1.people_count'], 40)
        self.assertFalse(before['L01-AUD-1.event_active'])
        scenarios.switch('auditorium_event', True)
        physics.step(300)
        values = physics.read()
        self.assertTrue(values['L01-AUD-1.event_active'])
        self.assertGreater(values['L01-AUD-1.people_count'], 250)
        self.assertGreater(values['L01-VAV-1.zone_co2'], before['L01-VAV-1.zone_co2'] + 100)
        self.assertGreater(values['L01-AHU-1.outdoor_air_damper'], 90)
        self.assertGreater(values['L01-AUD-1.stage_lighting_power'], 10)
        self.assertGreater(values['L01-EM-1.power'], before['L01-EM-1.power'] + 15)
        scenarios.switch('auditorium_event', False)
        physics.step(1800)
        values = physics.read()
        self.assertLess(values['L01-AUD-1.people_count'], 40)
        self.assertEqual(values['L01-AUD-1.stage_lighting_power'], 0.0)

    def test_an_event_needs_an_auditorium(self):
        _, scenarios = running(warm=0)
        with self.assertRaises(ScenarioError):
            scenarios.switch('auditorium_event', True)

    def test_a_bed_waters_itself_between_five_under_and_five_over_its_setpoint(self):
        physics, _ = running(DEMO, hour=10.0, warm=600)
        physics.apply('L04-BED-1.moisture_setpoint', 70.0)
        physics.step(30)
        values = physics.read()
        self.assertTrue(values['L04-BED-1.valve_open'])
        self.assertGreater(values['L04-BED-1.water_flow'], 5)
        physics.step(600)
        values = physics.read()
        self.assertFalse(values['L04-BED-1.valve_open'])
        self.assertTrue(73 < values['L04-BED-1.soil_moisture'] < 78)
        self.assertEqual(values['L04-BED-1.water_flow'], 0.0)
        # Told to stay shut, it stays shut however dry the setpoint says it is.
        physics.apply('L04-BED-3.valve_mode', 'Closed')
        physics.apply('L04-BED-3.moisture_setpoint', 80.0)
        physics.step(120)
        self.assertFalse(physics.read()['L04-BED-3.valve_open'])

    def test_a_blocked_line_alarms_a_minute_after_its_valve_opens_and_the_bed_stays_dry(self):
        physics, scenarios = running(DEMO, hour=10.0, warm=600)
        scenarios.switch('irrigation_blocked', True, 'L04-BED-2')
        physics.apply('L04-BED-2.valve_mode', 'Open')
        physics.step(30)
        before = physics.read()
        self.assertTrue(before['L04-BED-2.valve_open'])
        self.assertFalse(before['L04-BED-2.no_flow_alarm'])
        physics.step(60)
        values = physics.read()
        self.assertTrue(values['L04-BED-2.no_flow_alarm'])
        self.assertEqual(values['L04-BED-2.water_flow'], 0.0)
        self.assertLessEqual(values['L04-BED-2.soil_moisture'], before['L04-BED-2.soil_moisture'] + 0.5)
        scenarios.switch('irrigation_blocked', False)
        physics.step(30)
        values = physics.read()
        self.assertFalse(values['L04-BED-2.no_flow_alarm'])
        self.assertGreater(values['L04-BED-2.water_flow'], 5)
        with self.assertRaises(ScenarioError):
            scenarios.switch('irrigation_blocked', True, 'L04-GL-1')

    def test_the_feed_is_dosed_back_to_its_strength_and_its_tanks_run_down(self):
        physics, _ = running(DEMO, hour=10.0, warm=600)
        start = physics.read()
        physics.apply('L04-NUT-1.conductivity_setpoint', 2.4)
        physics.step(30)
        self.assertTrue(physics.read()['L04-NUT-1.dosing_pump_status'])
        physics.step(600)
        values = physics.read()
        self.assertAlmostEqual(values['L04-NUT-1.feed_conductivity'], 2.4, delta=0.15)
        self.assertLess(values['L04-NUT-1.nutrient_a_level'], start['L04-NUT-1.nutrient_a_level'])
        self.assertFalse(values['L04-NUT-1.low_nutrient_alarm'])
        physics.apply('L04-NUT-1.ph_setpoint', 6.5)
        physics.step(900)
        values = physics.read()
        self.assertAlmostEqual(values['L04-NUT-1.feed_ph'], 6.5, delta=0.2)
        self.assertFalse(values['L04-NUT-1.ph_alarm'])

    def test_misting_holds_the_humidity_and_obeys_its_mode(self):
        physics, _ = running(DEMO, hour=10.0, warm=600)
        physics.apply('L04-MST-1.humidity_setpoint', 75.0)
        physics.step(20)
        self.assertTrue(physics.read()['L04-MST-1.mist_valve_open'])
        physics.step(600)
        self.assertTrue(68 < physics.read()['L04-MST-1.humidity'] < 82)
        physics.apply('L04-MST-1.mode', 'Off')
        physics.step(20)
        values = physics.read()
        self.assertFalse(values['L04-MST-1.mist_valve_open'])
        self.assertEqual(values['L04-MST-1.water_flow'], 0.0)

    def test_every_point_stays_in_its_range_through_a_day(self):
        physics = SimpleBuilding(DEMO, start=WEDNESDAY)
        for _ in range(48):
            physics.step(1800)
            for key, value in physics.read().items():
                spec = DEMO.points[key].spec
                bounds = spec.get('limits') or spec.get('range')
                if spec['type'] == 'number' and bounds:
                    self.assertTrue(bounds[0] - 0.01 <= value <= bounds[1] + 0.01, f'{key} = {value} at {physics.now:%H:%M}')
                elif spec['type'] == 'state':
                    self.assertIn(value, spec['states'], key)

    def test_the_garden_floor_has_its_cold_stores_lights_and_six_beds(self):
        physics, _ = running(DEMO, hour=13.0, warm=3600)
        values = physics.read()
        self.assertLess(abs(values['L04-CR-1.room_temperature'] - 3.0), 1.5)
        self.assertLess(abs(values['L04-FR-1.room_temperature'] - -20.0), 1.5)
        for n in range(1, 7):
            self.assertTrue(values[f'L04-GL-{n}.lights_on'])
            self.assertTrue(30 < values[f'L04-BED-{n}.soil_moisture'] < 80)
        self.assertGreater(values['L04-EM-1.power'], 20)


if __name__ == '__main__':
    unittest.main()
