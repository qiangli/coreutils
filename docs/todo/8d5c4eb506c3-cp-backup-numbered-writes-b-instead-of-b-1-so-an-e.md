---
id: 8d5c4eb506c3
kind: bug
title: cp --backup=numbered writes B~ instead of B.~1~, so an earlier backup is lost
seq: 195
status: todo
priority: p0
labels:
    - coreutils
created: 2026-12-25T00:36:27.469034Z
---

Command, in an empty folder with A and B present:

    cp --backup=numbered A B

Expected (GNU cp, documented): the old B becomes B.~1~, the next run makes B.~2~.
Seen (rc.60): the old B becomes B~, exit 0. The second run overwrites B~, so the first backup is gone and nothing says so.

Fix: serve the documented controls of --backup (none/off, numbered/t, existing/nil, simple/never) and VERSION_CONTROL, or refuse a control that is not served. One test per control.
