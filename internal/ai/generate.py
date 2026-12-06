#!/usr/bin/env python3
"""Dump the text of the Python slicer's `ai.py` for slicer-go.

Usage: python3 -I -B generate.py --py-src SRC --out DIR

SRC is the Python checkout's `src` directory. Two directories come out under DIR:

- `prompts/`: each module-level constant of `slicer.ai` whose name is upper case.
  A str goes to `NAME.txt`, exactly as it is; an int, tuple, list or dict goes to
  `NAME.json` (a tuple as a JSON array, a dict in its key order). slicer-go embeds
  these files as `internal/ai/prompts/` and ports only the assembly around them.
- `golden/`: what the Python functions print for fixed arguments. slicer-go's tests
  compare its own assembly with these files byte for byte; they are committed as
  `internal/ai/testdata/python/`.

The Python checkout is never written to. Run the script again after a change in
`ai.py`: a test regenerates both directories into a temporary directory and fails
when they differ from the committed ones.
"""

import argparse
import json
import os
import sys

# A sample role matrix section: the generic text takes none, the project text takes
# the project's own render. The Go test reads this file instead of repeating it.
ROLES_SAMPLE = "### Example\n\nOne row for each role.\n\n"

# Constants that repeat another constant's text under a lookup key.
SKIP = {"PROMPTS"}


def write(path, text):
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(path, "w", encoding="utf-8", newline="") as handle:
        handle.write(text)


def dump_json(value):
    return json.dumps(value, ensure_ascii=False, indent=1) + "\n"


def prompts(ai, out):
    for name in sorted(vars(ai)):
        value = getattr(ai, name)
        if name.startswith("_") or not name.isupper() or name in SKIP:
            continue
        if isinstance(value, str):
            write(os.path.join(out, "prompts", name + ".txt"), value)
        elif isinstance(value, (int, tuple, list, dict)) and not isinstance(value, bool):
            write(os.path.join(out, "prompts", name + ".json"), dump_json(value))


def golden(ai, jsonio, out):
    def put(name, text):
        write(os.path.join(out, "golden", name), text)

    put("roles-sample.md", ROLES_SAMPLE)
    put("instructions.txt", ai.instructions_text())
    put("instructions-handoff.txt", ai.instructions_text("handoff"))
    put("instructions-kind.txt", ai.instructions_text("done", "review"))
    put("instructions-handoff-kind.txt", ai.instructions_text("handoff", "review"))
    put("rest.txt", ai.rest_text())
    put("loop.txt", ai.loop_text())
    put("loop-handoff.txt", ai.loop_text("handoff"))
    put("handoff-policy.txt", ai.handoff_policy_text("review"))
    put("skill.txt", ai.skill_text())
    put("skill-handoff.txt", ai.skill_text("handoff"))
    put("skill-kind.txt", ai.skill_text("done", "review"))
    put("relay.txt", ai.relay_text())
    put("relay-handoff.txt", ai.relay_text("handoff"))
    put("relay-kind.txt", ai.relay_text("done", "review"))
    put("relay-roles.txt", ai.relay_text(roles=ROLES_SAMPLE, in_project=True))
    put("relay-project.txt", ai.relay_text(in_project=True))
    put("orchestrator.txt", ai.orchestrator_text())
    put("orchestrator-handoff.txt", ai.orchestrator_text("handoff"))
    put("orchestrator-kind.txt", ai.orchestrator_text("done", "review"))
    put("orchestrator-session.txt", ai.orchestrator_text(session=True))
    put("orchestrator-session-handoff.txt", ai.orchestrator_text("handoff", session=True))
    put("contract.json", jsonio.dumps(ai.relay_contract()))
    put("contract-handoff.json", jsonio.dumps(ai.relay_contract("handoff")))
    put("contract-orchestrator.json", jsonio.dumps(ai.relay_contract(orchestrator=True)))
    put("contract-session.json",
        jsonio.dumps(ai.relay_contract("handoff", orchestrator=True, session=True)))
    put("hooks.json", jsonio.dumps(ai.hooks_settings()))
    put("pin-mismatch.txt", ai.pin_mismatch(12))


def main():
    parser = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    parser.add_argument("--py-src", required=True, help="the Python checkout's src directory")
    parser.add_argument("--out", required=True, help="the directory to write into")
    args = parser.parse_args()
    if not os.path.isdir(os.path.join(args.py_src, "slicer")):
        print(f"Error: {args.py_src} has no slicer package", file=sys.stderr)
        return 1
    sys.path.insert(0, args.py_src)
    from slicer import ai, jsonio

    prompts(ai, args.out)
    golden(ai, jsonio, args.out)
    return 0


if __name__ == "__main__":
    sys.exit(main())
