# Fork patches to upstream core

This fork keeps its own features under `internal/ext/`, `internal/ext/extstate/migrations/`
and `webui/src/features/ext*/` (see `doc/ext-design.md`). Every change to an upstream file
outside those paths must be listed here so upstream changes can be cherry-picked with
known conflict points.

| File | Function / area | Purpose | Requirement |
|---|---|---|---|
| `.gitignore` | — | ignore local data snapshots (`/snapshot-*/`) | R0 |
| `scripts/af-verify.sh` | — | af verification entry point (new file) | R0 |

Upstream base: v1.4.1 (`8e9f74e`).
