Review the documentation for this project and use it to build the roadmap into slicer
slices using the slicer CLI.

1. Read the project's agent instructions, README, docs and source layout. Run
   `slicer ai instructions --rest` for the filing rules and `slicer import --skeleton` for
   this project's outline keys and sections. If there is no .slicer/ directory, ask the
   owner before running `slicer init`.
2. Read what is already tracked with `slicer goals --json --lean` and
   `slicer list --json --lean`, so nothing is filed twice.
3. Propose the goals the documentation states and the work it describes as bounded slices,
   each with dependencies, acceptance checks and scores, citing the document it comes from.
   Mark anything the documentation leaves open as a question; do not invent scope.
4. Stop and show the owner the proposal. Once it is agreed, write it as one outline, run
   `slicer import OUTLINE --dry-run --json`, fix every problem, then
   `slicer import OUTLINE --render --json` and `slicer check --json`. Record agreed goals with
   `slicer prose edit goals --file GOALS --render`.
5. Do not implement, commit or push.
