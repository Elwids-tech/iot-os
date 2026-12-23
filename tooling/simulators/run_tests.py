#!/usr/bin/env python3
"""Run the simulator tests in processes of their own, several at a time.

`python -m unittest discover` runs them in one process, and most of their time is one
processor simulating a building's day: six to nine minutes in CI. This finds the same
tests, gives each test class a process of its own and runs as many at once as the
machine has processors. In the files that simulate whole days every test gets its own
process, because one class of them took as long as all the rest together. A process
that fails prints its whole output.

It fails when the processes together ran a different number of tests than discovery
found, so a class that ran nothing cannot pass unseen.

    python tooling/simulators/run_tests.py [--jobs N]

`python -m unittest discover -s tooling/simulators -p 'test_*.py'` still runs them all
in one process, and `python -m unittest test_bms_physics.DayTest` from this directory
runs one class.
"""
from __future__ import annotations

import argparse
import os
import re
import subprocess
import sys
import time
import unittest
from concurrent.futures import ThreadPoolExecutor, as_completed
from pathlib import Path

HERE = Path(__file__).resolve().parent

# These simulate whole days: each of their tests gets a process of its own. They share
# no set-up beyond building the model, which takes about a second.
ONE_TEST_EACH = ("test_bms_physics", "test_bms_scenarios", "test_bms_controls")

# These hold the long tests: starting them first keeps the longest from being the last
# one to start.
SLOW_FIRST = (*ONE_TEST_EACH, "test_bms_server")

RAN = re.compile(r"^Ran (\d+) tests? in ", re.MULTILINE)


def units(suite: unittest.TestSuite, one_test_each: tuple[str, ...] = ONE_TEST_EACH) -> dict[str, int]:
    """What each process runs, with how many tests it holds.

    A test class as `module.Class`, or one test as `module.Class.test` in the modules
    of `one_test_each`.
    """
    found: dict[str, int] = {}
    for entry in suite:
        if isinstance(entry, unittest.TestSuite):
            for name, count in units(entry, one_test_each).items():
                found[name] = found.get(name, 0) + count
        else:
            kind = type(entry)
            name = f"{kind.__module__}.{kind.__qualname__}"
            if kind.__module__ in one_test_each:
                name += f".{entry._testMethodName}"
            found[name] = found.get(name, 0) + 1
    return found


def ordered(names: list[str]) -> list[str]:
    """What the slow modules hold first, the rest in name order."""
    def rank(name: str) -> tuple[int, str]:
        module = name.split(".", 1)[0]
        return (SLOW_FIRST.index(module) if module in SLOW_FIRST else len(SLOW_FIRST), name)
    return sorted(names, key=rank)


def ran(output: str) -> int:
    """How many tests a unittest process says it ran."""
    return sum(int(count) for count in RAN.findall(output))


def run_unit(name: str, directory: Path) -> tuple[str, int, str, float]:
    started = time.monotonic()
    done = subprocess.run(
        [sys.executable, "-m", "unittest", name],
        cwd=directory, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, check=False,
    )
    return name, done.returncode, done.stdout, time.monotonic() - started


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--jobs", type=int, default=os.cpu_count() or 1, help="processes at a time (default: one per processor)")
    parser.add_argument("--directory", type=Path, default=HERE, help=argparse.SUPPRESS)
    arguments = parser.parse_args(argv)
    directory = arguments.directory.resolve()

    found = units(unittest.TestLoader().discover(str(directory), pattern="test_*.py"))
    broken = sorted(name for name in found if name.startswith("unittest."))
    if broken or not found:
        print("The tests could not be loaded. See why with:", file=sys.stderr)
        print(f"  python -m unittest discover -s {directory} -p 'test_*.py'", file=sys.stderr)
        return 1

    started = time.monotonic()
    failed: list[str] = []
    total = 0
    jobs = max(1, arguments.jobs)
    with ThreadPoolExecutor(max_workers=jobs) as pool:
        running = [pool.submit(run_unit, name, directory) for name in ordered(list(found))]
        for finished in as_completed(running):
            name, code, output, seconds = finished.result()
            count = ran(output)
            total += count
            if code != 0 or count != found[name]:
                failed.append(name)
                print(f"FAILED  {name}  ran {count} of {found[name]} tests in {seconds:.1f}s", flush=True)
                print(output, flush=True)
            else:
                print(f"ok      {name}  {count} tests in {seconds:.1f}s", flush=True)

    expected = sum(found.values())
    print(f"\nRan {total} of {expected} tests in {time.monotonic() - started:.1f}s, {jobs} at a time.")
    if failed or total != expected:
        print("FAILED: " + ", ".join(sorted(failed)) if failed else "FAILED: the count of tests run differs from the tests found")
        return 1
    print("OK")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
