"""Generate the jsonio golden files with Python's json module.

Usage: python3 gen.py [OUTDIR]

OUTDIR defaults to this script's directory. Each case in CASES is written as
NAME.json holding json.dumps(obj, ensure_ascii=False, indent=2) plus one
trailing newline, the format the Python slicer's jsonio writes. Each case in
LOADS_CASES is JSON text: it is written as NAME.input.txt, parsed with
json.loads, and the result is written as NAME.json the same way. Each case in
JSONL_CASES is written as NAME.jsonl holding one log record as the Python
slicer's append_jsonl writes it: json.dumps(obj, ensure_ascii=False) (default
separators ", " and ": ", no indent) plus one newline.

The Go tests in golden_test.go build the same values; keep both in step.
TestGoldens_MatchPythonGenerator runs this script and compares its output with
the committed files. `go test ./internal/jsonio/ -run TestGoldens -update`
rewrites them.

Characters that are hard to see, and JSON escapes, are built with chr() and
BS so that this file stays plain ASCII apart from a few visible letters.
"""

import json
import os
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
BS = "\\"


def esc(hex4):
    """A JSON \\u escape for the four hex digits hex4."""
    return BS + "u" + hex4


CASES = {
    "unicode_control": {
        "ascii": "plain text",
        "control": "".join(chr(c) for c in range(0x20)),
        "del": chr(0x7F),
        "quote_backslash_slash": '"' + BS + "/",
        "html": "<a href='x'>&amp;</a>",
        "latin": "café naïve",
        "cjk": "日本語",
        "emoji": chr(0x1F600) + chr(0x1F44D) + chr(0x1F3FD),
        "line_separators": chr(0x2028) + chr(0x2029),
        "bom_nbsp": chr(0xFEFF) + chr(0xA0),
        "keys": {"tab\tkey": 1, "ключ": 2, "": 3, "nl\n": 4},
    },
    "empty_containers": {
        "object": {},
        "array": [],
        "nested": [{}, [], [[]], {"a": {}}],
        "string": "",
    },
    "empty_object": {},
    "empty_array": [],
    "floats": [
        0.0,
        -0.0,
        1.0,
        -1.5,
        0.1,
        0.30000000000000004,
        100.0,
        3.141592653589793,
        1234.5678,
        0.001,
        1e-4,
        1e-5,
        2.5e-7,
        1e15,
        9999999999999998.0,
        1e16,
        123456789012345678.0,
        1e22,
        1e100,
        1.7976931348623157e308,
        2.2250738585072014e-308,
        5e-324,
        float("nan"),
        float("inf"),
        float("-inf"),
    ],
    "structure": {
        "zeta": 1,
        "alpha": [True, False, None],
        "ints": [0, -1, 9223372036854775807, -9223372036854775808],
        "mixed": [{"b": "x", "a": [1, {"c": None}]}, "s", 2.5],
    },
}

LOADS_CASES = {
    "roundtrip": (
        '{"b": 1, "a": [1.0, 1.50, 1E2, 1e-7, 0.1e1, -0, -0.0, 0, 12345678901234567890123,\n'
        "  -98765432109876543210, 1e400, -1e400, 1e-400, -1e-400, 2.5E+3,"
        " NaN, Infinity, -Infinity],\n"
        ' "dup": 1,\n'
        ' "esc": "'
        + esc("00e9") + esc("D83D") + esc("de00")
        + BS + "n" + BS + "t" + BS + "/" + BS + '"' + BS + BS
        + BS + "b" + BS + "f" + BS + "r"
        + esc("001f") + esc("007F") + esc("2028")
        + '",\n'
        ' "k' + esc("0041") + '": 0,\n'
        ' "raw": "café 日本 ' + chr(0x2029) + '",\n'
        ' "dup": 2,\n'
        '\t"nested": {"z": {}, "y": [], "x": [ ], "w": { }},\n'
        ' "t": true, "f": false, "n": null\r\n'
        "}\n"
    ),
}


JSONL_CASES = {
    "log_record": {
        "at": "2026-12-04T15:15:23Z",
        "op": "start",
        "id": "S05",
        "by": "Jöhn Röbbins 日本",
        "fields": {
            "status": {"from": "open", "to": "started"},
            "tags": ["a", "b"],
            "empty_object": {},
            "empty_array": [],
        },
        "note": "line1\nline2\ttab " + chr(0x2028) + " \"q\" " + BS,
        "n": 1,
        "x": 2.5,
        "ok": True,
        "nil": None,
    },
}


def dump(obj):
    return json.dumps(obj, ensure_ascii=False, indent=2) + "\n"


def dump_line(obj):
    """One JSONL record as the Python slicer's append_jsonl writes it."""
    return json.dumps(obj, ensure_ascii=False) + "\n"


def write(path, text):
    with open(path, "w", encoding="utf-8", newline="\n") as f:
        f.write(text)


def main():
    outdir = sys.argv[1] if len(sys.argv) > 1 else HERE
    for name, obj in CASES.items():
        write(os.path.join(outdir, name + ".json"), dump(obj))
    for name, text in LOADS_CASES.items():
        write(os.path.join(outdir, name + ".input.txt"), text)
        write(os.path.join(outdir, name + ".json"), dump(json.loads(text)))
    for name, obj in JSONL_CASES.items():
        write(os.path.join(outdir, name + ".jsonl"), dump_line(obj))


if __name__ == "__main__":
    main()
