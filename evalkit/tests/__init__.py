"""evalkit's tests.

The suite must run as `python3 -m unittest discover -s tests -t .` from the
evalkit directory without setting PYTHONPATH (some sandboxes cannot set an
environment variable in front of a command), so put src on the import path
when evalkit is not already importable.
"""
from __future__ import annotations

import importlib.util
import os
import sys

if importlib.util.find_spec("evalkit") is None:
    sys.path.insert(0, os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), "src"))
