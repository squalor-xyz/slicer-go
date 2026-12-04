#!/usr/bin/env python3
"""Extract the Python CLI surface from a slicer checkout.

Usage: python3 -I extract.py <src_path>

Prints a JSON object with "commands", "versions" and "codes" keys.
"""

import argparse
import ast
import json
import os
import sys

# TOP is the command path of the root parser's own (global) options. The Go
# side of the drift check uses the same key.
TOP = "__top__"


def walk_parser(parser, path=TOP):
    """Walk an argparse.ArgumentParser for subcommands and flags.

    Returns a dict mapping each command path to its sorted option strings.
    The root parser's options sit under TOP. A subcommand's path is its name;
    a nested subcommand's path joins the names with "/", for example
    "relay-roles/recommend". Every subparsers action is followed, whatever
    its dest. A command with no options maps to an empty list.
    """
    result = {path: []}

    for action in parser._actions:
        if isinstance(action, argparse._SubParsersAction):
            for name, subparser in action.choices.items():
                cmd_path = name if path == TOP else f"{path}/{name}"
                result.update(walk_parser(subparser, cmd_path))
        elif action.dest != "help":
            result[path].extend(action.option_strings)

    result[path].sort()
    return result


def extract_versions(src_dir):
    """Read the four version constants from the Python source.

    Returns a dict mapping name -> value.
    """
    versions = {}

    # model.py: SCHEMA_VERSION
    try:
        with open(os.path.join(src_dir, "slicer", "model.py")) as f:
            tree = ast.parse(f.read())
        for node in ast.walk(tree):
            if isinstance(node, ast.Assign):
                for target in node.targets:
                    if isinstance(target, ast.Name) and target.id == "SCHEMA_VERSION":
                        if isinstance(node.value, ast.Constant):
                            versions["schema"] = node.value.value
    except (FileNotFoundError, KeyError):
        pass

    # config.py: SCHEMA_VERSION (different from model.py)
    try:
        with open(os.path.join(src_dir, "slicer", "config.py")) as f:
            tree = ast.parse(f.read())
        for node in ast.walk(tree):
            if isinstance(node, ast.Assign):
                for target in node.targets:
                    if isinstance(target, ast.Name) and target.id == "SCHEMA_VERSION":
                        if isinstance(node.value, ast.Constant):
                            versions["config"] = node.value.value
    except (FileNotFoundError, KeyError):
        pass

    # roles.py: ROLES_VERSION
    try:
        with open(os.path.join(src_dir, "slicer", "roles.py")) as f:
            tree = ast.parse(f.read())
        for node in ast.walk(tree):
            if isinstance(node, ast.Assign):
                for target in node.targets:
                    if isinstance(target, ast.Name) and target.id == "ROLES_VERSION":
                        if isinstance(node.value, ast.Constant):
                            versions["roles"] = node.value.value
    except (FileNotFoundError, KeyError):
        pass

    # render.py: RENDER_FORMAT
    try:
        with open(os.path.join(src_dir, "slicer", "render.py")) as f:
            tree = ast.parse(f.read())
        for node in ast.walk(tree):
            if isinstance(node, ast.Assign):
                for target in node.targets:
                    if isinstance(target, ast.Name) and target.id == "RENDER_FORMAT":
                        if isinstance(node.value, ast.Constant):
                            versions["render"] = node.value.value
    except (FileNotFoundError, KeyError):
        pass

    return versions


def _assigned_value(node, name):
    """Return the value assigned to name by an Assign or AnnAssign node."""
    if isinstance(node, ast.Assign):
        for target in node.targets:
            if isinstance(target, ast.Name) and target.id == name:
                return node.value
    elif isinstance(node, ast.AnnAssign):
        if isinstance(node.target, ast.Name) and node.target.id == name:
            return node.value
    return None


def _string_constant(node):
    """Return node's value when it is a string constant, else None."""
    if isinstance(node, ast.Constant) and isinstance(node.value, str):
        return node.value
    return None


def _string_collection(node):
    """Return the string members of a set, list or tuple literal.

    A frozenset(...), set(...), tuple(...) or list(...) call around the
    literal is unwrapped.
    """
    if (isinstance(node, ast.Call) and isinstance(node.func, ast.Name)
            and node.func.id in ("frozenset", "set", "tuple", "list")
            and len(node.args) == 1):
        node = node.args[0]
    if not isinstance(node, (ast.Set, ast.List, ast.Tuple)):
        return []
    values = (_string_constant(elt) for elt in node.elts)
    return [v for v in values if v is not None]


def _base_name(node):
    """Return the class name of a base expression such as X or mod.X."""
    if isinstance(node, ast.Name):
        return node.id
    if isinstance(node, ast.Attribute):
        return node.attr
    return None


def collect_error_codes(src_dir):
    """Collect all error codes from the Python source.

    Walks src/slicer with the ast module and collects:
    - every string literal passed as a code= keyword argument;
    - the code class attribute of SlicerError and of each class that
      derives from it, directly or through other subclasses;
    - the members of INTERNAL_CODES in errors.py.
    """
    codes = set()
    classes = []  # (name, base names, code or None)

    slicer_dir = os.path.join(src_dir, "slicer")
    for root, dirs, files in os.walk(slicer_dir):
        dirs.sort()
        for fname in sorted(files):
            if not fname.endswith(".py"):
                continue
            filepath = os.path.join(root, fname)
            try:
                with open(filepath, encoding="utf-8") as f:
                    tree = ast.parse(f.read(), filepath)
            except (FileNotFoundError, SyntaxError):
                continue

            for node in ast.walk(tree):
                if isinstance(node, ast.Call):
                    for kw in node.keywords:
                        if kw.arg == "code":
                            value = _string_constant(kw.value)
                            if value is not None:
                                codes.add(value)
                elif isinstance(node, ast.ClassDef):
                    code = None
                    for item in node.body:
                        value = _assigned_value(item, "code")
                        if value is not None:
                            code = _string_constant(value)
                    bases = {_base_name(b) for b in node.bases}
                    classes.append((node.name, bases, code))

            if filepath == os.path.join(slicer_dir, "errors.py"):
                for node in tree.body:
                    value = _assigned_value(node, "INTERNAL_CODES")
                    if value is not None:
                        codes.update(_string_collection(value))

    # Resolve SlicerError's descendants by name until no class is added.
    error_classes = {"SlicerError"}
    changed = True
    while changed:
        changed = False
        for name, bases, _ in classes:
            if name not in error_classes and bases & error_classes:
                error_classes.add(name)
                changed = True

    for name, _, code in classes:
        if name in error_classes and code is not None:
            codes.add(code)

    return sorted(codes)


def main():
    if len(sys.argv) < 2:
        print("Usage: extract.py <src_path>", file=sys.stderr)
        sys.exit(1)

    src_dir = sys.argv[1]
    if not os.path.isdir(src_dir):
        print(f"Error: {src_dir} is not a directory", file=sys.stderr)
        sys.exit(1)

    # Insert src into sys.path before importing slicer.
    sys.path.insert(0, src_dir)

    # Build the Python CLI surface.
    import slicer.cli_parser

    parser = slicer.cli_parser.build_parser()
    commands = walk_parser(parser)

    # Read version constants.
    versions = extract_versions(src_dir)

    # Collect error codes.
    codes = collect_error_codes(src_dir)

    result = {
        "commands": dict(sorted(commands.items())),
        "versions": dict(sorted(versions.items())),
        "codes": sorted(codes),
    }

    print(json.dumps(result, sort_keys=True))


if __name__ == "__main__":
    main()
