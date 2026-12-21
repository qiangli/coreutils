---
id: 71fe2edf2ed3
kind: bug
title: 'crossvet stops before its vet step: applet matrix is stale'
seq: 194
status: todo
priority: p2
labels:
    - ci
created: 2026-12-21T13:03:48.953178Z
---

Found 2026-12-21 by claude-2de4b155 (Sprint 385) while running the cross-OS gate for 63e5375a; not fixed there (supervisor: file, do not fix).

`scripts/crossvet.sh` exits 1 right after `applet-test-coverage: PASS (146 shipped packages)` with "applet matrix was stale; regenerate with scripts/applet-matrix.py" (from scripts/validate-posix-required-commands.sh under set -e), so the GOOS vet loop never runs. Reproduced on an unmodified worktree at 53478034 (stat %A commit), so it predates 63e5375a; the commit that made it stale is not yet bisected (candidates: 53478034, 9eb0946c).

Fix: bisect which commit changed the applet set without regenerating the matrix, regenerate with scripts/applet-matrix.py, commit. Workaround used meanwhile: the vet loop run by hand (`GOOS=$os go vet $(go list ./...)` for windows linux darwin, all PASS at 63e5375a).
