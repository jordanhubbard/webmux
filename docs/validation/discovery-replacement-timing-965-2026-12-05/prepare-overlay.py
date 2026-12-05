"""Prepare an opt-in transport probe without writing into the Go package."""
import hashlib
import json
from pathlib import Path
import sys

if len(sys.argv) != 2:
    raise SystemExit("usage: prepare-overlay.py FRESH_ABSOLUTE_PRIVATE_DIRECTORY")
output = Path(sys.argv[1])
if not output.is_absolute():
    raise SystemExit("output must be absolute")
output.mkdir(mode=0o700, exist_ok=False)
fixture = Path(__file__).with_name("probe_test.go.txt")
source = output / "probe_test.go"
source.write_bytes(fixture.read_bytes())
source.chmod(0o600)
repository = Path(__file__).resolve().parents[3]
virtual = repository / "webmux/server/internal/discovery/qualification_replacement_test.go"
if virtual.exists():
    raise SystemExit("virtual probe path already exists; preserve it")
overlay = output / "overlay.json"
overlay.write_text(json.dumps({"Replace": {str(virtual): str(source)}}, indent=2))
overlay.chmod(0o600)
print(json.dumps({"overlay": str(overlay), "report": str(output / "native-report.json"),
                  "fixture_sha256": hashlib.sha256(source.read_bytes()).hexdigest()}))
