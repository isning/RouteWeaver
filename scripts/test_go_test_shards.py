import unittest

from go_test_shards import patterns


class GoTestShardTests(unittest.TestCase):
    def test_partition_is_disjoint_complete_and_deterministic(self):
        names = [f"TestCase{i}" for i in range(17)]
        shards = patterns(names, 4)
        self.assertEqual(shards, patterns(names, 4))
        assigned = [name for pattern in shards for name in pattern[2:-2].split("|")]
        self.assertCountEqual(assigned, names)
        self.assertEqual(len(shards), 4)

    def test_invalid_inventory_or_shard_count_fails_closed(self):
        for names, count in (([], 2), (["TestA", "TestA"], 2), (["bad"], 1), (["TestA"], 0)):
            with self.subTest(names=names, count=count), self.assertRaises(ValueError):
                patterns(names, count)


if __name__ == "__main__":
    unittest.main()
