"""Deterministic statistics: unit weighting, weighted quantiles, Wilson
intervals and the exact sign test."""
from __future__ import annotations

import math
from collections import Counter
from typing import Hashable, List, Optional, Sequence, Tuple

Z95 = 1.959963984540054


def unit_weights(entries: Sequence[Tuple[Hashable, float]]) -> List[Tuple[float, float]]:
    """Turn (unit, value) entries into (weight, value) pairs.

    Every unit has total weight 1, split equally over its entries, so a unit
    with 200 entries counts as much as one with 2.
    """
    counts = Counter(unit for unit, _ in entries)
    return [(1.0 / counts[unit], value) for unit, value in entries]


def weighted_mean(pairs: Sequence[Tuple[float, float]]) -> Optional[float]:
    total = math.fsum(w for w, _ in pairs)
    if total <= 0:
        return None
    return math.fsum(w * v for w, v in pairs) / total


def weighted_quantile(pairs: Sequence[Tuple[float, float]], q: float) -> Optional[float]:
    """Nearest-rank weighted quantile: the smallest value whose cumulative
    weight reaches q of the total."""
    if not pairs:
        return None
    ordered = sorted(pairs, key=lambda p: (p[1], p[0]))
    total = math.fsum(w for w, _ in ordered)
    target = q * total - 1e-12
    cumulative = 0.0
    for weight, value in ordered:
        cumulative += weight
        if cumulative >= target:
            return value
    return ordered[-1][1]


def wilson(share: float, n: int, z: float = Z95) -> Tuple[Optional[float], Optional[float]]:
    """Wilson score interval for an observed share out of n."""
    if n <= 0:
        return None, None
    z2 = z * z
    denominator = 1 + z2 / n
    centre = (share + z2 / (2 * n)) / denominator
    half = z * math.sqrt(share * (1 - share) / n + z2 / (4 * n * n)) / denominator
    return max(0.0, centre - half), min(1.0, centre + half)


def sign_test(wins: int, losses: int) -> float:
    """Exact two-sided sign test p-value (ties left out beforehand)."""
    n = wins + losses
    if n == 0:
        return 1.0
    k = min(wins, losses)
    tail = sum(math.comb(n, i) for i in range(k + 1)) / 2 ** n
    return min(1.0, 2 * tail)
