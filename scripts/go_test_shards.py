#!/usr/bin/env python3
"""Partition Go test functions into complete, deterministic test-runner shards."""

from __future__ import annotations

import argparse
import re
import sys

TEST_NAME = re.compile(r"Test[A-Za-z0-9_]+\Z")


def patterns(names: list[str], count: int) -> list[str]:
    if count < 1:
        raise ValueError("shard count must be positive")
    if any(not TEST_NAME.fullmatch(name) for name in names):
        raise ValueError("test listing contains an invalid Go test name")
    if len(names) != len(set(names)):
        raise ValueError("test listing contains duplicate Go test names")
    if not names:
        raise ValueError("test listing is empty")
    buckets = [names[index::count] for index in range(count)]
    return ["^(" + "|".join(bucket) + ")$" for bucket in buckets if bucket]


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("shards", type=int)
    args = parser.parse_args()
    try:
        result = patterns([line.strip() for line in sys.stdin if line.strip()], args.shards)
    except ValueError as error:
        print(error, file=sys.stderr)
        return 2
    print("\n".join(result))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
