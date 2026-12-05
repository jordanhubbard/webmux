"""Prepare a diagnostic namespace overlay for cmd/build's private source stage.

Usage: python3 prepare-namespace-overlay.py CLEAN_CHECKOUT FRESH_ABSOLUTE_OUTPUT
Only the owned build stage changes; tracked source and original qualifier stay intact.
The binaries mark source modified and must contain the generated service name.
"""
import hashlib
import json
from pathlib import Path
import secrets
import subprocess
import sys

if len(sys.argv) != 3:
    raise SystemExit("usage: prepare-namespace-overlay.py CLEAN_CHECKOUT FRESH_ABSOLUTE_OUTPUT")
repository = Path(sys.argv[1]).resolve(strict=True)
output = Path(sys.argv[2])
if not output.is_absolute():
    raise SystemExit("output must be absolute")
if subprocess.check_output(["git", "status", "--porcelain"], cwd=repository):
    raise SystemExit("commit source before native qualification")
head = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=repository, text=True).strip()
helper = repository / "webmux/server/cmd/build/main.go"
original = helper.read_text()
service = "_wm" + secrets.token_hex(4) + "._tcp"
old = 'const NodeService = "_webmux-node._tcp"'
new = "const NodeService = " + json.dumps(service)
node_source = repository / "webmux/server/internal/discovery/nodes.go"
if node_source.read_text().count(old) != 1:
    raise SystemExit("node service anchor changed; inspect before adapting")
anchor = '\tfor name, source := range map[string]string{"web": web, "config.defaults": defaults} {'
command_anchor = '\tcommand := exec.Command("go", "build",'
return_anchor = '\treturn command.Run()'
if any(original.count(value) != 1 for value in (anchor, command_anchor, return_anchor)):
    raise SystemExit("build helper anchors changed; inspect before adapting")
hook = '''\t// Diagnostic only: isolate this owned stage's node service namespace.
\tnodePath := filepath.Join(stage, "internal", "discovery", "nodes.go")
\tnodeSource, err := os.ReadFile(nodePath)
\tif err != nil { return err }
\tisolated := strings.Replace(string(nodeSource), %s, %s, 1)
\tif isolated == string(nodeSource) { return errors.New("namespace control source anchor missing") }
\tif err := os.WriteFile(nodePath, []byte(isolated), 0600); err != nil { return err }
''' % (json.dumps(old), json.dumps(new))
modified = original.replace(anchor, hook + anchor)
modified = modified.replace(command_anchor, '\tobserved.modified = "true" // Diagnostic overlay: not exact-source admission.\n' + command_anchor)
modified = modified.replace(return_anchor, '''\tif err := command.Run(); err != nil { return err }
\tcompiled, err := os.ReadFile(output)
\tif err != nil { return err }
\tif !strings.Contains(string(compiled), %s) { return errors.New("compiled namespace control not applied") }
\treturn nil''' % json.dumps(service))
output.mkdir(mode=0o700, exist_ok=False)
source = output / "build-main.go"
source.write_text(modified)
source.chmod(0o600)
overlay = output / "overlay.json"
overlay.write_text(json.dumps({"Replace": {str(helper): str(source)}}, indent=2))
overlay.chmod(0o600)
metadata = {"head": head, "node_service": service,
            "scope": "Diagnostic namespace-only runtime change in owned stage; binaries mark modified source; original qualifier predicates unchanged; not exact-source admission.",
            "original_build_helper_sha256": hashlib.sha256(original.encode()).hexdigest(),
            "overlay_build_helper_sha256": hashlib.sha256(source.read_bytes()).hexdigest(),
            "overlay_json_sha256": hashlib.sha256(overlay.read_bytes()).hexdigest()}
meta = output / "metadata.json"
meta.write_text(json.dumps(metadata, indent=2))
meta.chmod(0o600)
print(json.dumps({"overlay": str(overlay), "metadata": str(meta), "node_service": service}))
