"""Build a wheel that bundles an already built libzenith.

    python build_wheel.py --lib path/to/libzenith.dll --plat win_amd64

The wheel is smoke-tested by installing it into a throw-away virtualenv and
running a search, so a broken package never leaves this script.
"""
import argparse
import os
import shutil
import subprocess
import sys
import tempfile
import zipfile
from pathlib import Path

HERE = Path(__file__).resolve().parent


def run(*cmd, **kw):
    print("+", " ".join(map(str, cmd)))
    subprocess.run(list(map(str, cmd)), check=True, **kw)


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("--lib", required=True)
    ap.add_argument("--plat", required=True)
    ap.add_argument("--out", default=str(HERE / "dist"))
    a = ap.parse_args()

    lib = Path(a.lib)
    dest_dir = HERE / "zenith" / "_lib"
    shutil.rmtree(dest_dir, ignore_errors=True)
    dest_dir.mkdir(parents=True)
    shutil.copy2(lib, dest_dir / lib.name)
    (dest_dir / "__init__.py").write_text("")
    # What else is inside the library, and under which licences.
    run("go", "run", "./scripts/notices", "-o", dest_dir / "THIRD_PARTY_NOTICES.txt", cwd=HERE.parent.parent)
    shutil.rmtree(HERE / "build", ignore_errors=True)
    out = Path(a.out)
    shutil.rmtree(out, ignore_errors=True)
    env = dict(os.environ, ZENITH_PLAT=a.plat)
    # setuptools only packs a licence file that is inside the project folder.
    licence = HERE / "LICENSE"
    shutil.copy2(HERE.parent.parent / "LICENSE", licence)
    try:
        run(sys.executable, "-m", "build", "--wheel", "--outdir", out, cwd=HERE, env=env)
    finally:
        shutil.rmtree(dest_dir, ignore_errors=True)
        licence.unlink()
    wheel = next(out.glob("*.whl"))
    with zipfile.ZipFile(wheel) as z:
        if not any(n.endswith(".dist-info/licenses/LICENSE") for n in z.namelist()):
            sys.exit(f"{wheel.name} has no LICENSE")
    print("built", wheel.name)

    with tempfile.TemporaryDirectory() as td:
        venv = Path(td) / "venv"
        run(sys.executable, "-m", "venv", venv)
        py = venv / ("Scripts/python.exe" if sys.platform == "win32" else "bin/python")
        run(py, "-m", "pip", "install", "--quiet", "--no-index", wheel)
        # require_semantic: a wheel whose model or runtime is missing or unloadable
        # fails here, and so does one that loads them but ranks by words alone.
        smoke = (
            "import zenith;"
            "db=zenith.open(require_semantic=True);"
            "db.add('a','Users cannot sign in after the certificate expired.');"
            "db.add('b','The cafeteria menu changes every Monday.');"
            "assert db.search('authentication failure')[0]['id']=='a';"
            "print('smoke ok, semantic, library', zenith.library_info())"
        )
        env2 = {k: v for k, v in os.environ.items() if k != "ZENITH_LIB"}
        run(py, "-I", "-c", smoke, cwd=td, env=env2)


if __name__ == "__main__":
    main()
