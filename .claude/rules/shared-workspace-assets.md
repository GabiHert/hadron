# Shared workspace assets

Both Claude Code and Codex author workspace skills, agents and commands under
`.claude/skills/<name>/SKILL.md`, `.claude/agents/<name>.md` and
`.claude/commands/<name>.md`. Keep scripts and references beside the skill.
Use these same sources when changing, renaming or retiring an asset.

After an approved change, run `python3 scripts/sync-workspace-assets.py` from
this workspace. Run it again with `--check` and include the resulting Codex
adapters in the same change. A harness conductor runs these steps after the
author returns if the author cannot run commands. Preserve each role's tool
limits, workspace boundaries, review gates and required skills on both providers.
