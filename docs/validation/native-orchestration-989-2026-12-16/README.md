# Native orchestration exact-source receipt (#989), 2026-12-16

`receipt.json` was produced at source `188e140d` with a clean tree on
linux/amd64 (Go 1.27.5) by:

```bash
python3 scripts/qualify-native-orchestration.py --output receipt.json
```

All 10 ledger workflows passed (31 native Go tests, `-race -count=1`). This is
native-test evidence for one host and one source. It is not real-agent adoption
(`realAgentAdoption: false`), host-reboot recovery or MAC-joined acceptance. The
11 gaps in `openGaps` stay open under their tracking issues.
