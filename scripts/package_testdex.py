"""Build a portable testdex zipapp with the pure Python implementation of PyYAML."""
import hashlib
import io
from pathlib import Path
import sys
import tarfile
import tomllib
import urllib.request
import zipfile

src, output = map(Path, sys.argv[1:])
project = tomllib.loads((src / "pyproject.toml").read_text())
url = ("https://files.pythonhosted.org/packages/e8/84/"
       "61687654a726c5a28b92f74c70745ee9bf769167e0222135399fe183abbe/pyyaml-6.0.5.tar.gz")
with urllib.request.urlopen(url, timeout=60) as response:
    data = response.read()
if hashlib.sha256(data).hexdigest() != "0a4ff1cc504d5eb9d6b29df2b701379809d9a98a6d30c09a0ae135feb9b3b5f4":
    raise SystemExit("PyYAML source checksum mismatch")

app = output / "testdex-app"
app.write_bytes(b"#!/usr/bin/env python3\n")
with zipfile.ZipFile(app, "a", compression=zipfile.ZIP_DEFLATED) as archive:
    archive.writestr("__main__.py", "from testdex import main\nraise SystemExit(main())\n")
    for module in project["tool"]["setuptools"]["py-modules"]:
        archive.write(src / f"{module}.py", f"{module}.py")
    with tarfile.open(fileobj=io.BytesIO(data)) as source:
        (output / "PyYAML-LICENSE").write_bytes(source.extractfile("pyyaml-6.0.5/LICENSE").read())
        for member in source:
            if member.name.startswith("pyyaml-6.0.5/lib/yaml/") and member.name.endswith(".py"):
                archive.writestr(member.name.split("/", 2)[2], source.extractfile(member).read())
app.chmod(0o755)
