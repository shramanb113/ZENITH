"""Builds a platform wheel that bundles the native library.

The library is loaded with ctypes, so the wheel does not depend on the Python
version or ABI: it is tagged py3-none-<platform>. Set ZENITH_PLAT to the wheel
platform tag (win_amd64, manylinux2014_x86_64, macosx_11_0_arm64, ...) and put
the library in zenith/_lib/ first (see build_wheel.py).
"""
import os
import sys

from setuptools import setup

try:
    from wheel.bdist_wheel import bdist_wheel as _bdist_wheel
except ImportError:  # building an sdist only
    _bdist_wheel = None

cmdclass = {}
if _bdist_wheel is not None:

    class bdist_wheel(_bdist_wheel):
        def finalize_options(self):
            super().finalize_options()
            self.root_is_pure = False  # contains a native library

        def get_tag(self):
            plat = os.environ.get("ZENITH_PLAT")
            if not plat:
                sys.exit("ZENITH_PLAT is not set; refusing to build an untagged binary wheel "
                         "(it would install on platforms the bundled library cannot run on).")
            return "py3", "none", plat

    cmdclass["bdist_wheel"] = bdist_wheel

setup(cmdclass=cmdclass)
