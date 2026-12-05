Get started with slicer in this project.

1. Read the project's agent instructions (AGENTS.md, CLAUDE.md or similar) and its README.
2. Run `slicer ai instructions --rest` for the planning, filing and claim rules. If the
   slicer skill is not loaded, run `slicer ai instructions` instead.
3. Read the roadmap through the CLI, never from .slicer/ files: `slicer goals --json --lean`,
   `slicer status --json --lean` and `slicer next --ready --json --lean`.
4. If there is no .slicer/ directory, the project has no roadmap yet: ask the owner before
   running `slicer init`, then run `slicer ai build-roadmap`.
5. Stop there. Summarize the goals, the next ready slice and anything blocked, and ask the
   owner what to work on. Do not claim, edit or commit anything until the owner asks.
