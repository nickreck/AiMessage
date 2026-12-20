from __future__ import annotations

import unittest

from evalkit.stats import sign_test, unit_weights, weighted_mean, weighted_quantile, wilson


class StatsTest(unittest.TestCase):
    def test_wilson_eight_of_ten(self):
        low, high = wilson(0.8, 10)
        self.assertAlmostEqual(low, 0.490, places=3)
        self.assertAlmostEqual(high, 0.943, places=3)

    def test_wilson_edges(self):
        self.assertEqual(wilson(0.5, 0), (None, None))
        low, high = wilson(0.0, 5)
        self.assertEqual(low, 0.0)
        self.assertAlmostEqual(high, 0.434, places=3)
        low, high = wilson(1.0, 5)
        self.assertAlmostEqual(low, 0.566, places=3)
        self.assertEqual(high, 1.0)

    def test_sign_test(self):
        self.assertEqual(sign_test(5, 0), 0.0625)  # 2 * (1/2)^5
        self.assertEqual(sign_test(0, 5), 0.0625)
        self.assertEqual(sign_test(0, 0), 1.0)
        self.assertEqual(sign_test(3, 3), 1.0)  # 2 * 42/64 capped at 1
        self.assertAlmostEqual(sign_test(9, 1), 2 * 11 / 1024)

    def test_unit_weights(self):
        pairs = unit_weights([("a", 1.0), ("a", 3.0), ("b", 10.0)])
        self.assertEqual(pairs, [(0.5, 1.0), (0.5, 3.0), (1.0, 10.0)])
        # mean of unit means: (2 + 10) / 2
        self.assertEqual(weighted_mean(pairs), 6.0)
        self.assertIsNone(weighted_mean([]))

    def test_weighted_quantile_nearest_rank(self):
        self.assertIsNone(weighted_quantile([], 0.5))
        equal = [(1.0, v) for v in [5.0, 1.0, 3.0, 2.0, 4.0]]
        self.assertEqual(weighted_quantile(equal, 0.5), 3.0)
        self.assertEqual(weighted_quantile(equal, 0.85), 5.0)
        self.assertEqual(weighted_quantile(equal, 0.8), 4.0)
        # One heavy value carries the median.
        self.assertEqual(weighted_quantile([(0.25, 1.0), (0.25, 2.0), (1.0, 9.0)], 0.5), 9.0)


if __name__ == "__main__":
    unittest.main()
