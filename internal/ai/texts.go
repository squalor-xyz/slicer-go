// Package ai is the agent surface of slicer: the quick start, the slice relay
// and orchestrator contracts, the agent skill, the Claude Code hooks snippet
// and the guard that judges a PreToolUse payload (Python ai.py). The texts are
// the constants of ai.py, dumped by generate.py into prompts/ and embedded
// here; the package ports only the assembly around them. It reads no project
// state, except that the guard looks for .slicer/config.json.
package ai

import (
	"embed"
	"encoding/json"
	"fmt"
	"strconv"
)

// promptFiles is prompts/: NAME.txt for a text constant of ai.py, NAME.json
// for a number, tuple, list or dict. generate.py writes them.
//
//go:embed prompts
var promptFiles embed.FS

// text returns the text constant name. A name generate.py did not write is a
// build defect, so it panics.
func text(name string) string {
	data, err := promptFiles.ReadFile("prompts/" + name + ".txt")
	if err != nil {
		panic(fmt.Sprintf("ai: text constant %s is not embedded (run generate.py): %v", name, err))
	}
	return string(data)
}

// decode fills v from the JSON constant name.
func decode(name string, v any) {
	data, err := promptFiles.ReadFile("prompts/" + name + ".json")
	if err != nil {
		panic(fmt.Sprintf("ai: JSON constant %s is not embedded (run generate.py): %v", name, err))
	}
	if err := json.Unmarshal(data, v); err != nil {
		panic(fmt.Sprintf("ai: JSON constant %s: %v", name, err))
	}
}

// strs returns a tuple of strings.
func strs(name string) []string {
	var out []string
	decode(name, &out)
	return out
}

func number(name string) int {
	var n int
	decode(name, &n)
	return n
}

// pairs returns a tuple of (key, text) pairs.
func pairs(name string) [][2]string {
	var raw [][]string
	decode(name, &raw)
	out := make([][2]string, len(raw))
	for i, p := range raw {
		out[i] = [2]string{p[0], p[1]}
	}
	return out
}

// step is one numbered entry of a tuple such as RELAY_STEPS.
type step struct {
	N    int
	Text string
}

// steps returns a tuple of (number, text) pairs.
func steps(name string) []step {
	var items [][]json.RawMessage
	decode(name, &items)
	out := make([]step, len(items))
	for i, item := range items {
		if err := json.Unmarshal(item[0], &out[i].N); err != nil {
			panic(fmt.Sprintf("ai: %s[%d]: %v", name, i, err))
		}
		if err := json.Unmarshal(item[1], &out[i].Text); err != nil {
			panic(fmt.Sprintf("ai: %s[%d]: %v", name, i, err))
		}
	}
	return out
}

// role is one entry of RELAY_ROLES: its key, the ledger role it records
// under (nil for the outer session) and its text.
type role struct {
	Key    string
	Ledger *string
	Text   string
}

func relayRoles() []role {
	var items [][]json.RawMessage
	decode("RELAY_ROLES", &items)
	out := make([]role, len(items))
	for i, item := range items {
		if err := json.Unmarshal(item[0], &out[i].Key); err != nil {
			panic(fmt.Sprintf("ai: RELAY_ROLES[%d]: %v", i, err))
		}
		if err := json.Unmarshal(item[1], &out[i].Ledger); err != nil {
			panic(fmt.Sprintf("ai: RELAY_ROLES[%d]: %v", i, err))
		}
		if err := json.Unmarshal(item[2], &out[i].Text); err != nil {
			panic(fmt.Sprintf("ai: RELAY_ROLES[%d]: %v", i, err))
		}
	}
	return out
}

// parts returns a dict of texts, such as ONE_SLICE_PARTS.
func parts(name string) map[string]string {
	var out map[string]string
	decode(name, &out)
	return out
}

// ContractVersion is the relay contract version this build serves, Python's
// RELAY_CONTRACT.
func ContractVersion() int { return number("RELAY_CONTRACT") }

// ContractLine is the marker both relay texts start with, such as "relay v13".
func ContractLine() string { return "relay v" + strconv.Itoa(ContractVersion()) }
