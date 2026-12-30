"""Exercise the parts of the ESP32 Wi-Fi setup and status light that need no board."""
import ctypes as c
from pathlib import Path
import struct
import subprocess
import tempfile
import unittest

SETUP = Path(__file__).resolve().parents[2] / "firmware/wifi-setup"
ADDRESS = bytes([192, 168, 73, 1])
OFF, OPEN, JOINING, CLOCK, BROKER, ONLINE, ATTENTION = range(7)


class Network(c.Structure):
    _fields_ = [("ssid", c.c_char * 33), ("password", c.c_char * 65)]


class Colour(c.Structure):
    _fields_ = [("red", c.c_uint8), ("green", c.c_uint8), ("blue", c.c_uint8)]


def query(name=b"captive.example.com", kind=1, flags=0x0100, questions=1, extra=b""):
    labels = b"".join(bytes([len(part)]) + part for part in name.split(b"."))
    return struct.pack("!6H", 0x1234, flags, questions, 0, 0, 0) + labels + struct.pack("!BHH", 0, kind, 1) + extra


class WifiSetupTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.directory = tempfile.TemporaryDirectory()
        library = Path(cls.directory.name) / "setup.so"
        subprocess.run(["cc", "-std=c11", "-Wall", "-Wextra", "-Werror", "-shared", "-fPIC",
                        str(SETUP / "wifi_core.c"), str(SETUP / "light.c"), "-o", str(library)], check=True)
        cls.lib = c.CDLL(str(library))
        cls.lib.iotos__wifi_valid.restype = cls.lib.iotos__wifi_readable.restype = c.c_bool
        cls.lib.iotos__wifi_dns_reply.argtypes = [c.c_char_p, c.c_size_t, c.c_void_p, c.c_size_t, c.c_char_p]
        cls.lib.iotos__wifi_remember.argtypes = [c.c_void_p, c.c_size_t, c.POINTER(Network), c.c_bool]
        cls.lib.iotos__wifi_forget.argtypes = [c.c_void_p, c.c_size_t, c.c_char_p]
        for name in ("dns_reply", "remember", "forget"):
            getattr(cls.lib, "iotos__wifi_" + name).restype = c.c_size_t
        cls.lib.iotos_light_at.argtypes = [c.c_int, c.c_uint32]
        cls.lib.iotos_light_at.restype = Colour

    @classmethod
    def tearDownClass(cls):
        cls.directory.cleanup()

    def setUp(self):
        # One entry more than the list may hold, to notice a write past its end.
        self.list, self.count = (Network * 6)(), 0
        self.list[5].ssid = b"guard"

    def tearDown(self):
        self.assertEqual(self.list[5].ssid, b"guard")

    def remember(self, ssid, password, joined):
        self.count = self.lib.iotos__wifi_remember(self.list, self.count, c.byref(Network(ssid, password)), joined)

    def names(self):
        return [(entry.ssid, entry.password) for entry in self.list[:self.count]]

    def reply(self, data, size=512):
        out = c.create_string_buffer(b"\xee" * 520, 520)
        length = self.lib.iotos__wifi_dns_reply(data, len(data), out, size, ADDRESS)
        self.assertEqual(out.raw[max(length, 0):].strip(b"\xee"), b"")
        return out.raw[:length]

    def test_the_newest_network_comes_first_and_the_oldest_makes_room(self):
        for name in b"abcdefg":
            self.remember(bytes([name]), b"password", True)
        self.assertEqual([ssid for ssid, _ in self.names()], [b"g", b"f", b"e", b"d", b"c"])

    def test_a_mistyped_password_never_replaces_the_one_that_works(self):
        self.remember(b"home", b"works-well", True)
        self.remember(b"home", b"mistyped", False)
        self.assertEqual(self.names(), [(b"home", b"mistyped"), (b"home", b"works-well")])

    def test_a_password_that_works_replaces_the_others(self):
        self.remember(b"home", b"old-password", True)
        self.remember(b"office", b"password", True)
        self.remember(b"home", b"mistyped", False)
        self.remember(b"home", b"new-password", True)
        self.assertEqual(self.names(), [(b"home", b"new-password"), (b"office", b"password")])

    def test_saving_the_same_network_again_keeps_one_entry_in_a_full_list(self):
        for name in b"abcde":
            self.remember(bytes([name]), b"password", True)
        self.remember(b"a", b"password", False)
        self.assertEqual([ssid for ssid, _ in self.names()], [b"a", b"e", b"d", b"c", b"b"])

    def test_forgetting_takes_out_every_password_for_the_name(self):
        self.remember(b"home", b"works-well", True)
        self.remember(b"office", b"password", True)
        self.remember(b"home", b"mistyped", False)
        self.count = self.lib.iotos__wifi_forget(self.list, self.count, b"home")
        self.assertEqual(self.names(), [(b"office", b"password")])
        self.assertEqual(self.list[1].password, b"")

    def test_network_names_and_passwords_are_checked(self):
        for ssid, password in ((b"home", b"12345678"), (b"home", b""), (b"n" * 32, b"p" * 63), (b"home", b"aF" * 32)):
            self.assertTrue(self.lib.iotos__wifi_valid(ssid, password), (ssid, password))
        for ssid, password in ((b"", b"12345678"), (b"n" * 33, b"12345678"), (b"home", b"1234567"),
                               (b"home", b"g" * 64), (b"home", b"a" * 65)):
            self.assertFalse(self.lib.iotos__wifi_valid(ssid, password), (ssid, password))

    def test_only_names_that_can_be_shown_are_listed(self):
        for name in ("Example’s iPhone", "Café 2.4", "網路", "🏭"):
            self.assertTrue(self.lib.iotos__wifi_readable(name.encode()), name)
        for name in (b"", b"tab\t", b"\xff\xfe", b"cut \xe2\x80", b"\xc0\xaf", b"\xed\xa0\x80", b"\x7f"):
            self.assertFalse(self.lib.iotos__wifi_readable(name), name)

    def test_every_name_leads_to_the_setup_page(self):
        asked = query()
        answer = self.reply(asked)
        self.assertEqual(struct.unpack("!6H", answer[:12]), (0x1234, 0x8500, 1, 1, 0, 0))
        self.assertEqual(answer[12:len(asked)], asked[12:])
        self.assertEqual(answer[len(asked):], b"\xc0\x0c" + struct.pack("!HHIH", 1, 1, 0, 4) + ADDRESS)

    def test_an_ipv6_question_gets_no_records_and_edns_is_left_out(self):
        self.assertEqual(self.reply(query(kind=28))[6:8], b"\0\0")
        self.assertEqual(self.reply(query(extra=b"\0\0\x29\x10\0\0\0\0\0\0\0")), self.reply(query()))

    def test_other_packets_get_no_answer(self):
        for packet in (query(flags=0x8000), query(flags=0x2800), query(questions=0), query(questions=2),
                       query(name=b".".join([b"a" * 63] * 4)), query()[:12] + b"\xc0\x0c\0\1\0\1"):
            self.assertEqual(self.reply(packet), b"")
        for length in range(len(query())):
            self.assertEqual(self.reply(query()[:length]), b"")
        self.assertEqual(self.reply(query(), size=len(query()) + 15), b"")

    def test_every_state_has_its_own_rhythm(self):
        # What a single-colour LED shows: how often it lights up in 18 seconds, and for how long.
        rhythms = set()
        for light in (OPEN, JOINING, CLOCK, BROKER, ATTENTION):
            on = [any((k.red, k.green, k.blue)) for k in (self.lib.iotos_light_at(light, ms) for ms in range(0, 18000, 5))]
            starts = sum(now and not before for before, now in zip([False] + on, on))
            self.assertTrue(any(on) and not all(on))
            rhythms.add((starts, sum(on)))
        self.assertEqual(len(rhythms), 5)

    def test_online_is_shown_for_three_seconds(self):
        self.assertEqual(self.lib.iotos_light_at(ONLINE, 2999).green, 255)
        self.assertEqual(self.lib.iotos_light_at(ONLINE, 3000).green, 0)
        self.assertEqual(self.lib.iotos_light_at(ONLINE, 2**32 - 1).green, 0)
        self.assertEqual(self.lib.iotos_light_at(OFF, 0).red, 0)


if __name__ == "__main__":
    unittest.main()
