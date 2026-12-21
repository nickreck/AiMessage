"""evalkit's tests.

The suite must run as `python3 -m unittest discover -s tests -t .` from the
evalkit directory without setting PYTHONPATH (some sandboxes cannot set an
environment variable in front of a command). This project's src is always put
first on the import path, so the tests never run against another evalkit that
happens to be installed.
"""
from __future__ import annotations

import os
import sys

sys.path.insert(0, os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), "src"))
