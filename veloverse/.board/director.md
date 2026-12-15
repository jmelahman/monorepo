# Veloverse: director brief

**What it's for.** Veloverse is a free, open-source indoor cycling sim in Unreal 5. The goal is an immersive, lifelike world to ride through: real places (Chicago's 606 and Lakefront Trail turning into Big Sur's Highway 1, plus forest, alpine, heath and snow islands). Modded Skyrim is the minimum bar; the aim is a AAA environment.

**Two tracks, equal weight.**
- **Environment**: the look of the hub world `/Game/World/L_World` (coast, city, grass, light, rocks).
- **Life**: traffic, parked cars, harbour boats, gulls, sheep on the Moor, pedestrians and cyclists in town, wind in trees and grass.
- Supporting lanes: **Tech** (pipeline, tooling, sandbox), **Release** (packages, Windows, distribution).

**What good looks like.** Every visual change comes back as stills: full-res foreground crops beside the last version and the reference, with a note on what changed and why. Gemini's review sits beside Claude's (`scripts/gemini_review.sh`), and a visual step needs both to sign off. No crashes, fast iteration, real frames.

**How work runs.** Unreal is one resource (one editor, one GPU): every build is a job on resource `unreal`, one at a time. Workers each work in their own worktree, commit their own paths (Conventional Commits, scope `veloverse`), and never push. Performance comes later; it doesn't cap density or quality today.

**The user decides:** taste (any look call between options), scope (new features vs. world quality), spending (Fab assets: the director lists what it needs, and another agent fetches them), releases and packages, pushes, and branch merges.

**Sources of truth.** `AGENTS.md` (rules), `plans/roadmap.md` and `plans/aaa-gap-review.md` (being turned into tickets), `.ai/engine-notes.md` (detail).
